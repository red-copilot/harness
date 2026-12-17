"""Consumer-owned engine ports.

Port of ``engine/ports.go``. Adapters own every I/O, process and clock
interaction; the kernel talks only to these protocols. Durations are seconds.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, BinaryIO, Callable, Optional, Protocol, runtime_checkable

from ..core import Artifact, IntentAttempt, Observation, Usage, Verdict


@runtime_checkable
class Clock(Protocol):
    def now(self) -> datetime:
        ...


@runtime_checkable
class IDSource(Protocol):
    def new_run_id(self) -> str:
        ...


@runtime_checkable
class SecretSource(Protocol):
    def lookup_env(self, name: str) -> tuple[str, bool]:
        ...


@runtime_checkable
class RunDirs(Protocol):
    def root(self) -> str:
        ...

    def task_dir(self) -> str:
        ...

    def skills_dir(self) -> str:
        ...

    def session_dir(self, session_id: str) -> str:
        ...

    def prepare_session(self, session_id: str) -> str:
        ...


@dataclass
class EvidenceFile:
    """One opened workspace file, already confined to the workspace root."""

    rel: str
    size: int
    reader: BinaryIO


@runtime_checkable
class Workspace(Protocol):
    def prepare_run(
        self,
        root: str,
        run_id: str,
        materialize_skills: Optional[Callable[[str], None]],
    ) -> RunDirs:
        ...

    def clear_report(self, workspace_dir: str) -> None:
        ...

    def read_report(self, workspace_dir: str, max_bytes: int) -> bytes:
        ...

    def open_evidence(
        self, workspace_dir: str, rel_path: str, max_bytes: int
    ) -> EvidenceFile:
        ...

    def scan_harvest(
        self,
        run_root: str,
        workspace_dir: str,
        pattern: str,
        stop_signal_file: str,
        max_file_bytes: int,
        max_matches: int,
    ) -> tuple[list[str], list[str]]:
        ...

    def write_harvest_evidence(
        self, run_root: str, workspace_dir: str, values: list[str]
    ) -> str:
        ...

    def materialize_evidence(
        self,
        root: str,
        artifacts: list[Artifact],
        open_fn: Callable[[str], BinaryIO],
    ) -> tuple[str, Callable[[], None]]:
        ...


@runtime_checkable
class AgentRuntimeFactory(Protocol):
    def new_session(self, request: "RuntimeRequest") -> "AgentSession":
        ...


@runtime_checkable
class AgentSession(Protocol):
    """One untrusted runtime process.

    ``events()`` and ``logs()`` return a ``queue.Queue``-like object; ``None``
    on the event queue means the stream closed.
    """

    def prompt(self, prompt: str, timeout: Optional[float] = None) -> None:
        ...

    def reset(self, timeout: Optional[float] = None) -> None:
        ...

    def events(self) -> Any:
        ...

    def logs(self) -> Any:
        ...

    def usage(self) -> Usage:
        ...

    def abort(self, timeout: Optional[float] = None) -> None:
        ...

    def close(self) -> None:
        ...


@dataclass
class RuntimeRequest:
    """All runtime-neutral session inputs (Go ``engine.RuntimeRequest``)."""

    run_id: str
    session_id: str
    role: str
    agent: Any
    task: Any
    target: Any
    workspace_dir: str = ""
    task_dir: str = ""
    skills_dir: str = ""
    env: dict[str, str] = field(default_factory=dict)
    redactor: Any = None


@runtime_checkable
class TargetProvisioner(Protocol):
    def provision(self, request: "ProvisionRequest") -> Any:
        ...

    def close(self, binding: Any) -> None:
        ...


@runtime_checkable
class CompletionSource(Protocol):
    def observe(self, binding: Any) -> Any:
        ...


@runtime_checkable
class Backend(TargetProvisioner, CompletionSource, Protocol):
    ...


@runtime_checkable
class Verifier(Protocol):
    def verify(self, request: "VerifyRequest") -> Verdict:
        ...


@runtime_checkable
class ArtifactWriter(Protocol):
    def put(self, artifact_input: Any) -> Artifact:
        ...


@runtime_checkable
class ArtifactStore(ArtifactWriter, Protocol):
    def open(self, sha256: str) -> BinaryIO:
        ...


@dataclass
class ProvisionRequest:
    """Inputs a provisioner needs to create the per-Run Target."""

    run_id: str
    task: Any
    target: Any
    policy: Any


@dataclass
class VerifyRequest:
    """Everything a verifier needs; it never sees the whole workspace."""

    run_id: str
    task: Any
    target: Any
    claims: list[Any] = field(default_factory=list)
    evidence_dir: str = ""
    verdict_hint: Any = None


@dataclass
class Commit:
    """One atomic canonical board/audit transition."""

    run_id: str
    expected_revision: int
    revision: int
    claims: list[Any] = field(default_factory=list)
    intents: list[Any] = field(default_factory=list)
    attempts: list[IntentAttempt] = field(default_factory=list)
    observations: list[Observation] = field(default_factory=list)
    artifacts: list[Artifact] = field(default_factory=list)
    events: list[Any] = field(default_factory=list)


@dataclass
class FinalizationRecord:
    """The atomic terminal audit write."""

    run: Any
    verdict: Any = None
    event: Any = None
