"""Compatibility shim: agent contracts live in :mod:`red_harness.core.agent`.

Kept so existing ``red_harness.agent`` imports keep working; new code should
import :mod:`red_harness.core.agent` directly.
"""

from __future__ import annotations

from .core.agent import *  # noqa: F401,F403
from .core.agent import (  # noqa: F401
    AgentDescriptor,
    Mount,
    Usage,
    __all__,  # noqa: F401
    dataclass_dict,
)
