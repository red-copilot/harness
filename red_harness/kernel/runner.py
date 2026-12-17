"""Run lifecycle and adapter composition.

Python port of ``engine/kernel/runner.go`` and the ``Run`` handle from
``engine/kernel/run.go``. Concurrency is thread-based: a Run's controller
drives in a :class:`threading.Thread`, live records are published through a
bounded :class:`queue.Queue` (capacity 256, like the Go channel), and the Run's
terminal snapshot is built from the writer's committed state and board.

Controller interface
--------------------
The Run controller (Go ``activeRun``/``controller.go``) is ported separately.
This module only needs::

    class RunController(Protocol):
        def drive(self) -> None: ...
        def cancel(self) -> None: ...   # optional

``drive`` is called once in the Run's thread and must use
``context.writer`` for every journal write and set ``context.verdict`` before
finalizing a successful Run. If ``drive`` returns or panics without the writer
being closed, the Runner fails the Run closed with outcome ``failed`` (or
``interrupted`` if the journal is already terminal). ``cancel`` is optional;
the Runner always sets ``context.cancel_event`` first.

A stub :mod:`red_harness.kernel.controller` supplies a factory that refuses to
drive. Callers that need a working kernel must inject
``Config.controller_factory`` (a callable ``RunContext -> controller``).

Process isolation
-----------------
The Python :class:`~red_harness.store.V5Store` already takes an exclusive
``flock`` in ``open_writer``; a second writable process is refused there.
"""

from __future__ import annotations

import copy
import json
import queue
import threading
import time
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Callable, Optional

from ..core import (
    AgentDescriptor,
    HarnessError,
    Mount,
    Outcome,
    Phase,
    ResourceSpec,
    State,
    _blank,
    _utc,
    canonical_json,
)
from ..journal import Board, Record, RecordType, new_board, new_record
from ..redaction import Batch, Redactor
from ..result import RunResult, result_from
from .config import Config, Spec, run_session_count
from .safego import PanicError, run_safely
from .writer import Writer

__all__ = ["Run", "RunContext", "Runner", "RunController"]


# --- controller contract ------------------------------------------------------


class RunController:
    """Minimal interface the Runner expects from the ported controller.

    Subclass or duck-type it. See the module docstring for the contract.
    """

    def __init__(self, context: "RunContext") -> None:
        self.context = context

    def drive(self) -> None:  # pragma: no cover - contract only
        raise NotImplementedError("controller.drive is not implemented")

    def cancel(self) -> None:  # pragma: no cover - optional hook
        self.context.cancel_event.set()


# --- run context --------------------------------------------------------------


@dataclass
class RunContext:
    """Everything one Run's controller needs (stand-in for Go ``activeRun``)."""

    runner: "Runner"
    run_id: str
    spec: Spec
    manifest: Any
    digest: str
    scope_digest: str
    writer: Writer
    resumed: bool
    root: str
    sessions: int
    secret_env_snapshot: dict[str, str] = field(default_factory=dict)
    events: "queue.Queue[Record]" = field(default_factory=lambda: queue.Queue(maxsize=256))
    done: threading.Event = field(default_factory=threading.Event)
    cancel_event: threading.Event = field(default_factory=threading.Event)
    controller: Any = None
    ctx: Any = None
    verdict: Any = None
    drive_error: Optional[BaseException] = None
    persistence_error: Optional[BaseException] = None
    thread: Optional[threading.Thread] = field(default=None, repr=False)

    # -- handle helpers ----------------------------------------------------

    def result_snapshot(self) -> RunResult:
        state = self.writer.state_snapshot()
        board = self.writer.board_snapshot()
        verdict = self.verdict
        if verdict is None:
            try:
                verdict = self.runner.store.verdict(self.run_id)
            except Exception:  # noqa: BLE001 - a missing verdict is not fatal
                verdict = None
        return result_from(state, board, verdict)

    def cancel(self) -> None:
        """Signal run-scoped cancellation; the controller writes the terminal."""
        self.cancel_event.set()
        hook = getattr(self.controller, "cancel", None)
        if callable(hook):
            try:
                hook()
            except Exception:  # noqa: BLE001 - cancellation is best effort
                pass

    def publish(self, record: Record) -> None:
        try:
            self.events.put_nowait(record)
        except queue.Full:
            # Slow consumers drop live records; the store keeps them all.
            pass


class Run:
    """Stable handle for one controller-owned Run."""

    def __init__(self, run_id: str, active: RunContext) -> None:
        self.id = run_id
        self._active = active

    def events(self) -> "queue.Queue[Record]":
        """Live records; the queue never blocks a producer (slow readers drop)."""
        return self._active.events

    @property
    def done(self) -> threading.Event:
        """Set after the terminal state has been persisted."""
        return self._active.done

    def wait(self, timeout: Optional[float] = None) -> RunResult:
        """Block for the immutable terminal snapshot.

        Unlike Go's ``Wait(ctx)`` there is no context error path; a timeout
        raises :class:`TimeoutError` (the partial state remains readable via
        ``RunContext.writer``). A Run whose terminal write could not be
        persisted raises :class:`HarnessError` instead of returning a
        non-terminal snapshot as if the Run had finished.
        """
        if not self._active.done.wait(timeout):
            raise TimeoutError(f"run {self.id} did not finish")
        if self._active.persistence_error is not None:
            raise HarnessError(
                f"run {self.id} did not persist its terminal state: "
                f"{self._active.persistence_error}"
            ) from self._active.persistence_error
        return self._active.result_snapshot()

    def cancel(self) -> None:
        self._active.cancel()


# --- runner -------------------------------------------------------------------


class Runner:
    """Owns Run lifecycle and adapter composition."""

    def __init__(self, config: Config) -> None:
        if config.store is None:
            raise HarnessError("runner store is required")
        if config.clock is None:
            raise HarnessError("runner clock is required")
        if config.ids is None:
            raise HarnessError("runner id source is required")
        if config.secrets is None:
            raise HarnessError("runner secret source is required")
        if config.workspace is None:
            raise HarnessError("runner workspace is required")
        if (
            config.max_sessions < 0
            or config.poll_interval < 0
            or config.close_timeout < 0
            or config.finalize_timeout < 0
        ):
            raise HarnessError("runner durations and max_sessions must not be negative")
        self.store = config.store
        self.clock = config.clock
        self.ids = config.ids
        self.secrets = config.secrets
        self.workspace = config.workspace
        self.workspace_root = config.workspace_root or ".harness/workspaces"
        self.max_sessions = config.max_sessions or 4
        self.poll_interval = config.poll_interval or 0.5
        self.close_timeout = config.close_timeout or 10.0
        self.finalize_timeout = config.finalize_timeout or 15.0
        self.recovery_guard = config.recovery_guard
        self.controller_factory = config.controller_factory or _default_controller_factory
        self.resolver = config.resolver

        self._slots = threading.BoundedSemaphore(self.max_sessions)
        self._closed = threading.Event()
        self._close_once = threading.Lock()
        self._did_close = False
        self._mu = threading.Lock()
        self._runs: dict[str, Run] = {}

        if self.recovery_guard is not None:
            self._recover_interrupted()

    @classmethod
    def new(cls, config: Config) -> "Runner":
        """Go ``New``: validate the composition and return a Runner."""
        return cls(config)

    # -- public API --------------------------------------------------------

    def start(self, spec: Spec, ctx: Any = None) -> Run:
        """Create a Run and drive it asynchronously."""
        run_id = self.ids.new_run_id()
        return self.start_with_id(spec, run_id, ctx=ctx)

    def start_with_id(self, spec: Spec, run_id: str, ctx: Any = None) -> Run:
        """Create a Run with a caller-selected, already-safe identity."""
        _validate_run_id(run_id)
        if self._closed.is_set():
            raise HarnessError("runner is closed")
        spec.validate()
        spec.policy = _normalized(spec.policy)
        sessions = run_session_count(spec.policy)
        if sessions > self.max_sessions:
            raise HarnessError(
                f"run requires {sessions} sessions but runner allows {self.max_sessions}"
            )
        release = self._acquire(sessions, ctx)

        try:
            now = self._now()
            # The authorization window is a creation-time check. Loading an
            # expired Run must still work, so it is never re-checked on resume.
            if spec.scope is not None:
                spec.scope.check_window(now)
            secret_snapshot = self._snapshot_secret_env(spec)
            redactor = self.redactor_for(spec, secret_snapshot)
            sealed_manifest = redactor.seal_manifest(spec.manifest(run_id, now))
            manifest = sealed_manifest.manifest
            digest = manifest.digest()
            # Cite the sealed envelope: redaction may have changed it, and the
            # digest must identify what was actually persisted.
            scope_digest = manifest.scope.digest() if manifest.scope is not None else ""
            payload: dict[str, Any] = {
                "task_id": manifest.task.id,
                "target_id": manifest.target.id,
                "manifest_digest": digest,
                "reasoner_id": manifest.reasoner.id,
                "executor_id": manifest.executor.id,
            }
            if scope_digest:
                payload["scope_digest"] = scope_digest
            if manifest.scope is not None:
                # I10: what this Run claims to enforce, and what it only
                # records. A declared-but-advisory constraint is visible here
                # instead of being silently assumed to be a control.
                enforcement = manifest.scope.enforcement()
                if enforcement:
                    payload["scope_enforcement"] = enforcement
            record = new_record(
                run_id, 1, RecordType.RUN_CREATED, now, payload, digest
            )
            first = redactor.seal_batch(
                Batch(
                    run_id=run_id,
                    expected_head=0,
                    records=[record],
                    state=State(run_id=run_id, phase=Phase.QUEUED),
                    board_revision=0,
                )
            )
            state = self.store.create(
                manifest,
                first.batch.records,
                board_revision=0,
                state=first.batch.state,
            )
            active = self._new_active_run(
                spec,
                manifest,
                digest,
                scope_digest,
                state,
                new_board(run_id),
                resumed=False,
                sessions=sessions,
                ctx=ctx,
                secret_env_snapshot=secret_snapshot,
                redactor=redactor,
            )
            run = Run(run_id, active)
            self._register(run)
        except BaseException:
            release()
            raise
        self._spawn(run, release)
        return run

    def run(self, spec: Spec, ctx: Any = None) -> RunResult:
        """Start a Run and wait for its terminal result."""
        return self.start(spec, ctx=ctx).wait()

    def resume(self, run_id: str, spec: Spec, ctx: Any = None) -> Run:
        """Continue a non-terminal Run from its persisted manifest and journal."""
        spec.validate()
        if self._closed.is_set():
            raise HarnessError("runner is closed")
        with self._mu:
            live = run_id in self._runs
        if live:
            raise HarnessError(f"run {run_id} is already active")
        try:
            restored = self.store.replay(run_id)
        except HarnessError as err:
            raise HarnessError(f"replay run {run_id}: {err}") from err
        if restored.state.phase == Phase.TERMINAL:
            raise HarnessError(f"run {run_id} is already terminal")
        secret_snapshot = self._snapshot_secret_env(spec)
        redactor = self.redactor_for(spec, secret_snapshot)
        self.bindings_match(restored.manifest, spec, redactor=redactor)
        sessions = run_session_count(restored.manifest.policy)
        if sessions > self.max_sessions:
            raise HarnessError(
                f"run requires {sessions} sessions but runner allows {self.max_sessions}"
            )
        release = self._acquire(sessions, ctx)
        try:
            manifest = restored.manifest
            digest = manifest.digest()
            scope_digest = manifest.scope.digest() if manifest.scope is not None else ""
            active = self._new_active_run(
                spec,
                manifest,
                digest,
                scope_digest,
                restored.state,
                restored.board,
                resumed=True,
                sessions=sessions,
                ctx=ctx,
                secret_env_snapshot=secret_snapshot,
                redactor=redactor,
            )
            run = Run(run_id, active)
            with self._mu:
                if run_id in self._runs:
                    raise HarnessError(f"run {run_id} is already active")
                self._runs[run_id] = run
        except BaseException:
            release()
            raise
        self._spawn(run, release)
        return run

    def close(self, ctx: Any = None) -> None:
        """Cancel live Runs, wait for them to finalize, then close the store."""
        with self._close_once:
            if self._did_close:
                return
            self._did_close = True
        self._closed.set()
        with self._mu:
            runs = list(self._runs.values())
        for run in runs:
            run.cancel()
        deadline = time.monotonic() + (self.close_timeout if self.close_timeout > 0 else 0)
        for run in runs:
            remaining = max(0.0, deadline - time.monotonic())
            if not run.done.wait(remaining):
                raise HarnessError(f"close runner: run {run.id} did not finish")
        self.store.close()

    @staticmethod
    def run_session_count(policy: Any) -> int:
        return run_session_count(policy)

    # -- internals ---------------------------------------------------------

    def _now(self) -> datetime:
        value = self.clock.now()
        if not isinstance(value, datetime):
            raise HarnessError("runner clock returned a non-datetime value")
        return _utc(value)

    def _register(self, run: Run) -> None:
        with self._mu:
            if run.id in self._runs:
                raise HarnessError(f"run {run.id} is already active")
            self._runs[run.id] = run

    def _spawn(self, run: Run, release: Callable[[], None]) -> None:
        run._active.thread = threading.Thread(
            target=self._drive,
            args=(run, release),
            name=f"harness-run-{run.id}",
            daemon=True,
        )
        run._active.thread.start()

    def _drive(self, run: Run, release: Callable[[], None]) -> None:
        active = run._active
        try:
            run_safely(active.controller.drive)
            if not active.writer.closed_now():
                self._fail_closed(active, HarnessError("controller stopped without finalizing the run"))
        except PanicError as error:
            active.drive_error = error
            self._fail_closed(active, error)
        except BaseException as error:  # noqa: BLE001 - thread root must not leak
            active.drive_error = error
            self._fail_closed(active, error)
        finally:
            if not active.writer.closed_now() and active.persistence_error is None:
                active.persistence_error = HarnessError(
                    "controller stopped without persisting a terminal state"
                )
            active.done.set()
            with self._mu:
                self._runs.pop(active.run_id, None)
            try:
                release()
            except Exception:  # noqa: BLE001 - release is best effort
                pass

    def _fail_closed(self, active: RunContext, error: BaseException) -> None:
        """Persist a terminal failure when the controller could not."""
        try:
            if active.writer.closed_now():
                return
            active.writer.finalize(
                None, Outcome.FAILED, f"control error: {error}"
            )
        except BaseException as finalize_error:  # noqa: BLE001 - already failing
            active.persistence_error = finalize_error

    def _acquire(self, count: int, ctx: Any) -> Callable[[], None]:
        if self._closed.is_set():
            raise HarnessError("runner is closed")
        acquired = 0
        try:
            while acquired < count:
                if self._closed.is_set():
                    raise HarnessError("runner is closed")
                if _ctx_cancelled(ctx):
                    raise HarnessError("run acquisition cancelled")
                if self._slots.acquire(timeout=0.05):
                    acquired += 1
        except BaseException:
            for _ in range(acquired):
                self._slots.release()
            raise

        def release() -> None:
            for _ in range(count):
                self._slots.release()

        return release

    def _new_active_run(
        self,
        spec: Spec,
        manifest: Any,
        digest: str,
        scope_digest: str,
        state: State,
        board: Board,
        *,
        resumed: bool,
        sessions: int,
        ctx: Any,
        secret_env_snapshot: dict[str, str],
        redactor: Redactor,
    ) -> RunContext:
        root = spec.workspace_root or self.workspace_root
        active = RunContext(
            runner=self,
            run_id=manifest.run_id,
            spec=spec,
            manifest=manifest,
            digest=digest,
            scope_digest=scope_digest,
            writer=None,  # type: ignore[arg-type] - set immediately below
            resumed=resumed,
            root=root,
            sessions=sessions,
            ctx=ctx,
            secret_env_snapshot=secret_env_snapshot,
        )
        writer = Writer(
            self.store,
            redactor,
            self.clock,
            manifest,
            digest,
            state,
            board,
            active.publish,
        )
        source = getattr(self.ids, "new_entity_id", None)
        if callable(source):
            writer.new_entity = source
        active.writer = writer
        active.controller = self.controller_factory(active)
        return active

    # -- adapter composition ----------------------------------------------

    def _snapshot_secret_env(self, spec: Spec) -> dict[str, str]:
        """Resolve each requested environment secret once for this lifecycle call."""
        names = dict.fromkeys(
            [*spec.secret_env, *spec.reasoner.env_from, *spec.executor.env_from]
        )
        lookup = getattr(self.secrets, "lookup_env", None)
        if not callable(lookup):
            return {}
        snapshot: dict[str, str] = {}
        for name in names:
            try:
                value, ok = lookup(name)
            except Exception:  # noqa: BLE001 - never expose adapter errors/secrets
                raise HarnessError("secret environment lookup failed") from None
            if ok:
                snapshot[name] = value
        return snapshot

    def redactor_for(
        self, spec: Spec, secret_snapshot: Optional[dict[str, str]] = None
    ) -> Redactor:
        """Build the Run redactor; optional snapshot preserves call compatibility."""
        if secret_snapshot is None:
            secret_snapshot = self._snapshot_secret_env(spec)
        values = list(spec.known_secrets)
        values.extend(secret_snapshot.values())
        redaction_values = getattr(spec.verifier, "redaction_values", None)
        if callable(redaction_values):
            values.extend(redaction_values())
        for key in spec.secret_env:
            for agent in (spec.reasoner, spec.executor):
                if key in agent.env:
                    values.append(agent.env[key])
        return Redactor(*values)

    def bindings_match(
        self,
        manifest: Any,
        spec: Spec,
        *,
        redactor: Optional[Redactor] = None,
    ) -> None:
        """Require the caller's adapters to match the persisted, redacted manifest."""
        redactor = redactor or self.redactor_for(spec)
        for role, persisted, current in (
            ("reasoner", manifest.reasoner, spec.reasoner.descriptor()),
            ("executor", manifest.executor, spec.executor.descriptor()),
        ):
            redacted = redact_descriptor(redactor, current)
            want = canonical_json(persisted)
            got = canonical_json(redacted)
            if got != want:
                raise HarnessError(
                    f"{role} binding changed since the Run started; resume requires "
                    "an identical descriptor (image, command, mounts, network, "
                    "capabilities, environment and runtime config)"
                )
        verifier_id = (spec.verifier_id or "").strip() or "verifier"
        if manifest.verifier.id != verifier_id:
            raise HarnessError(
                f"verifier {verifier_id!r} does not match manifest {manifest.verifier.id!r}"
            )
        digest = manifest.verifier.config_digest
        if not digest:
            if spec.verifier is not None:
                raise HarnessError(
                    "manifest has no verifier binding; a verifier cannot be added on resume"
                )
        elif spec.verifier is None:
            raise HarnessError(
                "manifest binds a verifier; resume requires the same verifier"
            )
        elif _blank(spec.verifier_digest):
            raise HarnessError("resume requires the verifier config digest")
        elif spec.verifier_digest != digest:
            raise HarnessError(
                f"verifier config digest {spec.verifier_digest!r} does not match "
                f"manifest {digest!r}"
            )

    # -- crash recovery ----------------------------------------------------

    def _recover_interrupted(self) -> None:
        """Finalize non-terminal Runs as interrupted, gated by the guard.

        ``recovery_guard`` is a callable ``state -> bool``. It may veto a Run
        (``False``) so another owner can keep it. A guard error fails closed.
        """
        for state in self.store.non_terminal():
            try:
                allowed = bool(self.recovery_guard(state))
            except Exception as err:  # noqa: BLE001 - recovery must fail closed
                raise HarnessError(
                    f"recovery guard rejected run {state.run_id}: {err}"
                ) from err
            if not allowed:
                continue
            restored = self.store.replay(state.run_id)
            writer = Writer(
                self.store,
                Redactor(),
                self.clock,
                restored.manifest,
                restored.manifest.digest(),
                restored.state,
                restored.board,
            )
            writer.finalize(None, Outcome.INTERRUPTED, "interrupted on startup")


# --- helpers ------------------------------------------------------------------


def _normalized(policy: Any) -> Any:
    from ..core import normalize_run_policy

    return normalize_run_policy(copy.deepcopy(policy))


def _ctx_cancelled(ctx: Any) -> bool:
    if ctx is None:
        return False
    check = getattr(ctx, "is_set", None)
    if callable(check):
        return bool(check())
    return False


def _validate_run_id(run_id: str) -> None:
    if _blank(run_id):
        raise HarnessError("run id is required")
    if run_id != run_id.strip() or len(run_id) > 128:
        raise HarnessError("run id must be trimmed and at most 128 characters")
    if run_id in (".", ".."):
        raise HarnessError("run id must be a single safe path segment")
    for ch in run_id:
        if (
            ("a" <= ch <= "z")
            or ("A" <= ch <= "Z")
            or ("0" <= ch <= "9")
            or ch in "-_."
        ):
            continue
        raise HarnessError("run id contains an unsupported character")


def redact_descriptor(redactor: Redactor, descriptor: AgentDescriptor) -> AgentDescriptor:
    data = canonical_json(descriptor)
    redacted = redactor.redact_json(data)
    try:
        decoded = json.loads(redacted.decode("utf-8"))
    except (ValueError, UnicodeError) as err:
        raise HarnessError("descriptor became invalid after redaction") from err
    if not isinstance(decoded, dict):
        raise HarnessError("descriptor became invalid after redaction")
    return _descriptor_from_dict(decoded)


def _descriptor_from_dict(data: dict[str, Any]) -> AgentDescriptor:
    resources = data.get("resources") or {}
    mounts = [
        Mount(
            source=item["source"],
            destination=item["destination"],
            read_only=bool(item.get("read_only", False)),
        )
        for item in data.get("mounts") or []
    ]
    return AgentDescriptor(
        id=data["id"],
        image=data.get("image", ""),
        command=list(data.get("command") or []),
        env=dict(data.get("env") or {}),
        env_from=list(data.get("env_from") or []),
        mounts=mounts,
        network=data.get("network", ""),
        cap_add=list(data.get("cap_add") or []),
        resources=ResourceSpec(
            cpus=resources.get("cpus", ""),
            memory=resources.get("memory", ""),
            pids_limit=int(resources.get("pids_limit", 0)),
        ),
        runtime=data.get("runtime"),
    )


def _default_controller_factory(context: RunContext) -> Any:
    from .controller import Controller

    return Controller(context)
