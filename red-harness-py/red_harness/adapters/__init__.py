"""I/O adapters for the Red Harness kernel.

This package is intentionally free of import-time side effects other than one
documented composition step: importing :mod:`red_harness.adapters` calls
:func:`register`, which registers the Docker target backends with
:mod:`red_harness.config` so ``config.build_target`` resolves the ``image`` and
``compose`` kinds. The call is idempotent, and tests may call :func:`register`
explicitly instead of depending on import order.

Submodules:

- ``docker``   Docker target provisioners, hardened process starter, egress.
- ``verify``   external command verifier.
- ``naming``   Docker/Pi-safe identifier rules.
"""

from __future__ import annotations

from . import docker, naming, pi, verify

__all__ = ["docker", "naming", "pi", "verify", "register"]


def register() -> None:
    """Register all adapter factories with the configuration registries.

    Safe to call repeatedly; later calls replace the same entries.
    """

    docker.register()
    pi.register()


register()
