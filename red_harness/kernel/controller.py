"""The Run controller: the single writer that advances one Run's lifecycle.

Python port of ``engine/kernel/controller.go`` (with ``run.go``'s
``activeSlot``/``attemptResult``/``reasonResult`` folded in). Only the
controller thread advances the lifecycle. Attempt and Reason turns run in their
own threads and deliver results through one bounded :class:`queue.Queue`; the
controller is the only board writer, and every journalled record goes through
:class:`red_harness.kernel.writer.Writer`.

Loop state machine
------------------
``drive`` runs ``lifecycle`` then ``finish``:

* ``prepare_initial`` cleans the workspace, replays the resume normalization,
  and moves ``queued -> provisioning -> running`` (fresh) or re-attaches the
  target for a resumed phase.
* ``start_sessions`` creates one planner and ``max_concurrent_attempts``
  Executor sessions.
* ``loop`` then repeats:

  1. if nothing is in flight and a goal candidate is pending, ask the
     objective verifier (``check_objective``): done ends the loop, partial
     clears the candidate and asks the planner for the rest;
  2. if nothing is in flight and the Run is stopped or the objective is
     complete, end the loop;
  3. if a goal was proven (or the Run stopped), stop dispatching and give
     in-flight attempts ``settle_grace`` before cancelling them;
  4. otherwise ingest the hint file, fill every free Executor slot from the
     open-intent frontier, and wake the planner when the situation signature
     changed (or the heartbeat fired) and no frontier is open;
  5. block on the result queue with the engine poll interval.

* ``finish`` drains/cancels in-flight work, closes sessions and the target,
  harvests an unarchived objective artefact, decides the outcome/verdict, and
  finalizes the journal atomically.

Trust invariants preserved from the Go kernel
---------------------------------------------
Model output is a proposal only. Success comes from exactly one of two
authorities: the exploration graph (every goal ``met`` with a ``proves`` edge
to confirmed, evidence-backed fact/finding) or a verifier verdict. A configured
verifier is a required negative check: rejection, error, panic or timeout fails
the Run. Stale board revisions and malformed reports fail closed. The scope
gate runs before an Intent receives an identity, so a denied proposal never
consumes an Executor slot or an intent id. A failed attempt reopens the Intent
only while ``max_attempts_per_intent`` allows another try; it is not counted as
a stagnation round.

Deliberate simplifications (documented)
---------------------------------------
* Go carries a ``context.Context`` whose deadline produces ``timed_out`` and
  enables ``judgeOnTimeout``. The Python Runner has no run wall-time and only a
  cancellation event, so a cancelled Run finalizes ``cancelled``; the timeout
  judgement helper exists in :mod:`red_harness.kernel.objective` but is not on
  the live path.
* A Go ``panic`` at a goroutine root becomes a control error. Python has no
  panic/error split, so an unexpected exception is wrapped as
  :class:`PanicError`; expected turn errors (``HarnessError``,
  ``AgentUnavailable``, ``OSError``, ``MissingReport``) are ordinary attempt /
  reason failures.
* The artifact store port is ``put(ArtifactInput) -> Artifact`` (see
  :mod:`red_harness.kernel.evidence`); ``V5Store`` in this port does not yet
  implement it, so a Run without an artifact-capable store fails closed the
  first time it must archive evidence.
"""

from __future__ import annotations

import copy
import queue
import threading
from collections import deque
from datetime import datetime
from typing import Any, Optional

from ..core import TargetBinding, Verdict, normalize_run_policy
from ..intentest.retrieval import Retriever
from . import objective as objective_module
from .controller_attempts import _AttemptsMixin
from .controller_finish import _FinishMixin
from .controller_loop import _LoopMixin
from .controller_reason import _ReasonMixin
from .controller_setup import _SetupMixin
from .controller_support import (  # noqa: F401 - re-exported for callers
    _MAX_REASON_FACTS,
    _bounded_claims,
    _bounded_facts,
    _call_or_none,
    _claim_has_confirmed_evidence_node,
    _decode_event_data,
    _graph_verification,
    _join_errors,
    _json_object,
    _node_has_provenance,
    _redacted_verdict,
    _referenced_observations,
    _situation_signature,
    _truncate,
    _verdict_digest,
    budget_breach,
)
from .controller_types import (  # noqa: F401 - re-exported for callers
    _DEFAULT_DRAIN_TIMEOUT,
    _DEFAULT_POLL_INTERVAL,
    _DEFAULT_SETTLE_GRACE,
    _DEFAULT_STAGNATION_ROUNDS,
    _STREAMING_EVENTS,
    ActiveSlot,
    AttemptResult,
    ControllerError,
    ReasonResult,
)
from .rate_limit import DispatchRateLimiter

__all__ = ["Controller", "ControllerError"]


class Controller(_SetupMixin, _LoopMixin, _AttemptsMixin, _ReasonMixin, _FinishMixin):
    """The single controller for one Run (Go ``activeRun``)."""

    def __init__(self, context: Any) -> None:
        self.context = context
        self.runner = context.runner
        self.id = context.run_id
        self.spec = context.spec
        self.manifest = context.manifest
        self.digest = context.digest
        self.scope_digest = context.scope_digest
        self.writer = context.writer
        self.resumed = context.resumed
        self.root = context.root
        self.policy = normalize_run_policy(copy.deepcopy(self.manifest.policy))
        # I9: the resolver is injected by the composition root (L6). The kernel
        # never resolves a name itself; it records what the resolver returned
        # and re-asks before dispatch.
        self.resolver = self.runner.resolver
        # I10: max_rate_per_minute had no execution point before this. The
        # limiter takes the controller clock as an argument, so a fake clock
        # makes the gate testable and the limit is the manifest's number, not
        # a new one.
        scope = self.manifest.scope
        self.rate_limiter = DispatchRateLimiter(
            scope.max_rate_per_minute if scope is not None else 0
        )
        self._pins: dict[str, tuple[Any, ...]] = {}
        self._rate_refusals: set[str] = set()
        self._rate_window: Optional[int] = None

        self.dirs: Any = None
        self.target: Optional[TargetBinding] = None
        self.target_owned = False

        self.sessions: dict[str, Any] = {}
        self.session_ids: list[str] = []
        self.planner: Any = None
        self.executors: dict[str, Any] = {}

        self.active: dict[str, ActiveSlot] = {}
        self.reason_in_flight = False
        self.stopped = False
        self.goal_candidate = False
        self.stagnated = False
        self.non_growth = 0
        self.reason_failures = 0
        self.hint_seen = ""
        self.bridge_seen: set[str] = set()
        self.intent_graph = getattr(self.spec, "intent_graph", None)
        self.retriever = Retriever(self.intent_graph) if self.intent_graph is not None else None
        self.planned_situation = ""
        self.last_planned_at: Optional[datetime] = None
        self.settling_since: Optional[datetime] = None
        self.objective = objective_module.ObjectiveState()
        self.cached_verdict: Optional[Verdict] = None
        self.recent_failures: deque[str] = deque(maxlen=3)
        # A Run wall-time budget is a deadline, not a control failure: when it
        # passes the Run finalizes timed_out (or succeeded if a last verifier
        # look proves the objective, mirroring Go's judgeOnTimeout).
        self.timed_out = False
        self.run_deadline = self._compute_run_deadline()

        self._results: "queue.Queue[tuple[str, Any]]" = queue.Queue(
            maxsize=max(self.slot_count() + 2, 4)
        )
        self._tokens: dict[str, Any] = {}
        self._token_lock = threading.Lock()
        self._usage_lock = threading.Lock()
        self._err_lock = threading.Lock()
        self._control_err: Optional[BaseException] = None
        self._cleanup_err: Optional[BaseException] = None
        self._budget_err: Optional[BaseException] = None
