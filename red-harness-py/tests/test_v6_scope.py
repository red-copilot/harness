"""Scope envelope tests, ported from ``core/v6/scope_test.go``."""

from __future__ import annotations

import json
import unittest
from dataclasses import dataclass, field, replace
from datetime import datetime, timedelta, timezone
from typing import Optional

from red_harness.v6.errors import ScopeDenial
from red_harness.v6.event import EventProjectCreated, ProjectCreatedPayload
from red_harness.v6.projection import Replay
from red_harness.v6.sealed import SealedJSON, SealedText, canonical_json, from_json
from red_harness.v6.types import (
    PackRef,
    Project,
    Target,
)
from red_harness.v6.types_scope import (
    ScopeManifest,
    ScopeReasonTargetDenied,
    ScopeReasonWindowExpired,
    ScopeReasonWindowNotStarted,
)

from test_v6_helpers import ChainFixture, must_event, must_replay


def build_scope(now: datetime) -> ScopeManifest:
    return ScopeManifest(
        id="scope-1",
        authorization_ref="auth-2026-001",
        customer="example-customer",
        engagement="lab",
        cidrs=["10.0.0.0/24"],
        domains=["api.example.com", "*.apps.example.com"],
        ports=[443],
        exclusions=["10.0.0.9/32", "*.internal.example.com"],
        not_before=now - timedelta(hours=1),
        not_after=now + timedelta(hours=1),
    )


@dataclass
class OldTarget:
    id: str = ""
    description: SealedText = field(default_factory=SealedText)
    metadata: Optional[SealedJSON] = field(default=None, metadata={"omitempty": True})


@dataclass
class OldProject:
    """The pre-scope Project encoding, used to pin the canonical wire shape."""

    id: str = ""
    origin_fact_id: str = ""
    goal_fact_id: str = ""
    pack: PackRef = field(default_factory=PackRef)
    target: OldTarget = field(default_factory=OldTarget)
    status: str = ""
    completion_intent_id: str = field(default="", metadata={"omitempty": True})
    revision: int = 0
    reopen_count: int = 0
    created_at: Optional[datetime] = None
    updated_at: Optional[datetime] = None


class ScopeTest(unittest.TestCase):
    def test_scope_manifest_check_targets_and_window(self) -> None:
        now = datetime.fromtimestamp(1_800_000_000, timezone.utc)
        scope = build_scope(now)
        scope.Validate()

        valid_targets = [
            Target(addresses=["10.0.0.10:443"]),
            Target(addresses=["api.example.com:443"]),
            Target(addresses=["worker.apps.example.com:443"]),
        ]
        for target in valid_targets:
            scope.Check(target, now)

        denied = [
            ("out of scope", Target(addresses=["192.0.2.1:443"]), now, ScopeReasonTargetDenied),
            ("excluded address", Target(addresses=["10.0.0.9:443"]), now, ScopeReasonTargetDenied),
            (
                "excluded domain",
                Target(addresses=["api.internal.example.com:443"]),
                now,
                ScopeReasonTargetDenied,
            ),
            ("wildcard apex", Target(addresses=["apps.example.com:443"]), now, ScopeReasonTargetDenied),
            ("wrong port", Target(addresses=["10.0.0.10:8443"]), now, ScopeReasonTargetDenied),
            ("invalid address", Target(addresses=["https://10.0.0.10"]), now, ScopeReasonTargetDenied),
            ("unbound target", Target(), now, ScopeReasonTargetDenied),
            (
                "not started",
                Target(addresses=["10.0.0.10:443"]),
                now - timedelta(hours=2),
                ScopeReasonWindowNotStarted,
            ),
            (
                "expired",
                Target(addresses=["10.0.0.10:443"]),
                now + timedelta(hours=2),
                ScopeReasonWindowExpired,
            ),
        ]
        for name, target, at, reason in denied:
            with self.subTest(name=name):
                with self.assertRaises(ScopeDenial) as caught:
                    scope.Check(target, at)
                self.assertEqual(caught.exception.reason, reason)

    def test_scope_manifest_port_zero_allows_any_port(self) -> None:
        now = datetime.fromtimestamp(1_800_000_000, timezone.utc)
        scope = build_scope(now)
        scope.ports = [0]
        scope.Check(Target(addresses=["10.0.0.10:8443"]), now)

    def test_project_without_scope_canonical_encoding_and_replay_unchanged(self) -> None:
        chain = ChainFixture()
        got = canonical_json(chain.project)
        old_shape = OldProject(
            id=chain.project.id,
            origin_fact_id=chain.project.origin_fact_id,
            goal_fact_id=chain.project.goal_fact_id,
            pack=chain.project.pack,
            target=OldTarget(
                id=chain.project.target.id,
                description=chain.project.target.description,
                metadata=chain.project.target.metadata,
            ),
            status=chain.project.status,
            completion_intent_id=chain.project.completion_intent_id,
            revision=chain.project.revision,
            reopen_count=chain.project.reopen_count,
            created_at=chain.project.created_at,
            updated_at=chain.project.updated_at,
        )
        want = canonical_json(old_shape)
        self.assertEqual(got, want)

        encoded = canonical_json(chain.project)
        self.assertNotIn(b'"scope"', encoded)
        self.assertNotIn(b'"addresses"', encoded)
        decoded = from_json(Project, json.loads(encoded))
        decoded.Validate()

        projection = must_replay(chain.events)
        self.assertIsNone(projection.project.scope)

    def test_replay_validates_project_scope_target_binding(self) -> None:
        chain = ChainFixture()
        scope = build_scope(chain.at)
        project = replace(
            chain.project,
            scope=scope,
            target=replace(chain.project.target, addresses=["192.0.2.10:443"]),
        )
        event = must_event(
            project.id,
            1,
            EventProjectCreated,
            chain.at,
            "c-create",
            "consumer",
            ProjectCreatedPayload(
                project=project,
                origin_fact=chain.facts[project.origin_fact_id],
                goal_fact=chain.facts[project.goal_fact_id],
            ),
            project.pack.digest,
        )
        with self.assertRaises(Exception) as caught:
            Replay([event])
        self.assertIn(ScopeReasonTargetDenied, str(caught.exception))


if __name__ == "__main__":
    unittest.main()
