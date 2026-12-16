"""The protocol-compliant Explore strategy and bounded attempt turn pair.

Port of ``engine/explore.go``.
"""

from __future__ import annotations

import json
import math
import queue
import time
from typing import Any

from ..core import (
    AttemptReport,
    ClaimProposal,
    FactProposal,
    HarnessError,
    IntentAttemptPhase,
    ObservationProposal,
    validate_attempt_report,
)
from ..core.agent import AgentEventKind, TurnLimits
from ..core.blackboard import ExploreRequest
from .graph_render import render_graph_context
from .report import REPORT_PROTOCOL_INSTRUCTION, decode_report
from .turn import (
    Achieved,
    CancelToken,
    MissingReport,
    ToolCallLimit,
    ToolTimeout,
    run_agent_turn,
)
from .util import (
    abort_session,
    abort_session_quietly,
    sanitize_prompt_field,
)


class DefaultExploreStrategy:
    def execute_prompt(self, request: ExploreRequest) -> str:
        return execute_prompt(request)

    def conclude_prompt(self, request: ExploreRequest) -> str:
        return conclude_prompt(request)

    def parse(self, request: ExploreRequest, turn) -> AttemptReport:
        return parse_attempt_report(turn.report, request)


def default_explore_strategy() -> DefaultExploreStrategy:
    return DefaultExploreStrategy()


def parse_attempt_report(data: bytes, request: ExploreRequest) -> AttemptReport:
    report = attempt_report_from_dict(decode_report(data))
    if not report.intent_id or report.intent_id.upper() == "INTENT_ID":
        report.intent_id = request.intent.id
    if report.intent_id != request.intent.id:
        raise HarnessError(
            f"explore intent_id {report.intent_id!r} does not match {request.intent.id!r}"
        )
    if not report.phase:
        report.phase = IntentAttemptPhase.CONCLUDED
    try:
        validate_attempt_report(report)
    except HarnessError as err:
        raise HarnessError(f"parse attempt report: {err}") from err
    return report


def _report_string(value: Any, field: str) -> str:
    if value is None:
        return ""
    if not isinstance(value, str):
        raise HarnessError(f"explore report field {field!r} must be a string")
    return value


def _report_string_list(value: Any, field: str) -> list[str]:
    if value is None:
        return []
    if not isinstance(value, list) or not all(isinstance(item, str) for item in value):
        raise HarnessError(f"explore report field {field!r} must be a list of strings")
    return list(value)


def _report_confidence(value: Any) -> float:
    if value is None or value == "":
        return 0.0
    if isinstance(value, bool):
        raise HarnessError("fact confidence must be a number")
    try:
        confidence = float(value)
    except (TypeError, ValueError, OverflowError) as err:
        raise HarnessError("fact confidence must be a number") from err
    if not math.isfinite(confidence):
        raise HarnessError("fact confidence must be finite")
    return confidence


def attempt_report_from_dict(data: dict) -> AttemptReport:
    claim_data = data.get("claim")
    claim = None
    if claim_data is not None:
        if not isinstance(claim_data, dict):
            raise HarnessError("explore report field 'claim' must be an object")
        claim = ClaimProposal(
            kind=_report_string(claim_data.get("kind"), "claim.kind"),
            description=_report_string(claim_data.get("description"), "claim.description"),
            observation_refs=_report_string_list(
                claim_data.get("observation_refs"), "claim.observation_refs"
            ),
        )
    raw_observations = data.get("observations")
    if raw_observations is not None and not isinstance(raw_observations, list):
        raise HarnessError("explore report field 'observations' must be a list")
    observations: list[ObservationProposal] = []
    for item in raw_observations or []:
        if not isinstance(item, dict):
            raise HarnessError("explore report observation must be an object")
        raw_facts = item.get("facts")
        if raw_facts is not None and not isinstance(raw_facts, list):
            raise HarnessError("explore report field 'observations.facts' must be a list")
        facts: list[FactProposal] = []
        for fact in raw_facts or []:
            if not isinstance(fact, dict):
                raise HarnessError("explore report fact must be an object")
            facts.append(
                FactProposal(
                    kind=_report_string(fact.get("kind"), "facts.kind"),
                    subject=_report_string(fact.get("subject"), "facts.subject"),
                    predicate=_report_string(fact.get("predicate"), "facts.predicate"),
                    value=_report_string(fact.get("value"), "facts.value"),
                    confidence=_report_confidence(fact.get("confidence")),
                    taint=_report_string(fact.get("taint"), "facts.taint"),
                    evidence_files=_report_string_list(
                        fact.get("evidence_files"), "facts.evidence_files"
                    ),
                    edge_source=_report_string(fact.get("edge_source"), "facts.edge_source"),
                    edge_relation=_report_string(fact.get("edge_relation"), "facts.edge_relation"),
                    edge_target=_report_string(fact.get("edge_target"), "facts.edge_target"),
                )
            )
        observations.append(
            ObservationProposal(
                local_id=_report_string(item.get("local_id"), "observations.local_id"),
                kind=_report_string(item.get("kind"), "observations.kind"),
                summary=_report_string(item.get("summary"), "observations.summary"),
                target=_report_string(item.get("target"), "observations.target"),
                evidence_files=_report_string_list(
                    item.get("evidence_files"), "observations.evidence_files"
                ),
                facts=facts,
            )
        )
    return AttemptReport(
        intent_id=_report_string(data.get("intent_id"), "intent_id"),
        phase=_report_string(data.get("phase"), "phase"),
        claim=claim,
        observations=observations,
        error=_report_string(data.get("error"), "error"),
    )


def execute_prompt(req: ExploreRequest) -> str:
    out: list[str] = []
    out.append("You are an Explore task for one bounded authorized exploration Intent.\n")
    out.append(
        f"Intent: id={req.intent.id} "
        f"description={sanitize_prompt_field(req.intent.description, 512)}\n"
    )
    out.append(
        f"Objective: {sanitize_prompt_field(req.task.objective, 2048)}\n"
        f"Target: id={req.target.target_id} addresses={','.join(req.target.addresses)}\n"
    )
    out.append(
        f"Budget: {req.budget.max_tool_calls} tool calls, {req.budget.max_wall_time}s\n"
    )
    out.append("Source claims:\n")
    for claim in req.claims:
        out.append(
            f"- id={claim.id} kind={claim.kind} "
            f"description={sanitize_prompt_field(claim.description, 1024)}\n"
        )
    graph = render_graph_context(req.nodes, req.edges)
    if graph:
        out.append("\n" + graph + "\n")
    if req.recent_failures:
        out.append(
            "Previous attempts on this Intent failed for these reasons, newest "
            "last. Do not repeat the same action or the same malformed report; "
            "change the approach or fix the report shape:\n"
        )
        for failure in req.recent_failures:
            out.append(f"- {sanitize_prompt_field(failure, 240)}\n")
    out.append(REPORT_PROTOCOL_INSTRUCTION)
    # The example carries this Attempt's real intent and target ids. Placeholder
    # ids in the example were copied verbatim by smaller models, which then
    # produced a report that matched nothing and was rejected.
    intent_literal = json.dumps(req.intent.id)
    target_literal = json.dumps(req.target.target_id)
    out.append(
        "Return exactly one JSON object and nothing else.\n"
        'Example finding: {"intent_id":' + intent_literal + ',"phase":"concluded","claim":'
        '{"kind":"finding","description":"confirmed result, in your own words",'
        '"observation_refs":["obs-1"]},"observations":[{"local_id":"obs-1",'
        '"kind":"adapter.namespace","summary":"observed result","target":'
        + target_literal + '}]}'
        '\nExample negative: {"intent_id":' + intent_literal + ',"phase":"concluded","claim":'
        '{"kind":"negative","description":"what was ruled out, in your own words",'
        '"observation_refs":["obs-1"]},"observations":[{"local_id":"obs-1",'
        '"kind":"adapter.namespace","summary":"what was ruled out","target":'
        + target_literal + '}]}'
        + intent_literal + " is the intent you were given; echo it exactly. Write your own "
        "description and summary describing what you actually observed; never reuse the "
        "wording of these examples. Every observation must include an evidence_files array "
        "containing the workspace-relative paths of real files you created. Choose those "
        "paths from the files that actually exist; do not copy a path from an example or "
        "invent a filename. Each evidence path may appear in only one observation.\n"
        "Only produce a finding or negative Claim. Do not create Intents, child nodes, "
        "Knowledge, or a success verdict. Every finding and negative requires evidence "
        "files.\n"
        "Facts are optional but each one must cite an evidence file of the same "
        "observation: a fact the harness cannot trace to archived evidence is rejected "
        'and fails this attempt. If a fact describes a directed relationship, include '
        "edge_source, edge_relation, and edge_target together; omit all three unless "
        "the relationship and endpoints were actually observed. Do not infer edges from "
        'ordinary fact text. Mark "taint":"clean" only for values the harness '
        'produced itself; anything read from the target is "untrusted", which is also '
        "the default."
    )
    return "".join(out)


def conclude_prompt(req: ExploreRequest) -> str:
    return (
        "Stop exploring immediately. Do not run another investigative tool, scan, wait, "
        "or start any new action. Only use the file-writing tool to write the final "
        "report.\n"
        f"Summarize only what was already confirmed for Intent {req.intent.id}.\n"
        "Return exactly one JSON object using the same schema as the execute phase. If "
        "nothing was confirmed, return a negative claim with at least one evidence file.\n"
        "Do not create Intents, child nodes, Knowledge, or a success verdict.\n"
        f"{REPORT_PROTOCOL_INSTRUCTION}"
    )


def run_explore_attempt(
    session,
    req: ExploreRequest,
    limits: TurnLimits,
    conclude_timeout: float,
    sink,
    strategy: DefaultExploreStrategy | None,
    clock,
    workspace,
    *,
    cancel: CancelToken | None = None,
) -> tuple[AttemptReport, str]:
    """Execute one Intent, falling back to the same-session Conclude turn when
    execution times out or produces unusable output. Returns (report, phase)."""
    strategy = strategy or DefaultExploreStrategy()
    if session is None:
        raise ValueError("agent session is required")
    execute = strategy.execute_prompt(req)
    if req.workspace_dir:
        workspace.clear_report(req.workspace_dir)
    turn = None
    execute_err: Exception | None = None
    parse_err: Exception | None = None
    try:
        turn = run_agent_turn(
            session, execute, limits, sink, clock, cancel=cancel, abort_on_failure=False
        )
    except Achieved:
        execute_err = None
        turn = _last_turn_placeholder()
    except Exception as err:  # noqa: BLE001 - protocol boundary
        execute_err = err
    if execute_err is None and req.workspace_dir:
        try:
            turn.report = workspace.read_report(req.workspace_dir, req.max_report_bytes)
        except FileNotFoundError as err:
            execute_err = MissingReport(str(err))
        except Exception as err:  # noqa: BLE001
            execute_err = err
    if execute_err is None:
        try:
            return strategy.parse(req, turn), "execute"
        except HarnessError as err:
            parse_err = err

    if not should_conclude(execute_err, parse_err):
        raise execute_err or parse_err  # type: ignore[misc]

    if conclude_timeout <= 0:
        conclude_timeout = 90.0
    conclude_cancel = CancelToken()
    conclude_cancel.set_deadline(conclude_timeout)
    # Abort the active execute turn without killing the session, then ask the
    # same session to summarize what was already confirmed.
    try:
        abort_session(session, min(conclude_timeout, 15.0))
    except Exception as err:  # noqa: BLE001
        abort_session_quietly(session)
        raise _join(execute_err, parse_err, err) from err
    # The timed-out tool may still be running. One second is not long enough
    # for pi to accept the next prompt; "already processing" then fails the
    # conclude turn and the attempt's evidence is thrown away.
    if _tool_interrupted(execute_err):
        _drain_aborted_turn(session, min(conclude_timeout, 20.0))
    try:
        conclude = strategy.conclude_prompt(req)
    except Exception as err:  # noqa: BLE001
        abort_session_quietly(session)
        raise err
    if req.workspace_dir:
        try:
            workspace.clear_report(req.workspace_dir)
        except Exception as err:  # noqa: BLE001
            abort_session_quietly(session)
            raise err
    conclude_limits = TurnLimits(
        max_assistant_bytes=limits.max_assistant_bytes,
        report_only=True,
    )
    try:
        conclude_turn = run_agent_turn(
            session, conclude, conclude_limits, sink, clock,
            cancel=conclude_cancel, abort_on_failure=True,
        )
    except Exception as err:  # noqa: BLE001
        abort_session_quietly(session)
        raise _join(execute_err, parse_err, err) from err
    if req.workspace_dir:
        try:
            conclude_turn.report = workspace.read_report(
                req.workspace_dir, req.max_report_bytes
            )
        except FileNotFoundError:
            # Last resort: the conclude turn must not fail the whole attempt just
            # because the agent printed its JSON instead of writing the file.
            conclude_turn.report = conclude_turn.assistant_text.strip().encode("utf-8")
        except Exception as err:  # noqa: BLE001
            abort_session_quietly(session)
            raise _join(execute_err, parse_err, err) from err
    try:
        report = strategy.parse(req, conclude_turn)
    except HarnessError as err:
        abort_session_quietly(session)
        raise err
    return report, "conclude"


def _last_turn_placeholder():
    from ..core.agent import TurnResult

    return TurnResult()


def _drain_aborted_turn(session, timeout: float) -> None:
    """Wait until an interrupted turn settles, discarding its events.

    Only a turn that stopped mid-tool can still be settling. When the execute
    turn had already settled, the abort targets an idle session and no second
    event will arrive, so the caller gates this wait on ``_tool_interrupted``.
    """
    deadline = time.monotonic() + max(timeout, 0.0)
    events = session.events()
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return
        try:
            # ``Queue.get`` honours the remaining bound; slicing it into 0.2s
            # polls only burns wakeups.
            event = events.get(timeout=remaining)
        except queue.Empty:
            return
        if event is None or getattr(event, "kind", "") == AgentEventKind.SETTLED:
            return


def _tool_interrupted(err: Exception | None) -> bool:
    """Whether the execute turn stopped while a tool could still be running."""
    return isinstance(err, (ToolTimeout, ToolCallLimit))


def should_conclude(execute_err: Exception | None, parse_err: Exception | None) -> bool:
    """A timed-out execute turn still has files on disk. Write them down.

    Only an interrupted turn can still be summarized; a cancelled turn or a
    closed session has nothing to conclude from. The failures are typed at the
    turn boundary so this decision does not depend on their prose.
    """
    if parse_err is not None:
        return True
    if execute_err is None:
        return False
    if isinstance(execute_err, MissingReport):
        return True
    return _tool_interrupted(execute_err)


def _join(*errors: Exception | None) -> Exception:
    messages = [str(err) for err in errors if err is not None]
    return HarnessError("; ".join(messages))
