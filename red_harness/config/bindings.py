"""Platform-specific target/verifier bindings (Cyber Arena)."""

from __future__ import annotations

from typing import Any, Optional

from ..core import HarnessError, ScopeManifest
from .decode import _duration_seconds
from .target import TargetFileConfig

# --- platform bindings --------------------------------------------------------


def _cyberarena_platform(
    target: TargetFileConfig, scope: Optional[ScopeManifest]
) -> tuple[Optional[Any], str]:
    """Decode the ``cyberarena`` target binding and resolve its credential.

    The attempt identity is required to equal ``scope.authorization_ref``:
    both are persisted in the manifest, so a resume cannot silently point the
    same Run at a different attempt. The token is resolved once here, before
    any Run exists, and only the value is returned for redaction registration.
    """

    if target.kind.lower() != "cyberarena":
        return None, ""
    if target.platform is None:
        raise HarnessError("target.platform is required for kind cyberarena")
    from ..adapters.cyberarena import CyberArenaConfig

    platform = CyberArenaConfig.from_dict(target.platform)
    platform.validate()
    if not platform.challenge:
        raise HarnessError("target.platform.challenge is required for kind cyberarena")
    if platform.challenge != target.id:
        raise HarnessError(
            f"target.platform.challenge {platform.challenge!r} does not match "
            f"target.id {target.id!r}"
        )
    if scope is None:
        raise HarnessError(
            "kind cyberarena requires a scope manifest binding the attempt "
            "(authorization_ref must equal target.platform.attempt)"
        )
    if scope.authorization_ref != platform.attempt:
        raise HarnessError(
            f"scope.authorization_ref {scope.authorization_ref!r} does not match "
            f"target.platform.attempt {platform.attempt!r}"
        )
    if scope.egress is not None and scope.egress.enforce:
        raise HarnessError(
            "kind cyberarena cannot enforce scope egress: the harness owns no "
            "network ACL, the caller owns the attempt tunnel"
        )
    token = platform.resolve_token()
    return platform, token


def _cyberarena_verifier(data: dict, platform: Optional[Any]) -> Any:
    if platform is None:
        raise HarnessError("verifier kind cyberarena requires target kind cyberarena")
    allowed = {"kind", "base_url", "token_env", "timeout"}
    unknown = sorted(set(data) - allowed)
    if unknown:
        raise HarnessError(f"verifier: unknown field {unknown[0]!r}")
    from ..adapters.cyberarena import CyberArenaConfig, FlagVerifier

    overrides: dict[str, Any] = {}
    if data.get("base_url"):
        overrides["base_url"] = str(data["base_url"])
    if data.get("token_env"):
        overrides["token_env"] = str(data["token_env"])
    config = CyberArenaConfig(
        api=platform.api,
        base_url=overrides.get("base_url", platform.base_url),
        token_env=overrides.get("token_env", platform.token_env),
        attempt=platform.attempt,
        challenge=platform.challenge,
        start_timeout=platform.start_timeout,
        close_timeout=platform.close_timeout,
        request_timeout=_duration_seconds(data.get("timeout"))
        or platform.request_timeout,
        wait_interval=platform.wait_interval,
    )
    config.validate()
    token = config.resolve_token()
    return FlagVerifier(config, token=token)
