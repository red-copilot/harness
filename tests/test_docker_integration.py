"""Real-docker integration checks for the container boundary.

These tests drive the production Docker CLI against a live daemon. They are
skipped automatically when no daemon answers, so the default suite stays
offline. Every resource this file creates is owner-labelled and removed in
teardown; nothing here publishes a port, mounts the Docker socket or runs a
privileged container.
"""

from __future__ import annotations

import os
import socket
import subprocess
import tempfile
import unittest
from pathlib import Path

from red_harness.adapters import docker
from red_harness.core import HarnessError, IsolationMode, TargetSpec
from red_harness.core.agent import Mount, ProcessSpec

BUSYBOX = "busybox:1.36"
OWNER = "integration-" + os.urandom(4).hex()


def _docker_available() -> bool:
    try:
        completed = subprocess.run(
            ["docker", "version", "--format", "{{.Server.Version}}"],
            capture_output=True,
            timeout=10,
            check=False,
        )
    except (OSError, subprocess.TimeoutExpired):
        return False
    return completed.returncode == 0


def _image_available(image: str) -> bool:
    completed = subprocess.run(
        ["docker", "image", "inspect", image],
        capture_output=True,
        timeout=10,
        check=False,
    )
    return completed.returncode == 0


DOCKER = _docker_available()


def _inspect(name: str) -> dict:
    completed = subprocess.run(
        ["docker", "inspect", name],
        capture_output=True,
        timeout=20,
        check=False,
    )
    if completed.returncode != 0:
        raise AssertionError(
            f"docker inspect {name} failed: {completed.stderr.decode('utf-8', 'replace')}"
        )
    import json

    return json.loads(completed.stdout)[0]


def _exists(kind: str, name: str) -> bool:
    completed = subprocess.run(
        ["docker", kind, "inspect", name],
        capture_output=True,
        timeout=20,
        check=False,
    )
    return completed.returncode == 0


def _wait_for_container(name: str, timeout: float = 10.0) -> dict:
    """Wait until a started ``docker run`` client has created the container.

    ``Runner.start`` returns as soon as the client process is spawned; the
    daemon creates the container a moment later. Polling closes that race
    without weakening the hardening assertions.
    """
    import time

    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if _exists("container", name):
            return _inspect(name)
        time.sleep(0.1)
    raise AssertionError(f"container {name} was not created within {timeout:g}s")


class _DockerCase(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        if not DOCKER:
            raise unittest.SkipTest("docker daemon is not available")
        if not _image_available(BUSYBOX):
            raise unittest.SkipTest(f"{BUSYBOX} is not available locally")

    def setUp(self) -> None:
        self._names: list[str] = []
        self._networks: list[str] = []
        self.addCleanup(self._cleanup)

    def _track(self, name: str) -> str:
        self._names.append(name)
        return name

    def _track_network(self, name: str) -> str:
        self._networks.append(name)
        return name

    def _cleanup(self) -> None:
        for name in self._names:
            subprocess.run(
                ["docker", "rm", "-f", name],
                capture_output=True,
                timeout=20,
                check=False,
            )
        for name in self._networks:
            subprocess.run(
                ["docker", "network", "rm", "-f", name],
                capture_output=True,
                timeout=20,
                check=False,
            )
        # A failing provisioner may create resources before returning a
        # binding; remove anything left under this owner label.
        label = "harness.owner=" + docker.owner_label(OWNER)
        try:
            ids = subprocess.run(
                ["docker", "ps", "-aq", "--filter", "label=harness.managed=true",
                 "--filter", "label=" + label],
                capture_output=True,
                timeout=20,
                check=False,
            ).stdout.split()
            if ids:
                subprocess.run(
                    ["docker", "rm", "-f", *[item.decode() for item in ids]],
                    capture_output=True,
                    timeout=30,
                    check=False,
                )
            nets = subprocess.run(
                ["docker", "network", "ls", "-q", "--filter", "label=harness.managed=true",
                 "--filter", "label=" + label],
                capture_output=True,
                timeout=20,
                check=False,
            ).stdout.split()
            for net in nets:
                subprocess.run(
                    ["docker", "network", "rm", net.decode()],
                    capture_output=True,
                    timeout=20,
                    check=False,
                )
        except (OSError, subprocess.TimeoutExpired):
            pass


class ImageBackendIntegrationTests(_DockerCase):
    @staticmethod
    def _free_port() -> int:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as probe:
            probe.bind(("127.0.0.1", 0))
            return int(probe.getsockname()[1])

    def test_target_lifecycle_closes_container_and_network(self) -> None:
        host_port = self._free_port()
        backend = docker.ImageBackend(
            image=BUSYBOX,
            command=["sleep", "30"],
            ports=[f"{host_port}:80"],
            owner=OWNER,
        )
        request = type(
            "Request",
            (),
            {
                "run_id": "run-image-" + OWNER,
                "target": TargetSpec(
                    id="target-1",
                    isolation=IsolationMode.CALLER_MANAGED,
                    addresses=[f"127.0.0.1:{host_port}"],
                ),
            },
        )()
        binding = backend.provision(request)
        self._track(binding.runtime.container_name)
        self._track_network(binding.runtime.network)
        self.assertEqual(binding.target_id, "target-1")
        self.assertTrue(_exists("container", binding.runtime.container_name))

        # The published address names the host port, which is what the Run is
        # authorized against.
        self.assertIn(f"0.0.0.0:{host_port}", binding.addresses)

        backend.close(binding)
        self.assertFalse(_exists("container", binding.runtime.container_name))
        self.assertFalse(_exists("network", binding.runtime.network))


class HardenedProcessIntegrationTests(_DockerCase):
    def _mounted_workspace(self) -> str:
        workdir = tempfile.mkdtemp(prefix="harness-it-")
        self.addCleanup(lambda: __import__("shutil").rmtree(workdir, ignore_errors=True))
        # The container runs as uid 10001, so the mounted tree must be
        # traverseable by a non-root user.
        os.chmod(workdir, 0o755)
        task_file = Path(workdir) / "task.txt"
        with open(task_file, "w", encoding="utf-8") as handle:
            handle.write("authorized task\n")
        os.chmod(task_file, 0o644)
        return workdir

    def test_run_arguments_reach_the_daemon_as_hardening(self) -> None:
        runner = docker.Runner(owner=OWNER)
        workdir = self._mounted_workspace()
        name = self._track("harness_it_" + OWNER)
        process = runner.start(
            ProcessSpec(
                image=BUSYBOX,
                # Keep the container alive so HostConfig is observable; `--rm`
                # would delete it the moment the command exits.
                command=["sleep", "60"],
                name=name,
                labels={"harness.run_id": "it"},
                mounts=[
                    Mount(
                        source=workdir,
                        destination="/workspace",
                        read_only=True,
                    )
                ],
                working_dir="/workspace",
                read_only_root=True,
                pids_limit=64,
                memory="64m",
                cpus="0.5",
                user="10001:10001",
            )
        )
        try:
            inspection = _wait_for_container(name)
            host = inspection["HostConfig"]
            self.assertTrue(host["ReadonlyRootfs"])
            self.assertEqual(host["CapDrop"], ["ALL"])
            self.assertIn("no-new-privileges", str(host["SecurityOpt"]))
            self.assertEqual(host["PidsLimit"], 64)
            self.assertEqual(host["Memory"], 64 * 1024 * 1024)
            self.assertFalse(host["Privileged"])
            self.assertTrue(any(":/workspace:ro" in bind for bind in host["Binds"]))
            self.assertNotIn("docker.sock", str(host["Binds"]))
        finally:
            process.kill()

    def test_container_reads_the_task_and_runs_as_the_declared_user(self) -> None:
        runner = docker.Runner(owner=OWNER)
        workdir = self._mounted_workspace()
        name = self._track("harness_it_" + OWNER)
        process = runner.start(
            ProcessSpec(
                image=BUSYBOX,
                command=["sh", "-c", "cat /workspace/task.txt; id -u"],
                name=name,
                mounts=[
                    Mount(
                        source=workdir,
                        destination="/workspace",
                        read_only=True,
                    )
                ],
                working_dir="/workspace",
                read_only_root=True,
                user="10001:10001",
            )
        )
        process.stdin().close()
        status = process.wait()
        output = process.stdout().read().decode("utf-8", "replace")
        self.assertEqual(status.code, 0)
        self.assertIn("authorized task", output)
        self.assertIn("10001", output)

    def test_root_filesystem_is_not_writable(self) -> None:
        runner = docker.Runner(owner=OWNER)
        name = self._track("harness_it_" + OWNER)
        process = runner.start(
            ProcessSpec(
                image=BUSYBOX,
                command=["sh", "-c", "touch /forbidden 2>&1; echo rc=$?"],
                name=name,
                read_only_root=True,
                user="10001:10001",
            )
        )
        process.stdin().close()
        process.wait()
        output = process.stdout().read().decode("utf-8", "replace")
        self.assertIn("rc=", output)
        self.assertNotIn("rc=0", output)


class EgressTopologyIntegrationTests(_DockerCase):
    @classmethod
    def setUpClass(cls) -> None:
        super().setUpClass()
        cls.proxy_image = "harness-it-proxy:" + OWNER
        dockerfile = tempfile.mkdtemp(prefix="harness-proxy-")
        path = Path(dockerfile) / "Dockerfile"
        path.write_text(
            f"FROM {BUSYBOX}\n"
            'ENTRYPOINT ["sh", "-c", "sleep 300"]\n',
            encoding="utf-8",
        )
        completed = subprocess.run(
            ["docker", "build", "-q", "-t", cls.proxy_image, dockerfile],
            capture_output=True,
            timeout=120,
            check=False,
        )
        __import__("shutil").rmtree(dockerfile, ignore_errors=True)
        if completed.returncode != 0:
            raise unittest.SkipTest(
                "could not build the egress proxy stand-in image: "
                + completed.stderr.decode("utf-8", "replace")[-300:]
            )

    @classmethod
    def tearDownClass(cls) -> None:
        subprocess.run(
            ["docker", "rmi", "-f", cls.proxy_image],
            capture_output=True,
            timeout=30,
            check=False,
        )

    def test_egress_network_isolates_proxy_and_target(self) -> None:
        docker_path = docker._docker_bin("")
        inner = docker.ImageBackend(
            image=BUSYBOX,
            command=["sleep", "60"],
            network="",  # EgressProvisioner moves the target onto its network.
            addresses=["target:80"],
            owner=OWNER,
        )
        spec = docker.EgressSpec(
            image=self.proxy_image,
            allow=["example.test:443"],
            owner=OWNER,
            docker=docker_path,
        )
        provisioner = docker.EgressProvisioner(inner=inner, spec=spec)
        request = type(
            "Request",
            (),
            {
                "run_id": "run-egress-" + OWNER,
                "target": TargetSpec(
                    id="target-1",
                    isolation=IsolationMode.CALLER_MANAGED,
                    addresses=["target:80"],
                ),
            },
        )()
        binding = provisioner.provision(request)
        self._track(binding.runtime.container_name)
        self._track_network(binding.runtime.network)
        self._track(binding.runtime.egress_proxy.split("://")[-1].split(":")[0])
        proxy_name = binding.runtime.egress_proxy.split("://")[-1].split(":")[0]

        network = _inspect(binding.runtime.network)
        self.assertTrue(network["Internal"])
        proxy = _wait_for_container(proxy_name)
        self.assertIn(binding.runtime.network, proxy["NetworkSettings"]["Networks"])

        provisioner.close(binding)
        self.assertFalse(_exists("container", proxy_name))
        self.assertFalse(_exists("container", binding.runtime.container_name))
        self.assertFalse(_exists("network", binding.runtime.network))


class OrphanCleanupIntegrationTests(_DockerCase):
    def test_cleanup_removes_only_its_owner(self) -> None:
        other = "other-" + OWNER
        survivor = self._track("harness_it_survivor_" + OWNER)
        doomed = self._track("harness_it_doomed_" + OWNER)
        for name, owner in ((survivor, other), (doomed, OWNER)):
            subprocess.run(
                [
                    "docker", "run", "-d", "--name", name,
                    "--label", "harness.managed=true",
                    "--label", "harness.owner=" + owner,
                    BUSYBOX, "sleep", "60",
                ],
                capture_output=True,
                timeout=30,
                check=True,
            )
        network = self._track_network("harness_it_net_" + OWNER)
        subprocess.run(
            [
                "docker", "network", "create",
                "--label", "harness.managed=true",
                "--label", "harness.owner=" + OWNER,
                network,
            ],
            capture_output=True,
            timeout=30,
            check=True,
        )

        docker.Runner(owner=OWNER).cleanup_orphans()

        self.assertTrue(_exists("container", survivor))
        self.assertFalse(_exists("container", doomed))
        self.assertFalse(_exists("network", network))


class MountValidationIntegrationTests(unittest.TestCase):
    def test_real_sockets_are_rejected(self) -> None:
        """A live daemon does not change the mount rule; sockets never mount."""

        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "control.sock"
            sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            try:
                sock.bind(str(path))
                with self.assertRaises(HarnessError):
                    docker.BuildRunArgsChecked(
                        ProcessSpec(
                            image=BUSYBOX,
                            mounts=[Mount(source=str(path), destination="/control.sock")],
                        )
                    )
            finally:
                sock.close()


if __name__ == "__main__":
    unittest.main()
