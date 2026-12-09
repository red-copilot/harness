"""Intentest: structured state for long-horizon exploration.

This package is the Python form of the architecture in *Staying on the Attack
Path* (arXiv 2609.07344). It is deliberately pure: it never writes the journal,
never calls a model and never starts a process. The kernel consumes it in three
places:

* :mod:`red_harness.intentest.dag` enforces the fact-intent graph contract at
  intent admission (a front edge may only cite verified facts).
* :mod:`red_harness.intentest.scheduler` is the task-priority and Reason-gate
  policy used by the controller loop.
* :mod:`red_harness.intentest.retrieval` is an advisory tactical prior. A
  prediction is prompt context, never an Intent: the planner still has to cite
  facts and pass the same gate.

Keeping the layer side-effect free is what makes the paper's central claim
checkable here: the graph is the only communication medium, and model output
remains a proposal.
"""

from .dag import BOOTSTRAP_FACT, FactIntentDAG
from .retrieval import (
    AttackStep,
    BridgePrompt,
    LexicalEmbedder,
    OfflineIntentGraph,
    Prediction,
    Retriever,
    fact_line,
)
from .scheduler import Lease, Task, TaskKind, choose_task, reason_allowed

__all__ = [
    "BOOTSTRAP_FACT",
    "AttackStep",
    "BridgePrompt",
    "FactIntentDAG",
    "Lease",
    "LexicalEmbedder",
    "OfflineIntentGraph",
    "Prediction",
    "Retriever",
    "Task",
    "TaskKind",
    "choose_task",
    "fact_line",
    "reason_allowed",
]
