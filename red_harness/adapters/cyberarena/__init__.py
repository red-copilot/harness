"""Cyber Arena platform adapter.

One platform, two APIs with separate credentials:

* the management plane (``https://cyber-arena.chaitin.cn/v1``) is reachable
  from the public network and authenticated with a personal access token
  (``Authorization: Bearer arena_pat_...``);
* the solver plane (``http://<attempt-address>:8090/openapi/v1``) is reachable
  only through the attempt tunnel and authenticated with a scoped solver token
  (``Authorization: Bearer st_...``).

The kernel never sees either token or the platform's JSON: it sees a
:class:`~red_harness.engine.ports.TargetProvisioner` and a
:class:`~red_harness.engine.ports.Verifier`. Platform names stay in this
package and in ``examples/cyberarena``; ``core`` and ``engine`` stay
platform-free.

Submission truth
----------------
The management submission endpoint answers ``correct: true`` even for a flag
the platform then records as ``rejected``; the echo is not the verdict. This
adapter therefore treats the platform's own read-back (``correctFlagCount`` /
``correct_flag_count`` / ``is_completed``) as the authority and only counts a
submission as accepted when that count moved, or when the platform reports the
submission as a duplicate of an already-accepted flag. An explicit
``rejected`` verdict is always a rejection.
"""

from __future__ import annotations

from typing import Any, Callable

from .config import CyberArenaConfig
from .management import ManagementClient
from .provisioner import ChallengeProvisioner
from .solver import SolverClient
from .verifier import FlagVerifier

__all__ = [
    "ChallengeProvisioner",
    "CyberArenaConfig",
    "FlagVerifier",
    "ManagementClient",
    "SolverClient",
    "client_for",
    "register",
]


def client_for(config: CyberArenaConfig, token: str) -> Any:
    """Return the client for the configured API plane."""

    if config.api == "management":
        return ManagementClient(config, token)
    return SolverClient(config, token)


def register(register_target: Callable[[str, object], None]) -> None:
    """Register the ``cyberarena`` target backend.

    The composition root passes ``config.register_target_backend``; the call is
    idempotent and tests may repeat it without relying on import order.
    """

    register_target("cyberarena", _factory)


def _factory(config: Any, owner: str) -> ChallengeProvisioner:
    platform = getattr(config, "platform", None)
    if not isinstance(platform, dict):
        raise ValueError("target.platform must be a mapping for kind cyberarena")
    decoded = CyberArenaConfig.from_dict(platform)
    return ChallengeProvisioner(decoded)
