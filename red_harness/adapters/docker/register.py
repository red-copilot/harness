"""Register the built-in target backends with the composition root's registry."""

from __future__ import annotations

from typing import Callable

from .provisioners import _compose_factory, _image_factory

__all__ = [
    "register",
]

def register(register_target: Callable[[str, object], None]) -> None:
    """Register the ``image`` and ``compose`` target backends.

    The composition root passes ``config.register_target_backend``; the call is
    idempotent and tests may repeat it without relying on import order.
    """

    register_target("image", _image_factory)
    register_target("compose", _compose_factory)
