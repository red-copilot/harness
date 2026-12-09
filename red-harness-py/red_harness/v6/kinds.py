"""The v6 event vocabulary and membership check.

Kept separate from :mod:`red_harness.v6.event` so both the event payloads and
the lifecycle validators can import the vocabulary without a module cycle.
"""

from __future__ import annotations


EventProjectCreated = "project.created"

EventProjectCompleted = "project.completed"

EventProjectReopened = "project.reopened"

EventProjectStopped = "project.stopped"

EventProjectResumed = "project.resumed"

EventProjectStagnated = "project.stagnated"

EventFactCreated = "fact.created"

EventIntentCreated = "intent.created"

EventIntentClaimed = "intent.claimed"

EventIntentReleased = "intent.released"

EventIntentConcluded = "intent.concluded"

EventIntentSuperseded = "intent.superseded"

EventHintCreated = "hint.created"

EventHintWithdrawn = "hint.withdrawn"

EventWorkerRegistered = "worker.registered"

def EventTypes() -> list[str]:  # noqa: N802 - mirrors the Go function
    """The complete v6 event vocabulary in deterministic order."""
    return [
        EventFactCreated,
        EventHintCreated,
        EventHintWithdrawn,
        EventIntentClaimed,
        EventIntentConcluded,
        EventIntentCreated,
        EventIntentReleased,
        EventIntentSuperseded,
        EventProjectCompleted,
        EventProjectCreated,
        EventProjectReopened,
        EventProjectResumed,
        EventProjectStagnated,
        EventProjectStopped,
        EventWorkerRegistered,
    ]

def KnownEventType(typ: str) -> bool:  # noqa: N802
    return typ in EventTypes()
