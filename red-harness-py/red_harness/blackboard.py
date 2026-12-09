"""Compatibility shim: blackboard contracts live in :mod:`red_harness.core.blackboard`.

Kept so existing ``red_harness.blackboard`` imports keep working; new code
should import :mod:`red_harness.core.blackboard` directly.
"""

from __future__ import annotations

from .core.blackboard import *  # noqa: F401,F403
from .core.blackboard import __all__  # noqa: F401
