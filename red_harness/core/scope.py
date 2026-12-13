"""Scope manifest, parsing and the target scope check."""

from __future__ import annotations

import ipaddress
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Optional, Sequence

from .board import IntentClass
from .constants import (
    SCOPE_REASON_APPROVAL_UNSUPPORTED,
    SCOPE_REASON_CLASS_NOT_ALLOWED,
    SCOPE_REASON_CLASS_REQUIRED,
    SCOPE_REASON_EXCLUDED,
    SCOPE_REASON_INVALID_TARGET,
    SCOPE_REASON_NO_MANIFEST,
    SCOPE_REASON_OUT_OF_SCOPE,
    SCOPE_REASON_OUTSIDE_WINDOW,
    SCOPE_REASON_PORT_NOT_ALLOWED,
    SCOPE_REASON_PORT_REQUIRED,
    SCOPE_REASON_RESOLVED_OUT_OF_SCOPE,
    SCOPE_REASON_UNRESOLVED_TARGET,
)
from .errors import HarnessError
from .util import _blank, _utc, canonical_json, sha256_hex

__all__ = [
    "CONSTRAINT_ENFORCEMENT",
    "ENFORCEMENT_ADVISORY",
    "ENFORCEMENT_ENFORCED",
    "EgressPolicy",
    "ResolvedTarget",
    "ScopeDecision",
    "SCOPE_ALLOW",
    "ScopeManifest",
    "scope_check",
    "parse_scope_target",
]


# --- scope --------------------------------------------------------------------
@dataclass
class ScopeDecision:
    allow: bool
    reason: str = ""

SCOPE_ALLOW = ScopeDecision(True)


ENFORCEMENT_ENFORCED = "enforced"
ENFORCEMENT_ADVISORY = "advisory"

# Every declared constraint maps to exactly one of two states: the harness has
# an execution point for it, or the Run records that it is advisory. There is
# no third state, because "written in the manifest but never checked" is the
# failure mode this table exists to make unrepresentable.
CONSTRAINT_ENFORCEMENT: dict[str, str] = {
    "cidrs": ENFORCEMENT_ENFORCED,
    "domains": ENFORCEMENT_ENFORCED,
    "ports": ENFORCEMENT_ENFORCED,
    "exclusions": ENFORCEMENT_ENFORCED,
    "window": ENFORCEMENT_ENFORCED,
    "allowed_classes": ENFORCEMENT_ENFORCED,
    "max_rate_per_minute": ENFORCEMENT_ENFORCED,
    "denied_techniques": ENFORCEMENT_ADVISORY,
    "data_handling": ENFORCEMENT_ADVISORY,
    "egress": ENFORCEMENT_ADVISORY,
}


@dataclass
class EgressPolicy:
    """Declared Docker egress proxy policy, bound into the Run manifest."""

    enforce: bool = False
    allow: list[str] = field(default_factory=list)
    image: str = ""
    proxy_port: int = 0

    def validate(self) -> None:
        if not isinstance(self.enforce, bool):
            raise HarnessError("scope egress enforce must be a boolean")
        if any(not isinstance(item, str) or not item.strip() for item in self.allow):
            raise HarnessError("scope egress allow entries must be non-empty strings")
        if self.proxy_port < 0 or self.proxy_port > 65535:
            raise HarnessError("scope egress proxy_port is out of range")
        if self.enforce and (not self.image.strip() or not self.allow):
            raise HarnessError("enforced scope egress requires an image and allowlist")

    def to_dict(self) -> dict[str, Any]:
        data: dict[str, Any] = {}
        if self.enforce:
            data["enforce"] = True
        if self.allow:
            data["allow"] = list(self.allow)
        if self.image:
            data["image"] = self.image
        if self.proxy_port:
            data["proxy_port"] = self.proxy_port
        return data


@dataclass(frozen=True)
class ResolvedTarget:
    """One target's addresses, fixed at the moment the scope gate ran.

    ``addresses`` are literal IP strings. The kernel never resolves names
    itself; it receives this value from the injected resolver, records it, and
    re-asks before dispatch so a rebound name cannot be dispatched under the
    old decision.
    """

    host: str
    port: int
    addresses: tuple[str, ...]
    resolved_at: datetime

    def changed(self, other: "ResolvedTarget") -> bool:
        # Address identity is a set: the injected resolver promises a
        # sequence, not a stable order, so a reordered answer is not a rebind.
        return set(self.addresses) != set(other.addresses)

@dataclass
class ScopeManifest:
    id: str
    authorization_ref: str
    customer: str = ""
    engagement: str = ""
    cidrs: list[str] = field(default_factory=list)
    domains: list[str] = field(default_factory=list)
    ports: list[int] = field(default_factory=list)
    exclusions: list[str] = field(default_factory=list)
    not_before: Optional[datetime] = None
    not_after: Optional[datetime] = None
    max_rate_per_minute: int = 0
    allowed_classes: list[str] = field(default_factory=list)
    denied_techniques: list[str] = field(default_factory=list)
    data_handling: str = ""
    egress: Optional[EgressPolicy] = None

    def validate(self) -> None:
        if _blank(self.id):
            raise HarnessError("scope id is required")
        if _blank(self.authorization_ref):
            raise HarnessError("scope authorization_ref is required")
        if not self.cidrs and not self.domains:
            raise HarnessError("scope requires at least one cidr or domain")
        for cidr in self.cidrs:
            try:
                # Go ``netip.ParsePrefix`` rejects a prefix with host bits set,
                # so validation is strict here too.
                ipaddress.ip_network(cidr.strip(), strict=True)
            except ValueError as err:
                raise HarnessError(f"scope cidr {cidr!r} is invalid: {err}") from err
        for domain in self.domains:
            _validate_scope_domain(domain)
        for exclusion in self.exclusions:
            _validate_scope_exclusion(exclusion)
        for port in self.ports:
            if port <= 0 or port > 65535:
                raise HarnessError(f"scope port {port} is out of range")
        if self.max_rate_per_minute < 0:
            raise HarnessError("scope max_rate_per_minute must not be negative")
        if self.egress is not None:
            self.egress.validate()
        for class_ in self.allowed_classes:
            if not IntentClass.valid(class_):
                raise HarnessError(f"scope allowed class {class_!r} is unknown")
        if self.not_before and self.not_after and not (_utc(self.not_after) > _utc(self.not_before)):
            raise HarnessError("scope window ends before it starts")

    def check_window(self, now: datetime) -> None:
        now = _utc(now)
        if self.not_before and now < _utc(self.not_before):
            raise HarnessError(f"scope is not valid before {_utc(self.not_before).isoformat()}")
        if self.not_after and now > _utc(self.not_after):
            raise HarnessError(f"scope expired after {_utc(self.not_after).isoformat()}")

    def digest(self) -> str:
        return sha256_hex(canonical_json(self.to_dict()))

    def to_dict(self) -> dict[str, Any]:
        data: dict[str, Any] = {
            "id": self.id,
            "authorization_ref": self.authorization_ref,
        }
        for key, value in (
            ("customer", self.customer),
            ("engagement", self.engagement),
            ("cidrs", self.cidrs),
            ("domains", self.domains),
            ("ports", self.ports),
            ("exclusions", self.exclusions),
            ("max_rate_per_minute", self.max_rate_per_minute),
            ("allowed_classes", self.allowed_classes),
            ("denied_techniques", self.denied_techniques),
            ("data_handling", self.data_handling),
        ):
            if value:
                data[key] = value
        if self.not_before:
            data["not_before"] = _utc(self.not_before).isoformat().replace("+00:00", "Z")
        if self.not_after:
            data["not_after"] = _utc(self.not_after).isoformat().replace("+00:00", "Z")
        if self.egress is not None:
            egress = self.egress.to_dict()
            if egress:
                data["egress"] = egress
        return data

    def enforcement(self) -> dict[str, str]:
        """Return the enforcement state of every constraint this manifest declares.

        Defaults that were never set are omitted: they constrain nothing, so
        their absence is not a silent promise. Any declared constraint is
        returned with its mode, which lets ``run.created`` answer "what did
        this Run claim to enforce, and what was only advisory".
        """
        # ``to_dict`` already omits unset defaults, so it is the one place that
        # decides whether a constraint was declared; the table classifies it.
        declared = set(self.to_dict())
        if "not_before" in declared or "not_after" in declared:
            declared.add("window")
        return {
            name: (ENFORCEMENT_ENFORCED if name == "egress" and self.egress is not None and self.egress.enforce else mode)
            for name, mode in CONSTRAINT_ENFORCEMENT.items()
            if name in declared
        }

    def check(self, target: str, class_: str, now: datetime) -> ScopeDecision:
        try:
            self.check_window(now)
        except HarnessError:
            return ScopeDecision(False, SCOPE_REASON_OUTSIDE_WINDOW)
        if class_ == IntentClass.DESTRUCTIVE:
            return ScopeDecision(False, SCOPE_REASON_APPROVAL_UNSUPPORTED)
        if class_ and not IntentClass.valid(class_):
            return ScopeDecision(False, SCOPE_REASON_CLASS_NOT_ALLOWED)
        if self.allowed_classes:
            if not class_:
                return ScopeDecision(False, SCOPE_REASON_CLASS_REQUIRED)
            if class_ not in self.allowed_classes:
                return ScopeDecision(False, SCOPE_REASON_CLASS_NOT_ALLOWED)
        return self.check_target(target)

    def check_resolved(
        self,
        target: str,
        class_: str,
        now: datetime,
        resolved: ResolvedTarget,
    ) -> ScopeDecision:
        """Apply the lexical gate, then hold the resolved addresses to it.

        The lexical check alone authorises a *name*; this method authorises the
        addresses that name currently points at. A manifest that declares
        ``cidrs`` therefore cannot be satisfied by a name whose resolution
        lands outside them, and an excluded address is refused even when the
        name that produced it is allowed.
        """
        decision = self.check(target, class_, now)
        if not decision.allow:
            return decision
        return self.check_addresses(resolved)

    def check_addresses(self, resolved: ResolvedTarget) -> ScopeDecision:
        """Hold already-resolved addresses to the manifest's address rules."""
        if not resolved.addresses:
            return ScopeDecision(False, SCOPE_REASON_UNRESOLVED_TARGET)
        for address in resolved.addresses:
            try:
                ipaddress.ip_address(address)
            except ValueError:
                return ScopeDecision(False, SCOPE_REASON_UNRESOLVED_TARGET)
            if _matches_any(address, self.exclusions):
                return ScopeDecision(False, SCOPE_REASON_EXCLUDED)
            if self.cidrs and not _matches_any(address, self.cidrs):
                return ScopeDecision(False, SCOPE_REASON_RESOLVED_OUT_OF_SCOPE)
        return SCOPE_ALLOW

    def check_target(self, target: str) -> ScopeDecision:
        try:
            host, port = parse_scope_target(target)
        except HarnessError:
            return ScopeDecision(False, SCOPE_REASON_INVALID_TARGET)
        if _matches_any(host, self.exclusions):
            return ScopeDecision(False, SCOPE_REASON_EXCLUDED)
        if not _matches_any(host, self.cidrs) and not _matches_any(host, self.domains):
            return ScopeDecision(False, SCOPE_REASON_OUT_OF_SCOPE)
        if self.ports:
            # A declared port allowlist is not satisfied by a target that names
            # no port: "any port on this host" is wider than the manifest, so
            # the caller must name an allowed port explicitly.
            if port == 0:
                return ScopeDecision(False, SCOPE_REASON_PORT_REQUIRED)
            if port not in self.ports:
                return ScopeDecision(False, SCOPE_REASON_PORT_NOT_ALLOWED)
        return SCOPE_ALLOW

    def targets_in_scope(self, targets: Sequence[str]) -> ScopeDecision:
        if not targets:
            return ScopeDecision(False, SCOPE_REASON_OUT_OF_SCOPE)
        for target in targets:
            decision = self.check_target(target)
            if not decision.allow:
                return decision
        return SCOPE_ALLOW

def scope_check(manifest: Optional[ScopeManifest], target: str, class_: str, now: datetime) -> ScopeDecision:
    if manifest is None:
        return ScopeDecision(False, SCOPE_REASON_NO_MANIFEST)
    return manifest.check(target, class_, now)

def _validate_scope_domain(domain: str) -> None:
    value = domain.strip().lower()
    if not value:
        raise HarnessError("scope domain must not be empty")
    if any(ch in value for ch in " /"):
        raise HarnessError(f"scope domain {domain!r} contains whitespace or a path")
    if value.startswith("."):
        raise HarnessError(f"scope domain {domain!r} must not start with a dot")

def _validate_scope_exclusion(exclusion: str) -> None:
    value = exclusion.strip()
    if not value:
        raise HarnessError("scope exclusion must not be empty")
    try:
        ipaddress.ip_network(value, strict=True)
        return
    except ValueError:
        _validate_scope_domain(value)

def parse_scope_target(target: str) -> tuple[str, int]:
    value = target.strip()
    if not value:
        raise HarnessError("target is empty")
    if "://" in value:
        value = value.split("://", 1)[1]
    for marker in "/?#":
        if marker in value:
            value = value.split(marker, 1)[0]
    port = 0
    host = value
    if value.startswith("["):
        end = value.find("]")
        if end < 0:
            raise HarnessError(f"target {target!r} has an unterminated ipv6 literal")
        host = value[1:end]
        rest = value[end + 1 :].removeprefix(":")
        if rest:
            try:
                port = int(rest)
            except ValueError as err:
                raise HarnessError(f"target {target!r} port is invalid") from err
    elif value.count(":") == 1:
        host, raw_port = value.rsplit(":", 1)
        try:
            port = int(raw_port)
        except ValueError as err:
            raise HarnessError(f"target {target!r} port is invalid") from err
    host = host.strip().lower().removesuffix(".")
    if not host:
        raise HarnessError(f"target {target!r} has no host")
    if port < 0 or port > 65535:
        raise HarnessError(f"target {target!r} port is out of range")
    if host == "localhost":
        host = "127.0.0.1"
    return host, port

def _scope_matches(host: str, pattern: str) -> bool:
    value = pattern.strip()
    if not value:
        return False
    try:
        network = ipaddress.ip_network(value, strict=True)
    except ValueError:
        network = None
    if network is not None:
        try:
            return ipaddress.ip_address(host) in network
        except ValueError:
            return False
    domain = value.lower().removesuffix(".")
    if not domain:
        return False
    return host == domain or host.endswith("." + domain)

def _matches_any(host: str, patterns: Sequence[str]) -> bool:
    return any(_scope_matches(host, pattern) for pattern in patterns)
