"""Authorization envelope and target-address grammar, ported from
``core/v6/types_scope.go``.
"""

from __future__ import annotations

import ipaddress
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Optional

from .errors import ScopeDenial, ValidationError
from .sealed import _utc

# Stable protocol-facing deny reasons. They never identify the exact address,
# domain, port or exclusion that caused the decision.
ScopeReasonInvalid = "scope_invalid"
ScopeReasonAuthorizationRequired = "scope_authorization_ref_required"
ScopeReasonNotConfigured = "scope_not_configured"
ScopeReasonTargetDenied = "scope_target_denied"
ScopeReasonWindowNotStarted = "scope_window_not_started"
ScopeReasonWindowExpired = "scope_window_expired"


def _deny(reason: str) -> ScopeDenial:
    return ScopeDenial(reason)


@dataclass
class ScopeManifest:
    """The immutable authorization envelope bound to a Project at creation."""

    id: str = ""
    authorization_ref: str = ""
    customer: str = field(default="", metadata={"omitempty": True})
    engagement: str = field(default="", metadata={"omitempty": True})
    cidrs: list[str] = field(default_factory=list, metadata={"omitempty": True})
    domains: list[str] = field(default_factory=list, metadata={"omitempty": True})
    ports: list[int] = field(default_factory=list, metadata={"omitempty": True})
    exclusions: list[str] = field(default_factory=list, metadata={"omitempty": True})
    not_before: Optional[datetime] = field(default=None, metadata={"omitempty": True})
    not_after: Optional[datetime] = field(default=None, metadata={"omitempty": True})

    def Validate(self) -> None:  # noqa: N802 - mirrors the Go method
        if self is None:
            return
        if _blank(self.id):
            raise ValidationError("scope id is required")
        if _blank(self.authorization_ref):
            raise ValidationError("scope authorization_ref is required")
        if len(self.cidrs) == 0 and len(self.domains) == 0:
            raise ValidationError("scope requires at least one cidr or domain")
        for index, cidr in enumerate(self.cidrs):
            if _parse_prefix(cidr.strip()) is None:
                raise ValidationError(f"scope cidrs[{index}] is invalid")
        for index, domain in enumerate(self.domains):
            try:
                validate_scope_domain(domain, True)
            except ValidationError as err:
                raise ValidationError(f"scope domains[{index}]: {err}") from err
        for index, exclusion in enumerate(self.exclusions):
            try:
                validate_scope_exclusion(exclusion)
            except ValidationError as err:
                raise ValidationError(f"scope exclusions[{index}]: {err}") from err
        for index, port in enumerate(self.ports):
            if port < 0 or port > 65535:
                raise ValidationError(f"scope ports[{index}] is out of range")
        if self.not_before is not None and self.not_after is not None:
            if not (_utc(self.not_after) > _utc(self.not_before)):
                raise ValidationError("scope window ends before it starts")

    def Check(self, target: Any, now: datetime) -> None:  # noqa: N802
        if self is None:
            raise _deny(ScopeReasonNotConfigured)
        try:
            self.Validate()
        except ValidationError:
            raise _deny(ScopeReasonInvalid) from None
        now = _utc(now)
        if self.not_before is not None and now < _utc(self.not_before):
            raise _deny(ScopeReasonWindowNotStarted)
        if self.not_after is not None and not (now < _utc(self.not_after)):
            raise _deny(ScopeReasonWindowExpired)
        return self.CheckTarget(target)

    def CheckTarget(self, target: Any) -> None:  # noqa: N802
        if self is None:
            raise _deny(ScopeReasonNotConfigured)
        try:
            self.Validate()
        except ValidationError:
            raise _deny(ScopeReasonInvalid) from None
        addresses = list(getattr(target, "addresses", []) or [])
        if len(addresses) == 0:
            raise _deny(ScopeReasonTargetDenied)
        for address in addresses:
            parsed = parse_target_address(address)
            if parsed is None:
                raise _deny(ScopeReasonTargetDenied)
            host, port = parsed
            if self._matches_any(host, self.exclusions):
                raise _deny(ScopeReasonTargetDenied)
            if not self._matches_any(host, self.cidrs) and not self._matches_any(host, self.domains):
                raise _deny(ScopeReasonTargetDenied)
            if len(self.ports) > 0 and not _scope_allows_port(self.ports, port):
                # A declared port allowlist is not satisfied by a target that
                # names no port ("any port" is wider than the manifest).
                raise _deny(ScopeReasonTargetDenied)

    def _matches_any(self, host: str, patterns: list[str]) -> bool:
        return any(scope_matches(host, pattern) for pattern in patterns)


def ValidateTargetAddresses(addresses: list[str]) -> None:  # noqa: N802
    for index, address in enumerate(addresses):
        if parse_target_address(address) is None:
            raise ValidationError(f"target.addresses[{index}] is invalid")


def _scope_allows_port(ports: list[int], port: int) -> bool:
    return any(candidate == 0 or candidate == port for candidate in ports)


def _blank(value: object) -> bool:
    return value is None or str(value).strip() == ""


def validate_scope_domain(domain: str, wildcard: bool) -> None:
    value = domain.strip().lower()
    if value == "":
        raise ValidationError("scope domain must not be empty")
    if any(ch in value for ch in " /\\"):
        raise ValidationError(f"scope domain {domain!r} contains whitespace, a path or a backslash")
    if value.startswith(".") or value.endswith("."):
        raise ValidationError(f"scope domain {domain!r} must not start or end with a dot")
    if value.startswith("*."):
        if not wildcard:
            raise ValidationError(f"scope domain {domain!r} cannot use a wildcard here")
        value = value[2:]
    elif "*" in value:
        raise ValidationError(f"scope domain {domain!r} has an unsupported wildcard")
    if value == "":
        raise ValidationError("scope domain wildcard has no suffix")
    validate_hostname(value)


def validate_scope_exclusion(exclusion: str) -> None:
    value = exclusion.strip()
    if value == "":
        raise ValidationError("scope exclusion must not be empty")
    if _parse_prefix(value) is not None:
        return
    if _parse_addr(value) is not None:
        return
    validate_scope_domain(value, True)


def validate_hostname(value: str) -> None:
    if len(value) > 253:
        raise ValidationError("scope hostname is too long")
    for label in value.split("."):
        if label == "" or len(label) > 63:
            raise ValidationError(f"scope hostname {value!r} has an invalid label")
        if label[0] == "-" or label[-1] == "-":
            raise ValidationError(f"scope hostname {value!r} has a label with a leading or trailing hyphen")
        for ch in label:
            if ("a" <= ch <= "z") or ("0" <= ch <= "9") or ch == "-":
                continue
            raise ValidationError(f"scope hostname {value!r} contains an invalid character")


def _parse_addr(value: str):
    try:
        return ipaddress.ip_address(value)
    except ValueError:
        return None


def _parse_prefix(value: str):
    try:
        return ipaddress.ip_network(value, strict=False)
    except ValueError:
        return None


def _addr_string(address) -> str:
    mapped = getattr(address, "ipv4_mapped", None)
    if address.version == 6 and mapped is not None:
        return f"::ffff:{mapped}"
    return str(address)


def parse_target_address(address: str) -> Optional[tuple[str, int]]:
    """Return ``(host, port)`` or None when Go's parser would reject it."""
    value = address.strip()
    if value == "":
        return None
    host = value
    port = 0
    if value.startswith("["):
        end = value.find("]")
        if end < 0:
            return None
        host = value[1:end]
        rest = value[end + 1 :]
        if rest != "":
            if not rest.startswith(":") or len(rest) == 1:
                return None
            try:
                port = int(rest[1:])
            except ValueError:
                return None
    else:
        parsed = _parse_addr(value)
        if parsed is not None:
            host = _addr_string(parsed)
        elif ":" in value:
            if value.count(":") != 1:
                return None
            index = value.rfind(":")
            host = value[:index]
            if host == "" or index == len(value) - 1:
                return None
            try:
                port = int(value[index + 1 :])
            except ValueError:
                return None
    host = host.strip().lower()
    if host.endswith("."):
        host = host[: -1]
    if host == "":
        return None
    parsed = _parse_addr(host)
    if parsed is not None:
        host = _addr_string(parsed)
    else:
        try:
            validate_hostname(host)
        except ValidationError:
            return None
    if port < 0 or port > 65535:
        return None
    return host, port


def scope_matches(host: str, pattern: str) -> bool:
    value = pattern.strip()
    if value == "":
        return False
    prefix = _parse_prefix(value)
    if prefix is not None:
        address = _parse_addr(host)
        return address is not None and address in prefix
    address = _parse_addr(value)
    if address is not None:
        return host == _addr_string(address)
    domain = value.lower()
    if domain.endswith("."):
        domain = domain[: -1]
    if domain.startswith("*."):
        suffix = domain[2:]
        return suffix != "" and host.endswith("." + suffix)
    return host == domain


# Go's spelling of the helpers; kept as aliases for callers porting code.
validateScopeDomain = validate_scope_domain
validateScopeExclusion = validate_scope_exclusion
validateHostname = validate_hostname
parseTargetAddress = parse_target_address
scopeMatches = scope_matches
