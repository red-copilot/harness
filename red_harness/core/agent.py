"""Runtime-neutral agent contracts.

Python port of ``core/agent.go``: the serializable agent descriptor, the
bounded turn result/limits, session disposition and the process sandbox
contract. Like the rest of this package it is pure: no process, clock or store
I/O. ``Process`` is the port an adapter implements.

Go ``time.Duration`` values are seconds (floats), matching the rest of the
Python port.

``json:"-"`` fields
-------------------
Go marks several fields ``json:"-"`` so the adapter-native audit data never
reaches persisted JSON. The shared encoder (``core.dataclass_dict``) only
consults ``__dataclass_fields__``, and this port must not extend that global
encoder. So the excluded members are declared as dataclass fields with
``field(metadata={"json": "-"})`` (they stay constructible, comparable and
visible in ``repr``) and the ``_hide_json_negative`` decorator then drops them
from ``__dataclass_fields__``. Result: ``dataclass_dict``, ``canonical_json``
and ``dataclasses.asdict`` skip them exactly like ``json:"-"``, while
``to_public_dict()`` states the wire shape explicitly.
"""

from __future__ import annotations

from abc import ABC, abstractmethod
from dataclasses import dataclass, field
from typing import Any, Callable, Optional

from .state import Usage
from .target import AgentDescriptor, Mount
from .util import dataclass_dict

__all__ = [
    "AgentDescriptor",
    "AgentEvent",
    "AgentEventKind",
    "AgentRole",
    "ExitStatus",
    "Process",
    "ProcessSpec",
    "SessionResult",
    "SessionStatus",
    "TurnLimits",
    "TurnResult",
]


def _hide_json_negative(cls: Any) -> Any:
    """Hide ``metadata={"json": "-"}`` fields from the shared dataclass encoder.

    ``core.dataclass_dict`` iterates ``__dataclass_fields__``; removing the
    marked entries after the class is built leaves ``__init__``, ``__eq__``
    and ``__repr__`` (generated at decoration time) intact but makes every
    encoder skip the fields, mirroring Go's ``json:"-"``. Nothing global is
    changed.
    """

    hidden = [
        name
        for name, f in cls.__dataclass_fields__.items()
        if f.metadata.get("json") == "-"
    ]
    for name in hidden:
        del cls.__dataclass_fields__[name]
    return cls


class AgentRole:
    """Fixed capability policy enforced by a runtime (Go ``AgentRole``)."""

    REASONER = "reasoner"
    EXECUTOR = "executor"


# ``AgentDescriptor`` is imported from ``core`` unchanged: its fields and
# omitempty behaviour already match ``core/agent.go`` exactly.


@_hide_json_negative
@dataclass
class TurnResult:
    """Bounded result of one runtime turn (Go ``TurnResult``).

    ``report`` is the protocol report bytes; Go tags it ``json:"-"`` so it is
    excluded from the public dict.
    """

    assistant_text: str = ""
    report: bytes = field(default=b"", metadata={"json": "-"}, repr=False, compare=False)
    usage: Usage = field(default_factory=Usage)

    def to_public_dict(self) -> dict[str, Any]:
        """JSON-visible shape: ``report`` never appears."""
        out: dict[str, Any] = {}
        if self.assistant_text:
            out["assistant_text"] = self.assistant_text
        if not self.usage.empty():
            out["usage"] = dataclass_dict(self.usage)
        return out


@dataclass
class TurnLimits:
    """Limits enforced while an agent turn is live (Go ``TurnLimits``)."""

    max_tool_calls: int = 0
    max_assistant_bytes: int = 0
    tool_timeout: float = 0.0
    # ReportOnly permits only writes to the protocol report file. The Conclude
    # fallback uses it so an untrusted agent cannot keep exploring by ignoring
    # the prompt.
    report_only: bool = False
    # StopWhen is polled after each completed tool call. True ends the turn
    # early with the "achieved" signal so an agent that already met its
    # objective stops instead of exploring until the wall clock runs out. It
    # must be cheap and concurrency-safe; the kernel supplies a workspace
    # probe. ``None`` disables the probe.
    stop_when: Optional[Callable[[], bool]] = field(default=None, repr=False)


class SessionStatus:
    """Disposition of one runtime session (Go ``SessionStatus``)."""

    RUNNING = "running"
    SUCCEEDED = "succeeded"
    FAILED = "failed"
    CANCELLED = "cancelled"


@dataclass
class SessionResult:
    """Immutable terminal projection of one runtime session."""

    id: str
    status: str
    exit_code: int = 0
    usage: Usage = field(default_factory=Usage)
    error: str = ""


class AgentEventKind:
    """Runtime-neutral signal the turn protocol consumes."""

    MESSAGE = "message"
    TOOL_START = "tool_start"
    TOOL_END = "tool_end"
    SETTLED = "settled"
    END = "end"
    ERROR = "error"


@_hide_json_negative
@dataclass
class AgentEvent:
    """Adapter-native audit record plus normalized control signal.

    ``type``/``data`` are the serialized audit payload. ``kind``, ``text``,
    ``tools``, ``tool``, ``tool_path`` and ``writes_file`` are the normalized
    control view and are ``json:"-"`` in Go.
    """

    type: str
    data: Any = None
    kind: str = field(default="", metadata={"json": "-"}, repr=False, compare=False)
    text: str = field(default="", metadata={"json": "-"}, repr=False, compare=False)
    tools: list[str] = field(
        default_factory=list, metadata={"json": "-"}, repr=False, compare=False
    )
    tool: str = field(default="", metadata={"json": "-"}, repr=False, compare=False)
    tool_path: str = field(default="", metadata={"json": "-"}, repr=False, compare=False)
    writes_file: bool = field(
        default=False, metadata={"json": "-"}, repr=False, compare=False
    )

    def to_public_dict(self) -> dict[str, Any]:
        """JSON-visible shape: only ``type`` and optional ``data``."""
        out: dict[str, Any] = {"type": self.type}
        if self.data not in (None, "", b"", [], {}):
            out["data"] = dataclass_dict(self.data)
        return out


@dataclass
class ProcessSpec:
    """The sandbox contract (Go ``ProcessSpec``). No JSON tags in Go either."""

    image: str = ""
    command: list[str] = field(default_factory=list)
    env: dict[str, str] = field(default_factory=dict)
    mounts: list[Mount] = field(default_factory=list)
    network: str = ""
    cap_add: list[str] = field(default_factory=list)
    name: str = ""
    labels: dict[str, str] = field(default_factory=dict)
    working_dir: str = ""
    user: str = ""
    read_only_root: bool = False
    pids_limit: int = 0
    memory: str = ""
    cpus: str = ""
    # Publish maps host ports into the container ("hostPort:containerPort" or
    # "ip:hostPort:containerPort"). It exists for one reason: a controlled
    # channel needs somewhere to land, so a reverse shell from the target has
    # somewhere to connect.
    publish: list[str] = field(default_factory=list)


@dataclass
class ExitStatus:
    """Terminal status of a process (Go ``ExitStatus``)."""

    code: int = 0


class Process(ABC):
    """Port an adapter implements for one sandboxed process.

    Go's ``Wait(ctx) (ExitStatus, error)`` and ``Kill(ctx) error`` map to
    Python return values and exceptions: ``wait`` returns an ``ExitStatus`` or
    raises, ``kill`` returns ``None`` or raises.
    """

    @abstractmethod
    def stdin(self) -> Any:
        """Writable binary stream for process stdin."""

    @abstractmethod
    def stdout(self) -> Any:
        """Readable binary stream for process stdout."""

    @abstractmethod
    def stderr(self) -> Any:
        """Readable binary stream for process stderr."""

    @abstractmethod
    def wait(self, ctx: Any = None) -> ExitStatus:
        """Wait for exit and return its status, or raise."""

    @abstractmethod
    def kill(self, ctx: Any = None) -> None:
        """Terminate the process, or raise."""
