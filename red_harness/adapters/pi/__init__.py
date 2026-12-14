"""Pi RPC agent runtime adapter.

Port of the Go ``pi`` package (``session.go`` and ``toolchain.go``): the
hardened process command line, the strict-LF JSONL transport, event
normalization and the ``AgentSession`` implementation the kernel consumes.

The kernel never imports this module. Composition roots wire it in by calling
:func:`register` (the other adapters are registered the same way), which adds
the ``"pi"`` runtime kind to :mod:`red_harness.config`. This module deliberately
does not import ``red_harness.adapters.docker``: the process starter is a
duck-typed :class:`Starter` supplied by the composition root.

Wire/trust rules preserved from Go
----------------------------------
* Framing is strict LF JSONL. A final line without ``\\n``, a partial line,
  invalid JSON/binary garbage, or a frame over the byte bound is reported as a
  protocol failure event (and recorded as a typed error on the session); it is
  never silently skipped.
* ``agent_settled`` is completion; ``agent_end`` is *not* completion.
* Commands are explicit argv (no shell), JSON-encoded one-per-line, and secret
  values never reach the logs.

The aggregate modules are ``errors`` (typed RPC failures), ``config`` (session
configuration and command construction), ``rpc`` (event normalization and
bounded framing) and ``session`` (``Factory``/``Session``/``register``); this
package re-exports their historical single-module import surface, including
``ProcessSpec``/``Process``/``ExitStatus``, which tests reach through this path.
"""

from __future__ import annotations

from ...core.agent import ExitStatus, Process, ProcessSpec  # noqa: F401  (historical re-export)
from .config import *  # noqa: F401,F403
from .errors import *  # noqa: F401,F403
from .rpc import *  # noqa: F401,F403
from .session import *  # noqa: F401,F403

__all__ = [
    "Config",
    "DEFAULT_IMAGE",
    "Factory",
    "LogEvent",
    "MAX_RPC_FRAME_BYTES",
    "RPCClosedError",
    "RPCCommandError",
    "RPCError",
    "RPCFrameTooLargeError",
    "RPCProtocolError",
    "RPCTimeoutError",
    "ReverseShell",
    "Session",
    "Starter",
    "add_usage",
    "build_command",
    "compose_system_prompt",
    "derived_host_port",
    "discover_skills",
    "merge_config",
    "new_factory",
    "normalize_event",
    "parse_tool_start",
    "parse_turn_message",
    "read_bounded_line",
    "register",
    "reverse_shell_env",
]
