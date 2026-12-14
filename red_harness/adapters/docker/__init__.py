"""Docker target provisioners, agent-process starter, egress enforcement.

Python port of ``sandbox/docker/*.go``. This package owns the container
boundary: target lifecycle (image/compose/external), the hardened Docker CLI
arguments used to start agent processes, egress allowlist enforcement and
owner-scoped orphan cleanup.

Trust invariants preserved from the Go implementation and ``AGENTS.md``
----------------------------------------------------------------------
* Containers never receive the Docker socket. The mount validator rejects
  ``docker.sock``, ``/var/run`` and ``/run`` (including through symlinks).
* Agent containers get a read-only root filesystem when requested, a bounded
  ``/tmp`` tmpfs, ``--cap-drop ALL``, ``--security-opt no-new-privileges``,
  optional pids/memory/cpu limits, and never ``--privileged``.
* Secret values reach the container through the Docker client's environment,
  never argv. The Docker CLI is invoked with argument lists only.
* Target authorization identity (:class:`TargetSpec`) is separate from the
  runtime binding (:class:`TargetRuntime`); provisioners only add runtime
  details and copy the authorized id/isolation.
* Unknown target kinds/options fail closed (see :func:`register` and
  :func:`red_harness.config.build_target`).

The aggregate modules are ``cli`` (argument construction and the mount
validator), ``process`` (the agent-process starter), ``provisioners`` (image,
compose, external) and ``egress`` (the allowlist proxy); ``register`` wires the
built-in kinds. This package re-exports their historical single-module surface,
including ``_docker_bin``, which a test reaches directly.
"""

from __future__ import annotations

from .cli import *  # noqa: F401,F403
from .cli import _docker_bin  # noqa: F401  (reached by tests)
from .egress import *  # noqa: F401,F403
from .process import *  # noqa: F401,F403
from .provisioners import *  # noqa: F401,F403
from .register import *  # noqa: F401,F403

__all__ = [
    "ComposeBackend",
    "EgressProvisioner",
    "EgressSpec",
    "ExternalBackend",
    "ImageBackend",
    "ProcessExit",
    "Runner",
    "BuildRunArgs",
    "BuildRunArgsChecked",
    "ValidateMount",
    "ValidateEgressAddresses",
    "OwnerForDatabase",
    "New",
    "NewWithOwner",
    "default_owner",
    "normalize_publish",
    "owner_label",
    "register",
    "EgressTargetAlias",
]
