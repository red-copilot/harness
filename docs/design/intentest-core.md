# Intentest as the core architecture

Source: Weizhe Wang et al., **Staying on the Attack Path: Structured State for
Long-Horizon Automated Penetration Testing**, arXiv:2609.07344 (2026-09-07).

The paper's thesis is that an LLM loses long-horizon state in its context
window: earlier facts disappear and the agent drifts into repetitive probing.
Intentest externalises that state into a persistent **fact-intent DAG** and runs
three layers over it:

1. **Fact-intent mapping** — the global, persistent belief state.
2. **Task scheduling and allocation** — Bootstrap / Explore / Reason, a Reason
   gate, heartbeat leases and two-phase degradation.
3. **Intent retrieval and prediction** — an offline attack graph, a five-stage
   filter and an asynchronous intent bridge.

This repository adopts those three layers as the kernel's core architecture.
The Python package is `red_harness.intentest`; the kernel remains the only
writer and the trust invariants are unchanged.

## 1. Fact-intent mapping layer

### Graph

| Intentest | `red_harness` |
|---|---|
| Fact node, immutable and verified | `NodeKind.FACT` / `NodeKind.FINDING`, state `confirmed` |
| Intent node | `NodeKind.INTENT` |
| Front edge `fact -> intent` | `EdgeRel.DERIVED_FROM` |
| Back edge `intent -> fact` | `EdgeRel.YIELDS` |
| Goal (outside the DAG proper) | `NodeKind.GOAL`, proven via `EdgeRel.PROVES` |

`red_harness/intentest/dag.py` enforces the invariants:

* an Intent may only be admitted when **every** `from_claim_id` resolves to a
  `confirmed` fact/finding node (`FactIntentDAG.trigger_error`);
* a `confirmed` fact/finding is **terminal** — it cannot fall back to
  `candidate` or `dismissed` (`core.validate_node_transition`), so a later turn
  cannot rewrite the belief the planner reasoned from;
* front/back edges alternate fact/intent and the graph is acyclic. The single
  writer refuses an edge that would close a loop
  (`journal.Board._cycle_with`), because that would let an Intent justify itself
  with a fact it produced.

The `origin` claim is the bootstrap fact: it is confirmed at Run creation and is
the only trigger available before the first attempt has observed anything.

### Six persistent tables

| Intentest | `red_harness` |
|---|---|
| `project` | `run_manifests` / `run_state` (one Run, one logical project) |
| `fact` | `rm_claims` + `rm_nodes` (`fact`/`finding`), immutable once confirmed |
| `intent` | `rm_intents` + `rm_nodes` (`intent`) |
| `intent-source` | `Intent.from_claim_ids` — a list, so one Intent can be jointly triggered by several facts |
| `prompt` | `hint` nodes; the operator file is `policy.hint_file`, the automatic bridge writes a hint node directly |
| `scope` | `ScopeManifest` in the manifest and the dispatch gate |

The graph is a journal projection (`journal.Board`), not a second writable path.
Every node and edge is an atomic journal record.

### Edge direction and negative findings

Two rules the paper states that the writer enforces directly:

* **Alternation.** A `derived_from` edge is a front edge (fact -> intent) and a
  `yields` edge is a back edge (intent -> fact). `Board._add_edge` rejects an
  edge whose endpoints break that direction, so `intent -> intent` and
  `fact -> fact` edges never enter the projection even though they would still
  form an acyclic graph. The check allows a missing endpoint, so a replayed
  record whose node arrives later is not refused.
* **Negative findings are triggers, not proofs.** A negative claim ("the
  endpoint is absent") is a verified observation, so it is written as a
  confirmed fact and can trigger a later Intent. It cannot prove a goal:
  `Board._validate_evidence_node` refuses a `proves` edge whose claim is
  negative, because "nothing was found here" is not the effect the objective
  asked for. The node payload records `polarity` so the distinction survives
  replay.

### Intent FSM

Intentest uses `CREATED -> CLAIMED -> CONCLUDED -> COMPLETED`, with a `timeout`
event returning `CLAIMED -> CREATED`.

| Intentest | `IntentState` |
|---|---|
| `CREATED` (s1) | `open` |
| `CLAIMED` (s2) | `claimed` |
| `CONCLUDED` (s3) | `concluded` |
| `COMPLETED` (s4) | `completed` |
| timeout reclaim | `intent.reopened` (attempt timeout / resume) |
| failure terminal | `abandoned` (not in the paper; kept for audit) |

When the goal is proven, `Controller._complete_open_intents` migrates every
**open** Intent to `completed` and closes the scheduling frontier. Claimed
Intents are deliberately left alone: they are inside `settle_grace`, and their
attempt must still conclude or abandon on its own. Marking them completed would
make the subsequent `attempt.concluded` replay invalid.

## 2. Task scheduling and allocation layer

`red_harness/intentest/scheduler.py` carries the policy; the controller loop is
the executor.

| Intentest | `red_harness` |
|---|---|
| Explore is the regular priority | `pick_open_intent` claims the oldest open Intent first |
| Reason only when no unclaimed Explore exists | `reason_allowed(frontier_open=...)` |
| Reason only on new facts/prompts | `reason_allowed(new_input=...)` via the situation signature + `planner_heartbeat` |
| Single-project Reason mutex | `reason_in_flight` |
| Heartbeat lease, reclaim on expiry | Claimed Intents are reclaimed by the attempt timeout and by `run.resumed` normalisation. `scheduler.Lease` is the paper's model of that lease and is unit-tested, but the kernel enforces expiry through those two paths rather than through a live `Lease` instance (F3). `choose_task` / `order_tasks` are the paper's three-kind ordering as a reference model; the loop's live path is `pick_open_intent` + `reason_allowed` (F3) |
| Bootstrap | First Reason round with only the `origin` fact; no separate task kind is dispatched because the kernel's frontier already models it |
| Two-phase degradation (180 s + 90 s) | `max_wall_time_per_attempt` + `conclude_timeout` (default 90 s) and the same-session Conclude fallback in `engine/explore.py` |
| Explore/Bootstrap degrade, Reason fails outright | Explore falls back to Conclude; a Reason turn that fails is rejected and counted against `max_reasoner_failures` |

**Not adopted:** the paper's multi-dimensional adaptive load balancing scores a
pool of distributed worker nodes (protocol coherence, capacity, health probe,
priority weight, active load, jitter). A Run here has a fixed number of local
Executor sessions with capacity one, so there is no node pool to score.
`scheduler.Lease` keeps the paper's heartbeat model as a tested value type; the
kernel reclaims a claimed Intent on attempt timeout and on `run.resumed`
normalisation instead of running a renewing lease holder (F3).

## 3. Intent retrieval and prediction layer

`red_harness/intentest/retrieval.py` implements the five stages with a
deterministic local embedder:

| Stage | Paper | Implementation |
|---|---|---|
| 1 | embed and rank by cosine | `LexicalEmbedder` term-frequency cosine; `Embedder` is a protocol, so a model-backed embedder can be supplied |
| 2 | subgraph isomorphism | every `requires` predicate and every predecessor's `produces` predicate must already exist as a verified fact |
| 3 | Jaccard fuzzy match | triggers only when stage 2 is empty **and** a caller supplies a floor; the paper publishes none, so the default is `None` and the stage is skipped |
| 4 | goal alignment | the chain's `goal_tags` must overlap the objective's tokens, then rank |
| 5 | LLM heuristic reasoning | not duplicated: an empty deterministic result simply means "no prior", and the kernel's normal Reason turn is the open-ended stage |

**Async bridge.** After a successful attempt archives new facts,
`Controller._emit_intent_bridge` asks the retriever for one prediction and, when
its score is at or above `0.3`, writes a hint node with the paper's three blocks
(recommended action, supporting evidence, project context). The rendered prompt
is wrapped in the existing `<untrusted_data>` fence and every field is
sanitised, because some of the context is target-derived.

**Metadata stripping.** Scores, chain ids and matching-stage names never reach a
prompt. `ReasonRequest.to_dict` also drops the prediction list.

**Authorization gate.** A prediction is advisory. It never becomes an Intent:
the planner must still emit a proposal with a verified `from` source, and the
DAG gate runs before the Intent gets an identity.

The offline graph is optional (`intent_graph:` in the run config, resolved
beside the config file). Without it the retriever is absent and the kernel
behaves exactly as before.

### Task kind in the journal

`reason.started` records `task_kind: bootstrap | reason`, and `intent.claimed`
records `task_kind: explore`. The distinction is computed from the board, not
from a prompt: a planning round is `bootstrap` while the only confirmed fact is
the origin fact (`Controller._reason_task_kind`). This makes the paper's
three-task taxonomy replayable without introducing a second queue.

## Trust boundary

The paper's central safety claim — *facts can only enter the graph after
execution verifies them, and an intent can only be written if triggered by
already-verified facts* — maps onto the repo's existing authorities:

* model text is a proposal; the kernel is the only board writer;
* `Artifact -> Observation -> Claim` provenance is unchanged;
* success still comes only from the graph (`proves`) or a verifier;
* the retrieval layer is prompt context, never evidence;
* redaction and the Docker sandbox are untouched.

## Deliberate divergences

* **No distributed scheduler.** Load balancing across worker nodes is not
  modelled (single-host, fixed sessions).
* **No bundled embedding model.** The default is deterministic lexical cosine;
  a caller may inject an embedding model through the `Embedder` protocol.
* **Stage 5 is the normal Reason turn**, not a second model call inside the
  retriever.
* **`abandoned` remains.** The paper has no failure terminal for an Intent; the
  kernel keeps `abandoned` so exhausted or cancelled work stays auditable.
* **Claimed Intents are not force-completed** at goal proof; they settle.

## Verification

```bash
PYTHONPATH=. pytest tests -q
```

`tests/test_intentest.py` pins the DAG trigger gate, immutability, cycle
rejection, scheduler gate, five-stage retrieval and bridge stripping;
`tests/test_kernel_controller.py` exercises the admission gate through the real
controller; `tests/test_journal.py` covers the `intent.completed` record and
write-time cycle refusal.
