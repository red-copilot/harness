"""Tests for the Docker target/process adapter.

Scenario-for-scenario port of ``sandbox/docker/*_test.go``. The Docker binary is
replaced by a temporary shell script, so no daemon is required.
"""

import os
import socket
import stat
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from red_harness.adapters import docker
from red_harness.adapters.docker import (
    ComposeBackend,
    EgressProvisioner,
    EgressSpec,
    ExternalBackend,
    ImageBackend,
    ProcessExit,
    Runner,
    ValidateEgressAddresses,
)
from red_harness.agent import ProcessSpec
from red_harness.config import TargetFileConfig, build_target
from red_harness.core import (
    HarnessError,
    IsolationMode,
    Mount,
    TargetBinding,
    TargetRuntime,
    TargetSpec,
)
from red_harness.engine.ports import ProvisionRequest


def _write_executable(path: Path, script: str) -> str:
    path.write_text(script, encoding="utf-8")
    path.chmod(0o755)
    return str(path)


def _request(run_id="run-1", target_id="target-1", addresses=None):
    return ProvisionRequest(
        run_id=run_id,
        task=None,
        target=TargetSpec(
            id=target_id,
            isolation=IsolationMode.CALLER_MANAGED,
            addresses=list(addresses or []),
        ),
        policy=None,
    )


class FakeDockerMixin(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self._tmp.cleanup)
        self.dir = Path(self._tmp.name)

    def fake_docker(self, body: str) -> str:
        return _write_executable(self.dir / "docker", "#!/bin/sh\n" + body)

    def read(self, path) -> str:
        try:
            return Path(path).read_text(encoding="utf-8")
        except FileNotFoundError:
            return ""


class ImageBackendTests(FakeDockerMixin):
    def test_keeps_secret_values_out_of_argv(self):
        argv_path = self.dir / "argv"
        env_path = self.dir / "env"
        docker_path = self.fake_docker(
            'printf \'%s\\n\' "$@" > "$FAKE_DOCKER_ARGV"\n'
            'printf \'%s\' "$TARGET_SECRET" > "$FAKE_DOCKER_ENV"\n'
            "echo fake-container\n"
        )
        secret = "s3cr3t-target-value"
        backend = ImageBackend(
            docker=docker_path,
            image="kali:local",
            network="host",
            name="harness_target_test",
            env={"TARGET_SECRET": secret},
        )
        with mock.patch.dict(
            os.environ,
            {"FAKE_DOCKER_ARGV": str(argv_path), "FAKE_DOCKER_ENV": str(env_path)},
        ):
            backend.provision(_request())

        argv = argv_path.read_text(encoding="utf-8")
        self.assertNotIn(secret, argv)
        self.assertIn("-e\nTARGET_SECRET\n", argv)
        self.assertEqual(env_path.read_text(encoding="utf-8"), secret)

    def test_labels_owner(self):
        log = self.dir / "argv"
        docker_path = self.fake_docker(f'printf \'%s\\n\' "$@" >> "{log}"\n')
        backend = ImageBackend(
            docker=docker_path,
            image="kali:local",
            network="host",
            name="harness_target_test",
            owner="node-a",
        )
        backend.provision(_request())
        self.assertIn("harness.owner=node-a", log.read_text(encoding="utf-8"))

    def test_provision_failure_cleans_up_network(self):
        log = self.dir / "docker.log"
        docker_path = self.fake_docker(
            f'printf \'%s\\n\' "$*" >> "{log}"\n'
            'if [ "$1" = run ]; then echo target failed >&2; exit 9; fi\n'
            "exit 0\n"
        )
        backend = ImageBackend(docker=docker_path, image="target:test")
        with self.assertRaises(HarnessError):
            backend.provision(_request())
        self.assertIn("network rm", log.read_text(encoding="utf-8"))

    def test_close_is_idempotent(self):
        docker_path = self.fake_docker("exit 0\n")
        backend = ImageBackend(docker=docker_path)
        target = TargetBinding(
            target_id="target",
            runtime=TargetRuntime(container_name="c", network="n"),
        )
        backend.close(target)
        backend.close(target)

    def test_close_propagates_cleanup_errors(self):
        docker_path = self.fake_docker(
            'if [ "$1" = rm ]; then echo container-rm-failed >&2; exit 7; fi\n'
            'if [ "$1" = network ]; then echo network-rm-failed >&2; exit 8; fi\n'
            "exit 0\n"
        )
        backend = ImageBackend(docker=docker_path)
        target = TargetBinding(
            target_id="target",
            runtime=TargetRuntime(container_name="container", network="network"),
        )
        with self.assertRaises(HarnessError) as ctx:
            backend.close(target)
        message = str(ctx.exception)
        self.assertIn("container", message)
        self.assertIn("network", message)


class ComposeBackendTests(FakeDockerMixin):
    def test_labels_every_service_and_removes_override(self):
        log = self.dir / "argv"
        docker_path = self.fake_docker(
            f'printf \'%s\\n\' "$*" >> "{log}"\n'
            'case "$*" in *"config --services"*) printf \'web\\napi\\n\' ;; esac\n'
            "exit 0\n"
        )
        compose_file = self.dir / "compose.yaml"
        compose_file.write_text("services: {}\n", encoding="utf-8")

        backend = ComposeBackend(
            docker=docker_path, file=str(compose_file), owner="node-a"
        )
        target = backend.provision(_request())

        self.assertIsNotNone(target.runtime)
        self.assertTrue(target.runtime.compose_override)
        override = Path(target.runtime.compose_override).read_text(encoding="utf-8")
        for want in ('"web"', '"api"', "harness.managed", "harness.owner", "node-a", "run-1"):
            self.assertIn(want, override)
        self.assertIn(
            target.runtime.compose_override, log.read_text(encoding="utf-8")
        )

        backend.close(target)
        self.assertFalse(Path(target.runtime.compose_override).exists())


class BuildRunArgsTests(FakeDockerMixin):
    def test_hardens_and_scopes_container(self):
        args = docker.BuildRunArgs(
            ProcessSpec(
                image="harness/pi:test",
                command=["pi", "--mode", "rpc"],
                env={"A": "1"},
                network="host",
                cap_add=["NET_RAW"],
                mounts=[
                    Mount(source="/host/task", destination="/task", read_only=True),
                    Mount(source="/host/ws", destination="/workspace"),
                ],
                name="harness_pi_test",
                labels={"harness.run_id": "r1", "harness.session_id": "s1"},
                working_dir="/workspace",
                user="1000:1000",
                read_only_root=True,
                pids_limit=256,
                memory="2g",
                cpus="2",
            )
        )
        joined = " ".join(args)
        for want in [
            "run --rm -i",
            "--name harness_pi_test",
            "--label harness.managed=true",
            "--label harness.run_id=r1",
            "--network host",
            "--read-only",
            "--cap-drop ALL",
            "--cap-add NET_RAW",
            "--security-opt no-new-privileges",
            "--pids-limit 256",
            "--memory 2g",
            "--cpus 2",
            "-v /host/task:/task:ro",
            "-v /host/ws:/workspace",
            "-w /workspace",
            "--user 1000:1000",
            "-e A",
            "harness/pi:test pi --mode rpc",
        ]:
            self.assertIn(want, joined)
        self.assertNotIn("docker.sock", joined)
        self.assertNotIn("--privileged", joined)
        self.assertIn("--tmpfs /tmp:rw,nosuid,nodev,size=256m", joined)

    def test_rejects_missing_image(self):
        with self.assertRaises(HarnessError):
            docker.BuildRunArgsChecked(ProcessSpec())

    def test_rejects_docker_socket_mounts(self):
        socket_file = self.dir / "docker.sock"
        socket_file.write_bytes(b"")
        link = self.dir / "socket-link"
        os.symlink(socket_file, link)
        real_sock = self.dir / "real.sock"
        sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        try:
            sock.bind(str(real_sock))
            self.assertTrue(stat.S_ISSOCK(os.stat(real_sock).st_mode))
            mounts = [
                Mount(source="/", destination="/host"),
                Mount(source="/var", destination="/host-var"),
                Mount(source="/run", destination="/host-run"),
                Mount(
                    source="/var/run/docker.sock",
                    destination="/var/run/docker.sock",
                ),
                Mount(source=str(socket_file), destination="/run/docker.sock"),
                Mount(source=str(link), destination="/tmp/control.sock"),
                Mount(source="/var/run", destination="/host-run"),
                Mount(source=str(real_sock), destination="/tmp/real.sock"),
            ]
            for mount in mounts:
                with self.subTest(mount=mount):
                    with self.assertRaises(HarnessError):
                        docker.BuildRunArgsChecked(
                            ProcessSpec(image="image", mounts=[mount])
                        )
        finally:
            sock.close()

    def test_rejects_mounts_missing_source_or_destination(self):
        with self.assertRaises(HarnessError):
            docker.BuildRunArgsChecked(
                ProcessSpec(image="image", mounts=[Mount(source="", destination="")])
            )


class PublishTests(unittest.TestCase):
    def test_publish_is_validated_before_docker(self):
        cases = {
            "host to container": ("4444:4444", "4444:4444/tcp", False),
            "explicit address": ("10.0.0.5:4444:4444", "10.0.0.5:4444:4444/tcp", False),
            "udp": ("53:53/udp", "53:53/udp", False),
            "empty": ("", "", True),
            "missing container": ("4444", "", True),
            "port out of range": ("70000:4444", "", True),
            "non numeric": ("http:4444", "", True),
            "unknown protocol": ("4444:4444/sctp", "", True),
            "bad address": ("localhost:4444:4444", "", True),
            "too many colon groups": ("a:b:4444:4444", "", True),
        }
        for name, (mapping, want, want_err) in cases.items():
            with self.subTest(name=name):
                if want_err:
                    with self.assertRaises(HarnessError):
                        docker.BuildRunArgsChecked(
                            ProcessSpec(image="image", publish=[mapping])
                        )
                    continue
                args = docker.BuildRunArgsChecked(
                    ProcessSpec(image="image", publish=[mapping])
                )
                self.assertIn("--publish " + want, " ".join(args))

    def test_no_publish_adds_no_flag(self):
        args = docker.BuildRunArgs(ProcessSpec(image="image"))
        self.assertNotIn("--publish", " ".join(args))


class CleanupOrphanTests(FakeDockerMixin):
    def test_cleanup_is_owner_scoped(self):
        log = self.dir / "docker.log"
        docker_path = self.fake_docker(f'printf \'%s\\n\' "$*" >> "{log}"\nexit 0\n')
        runner = Runner(docker=docker_path, owner="node-a")
        runner.cleanup_orphans()
        data = log.read_text(encoding="utf-8")
        self.assertIn("label=harness.managed=true", data)
        self.assertIn("label=harness.owner=node-a", data)

    def test_cleanup_refuses_empty_owner(self):
        runner = Runner(docker="docker")
        with self.assertRaises(HarnessError) as ctx:
            runner.cleanup_orphans()
        self.assertIn("database-scoped owner", str(ctx.exception))

    def test_cleanup_removes_only_the_scoped_ids(self):
        log = self.dir / "docker.log"
        docker_path = self.fake_docker(
            f'printf \'%s\\n\' "$*" >> "{log}"\n'
            'case "$1" in\n'
            '  ps) printf "abc\\ndef\\n" ;;\n'
            '  network) if [ "$2" = ls ]; then printf "net1\\n"; fi ;;\n'
            "esac\n"
            "exit 0\n"
        )
        Runner(docker=docker_path, owner="node-a").cleanup_orphans()
        data = log.read_text(encoding="utf-8")
        self.assertIn("rm -f abc def", data)
        self.assertIn("network rm net1", data)


class OwnerTests(unittest.TestCase):
    def test_owner_for_database_is_stable_and_path_scoped(self):
        base = docker.OwnerForDatabase("/tmp/harness-a/harness.db")
        self.assertTrue(base)
        self.assertEqual(
            docker.OwnerForDatabase("/tmp/harness-a/./harness.db"), base
        )
        self.assertNotEqual(
            docker.OwnerForDatabase("/tmp/harness-b/harness.db"), base
        )

    def test_new_with_owner_defaults(self):
        self.assertTrue(docker.NewWithOwner("").owner)
        self.assertEqual(docker.NewWithOwner("node-a").owner, "node-a")


class ExternalBackendTests(unittest.TestCase):
    def test_external_backend_copies_authorized_addresses(self):
        target = TargetSpec(
            id="target-1",
            isolation=IsolationMode.CALLER_MANAGED,
            addresses=["10.0.0.1:80"],
        )
        binding = ExternalBackend().provision(_request())
        # Empty backend target falls back to the request target.
        self.assertEqual(binding.target_id, "target-1")
        self.assertEqual(binding.isolation, IsolationMode.CALLER_MANAGED)
        self.assertEqual(binding.addresses, [])
        self.assertIsNone(binding.runtime)

        explicit = ExternalBackend(target=target)
        binding = explicit.provision(_request())
        self.assertEqual(binding.target_id, "target-1")
        self.assertEqual(binding.addresses, ["10.0.0.1:80"])
        explicit.close(binding)

    def test_provisioners_are_not_completion_authorities(self):
        for backend in (ExternalBackend(), ImageBackend(), ComposeBackend()):
            self.assertFalse(hasattr(backend, "observe"))
            self.assertTrue(hasattr(backend, "provision"))
            self.assertTrue(hasattr(backend, "close"))


class _InnerProvisioner:
    def __init__(self, binding):
        self.binding = binding
        self.closed = 0

    def provision(self, request):
        return self.binding

    def close(self, binding):
        self.closed += 1
        return None


def _container_binding(addresses=None):
    return TargetBinding(
        target_id="target-1",
        addresses=list(addresses or ["target:18080"]),
        isolation=IsolationMode.CALLER_MANAGED,
        runtime=TargetRuntime(
            container_name="harness_target_run1", network="harness_net_run1"
        ),
    )


class EgressTests(FakeDockerMixin):
    def test_builds_a_controlled_exit(self):
        log = self.dir / "docker.log"
        docker_path = self.fake_docker(f'printf \'%s\\n\' "$*" >> "{log}"\nexit 0\n')
        inner = _InnerProvisioner(_container_binding())
        provisioner = EgressProvisioner(
            inner=inner,
            spec=EgressSpec(
                docker=docker_path,
                image="harness-egress:test",
                allow=["api.provider.test:443"],
                owner="owner",
            ),
        )
        binding = provisioner.provision(_request(run_id="run1"))
        self.assertEqual(
            binding.runtime.egress_proxy, "http://harness_egress_proxy_run1:3128"
        )
        self.assertEqual(binding.runtime.network, "harness_egress_run1")
        data = log.read_text(encoding="utf-8")
        for want in [
            "network create --internal",
            "network connect --alias target harness_egress_run1 harness_target_run1",
            "run -d --name harness_egress_proxy_run1 --network bridge",
            "--allow api.provider.test:443",
            "network connect harness_egress_run1 harness_egress_proxy_run1",
            "network disconnect harness_net_run1 harness_target_run1",
        ]:
            self.assertIn(want, data)
        self.assertEqual(binding.runtime.original_network, "harness_net_run1")
        provisioner.close(binding)
        closed = log.read_text(encoding="utf-8")
        self.assertIn("network disconnect harness_egress_run1 harness_target_run1", closed)
        self.assertIn("network rm -f harness_egress_run1", closed)
        self.assertEqual(binding.runtime.network, "harness_net_run1")

    def test_proxy_start_failure_cleans_internal_network_and_target(self):
        log = self.dir / "docker-fail.log"
        docker_path = self.fake_docker(
            f'printf \'%s\\n\' "$*" >> "{log}"\n'
            'case "$*" in *"run -d --name harness_egress_proxy"*) exit 1;; esac\n'
            'exit 0\n'
        )
        inner = _InnerProvisioner(_container_binding())
        provisioner = EgressProvisioner(
            inner=inner,
            spec=EgressSpec(
                docker=docker_path,
                image="harness-egress:test",
                allow=["api.provider.test:443"],
                owner="owner",
            ),
        )
        with self.assertRaises(HarnessError):
            provisioner.provision(_request(run_id="run1"))
        data = log.read_text(encoding="utf-8")
        self.assertIn("network rm -f harness_egress_run1", data)
        self.assertIn("network disconnect harness_egress_run1 harness_target_run1", data)
        self.assertEqual(inner.closed, 1)

    def test_refuses_non_container_target(self):
        docker_path = self.fake_docker("exit 0\n")
        binding = TargetBinding(
            target_id="target-1", isolation=IsolationMode.CALLER_MANAGED
        )
        inner = _InnerProvisioner(binding)
        provisioner = EgressProvisioner(
            inner=inner,
            spec=EgressSpec(
                docker=docker_path, image="harness-egress:test", allow=["api:443"]
            ),
        )
        with self.assertRaises(HarnessError):
            provisioner.provision(_request(run_id="run1"))
        self.assertEqual(inner.closed, 1)

    def test_spec_validate(self):
        cases = {
            "no image": EgressSpec(allow=["api:443"]),
            "no allow": EgressSpec(image="harness-egress:test"),
            "empty entry": EgressSpec(image="harness-egress:test", allow=[" "]),
            "bad port": EgressSpec(
                image="harness-egress:test", allow=["api:443"], proxy_port=70000
            ),
        }
        for name, spec in cases.items():
            with self.subTest(name=name):
                with self.assertRaises(HarnessError):
                    spec.validate()
        EgressSpec(image="harness-egress:test", allow=["api:443"]).validate()

    def test_requires_the_alias_address(self):
        docker_path = self.fake_docker("exit 0\n")
        inner = _InnerProvisioner(_container_binding(["0.0.0.0:18080"]))
        provisioner = EgressProvisioner(
            inner=inner,
            spec=EgressSpec(
                docker=docker_path, image="harness-egress:test", allow=["api:443"]
            ),
        )
        with self.assertRaises(HarnessError):
            provisioner.provision(_request(run_id="run1"))
        self.assertEqual(inner.closed, 1)

    def test_validate_egress_addresses(self):
        ValidateEgressAddresses(["target:18080"])
        ValidateEgressAddresses(["target:443"])
        for bad in ([], ["0.0.0.0:18080"], ["target"], ["target:"]):
            with self.subTest(bad=bad):
                with self.assertRaises(HarnessError):
                    ValidateEgressAddresses(bad)


class RunnerStartTests(FakeDockerMixin):
    def test_start_round_trip(self):
        docker_path = self.fake_docker("cat\n")
        runner = Runner(docker=docker_path)
        proc = runner.start(ProcessSpec(image="image"))
        proc.stdin().write(b"hello\n")
        proc.stdin().flush()
        proc.stdin().close()
        self.assertEqual(proc.stdout().read().strip(), b"hello")
        self.assertEqual(proc.wait().code, 0)

    def test_start_accepts_context_form(self):
        docker_path = self.fake_docker("cat\n")
        proc = Runner(docker=docker_path).start(None, ProcessSpec(image="image"))
        proc.stdin().write(b"ctx\n")
        proc.stdin().flush()
        proc.stdin().close()
        self.assertEqual(proc.stdout().read().strip(), b"ctx")
        self.assertEqual(proc.wait().code, 0)

    def test_nonzero_exit_raises_with_status(self):
        docker_path = self.fake_docker("exit 4\n")
        proc = Runner(docker=docker_path).start(ProcessSpec(image="image"))
        with self.assertRaises(ProcessExit) as ctx:
            proc.wait()
        self.assertEqual(ctx.exception.status.code, 4)

    def test_start_rejects_missing_image(self):
        with self.assertRaises(HarnessError):
            Runner(docker="docker").start(ProcessSpec())


class RegistrationTests(unittest.TestCase):
    def test_build_target_resolves_docker_kinds(self):
        import red_harness.adapters as adapters
        from red_harness import config

        adapters.register(config.register_agent_runtime, config.register_target_backend)
        image = build_target(
            TargetFileConfig(kind="image", image="kali:local"), "owner"
        )
        self.assertIsInstance(image, ImageBackend)
        compose = build_target(
            TargetFileConfig(kind="compose", compose_file="/tmp/c.yaml"), "owner"
        )
        self.assertIsInstance(compose, ComposeBackend)

    def test_unknown_kind_fails_closed(self):
        with self.assertRaises(HarnessError):
            build_target(TargetFileConfig(kind="mystery"), "owner")


if __name__ == "__main__":
    unittest.main()
