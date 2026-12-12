"""The protocol-compliant Explore strategy and bounded attempt turn pair.

Port of ``engine/explore.go``.
"""

from __future__ import annotations

import json
import queue
import time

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
    AgentUnavailable,
    CancelToken,
    MissingReport,
    run_agent_turn,
)
from .util import sanitize_prompt_field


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


def attempt_report_from_dict(data: dict) -> AttemptReport:
    claim_data = data.get("claim")
    claim = None
    if isinstance(claim_data, dict):
        claim = ClaimProposal(
            kind=claim_data.get("kind", "") or "",
            description=claim_data.get("description", "") or "",
            observation_refs=list(claim_data.get("observation_refs") or []),
        )
    observations = [
        ObservationProposal(
            local_id=item.get("local_id", "") or "",
            kind=item.get("kind", "") or "",
            summary=item.get("summary", "") or "",
            target=item.get("target", "") or "",
            evidence_files=list(item.get("evidence_files") or []),
            facts=[
                FactProposal(
                    kind=fact.get("kind", "") or "",
                    subject=fact.get("subject", "") or "",
                    predicate=fact.get("predicate", "") or "",
                    value=fact.get("value", "") or "",
                    confidence=float(fact.get("confidence") or 0.0),
                    taint=fact.get("taint", "") or "",
                    evidence_files=list(fact.get("evidence_files") or []),
                )
                for fact in item.get("facts") or []
                if isinstance(fact, dict)
            ],
        )
        for item in data.get("observations") or []
        if isinstance(item, dict)
    ]
    return AttemptReport(
        intent_id=data.get("intent_id", "") or "",
        phase=data.get("phase", "") or "",
        claim=claim,
        observations=observations,
        error=data.get("error", "") or "",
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
        + target_literal + ',"evidence_files":["relative/file"],"facts":[{"kind":"endpoint",'
        '"subject":"<url or host you probed>","predicate":"method","value":"POST",'
        '"confidence":0.9,"taint":"untrusted","evidence_files":["relative/file"]}]}]}\n'
        'Example negative: {"intent_id":' + intent_literal + ',"phase":"concluded","claim":'
        '{"kind":"negative","description":"what was ruled out, in your own words",'
        '"observation_refs":["obs-1"]},"observations":[{"local_id":"obs-1",'
        '"kind":"adapter.namespace","summary":"what was ruled out","target":'
        + target_literal + ',"evidence_files":["relative/file"]}]}\n'
        + intent_literal + " is the intent you were given; echo it exactly. Write your own "
        "description and summary describing what you actually observed; never reuse the "
        "wording of these examples.\n"
        "Only produce a finding or negative Claim. Do not create Intents, child nodes, "
        "Knowledge, or a success verdict. Every finding and negative requires evidence "
        "files.\n"
        "Facts are optional but each one must cite an evidence file of the same "
        "observation: a fact the harness cannot trace to archived evidence is rejected "
        'and fails this attempt. Mark "taint":"clean" only for values the harness '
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
        session.abort()
    except Exception as err:  # noqa: BLE001
        _abort_session(session)
        raise _join(execute_err, parse_err, err) from err
    _drain_aborted_turn(session, conclude_timeout)
    try:
        conclude = strategy.conclude_prompt(req)
    except Exception as err:  # noqa: BLE001
        _abort_session(session)
        raise err
    if req.workspace_dir:
        try:
            workspace.clear_report(req.workspace_dir)
        except Exception as err:  # noqa: BLE001
            _abort_session(session)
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
        _abort_session(session)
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
            _abort_session(session)
            raise _join(execute_err, parse_err, err) from err
    try:
        report = strategy.parse(req, conclude_turn)
    except HarnessError as err:
        _abort_session(session)
        raise err
    return report, "conclude"


def _last_turn_placeholder():
    from ..core.agent import TurnResult

    return TurnResult()


def _drain_aborted_turn(session, timeout: float) -> None:
    """Discard the settlement emitted for the turn that was just aborted."""
    deadline = time.monotonic() + min(timeout, 1.0)
    events = session.events()
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return
        try:
            event = events.get(timeout=remaining)
        except queue.Empty:
            return
        if event is None or getattr(event, "kind", "") == AgentEventKind.SETTLED:
            return


def should_conclude(execute_err: Exception | None, parse_err: Exception | None) -> bool:
    if parse_err is not None:
        return True
    if execute_err is None:
        return False
    if isinstance(execute_err, (AgentUnavailable,)):
        return False
    if isinstance(execute_err, MissingReport):
        return True
    message = str(execute_err).lower()
    return "tool timeout" in message or "tool call limit" in message


def _abort_session(session) -> None:
    try:
        session.abort()
    except Exception:
        pass


def _join(*errors: Exception | None) -> Exception:
    messages = [str(err) for err in errors if err is not None]
    return HarnessError("; ".join(messages))
