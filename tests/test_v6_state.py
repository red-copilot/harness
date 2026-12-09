"""Lifecycle transition tests, ported from ``core/v6/state_test.go``."""

from __future__ import annotations

import unittest

from red_harness.v6.errors import V6Error
from red_harness.v6.event import (
    EventProjectCompleted,
    EventProjectCreated,
    EventProjectReopened,
    EventProjectResumed,
    EventProjectStopped,
)
from red_harness.v6.state import (
    ValidateHintTransition,
    ValidateIntentTransition,
    ValidateProjectEventTransition,
    ValidateProjectTransition,
)
from red_harness.v6.types import (
    HintActive,
    HintWithdrawn,
    IntentClaimed,
    IntentConcluded,
    IntentOpen,
    IntentReleased,
    IntentSuperseded,
    ProjectActive,
    ProjectCompleted,
    ProjectStopped,
)

STATES = ["", ProjectActive, ProjectStopped, ProjectCompleted]


class StateTest(unittest.TestCase):
    def test_project_transition_property(self) -> None:
        allowed = {
            ("", ProjectActive),
            (ProjectActive, ProjectStopped),
            (ProjectActive, ProjectCompleted),
            (ProjectCompleted, ProjectStopped),
            (ProjectCompleted, ProjectActive),
            (ProjectStopped, ProjectActive),
        }
        for from_state in STATES:
            for to_state in STATES:
                accepted = True
                try:
                    ValidateProjectTransition(from_state, to_state)
                except V6Error:
                    accepted = False
                self.assertEqual(accepted, (from_state, to_state) in allowed)

    def test_project_transition_cause_property(self) -> None:
        causes = [
            EventProjectCreated,
            EventProjectCompleted,
            EventProjectStopped,
            EventProjectResumed,
            EventProjectReopened,
        ]
        for cause in causes:
            for from_state in STATES:
                for to_state in STATES:
                    try:
                        ValidateProjectEventTransition(from_state, to_state, cause)
                    except V6Error:
                        continue
                    if cause == EventProjectCreated:
                        self.assertEqual((from_state, to_state), ("", ProjectActive))
                    elif cause == EventProjectCompleted:
                        self.assertEqual(
                            (from_state, to_state), (ProjectActive, ProjectCompleted)
                        )
                    elif cause == EventProjectStopped:
                        self.assertIn(from_state, (ProjectActive, ProjectCompleted))
                        self.assertEqual(to_state, ProjectStopped)
                    elif cause == EventProjectResumed:
                        self.assertEqual((from_state, to_state), (ProjectStopped, ProjectActive))
                    elif cause == EventProjectReopened:
                        self.assertEqual((from_state, to_state), (ProjectCompleted, ProjectActive))
                    else:  # pragma: no cover
                        self.fail("unreachable")

    def test_intent_transition_property(self) -> None:
        states = [
            "",
            IntentOpen,
            IntentClaimed,
            IntentConcluded,
            IntentReleased,
            IntentSuperseded,
        ]
        allowed = {
            ("", IntentOpen),
            (IntentOpen, IntentClaimed),
            (IntentOpen, IntentReleased),
            (IntentClaimed, IntentOpen),
            (IntentClaimed, IntentConcluded),
            (IntentClaimed, IntentReleased),
            (IntentConcluded, IntentSuperseded),
        }
        for from_state in states:
            for to_state in states:
                accepted = True
                try:
                    ValidateIntentTransition(from_state, to_state)
                except V6Error:
                    accepted = False
                self.assertEqual(accepted, (from_state, to_state) in allowed)

    def test_hint_transition_property(self) -> None:
        states = ["", HintActive, HintWithdrawn]
        allowed = {("", HintActive), (HintActive, HintWithdrawn)}
        for from_state in states:
            for to_state in states:
                accepted = True
                try:
                    ValidateHintTransition(from_state, to_state)
                except V6Error:
                    accepted = False
                self.assertEqual(accepted, (from_state, to_state) in allowed)

    def test_unknown_states_fail_closed(self) -> None:
        with self.assertRaises(V6Error):
            ValidateProjectTransition("active", "bogus")
        with self.assertRaises(V6Error):
            ValidateIntentTransition("open", "bogus")
        with self.assertRaises(V6Error):
            ValidateHintTransition("active", "bogus")


if __name__ == "__main__":
    unittest.main()
