"""Pure domain contracts for the Red Harness Claim/Intent kernel.

This is the Python port of ``github.com/red-copilot/harness/core``. It stays
free of adapters: no process, clock, or store I/O. Durations are seconds
(floats), matching the Go ``time.Duration`` values divided by ``time.Second``.

The domain is split into aggregate modules (constants, errors, util, state,
graph, board, facts, scope, policy, contracts, manifest, target, redact) and
re-exported here so ``red_harness.core`` keeps its historical single-module
import surface.
"""

from __future__ import annotations

from .board import *  # noqa: F401,F403
from .constants import *  # noqa: F401,F403
from .contracts import *  # noqa: F401,F403
from .errors import *  # noqa: F401,F403
from .facts import *  # noqa: F401,F403
from .graph import *  # noqa: F401,F403
from .manifest import *  # noqa: F401,F403
from .policy import *  # noqa: F401,F403
from .redact import *  # noqa: F401,F403
from .scope import *  # noqa: F401,F403
from .state import *  # noqa: F401,F403
from .target import *  # noqa: F401,F403
from .util import *  # noqa: F401,F403
from .util import _blank, _utc  # noqa: F401  (internal helpers used by the journal)

__all__ = [
    "AgentDescriptor",
    "Artifact",
    "AttemptReport",
    "Budget",
    "CHECKPOINT_SCHEMA_VERSION",
    "CURRENT_SCHEMA_VERSION",
    "Checkpoint",
    "Claim",
    "ClaimKind",
    "ClaimProposal",
    "ClaimVerdict",
    "Completion",
    "ContextPolicy",
    "CorruptJournal",
    "Edge",
    "EdgeRel",
    "EvidenceArchiveRequest",
    "EvidencePolicy",
    "ExplorationPolicy",
    "Fact",
    "FactProposal",
    "FactProvenanceError",
    "FactRejection",
    "FactSource",
    "GoalCandidate",
    "GoalProof",
    "HarnessError",
    "Intent",
    "IntentAttempt",
    "IntentAttemptPhase",
    "IntentClass",
    "IntentProposal",
    "IntentState",
    "IsolationMode",
    "MANIFEST_SCHEMA_VERSION",
    "MAX_CONCURRENT_ATTEMPTS_CEILING",
    "MAX_FACT_VALUE_BYTES",
    "MAX_PROPOSALS_CEILING",
    "Manifest",
    "Mount",
    "Node",
    "NodeKind",
    "NodeState",
    "NotFound",
    "Observation",
    "ObservationProposal",
    "Outcome",
    "Phase",
    "ProvisionRequest",
    "REDACTED_VALUE",
    "ReasonReport",
    "Redactor",
    "ResourceSpec",
    "Result",
    "RunDescriptor",
    "RunPhase",
    "RunPolicy",
    "SCOPE_ALLOW",
    "SCOPE_REASON_APPROVAL_UNSUPPORTED",
    "SCOPE_REASON_CLASS_NOT_ALLOWED",
    "SCOPE_REASON_CLASS_REQUIRED",
    "SCOPE_REASON_EXCLUDED",
    "SCOPE_REASON_INVALID_TARGET",
    "SCOPE_REASON_NO_MANIFEST",
    "SCOPE_REASON_OUTSIDE_WINDOW",
    "SCOPE_REASON_OUT_OF_SCOPE",
    "SCOPE_REASON_PORT_NOT_ALLOWED",
    "SCOPE_REASON_PORT_REQUIRED",
    "ScopeDecision",
    "ScopeManifest",
    "ScopePolicy",
    "SessionResult",
    "SessionStatus",
    "StaleHead",
    "State",
    "Taint",
    "TargetBinding",
    "TargetRuntime",
    "TargetSpec",
    "Task",
    "TerminalRun",
    "Transition",
    "TransitionKind",
    "Usage",
    "Verdict",
    "VerdictAuthority",
    "VerificationLevel",
    "VerificationPolicy",
    "VerifierDescriptor",
    "VerifyRequest",
    "advance",
    "authorize_target",
    "canonical_json",
    "dataclass_dict",
    "default_run_policy",
    "evidence_digest",
    "materialize_facts",
    "materialize_facts_lenient",
    "normalize_run_policy",
    "parse_scope_target",
    "scope_check",
    "sha256_hex",
    "target_fingerprint",
    "validate_attempt_report",
    "validate_claim",
    "validate_descriptor",
    "validate_edge_rel",
    "validate_fact",
    "validate_fact_proposal",
    "validate_intent",
    "validate_intent_transition",
    "validate_node_kind",
    "validate_node_transition",
    "validate_observation",
    "validate_reason_report",
    "validate_run_policy",
    "validate_run_state",
    "validate_run_transition",
    "validate_success_verdict",
    "validate_success_verdict_with_policy",
    "validate_target_binding",
]
