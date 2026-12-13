"""I9/I10 domain contracts: resolved targets and constraint classification.

These are pure tests: no clock, no store, no resolver. They pin the two
properties the kernel relies on — every declared constraint has a decision
about how it is enforced, and a resolved address is held to the same envelope
as the name that produced it.
"""

from __future__ import annotations

import unittest
from dataclasses import fields
from datetime import datetime, timedelta, timezone

from red_harness.core import (
    CONSTRAINT_ENFORCEMENT,
    ENFORCEMENT_ADVISORY,
    ENFORCEMENT_ENFORCED,
    SCOPE_REASON_EXCLUDED,
    SCOPE_REASON_OUT_OF_SCOPE,
    SCOPE_REASON_PORT_NOT_ALLOWED,
    SCOPE_REASON_RESOLVED_OUT_OF_SCOPE,
    SCOPE_REASON_UNRESOLVED_TARGET,
    ResolvedTarget,
    ScopeManifest,
)

NOW = datetime(2026, 12, 12, 9, 0, tzinfo=timezone.utc)


def resolved(*addresses: str, host: str = "rebind.test", port: int = 443) -> ResolvedTarget:
    return ResolvedTarget(
        host=host, port=port, addresses=tuple(addresses), resolved_at=NOW
    )


def manifest(**overrides) -> ScopeManifest:
    values = dict(
        id="scope-1",
        authorization_ref="AUTH-1",
        cidrs=["10.0.0.0/24"],
        domains=["rebind.test"],
        ports=[443],
        exclusions=["10.0.0.9/32"],
        max_rate_per_minute=2,
        allowed_classes=["info"],
        denied_techniques=["dos"],
        data_handling="no exfiltration",
    )
    values.update(overrides)
    scope = ScopeManifest(**values)
    scope.validate()
    return scope


class ConstraintClassificationTests(unittest.TestCase):
    def test_every_constraint_field_is_classified(self) -> None:
        # A new field that nobody classified would be a constraint the manifest
        # accepts and the harness never enforces. Adding one must fail here.
        constraint_fields = {
            item.name
            for item in fields(ScopeManifest)
            if item.name
            not in {
                "id",
                "authorization_ref",
                "customer",
                "engagement",
                "not_before",
                "not_after",
            }
        }
        self.assertLessEqual(constraint_fields, set(CONSTRAINT_ENFORCEMENT))
        self.assertEqual(len(CONSTRAINT_ENFORCEMENT), len(constraint_fields) + 1)
        self.assertIn("window", CONSTRAINT_ENFORCEMENT)

    def test_advisory_is_explicit_and_small(self) -> None:
        advisory = {
            name
            for name, mode in CONSTRAINT_ENFORCEMENT.items()
            if mode == ENFORCEMENT_ADVISORY
        }
        self.assertEqual(
            advisory, {"denied_techniques", "data_handling", "egress"}
        )
        self.assertEqual(
            set(CONSTRAINT_ENFORCEMENT) - advisory,
            {
                "cidrs",
                "domains",
                "ports",
                "exclusions",
                "window",
                "allowed_classes",
                "max_rate_per_minute",
            },
        )
        for mode in CONSTRAINT_ENFORCEMENT.values():
            self.assertIn(mode, {ENFORCEMENT_ENFORCED, ENFORCEMENT_ADVISORY})

    def test_enforcement_lists_only_declared_constraints(self) -> None:
        scope = manifest()
        self.assertEqual(
            scope.enforcement(),
            {
                "cidrs": ENFORCEMENT_ENFORCED,
                "domains": ENFORCEMENT_ENFORCED,
                "ports": ENFORCEMENT_ENFORCED,
                "exclusions": ENFORCEMENT_ENFORCED,
                "max_rate_per_minute": ENFORCEMENT_ENFORCED,
                "allowed_classes": ENFORCEMENT_ENFORCED,
                "denied_techniques": ENFORCEMENT_ADVISORY,
                "data_handling": ENFORCEMENT_ADVISORY,
            },
        )

    def test_defaults_are_not_reported_as_promises(self) -> None:
        scope = ScopeManifest(id="scope-2", authorization_ref="AUTH-2", cidrs=["10.0.0.0/24"])
        scope.validate()
        self.assertEqual(scope.enforcement(), {"cidrs": ENFORCEMENT_ENFORCED})


class ResolvedTargetCheckTests(unittest.TestCase):
    def test_address_inside_the_envelope_is_allowed(self) -> None:
        decision = manifest().check_resolved(
            "rebind.test:443", "info", NOW, resolved("10.0.0.5")
        )
        self.assertTrue(decision.allow, decision.reason)

    def test_name_that_resolves_outside_the_cidrs_is_denied(self) -> None:
        # The lexical gate would allow "rebind.test" because it is in domains.
        # The resolved gate is what stops it from reaching 192.0.2.10.
        decision = manifest().check_resolved(
            "rebind.test:443", "info", NOW, resolved("192.0.2.10")
        )
        self.assertFalse(decision.allow)
        self.assertEqual(decision.reason, SCOPE_REASON_RESOLVED_OUT_OF_SCOPE)

    def test_one_bad_address_poisons_the_set(self) -> None:
        decision = manifest().check_resolved(
            "rebind.test:443", "info", NOW, resolved("10.0.0.5", "10.0.1.5")
        )
        self.assertFalse(decision.allow)
        self.assertEqual(decision.reason, SCOPE_REASON_RESOLVED_OUT_OF_SCOPE)

    def test_excluded_address_is_denied_even_when_the_name_is_allowed(self) -> None:
        decision = manifest().check_resolved(
            "rebind.test:443", "info", NOW, resolved("10.0.0.9")
        )
        self.assertFalse(decision.allow)
        self.assertEqual(decision.reason, SCOPE_REASON_EXCLUDED)

    def test_empty_resolution_fails_closed(self) -> None:
        decision = manifest().check_resolved(
            "rebind.test:443", "info", NOW, resolved()
        )
        self.assertFalse(decision.allow)
        self.assertEqual(decision.reason, SCOPE_REASON_UNRESOLVED_TARGET)

    def test_non_literal_resolution_fails_closed(self) -> None:
        decision = manifest().check_resolved(
            "rebind.test:443", "info", NOW, resolved("not-an-address")
        )
        self.assertFalse(decision.allow)
        self.assertEqual(decision.reason, SCOPE_REASON_UNRESOLVED_TARGET)

    def test_lexical_gate_still_runs_first(self) -> None:
        decision = manifest().check_resolved(
            "rebind.test:8443", "info", NOW, resolved("10.0.0.5")
        )
        self.assertFalse(decision.allow)
        self.assertEqual(decision.reason, SCOPE_REASON_PORT_NOT_ALLOWED)

    def test_unknown_name_is_not_authorised_by_an_ip_manifest(self) -> None:
        decision = manifest(domains=[]).check_resolved(
            "other.test:443", "info", NOW, resolved("10.0.0.5")
        )
        self.assertFalse(decision.allow)
        self.assertEqual(decision.reason, SCOPE_REASON_OUT_OF_SCOPE)

    def test_changed_compares_address_sets(self) -> None:
        before = resolved("10.0.0.5")
        after = ResolvedTarget(
            host="rebind.test",
            port=443,
            addresses=("10.0.0.6",),
            resolved_at=NOW + timedelta(seconds=5),
        )
        self.assertTrue(before.changed(after))
        self.assertFalse(before.changed(resolved("10.0.0.5")))

    def test_changed_ignores_answer_order(self) -> None:
        # The injected resolver promises a sequence, not a stable order. The
        # same set in a different order is not a rebound target.
        before = resolved("10.0.0.5", "10.0.0.6")
        after = ResolvedTarget(
            host="rebind.test",
            port=443,
            addresses=("10.0.0.6", "10.0.0.5"),
            resolved_at=NOW + timedelta(seconds=5),
        )
        self.assertFalse(before.changed(after))


class RateLimitResumeTests(unittest.TestCase):
    def test_seeded_marks_count_after_a_restart(self) -> None:
        from red_harness.kernel.rate_limit import DispatchRateLimiter

        limiter = DispatchRateLimiter(1)
        limiter.seed([NOW - timedelta(seconds=5)])
        self.assertFalse(limiter.allow(NOW))

    def test_marks_outside_the_window_are_pruned(self) -> None:
        from red_harness.kernel.rate_limit import RATE_WINDOW, DispatchRateLimiter

        limiter = DispatchRateLimiter(1)
        limiter.seed([NOW - RATE_WINDOW - timedelta(seconds=1)])
        self.assertTrue(limiter.allow(NOW))


if __name__ == "__main__":
    unittest.main()
