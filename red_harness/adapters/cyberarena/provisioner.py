"""Target provisioner: one Cyber Arena challenge environment per Run."""

from __future__ import annotations

import os
from typing import Any, Mapping, Optional

from ...core import HarnessError, TargetBinding
from .config import CyberArenaConfig
from .management import ManagementClient
from .solver import SolverClient

__all__ = ["ChallengeProvisioner"]


class ChallengeProvisioner:
    """Start the attempt's challenge environment and bind its addresses.

    The provisioner is deliberately thin: it validates that the Run is driving
    the challenge the platform config names, starts (or reuses) that one
    environment, and returns the addresses the agent must target. The
    platform's own slot lifecycle stays with :meth:`close`.
    """

    def __init__(
        self,
        config: CyberArenaConfig,
        *,
        token: str = "",
        client: Optional[Any] = None,
        environ: Optional[Mapping[str, str]] = None,
    ) -> None:
        self.config = config
        self._token = token
        self._client = client
        self._environ = environ

    def client(self) -> Any:
        if self._client is None:
            token = self._token or self.config.resolve_token(self._environ or os.environ)
            if self.config.api == "management":
                self._client = ManagementClient(self.config, token)
            else:
                self._client = SolverClient(self.config, token)
        return self._client

    def provision(self, request: Any) -> TargetBinding:
        target = getattr(request, "target", None)
        target_id = str(getattr(target, "id", "") or "").strip()
        isolation = str(getattr(target, "isolation", "") or "")
        if not target_id:
            raise HarnessError("cyberarena: target.id is required")
        if self.config.challenge and self.config.challenge != target_id:
            raise HarnessError(
                f"cyberarena: platform.challenge {self.config.challenge!r} "
                f"does not match target.id {target_id!r}"
            )
        if not self.config.challenge:
            self.config.challenge = target_id
        addresses = self._start(target_id)
        if not addresses:
            raise HarnessError(f"cyberarena: challenge {target_id!r} started without addresses")
        return TargetBinding(
            target_id=target_id,
            isolation=isolation,
            addresses=list(addresses),
        )

    def close(self, binding: Any) -> None:
        target_id = str(getattr(binding, "target_id", "") or "").strip()
        challenge = self.config.challenge or target_id
        if not challenge:
            raise HarnessError("cyberarena: cannot close an unbound environment")
        client = self.client()
        if self.config.api == "management":
            client.close_environment(challenge)
        else:
            client.close(challenge)

    def _start(self, challenge_id: str) -> list[str]:
        client = self.client()
        result: list[str]
        if self.config.api == "management":
            result = client.start_environment(challenge_id)
        else:
            result = client.start(challenge_id)
        return result
