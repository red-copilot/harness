"""I/O adapters for the Red Harness kernel.

Importing this package has no side effects. The composition root
(:mod:`red_harness.config`) installs the built-in factories by calling
:func:`register` with its registry functions, so the dependency direction stays
``config -> adapters`` and adapters never import the composition root.

Submodules:

- ``docker``      Docker target provisioners, hardened process starter, egress.
- ``cyberarena``  Cyber Arena platform provisioner and flag verifier.
- ``verify``      external command verifier.
- ``net``         system name resolver, the only place DNS is performed.
- ``naming``      Docker/Pi-safe identifier rules.
"""

from __future__ import annotations

from typing import Callable

from . import cyberarena, docker, naming, net, pi, verify

__all__ = ["cyberarena", "docker", "naming", "net", "pi", "verify", "register"]


def register(
    register_runtime: Callable[[str, object], None],
    register_target: Callable[[str, object], None],
) -> None:
    """Register all adapter factories with the given registries.

    The composition root passes ``config.register_agent_runtime`` and
    ``config.register_target_backend``; safe to call repeatedly.
    """

    docker.register(register_target)
    cyberarena.register(register_target)
    pi.register(register_runtime)
