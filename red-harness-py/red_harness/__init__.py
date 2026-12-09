"""Red Harness — Python implementation of the Claim/Intent execution kernel.

Public library surface (usable without the CLI):

- :mod:`red_harness.core`       domain contracts, policy, validators, graph
- :mod:`red_harness.journal`    canonical journal records and board projection
- :mod:`red_harness.store`      SQLite event-sourced store, replay and read model
- :mod:`red_harness.kernel`     Runner, single-writer journal, controller
- :mod:`red_harness.engine`     turns, reason/explore protocols, evidence
- :mod:`red_harness.adapters`   Docker targets, Pi RPC runtime, verifier
"""

from __future__ import annotations

__version__ = "0.1.0"

__all__ = ["__version__"]
