"""System name resolver (L6).

DNS is process and network I/O, so it lives in the adapter layer and nowhere
else. The kernel calls this through an injected callable and records what it
returned; it never resolves a name itself.

The resolver returns literal addresses only, de-duplicated and sorted, so the
pinned value a Run records is stable and comparable across calls.
"""

from __future__ import annotations

import socket

__all__ = ["SystemResolver"]


class SystemResolver:
    """Resolve ``host`` to its stream addresses via the OS resolver."""

    def __call__(self, host: str, port: int) -> tuple[str, ...]:
        infos = socket.getaddrinfo(host, port or 0, type=socket.SOCK_STREAM)
        addresses = {str(info[4][0]) for info in infos if info[4]}
        return tuple(sorted(addresses))
