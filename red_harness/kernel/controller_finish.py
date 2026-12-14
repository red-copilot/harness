"""Finalization: verdicts, artifact checks, cleanup and terminal persistence."""

from __future__ import annotations

import copy
from typing import Any, Optional

from ..core import (
    HarnessError,
    Outcome,
    Phase,
    Transition,
    TransitionKind,
    Verdict,
    VerdictAuthority,
    sha256_hex,
    validate_success_verdict_with_policy,
)
from ..engine.ports import VerifyRequest
from ..engine.util import abort_session
from ..journal import RecordType
from . import objective as objective_module
from .controller_support import (
    _graph_verification,
    _join_errors,
    _redacted_verdict,
    _sealed_verdict,
)
from .controller_types import _DEFAULT_TEARDOWN_TIMEOUT, ControllerError
from .entries import Entry
from .harvest import harvest_objective
from .safego import capture_panic


class _FinishMixin:
    """Finalization: verdicts, artifact checks, cleanup and terminal persistence."""

    def _finish(self) -> None:
        self._stop_work()
        teardown = self._cleanup_sessions() + self._cleanup_target()
        if teardown:
            self._set_cleanup_error(_join_errors(teardown))
        # Look for the objective artefact the agent may have produced without
        # archiving it. Harvest adds evidence and a claim; whether it counts is
        # still the verifier's call.
        try:
            found = harvest_objective(self)
        except BaseException as err:  # noqa: BLE001 - teardown boundary
            self._set_cleanup_error(ControllerError(f"harvest: {err}"))
        else:
            if found > 0:
                self.goal_candidate = True
                # The harvest just archived evidence that did not exist when
                # the objective check last asked the verifier. A cached refusal
                # was reached on the older evidence and must not decide this
                # Run; a cached acceptance already covers the objective.
                if (
                    self.cached_verdict is not None
                    and not self.cached_verdict.success
                ):
                    self.cached_verdict = None
        outcome, verdict, error_text, _decision_err = self._decide()
        if outcome == Outcome.SUCCEEDED and (
            verdict is None or not verdict.success
        ):
            outcome = Outcome.FAILED
            error_text = "success requires a successful graph or verifier verdict"
            _decision_err = ControllerError(error_text)
        # A non-success outcome may never advertise a successful verdict.
        if outcome != Outcome.SUCCEEDED and verdict is not None and verdict.success:
            verdict = None
        try:
            self._persist_terminal(outcome, verdict, error_text)
        except BaseException:
            self.context.verdict = None
            raise
        self.context.verdict = _redacted_verdict(self.writer.redactor, verdict)
        self.cancel()

    def _decide(self) -> tuple[str, Optional[Verdict], str, Optional[BaseException]]:
        error = self.control_error()
        if error is not None:
            return Outcome.FAILED, None, str(error), error
        breach = self.budget_error()
        if breach is not None:
            return Outcome.FAILED, None, str(breach), breach
        if self.stop.is_set():
            # No run wall-time in this port, so cancellation is always an
            # operator cancel rather than a deadline.
            cancel_error = ControllerError("run canceled")
            return Outcome.CANCELLED, None, "run canceled", cancel_error
        if self.timed_out:
            judged = objective_module.judge_on_timeout(self)
            if judged is not None:
                # ``judge_on_timeout`` returns (outcome, verdict, message);
                # the fourth element is the control error, and a judged
                # timeout is explained by its message, not by an exception.
                outcome, verdict, message = judged
                if outcome == Outcome.SUCCEEDED:
                    # A success verdict needs the verifying phase, and the loop
                    # that would have advanced it has already exited on the
                    # deadline. Without this the finalize fails closed on a Run
                    # that did recover its flag: the state machine answered
                    # "success requires verifying phase, have 'running'".
                    moved = self._enter_verifying()
                    if moved is not None:
                        return Outcome.FAILED, verdict, str(moved), moved
                    # The deadline path must clear the same bar as `_verify`:
                    # the state machine checks authority and completeness, but
                    # the configured minimum verification level and the
                    # claim-level structure are policy and are checked here.
                    rejected = self._policy_rejection(verdict)
                    if rejected is not None:
                        return Outcome.FAILED, verdict, str(rejected), None
                return outcome, verdict, message, None
            timeout_error = ControllerError("run wall time exceeded")
            return Outcome.TIMED_OUT, None, "run wall time exceeded", timeout_error
        if self.stagnated:
            if self.objective.accepted > 0:
                return (
                    Outcome.FAILED,
                    None,
                    f"partial {self.objective.accepted}/{self.objective.total}: "
                    "the Run stopped before the objective was complete",
                    None,
                )
            return (
                Outcome.STAGNATED,
                None,
                "run stagnated without proving its goals or obtaining a verifier verdict",
                None,
            )
        if self.goal_candidate:
            return self._verify()
        # Teardown failures only explain a Run that has nothing else to say.
        cleanup = self.cleanup_error()
        if cleanup is not None:
            return Outcome.FAILED, None, str(cleanup), cleanup
        error = ControllerError("run ended without a goal candidate")
        return Outcome.FAILED, None, str(error), error

    # -- verification ------------------------------------------------------
    def _enter_verifying(self) -> Optional[BaseException]:
        """Move a running Run into ``verifying`` so a verdict can finalize.

        Returns the error when the state machine refuses the transition, or
        ``None`` when the Run is (now) in the verifying phase. The success
        contract requires this phase, and more than one path can reach a
        verdict: the loop's goal-candidate, and the deadline handler's last
        verifier look. Both must cross the same boundary.
        """
        state = self.writer.state_snapshot()
        if state.phase == Phase.VERIFYING:
            return None
        if state.phase != Phase.RUNNING:
            return ControllerError(f"run cannot verify from phase {state.phase!r}")
        try:
            self.writer.advance(
                Transition(kind=TransitionKind.GOAL_CANDIDATE, at=self._now())
            )
        except HarnessError as err:
            return err
        return None

    def _policy_rejection(self, verdict: Optional[Verdict]) -> Optional[BaseException]:
        """Apply the configured success bar, clearing success when it fails."""
        try:
            validate_success_verdict_with_policy(
                verdict, self.policy.min_level_for_success()
            )
        except HarnessError as err:
            if verdict is not None:
                verdict.success = False
                verdict.message = str(err)
            return err
        return None

    def _verify(self) -> tuple[str, Optional[Verdict], str, Optional[BaseException]]:
        moved = self._enter_verifying()
        if moved is not None:
            return Outcome.FAILED, None, str(moved), moved
        state = self.writer.state_snapshot()
        if not state.goal_candidate:
            error = ControllerError("verification requires a goal candidate")
            return Outcome.FAILED, None, str(error), error
        board = self.writer.board_snapshot()
        if board.goals_met():
            level, claims = _graph_verification(board)
            verdict = Verdict(
                authority=VerdictAuthority.GRAPH,
                success=True,
                score=100,
                level=level,
                claims=claims,
                message="every goal is met by an evidenced prove_goal",
            )
            # Board metadata cannot detect a deleted or tampered artifact blob,
            # so reopen and re-hash the evidence every proving edge cites.
            try:
                self._verify_proof_artifacts(board)
            except HarnessError as err:
                return Outcome.FAILED, None, str(err), err
            if self.spec.verifier is not None:
                ok, verifier_verdict, message, verifier_err = (
                    self._run_optional_verifier()
                )
                if verifier_err is not None:
                    return Outcome.FAILED, None, message or str(verifier_err), verifier_err
                if not ok:
                    return Outcome.FAILED, verifier_verdict, message, None
                # The verifier is a required negative check, and it is also the
                # only authority that knows whether a multi-part objective is
                # finished. A verdict that accepted one of three flags still
                # reports success=True; treating it as completion would close
                # the Run on its own partial progress.
                incomplete = objective_module.incomplete_message(verifier_verdict)
                if incomplete:
                    return Outcome.FAILED, verifier_verdict, incomplete, None
            # Keep the level and the reason, drop the success claim.
            rejected = self._policy_rejection(verdict)
            if rejected is not None:
                return Outcome.FAILED, verdict, str(rejected), None
            return Outcome.SUCCEEDED, verdict, "", None

        if self.spec.verifier is None:
            message = "goals are not proven and no verifier is configured"
            return Outcome.FAILED, None, message, ControllerError(message)
        if self.cached_verdict is None:
            try:
                self.writer.append(
                    self._now(), Entry(RecordType.VERIFIER_STARTED, {})
                )
            except HarnessError as err:
                return Outcome.FAILED, None, str(err), err
        try:
            artifacts = self._list_artifacts()
        except HarnessError as err:
            return Outcome.FAILED, None, str(err), err
        try:
            evidence_dir, cleanup = self.runner.workspace.materialize_evidence(
                self.root, artifacts, self._open_artifact
            )
        except BaseException as err:  # noqa: BLE001 - adapter boundary
            return Outcome.FAILED, None, str(err), err
        try:
            started = self._now()
            if self.cached_verdict is not None:
                # The objective check already asked the arena; asking again
                # would spend a second submission for the same evidence.
                verdict = copy.deepcopy(self.cached_verdict)
                verify_err: Optional[BaseException] = None
            else:
                verdict, verify_err = self._verify_safe(
                    VerifyRequest(
                        run_id=self.id,
                        task=self.manifest.task,
                        target=self.target,
                        evidence_dir=evidence_dir,
                        claims=list(board.claims),
                    )
                )
            duration_ms = int((self._now() - started).total_seconds() * 1000)
            verdict_sha = ""
            verdict_payload = None
            if verify_err is None and verdict is not None:
                verdict.authority = VerdictAuthority.VERIFIER
                verdict_sha, verdict_payload = _sealed_verdict(
                    self.writer.redactor, verdict
                )
            if self.cached_verdict is None:
                try:
                    self.writer.append(
                        self._now(),
                        Entry(
                            RecordType.VERIFIER_COMPLETED,
                            {
                                "verdict_sha256": verdict_sha,
                                "duration_ms": duration_ms,
                                "verdict": verdict_payload,
                            },
                        ),
                    )
                except HarnessError as err:
                    return Outcome.FAILED, None, str(err), err
        finally:
            if cleanup is not None:
                try:
                    cleanup()
                except Exception:  # noqa: BLE001 - best effort
                    pass
        if self.stop.is_set():
            cancel_error = ControllerError("run canceled")
            return Outcome.CANCELLED, None, "run canceled", cancel_error
        if verify_err is not None:
            return Outcome.FAILED, None, str(verify_err), verify_err
        if verdict is None:
            error = ControllerError("verifier returned no verdict")
            return Outcome.FAILED, None, str(error), error
        if verdict.success:
            incomplete = objective_module.incomplete_message(verdict)
            if incomplete:
                return Outcome.FAILED, verdict, incomplete, None
            rejected = self._policy_rejection(verdict)
            if rejected is not None:
                return Outcome.FAILED, verdict, str(rejected), None
            return Outcome.SUCCEEDED, verdict, "", None
        message = str(verdict.message or "").strip()
        if not message:
            message = "verifier did not confirm the goal"
        return Outcome.FAILED, verdict, message, None

    def _verify_safe(
        self, request: VerifyRequest
    ) -> tuple[Optional[Verdict], Optional[BaseException]]:
        try:
            if self.spec.verifier is None:
                raise ControllerError("verifier is required")
            return self.spec.verifier.verify(request), None
        except (KeyboardInterrupt, SystemExit):
            raise
        except HarnessError as err:
            return None, err
        except BaseException as err:  # noqa: BLE001 - panic boundary
            return None, capture_panic(err)

    def _run_optional_verifier(
        self,
    ) -> tuple[bool, Optional[Verdict], str, Optional[BaseException]]:
        """Run the configured verifier as a required negative check.

        Any error, timeout or refusal fails the Run; only a clean confirmation
        lets the graph verdict stand.
        """
        if self.cached_verdict is not None:
            cached = copy.deepcopy(self.cached_verdict)
            return cached.success, cached, "", None
        try:
            artifacts = self._list_artifacts()
        except BaseException as err:  # noqa: BLE001 - adapter boundary
            return False, None, "list verifier evidence: " + str(err), err
        try:
            evidence_dir, cleanup = self.runner.workspace.materialize_evidence(
                self.root, artifacts, self._open_artifact
            )
        except BaseException as err:  # noqa: BLE001 - adapter boundary
            return False, None, "materialize verifier evidence: " + str(err), err
        try:
            try:
                self.writer.append(
                    self._now(), Entry(RecordType.VERIFIER_STARTED, {})
                )
            except HarnessError as err:
                return False, None, str(err), err
            started = self._now()
            verdict, verify_err = self._verify_safe(
                VerifyRequest(
                    run_id=self.id,
                    task=self.manifest.task,
                    target=self.target,
                    evidence_dir=evidence_dir,
                    claims=list(self.writer.board_snapshot().claims),
                )
            )
            duration_ms = int((self._now() - started).total_seconds() * 1000)
            digest = ""
            verdict_payload = None
            if verify_err is None and verdict is not None:
                verdict.authority = VerdictAuthority.VERIFIER
                digest, verdict_payload = _sealed_verdict(
                    self.writer.redactor, verdict
                )
            try:
                self.writer.append(
                    self._now(),
                    Entry(
                        RecordType.VERIFIER_COMPLETED,
                        {"verdict_sha256": digest, "duration_ms": duration_ms, "verdict": verdict_payload},
                    ),
                )
            except HarnessError as err:
                return False, None, str(err), err
        finally:
            if cleanup is not None:
                try:
                    cleanup()
                except Exception:  # noqa: BLE001 - best effort
                    pass
        if self.stop.is_set():
            return False, None, "run canceled", ControllerError("run canceled")
        if verify_err is not None:
            return False, None, str(verify_err), verify_err
        if verdict is None:
            return False, None, "verifier returned no verdict", ControllerError(
                "verifier returned no verdict"
            )
        if not verdict.success:
            message = str(verdict.message or "").strip()
            if not message:
                message = "optional verifier did not confirm the graph verdict"
            return False, verdict, message, None
        return True, verdict, "", None

    def run_optional_verifier(
        self,
    ) -> tuple[bool, Optional[Verdict], str, Optional[BaseException]]:
        """Public spelling used by :mod:`red_harness.kernel.objective`."""
        return self._run_optional_verifier()

    # -- artifact access ---------------------------------------------------
    def _list_artifacts(self) -> list[Any]:
        store = self.runner.store
        for name in ("list_artifacts", "artifacts"):
            method = getattr(store, name, None)
            if callable(method):
                return list(method(self.id))
        raise ControllerError("store does not implement artifact listing")

    def _open_artifact(self, digest: str) -> Any:
        store = self.runner.store
        for name in ("open_artifact", "open"):
            method = getattr(store, name, None)
            if callable(method):
                return method(digest)
        raise ControllerError("store does not implement artifact reading")

    def _verify_proof_artifacts(self, board: Any) -> None:
        for artifact in board.proven_artifacts():
            self._verify_artifact(artifact)

    def _verify_artifact(self, artifact: Any) -> None:
        if not artifact.sha256:
            raise ControllerError(f"proof artifact {artifact.id} has no sha256")
        try:
            reader = self._open_artifact(artifact.sha256)
        except HarnessError:
            raise
        except Exception as err:  # noqa: BLE001 - adapter boundary
            raise ControllerError(
                f"open proof artifact {artifact.id}: {err}"
            ) from err
        try:
            data = reader.read()
        except Exception as err:  # noqa: BLE001 - adapter boundary
            raise ControllerError(
                f"read proof artifact {artifact.id}: {err}"
            ) from err
        finally:
            try:
                reader.close()
            except Exception:  # noqa: BLE001 - best effort
                pass
        digest = sha256_hex(data)
        if digest != artifact.sha256:
            raise ControllerError(
                f"verify proof artifact {artifact.id}: content hash {digest} "
                f"does not match metadata {artifact.sha256}"
            )
        if artifact.size and artifact.size != len(data):
            raise ControllerError(
                f"verify proof artifact {artifact.id}: content size {len(data)} "
                f"does not match metadata {artifact.size}"
            )

    def _persist_terminal(
        self, outcome: str, verdict: Optional[Verdict], error_text: str
    ) -> None:
        extra: list[Entry] = []
        cleanup = self.cleanup_error()
        if cleanup is not None:
            extra.append(
                Entry(
                    RecordType.CLEANUP_FAILED,
                    {
                        "error": self.writer.redactor.redact(str(cleanup)),
                        "at": self._now(),
                    },
                )
            )
        self.writer.finalize(self._now(), outcome, error_text, verdict, *extra)

    # -- cleanup / finish ------------------------------------------------
    def _cleanup_sessions(self) -> list[BaseException]:
        """Stop every session without letting one stuck RPC hold the Run open.

        ``abort`` waits for the adapter to acknowledge the command. A pi process
        that has already settled and is idle on stdin may never answer, and an
        un-timed wait then blocks finalization forever: the wall-clock guard
        lives in the controller loop, which has already exited by this point, so
        a hung shutdown is unrecoverable. The abort is therefore bounded, and a
        timeout is not fatal — ``close`` still closes stdin and kills the
        process, which is what actually releases the container.
        """
        errors: list[BaseException] = []
        timeout = self._teardown_timeout()
        for session_id in list(self.session_ids):
            session = self.sessions.get(session_id)
            if session is None:
                continue
            try:
                abort_session(session, timeout)
            except BaseException as err:  # noqa: BLE001 - teardown boundary
                # A timed-out abort is expected for an idle session; anything
                # else is recorded. Either way close() follows. The pi adapter
                # reports its timeout by message and other adapters may raise
                # the builtin TimeoutError, so both spellings count.
                timed_out = isinstance(err, TimeoutError) or "timed out" in str(err)
                if not timed_out:
                    errors.append(ControllerError(f"abort session {session_id}: {err}"))
            try:
                session.close()
            except BaseException as err:  # noqa: BLE001 - teardown boundary
                errors.append(ControllerError(f"close session {session_id}: {err}"))
        return errors

    def _teardown_timeout(self) -> float:
        # The Run policy already declares how long an abort may wait; using
        # the Runner's finalize budget here would ignore that knob.
        timeout = float(self.policy.exploration.abort_timeout)
        return timeout if timeout > 0 else _DEFAULT_TEARDOWN_TIMEOUT

    def _cleanup_target(self) -> list[BaseException]:
        if not self.target_owned or self.spec.provisioner is None:
            return []
        self.target_owned = False
        try:
            self.spec.provisioner.close(self.target)
        except BaseException as err:  # noqa: BLE001 - teardown boundary
            return [ControllerError(f"close target: {err}")]
        return []
