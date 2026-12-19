# Repository Guidelines

## Status and Direction

This is a standalone Python SDK (Python 3.11+, package `red_harness` at the
repository root) for the Red Harness execution and trust boundary. The Go
implementation was removed after the Python port reached parity on the kernel,
storage and CLI surface. Do not reintroduce Go code.

Claim/Intent v4 is the current implementation; it uses descriptor schema `4`
and the v5 journal SQLite schema (`schema_meta.version = 6`, see
`red_harness/store.py`). The released Go single-session
exploration path is historical context only and must not be reintroduced.

The repository is deliberately harness-only: the kernel, its adapters and the
CLI remain. The HTTP projection/control plane, workbench supervisor, v6 daemon,
TSec, sweeps, arena integration and Bootstrap were removed with the Go tree.
`red_harness/v6/` survives as a pure-domain port (values, sealed payloads,
event chain, projection) with its own tests; it is not wired into the v4/v5
Run loop and has no daemon or storage. The former `web/` frontend was removed;
there is no frontend in this repository.

Stale assets remain under `examples/`: `examples/v6/demo.sh` builds Go
`cmd/harnessd`/`harnessctl`/`harness-worker` binaries that do not exist in this
tree, `examples/arena/README.md` documents a `harness arena` command the
Python CLI does not have, and `examples/workbench/presets.yaml` +
`examples/tsecbench/` target removed platform/arena surfaces. Treat all of
them as historical context; do not cite them as current behaviour or extend
them.

## Authority, Principles and Direction

Five rules, in this order. A later rule does not override an earlier one.

1. **Papers are the factual authority for a mechanism.** A cited paper's
   statement of its own mechanism is the fact. Intentest (arXiv 2609.07344)
   is the only paper reduced to kernel layers (`intentest/dag.py`,
   `scheduler.py`, `retrieval.py`). The mapping and the fidelity grades
   (F1 direct, F2 environment-adapted, F3 partial, F4 citation only) live
   in `research/核心架构.md` and `research/分层架构工程实现规范.md`; local
   extracts live in `research/arxiv/`. Do not invent a mechanism, a
   parameter or a "reasonable default" the paper does not state.
   Unpublished top-k, the Jaccard floor, node weights, capacities and tick
   periods stay unset: retrieval skips a cutoff it was not given instead of
   inventing one. A deviation is allowed only for this environment (single
   process, offline, Python, no cluster) and must be recorded as a
   fidelity note, not slipped into code. Paper scores (Intentest's 88.2%
   and any cross-paper comparison) are that paper's result under its
   conditions, not a requirement and not a baseline. Do not rewrite a
   working enforcement point to chase a score.

2. **First principles are the philosophy and the coding rules.** An
   autonomous run is a constrained, partially observable process: actions
   are irreversible, observations can lie, success is sparse, and a
   sentence from the model is not a fact. A proposition becomes an
   invariant only when it has one enforcement point, fails closed, and
   stays model-agnostic — swap the model, the target or the benchmark and
   the control flow and terminal semantics do not change. Ask only: where
   does state live, who chooses the next step, who may declare success,
   does failure close or continue, and what record proves it. Slot counts,
   agent swarms, learned schedulers, embedding retrieval used as
   authorization, and an LLM-as-judge fail those tests and are not
   architecture. Constraints are types, ports, SQL and the import
   boundary, never a longer prompt.

3. **The MVP and the prototype are the project direction.** Make the
   minimal closed loop's invariants unbypassable. Do not add research, a
   platform or a score chase. The orientation fixture is model-free,
   secret-free and Docker-free:

   ```bash
   PYTHONPATH=. python3 examples/mcl/prototype/script.py
   PYTHONPATH=. python3 -m unittest tests.test_mcl_prototype
   ```

   It proves the §4 path in `research/核心架构.md` replays (`intent.denied`
   → propose → claim → archive → verifier → finalize). It does not prove
   a solve rate. The outer ring stays in `examples/` (one YAML per
   target; scripts only fetch, start, submit and stop). Platform names
   never enter `core/` or `engine/`. Do not reintroduce the workbench, the
   HTTP control plane, a multi-agent protocol, a learned priority or an
   LLM judge. `examples/mcl/run.sh` is that same loop: it execs
   `examples/mcl/prototype/script.py` and does not call the removed Go fixture.

4. **Layered modules are the architecture.** Eight layers, numbered by
   stability, not by dependency. Each layer does one job.

   | Layer | Only this | Where |
   |---|---|---|
   | L1 contract | proposals, facts, scope and verdicts are types | `red_harness/core/` |
   | L2 truth | one hash chain per Run; the board is a projection | `store.py`, `journal/` |
   | L3 turn | one report is accepted or rejected as a whole | `engine/` |
   | L4 kernel | the only writer; scope, slots, DAG and budget run before an identity is issued | `kernel/` |
   | L5 schedule | advisory next step; off unless configured; never writes the journal | `intentest/` |
   | L6 I/O | the only process, clock and network edge | `adapters/`, `runtime.py` |
   | L7 trust | success is the graph or the verifier; redaction targets registered values | `kernel/objective.py`, `controller_finish` |
   | L8 proof | the model-free replay of this chain | `examples/mcl/prototype/`, `tests/` |

   Dependency direction, including function-local imports, is
   `core ← domain ← engine ← kernel/store/adapters ← composition`
   (`tests/test_import_boundary.py`). Three uniques follow: one writer
   (`kernel/writer.py` plus the store `flock`), one truth (the per-run
   journal), one authority (`proves` edges or `Verifier`).

5. **No god file.** A module owns one responsibility, not a layer. Split
   by aggregate or by lifecycle phase, the way `core/` is split by
   aggregate and `kernel/controller_{setup,loop,attempts,reason,finish}.py`
   is split by phase, with `Controller` composing the mixins. Do not add a
   root facade, a second writer, or a plugin surface that hides which path
   mutates state. `store.py`, `adapters/pi.py`, `adapters/docker.py`,
   `journal/projection.py` and `records.py` are already concentrated; when
   a change to one of them is more than a local fix, extract the new
   responsibility into its own module instead of appending. Do not split
   or reformat them inside an unrelated change.

## Layout and Boundaries

- `red_harness/core/`: pure domain contracts, policy,
  validators, typed events and the exploration graph; standard library only.
  Split by aggregate (`state`, `graph`, `board`, `facts`, `scope`, `policy`,
  `contracts`, `manifest`, `target`, `redact`, plus `constants`/`errors`/`util`)
  and re-exported from `core/__init__.py`, which remains the import surface.
- `records.py` / `events.py`: canonical journal/event vocabularies and payload
  codecs. `journal/`: canonical records, manifest/checkpoint and board
  projection, split into `records.py` / `manifest.py` / `projection.py` and
  re-exported from `journal/__init__.py`.
- `agent.py` / `blackboard.py`: compatibility shims; the contracts live in
  `core/agent.py` and `core/blackboard.py`.
- `store.py`: SQLite event-sourced store, replay and read model. It is the
  canonical audit store and the only writable journal path.
- `redaction.py` / `result.py` / `env.py`: secret-value redaction and sealing,
  the immutable terminal `RunResult` snapshot, and the non-overriding `.env`
  loader.
- `v6/`: the pure-domain v6 search-platform port (`types`, `types_scope`,
  `event`, `state`, `idempotency`, `sealed`, `projection`, `errors`). It must
  stay independent of the v4/v5 Run model: no storage, clock, transport or
  process I/O, and nothing in the v4 path may import it while the two models
  are separate. It is layered as a domain root by
  `tests/test_import_boundary.py`.
- `kernel/`: single-writer Run lifecycle (`runner.py`, `writer.py`,
  `controller.py`), objective/harvest/evidence helpers and budgets
  (`objective.py`, `harvest.py`, `evidence.py`, `rate_limit.py`, `safego.py`).
  `kernel/config.py` is the Runner wiring object; its `resolver` field carries
  the injected L6 DNS callable. The controller is split by lifecycle phase into
  `controller_{setup,loop,attempts,reason,finish}.py` mixins over shared
  `controller_types.py` / `controller_support.py`; `Controller` composes them.
- `engine/`: runtime-neutral turn protocol, Reason/Explore strategies, graph
  rendering, evidence archiving and consumer-owned ports. It imports `core`
  and the standard library only; no adapters.
- `intentest/`: the paper's three layers (arXiv 2609.07344) — `dag.py`
  (fact-intent invariants and admission gate), `scheduler.py` (task priority,
  Reason gate, leases), `retrieval.py` (offline intent graph, five-stage filter,
  async bridge). Pure and advisory: it never writes the journal.
- `adapters/`: `docker.py` (target provisioners, hardened process starter,
  egress), `pi.py` (Pi RPC session), `verify.py` (external command verifier),
  `naming.py` (shared identifier rules), `net.py` (system DNS resolver). The
  resolver is injected into the kernel by the composition root; the kernel
  never calls `socket` itself. Adapter factories are registered by the
  composition root (`config.install_builtin_adapters`); adapters never import
  `config`.
- Dependency direction is enforced by `tests/test_import_boundary.py`: `core`
  ← domain ← `engine` ← `kernel`/`store`/`adapters` ← composition. `store` and
  `adapters` must not import `kernel`; `adapters` may import only `core`; the
  module graph must stay acyclic (function-local imports count).
- `runtime.py`: production clock, IDs, secrets and the confined OS workspace.
- `config.py`: strict run/preset decoding plus adapter registries (`image`,
  `compose` target kinds; the `pi` runtime is the default).
- `report.py` / `explain.py` / `backup.py`: operator projections and the
  verified SQLite backup.
- `pathview.py` / `review.py` / `drill.py`: read-only projections outside the
  Run loop — the exploration-path view used by `runs path`, SQLite/batch
  verification used by `runs review`, and the offline drill archive used by
  `harness drill`. They are composition-layer modules and write no journal
  state (the drill archive is its own separate SQLite database).
- `cli/main.py`: the `harness` command surface; `__main__.py` adds `journal`
  and `drill` compatibility helpers.
- `tests/`: `unittest` cases run under `pytest`; they are the behavioural
  oracle, including an end-to-end kernel lifecycle test.

`pyproject.toml` lives at the repository root. Run tests from the repository
root with `PYTHONPATH=.`.

## Toolchain and Dependencies

- Python 3.11+; runtime dependencies are `PyYAML` only. Tests use `pytest`.
- Keep the kernel deterministic and side-effect free outside declared ports;
  adapters own all I/O, process and clock interaction.
- Persisted-struct compatibility rule: the manifest digest is the journal's
  genesis `prev_hash` and is recomputed on every read, so **any new field on
  `Manifest`, `RunPolicy`, `ContextPolicy`, `EvidencePolicy` or `Checkpoint`
  must be optional with `omitempty` semantics**. A value field that always
  encodes changes the canonical encoding of every stored Run and breaks
  resume, report and replay. `core/util.py`'s `dataclass_dict` drops empty values;
  keep it that way.
- SQLite schema is `6` for the v5 journal store. Do not bump it casually; the
  approved cutover is backup-then-rebuild as described below.

## CLI and Configuration

```bash
PYTHONPATH=. python3 -m red_harness run --config examples/run.yaml [--db path] [--json] [--resume run-id]
PYTHONPATH=. python3 -m red_harness runs list [--db path] [--limit n] [--json]
PYTHONPATH=. python3 -m red_harness runs show|events|board|artifacts|report|explain|path --db path --id run-id
PYTHONPATH=. python3 -m red_harness runs review (--id run-id [--db path] | --batch index.json)
PYTHONPATH=. python3 -m red_harness runs logs --db path --id run-id [--tail n]
PYTHONPATH=. python3 -m red_harness runs cancel --db path --id run-id
PYTHONPATH=. python3 -m red_harness drill --scenario id [--db path]
PYTHONPATH=. python3 -m red_harness doctor [--db path]
PYTHONPATH=. python3 -m red_harness backup --db path --out path [--manifest path] [--workbench dir]
PYTHONPATH=. python3 -m red_harness version
```

- `red_harness/__main__.py` intercepts `journal` (narrow `status`/`init`
  helpers) and `drill` before the main parser; both keep their own default DBs
  (`.harness/harness-python.db` and `.harness/drill-python.db`) that differ
  from the main CLI default `.harness/harness.db`. Pass `--db` explicitly when
  scripting them.
- `runs path --format tree|mermaid|json` renders the proof path from
  `pathview.py`; `runs review` is a read-only chain/verdict audit and exposes
  no artifact contents.
- Configs must declare `apiVersion: harness/v4`; legacy keys are rejected
  (`tests/test_config.py`). An optional top-level `intent_graph:` path enables
  the Intentest retriever; it is resolved beside the config file and is never
  part of the manifest digest.
- An optional top-level `skills:` path names a skill pack: each child
  directory holding a `SKILL.md` is copied into the Run's `skills/` dir and
  mounted read-only at `/skills` by the Pi adapter. It resolves beside the
  config, a missing directory fails closed at load time, and the whole pack is
  validated before any byte is written (`runtime.copy_skill_pack`): symlinks,
  special files and path escapes are refused. Without `skills:` the mount
  stays empty, so existing configs are unchanged. Keep stray files (`.env`,
  backups) out of the pack — only `SKILL.md` directories are copied, but
  don't rely on that to hold secrets.
- The CLI auto-loads `.env` from the working directory without overriding
  existing values; `.env` and `*.ovpn` are gitignored and must never be
  committed.
- The default database is `.harness/harness.db`; the single-writer `flock` is
  `<db>.lock`, held for the process lifetime by `V5Store.open_writer`.
- `harness run` composes adapters through the registries; unknown target kinds
  or runtimes fail closed.
- Tokens/secrets are never logged. Redaction targets registered secret values,
  never a value's shape.

## Build and Test

CI (`.github/workflows/ci.yml`) has two jobs:

- `lint`: `make lint` (required) and `make lint-report` (advisory diagnostics,
  tool failures still block). See `docs/engineering/lint.md`.
- `test`: `compileall` and `pytest --cov=red_harness` (coverage is reported,
  not thresholded).

Docker integration checks are environment-dependent; do not present them as
passing unless they were actually run.

For documentation-only changes, at minimum run `git diff --check` and verify
links and code symbols; do not claim the full suite was run.

## Lint and Static Analysis

`pytest` is the test runner, not a linter. The toolchain is Ruff (lint +
formatter), mypy (type check), Bandit (security) and pytest-cov, pinned in
`requirements-dev.txt`; runtime dependencies stay in
`pyproject.toml` (`PyYAML` only).

```bash
python3 -m pip install -r requirements-dev.txt -e .
```

Run from the repository root:

```bash
make lint                                    # Ruff, strict mypy, Bandit and project checks
make lint-report                             # advisory diagnostics, fail on tool errors
make compile test PYTEST_ARGS="--cov=red_harness --cov-report=term-missing"
```

Local pre-commit gate (fast, changed files); CI runs the same checks in full:

```bash
pre-commit install
pre-commit run --all-files
pre-commit run ruff-format --all-files --hook-stage manual  # opt-in formatting
```

Status and expectations:

- `ruff check` selects `I,E4,E7,E9,F,B` and is clean. The
  `[tool.ruff.lint.per-file-ignores]` entries cover package `__init__`
  re-exports and the `agent.py` / `blackboard.py` compatibility shims; do not
  silence other findings wholesale. Add rule groups in separate PRs (`UP`,
  `SIM`, `RUF` are the next candidates).
- `mypy` is strict and blocking for `core/` and `env.py`; the rest of the package is
  advisory (several hundred pre-existing errors, including mixin attribute
  inference in `kernel/controller.py`). Do not add blanket ignores; fix types
  in code you touch and tighten modules one at a time.
- `bandit` is blocking at Medium and above. The seven Medium findings
  (`B608` internal SQL identifiers in `store.py`/`backup.py`, `B108`
  container-internal `/tmp` in `adapters/docker.py`) carry a per-line
  `# nosec Bxxx` with the reason on the line above; the 27 Low findings are
  reported but not gated. Do not suppress without a reason.
- `ruff format` would rewrite most files. Use `make fmt FILES="..."` or the
  manual hook for selected files. Never reformat the tree inside an unrelated change.

Ruff replaces flake8/isort/pyupgrade for this repo; Pylint (deeper, slower) and
pyright (alternative type checker) are not configured.

## Run Flow

```text
queued -> provisioning -> running -> finalizing -> verifying -> terminal
outcome: succeeded | failed | cancelled | timed_out | stagnated | interrupted
```

- The Reasoner reads a bounded Claim/Intent graph, the goal nodes and the whole
  exploration graph, and proposes at most one Intent per free Executor slot;
  proposals beyond the free slot count, stale revisions and malformed reports
  are rejected wholesale. `max_proposals` opts into a frontier: that many valid
  Intents are stored `open`, only free slots are claimed, and Reason does not
  run again until the frontier is empty. Zero keeps the slot ceiling.
- The planner is woken by new information, not by an idle slot: the situation
  signature counts findings, negative claims, hints, goal state and settled
  attempts. `planner_heartbeat` adds a fallback wake.
- A proven goal stops dispatch immediately and gives in-flight attempts
  `settle_grace` to land their own result before cancelling them.
- `max_total_intents` is a resource limit, not a control failure: the Run hands
  the decision to the graph authority.
- `stagnation_rounds` bounds consecutive rounds where the planner returned no
  Intent while a slot was shown free. A quiet round the planner was told to
  produce (no free slot) is neither progress nor a stall and is not counted.
- Explore advances one Intent/Attempt per slot, sees the whole graph, and must
  emit an evidence-backed finding claim or negative claim bound to the current
  Attempt's Observation and archived Artifact.
- Operator guidance: rewriting `<run>/<policy.hint_file>` records a `hint`
  node once per distinct content.
- Context bounding is auditable: a dropped claim writes `context.truncated`
  with candidates/kept/dropped.
- Execute timeout or unparseable output triggers the same-session Conclude
  fallback.
- Intentest layers: the DAG gate admits only fact-triggered Intents, Reason is
  woken by new information behind an empty frontier, and an optional offline
  intent graph supplies advisory predictions. The bridge hint is fenced as
  untrusted data and carries no score or pattern metadata.
- `goal_candidate` requests verification; a `proofs` entry marks a goal met.
  Neither is success on its own.
- Reasoner failures reaching `max_reasoner_failures` stop new work and enter the
  authority-terminal flow.
- `budget.wall_time` produces `timed_out`; the final verifier look may still
  succeed or partially complete the Run.
- Crash recovery is explicit: `V5Store.replay` restores the newest checkpoint,
  returns claimed intents to open and re-provisions sessions. A damaged or
  revision-mismatched snapshot fails closed. `harness run --resume run-id` is
  the operator entry.
- Process isolation is a `flock` on `<db>.lock`; a second process refuses.
- Target backends and agent runtimes are registries; add one by registering it.

## Coding Conventions

- Fail closed: raise wrapped `HarnessError`/`ValueError`; never `panic` or
  silently succeed on malformed external input.
- No god file: put new behavior in the layer and module that already own
  that responsibility. Do not append a new responsibility onto `store.py`,
  `adapters/pi.py`, `adapters/docker.py`, `journal/projection.py` or
  `records.py`.
- Keep package/module docstrings in the idiom already used.
- Use `datetime` timezone-aware UTC; durations are seconds (floats).
- New policy knobs need defaults in `core`, a distinct test proving independent
  defaults, and rejection of unknown keys.
- Prefer `unittest` cases (pytest collects them). Add negative/fail-closed
  cases for malformed input, stale revisions, evidence escape, cancellation,
  process exit, persistence failure, verification errors and cleanup.

## Read Before Changing Sensitive Areas

- Package boundaries and ports: `engine/ports.py`, `import_boundary` semantics
  are now enforced by module imports and tests.
- Engine semantics: `kernel/controller.py`, `kernel/writer.py`,
  `tests/test_kernel_*.py`.
- Pi RPC framing and completion: `adapters/pi.py` (`agent_settled` completes;
  `agent_end` does not).
- Pi runtime config selection: `kernel.config.AgentSpec` carries the adapter
  factory in `.runtime` and the JSON/dict in `.runtime_config`;
  `core.AgentDescriptor.runtime` is the raw config. `adapters/pi.py` resolves
  the override through `_runtime_override_config` so a spec passed through
  whole never misreads a factory object as settings. Keep that distinction
  when adding a runtime field.
- Workspace writes are agent-touchable: `.pi/` and `models.json` are written
  with `O_NOFOLLOW` after an `lstat` directory check because the agent can
  plant a symlink in its own workspace (`adapters/pi.py`,
  `tests/test_pi.py`). Never reopen a workspace path with plain `open(..., "w")`.
- Skill packs: `runtime.copy_skill_pack` / `OSWorkspace.prepare_run`, tested by
  `tests/test_skillpack.py`.
- SQLite schema, backup and rollback: `store.py`, `backup.py`,
  `tests/test_backup.py`, `tests/test_store_atomicity.py`.
- Read-only audit surfaces: `review.py` (chain/verdict audit) and
  `pathview.py` (proof-path projection). They read snapshots and expose no
  artifact contents; do not make them write.
- Run/board contract: `core/` types are the contract; CLI is a projection.
- Mechanism meaning and fidelity: `research/核心架构.md`,
  `research/分层架构工程实现规范.md`, `docs/design/intentest-core.md`,
  with extracts in `research/arxiv/`. The paper states the mechanism;
  those notes are the F1–F4 map, not a second spec. `docs/design/` is
  design history. Where it disagrees with the code, the code is what
  runs; where the code disagrees with the paper, keep the disagreement
  as an explicit recorded deviation. Do not invent the missing parameter.
- Papers and research notes are Chinese-language; keep new `research/` prose
  in the same idiom. `docs/design/README.md` still describes a stale schema 8
  / v5 target — do not treat its "current state" banner as accurate.

## Engineering Rules

- Keep the public library usable without the CLI.
- Never let agent messages, tool exits or benchmark prose establish success.
  Success comes from exactly one of two authorities: the exploration graph
  (every goal node `met`, each with a `proves` edge to an evidence node) or a
  `Verifier` verdict. Claims, Reason completion, `goal_candidate` and
  `agent_settled` are observations, not success. A configured `Verifier` is a
  required negative check: a rejection, error, panic or timeout fails the Run.
- Preserve the v4 trust invariants: model output is a proposal;
  `Artifact -> Observation -> Claim` provenance is mandatory; the engine loop
  is the only board writer; commits are atomic; stale board revisions and
  malformed reports fail closed.
- The exploration graph is a journal projection, not a second writable path:
  nodes are `goal|intent|fact|finding|hint`, edges are
  `spawns|derived_from|yields|proves`, and only the kernel writes them. Node
  kind/state pairing is validated, terminal states cannot be re-entered, and
  duplicate edges are idempotent.
- Fact-intent DAG invariants (Intentest core): an Intent may only be admitted
  when every `from` source is a confirmed fact/finding node; a confirmed
  fact/finding is immutable; front/back edges alternate and must not close a
  cycle. `origin` is the bootstrap fact. The retrieval layer is advisory prompt
  context — predictions never become Intents and never establish success.
- When a goal is proven, open Intents migrate to `completed`; claimed Intents
  are left to settle. Do not force-complete a claimed Intent: its
  `attempt.concluded` record must still replay.
- Do not introduce a second writable exploration path. Do not reintroduce
  Branch/Knowledge writes.
- SQLite is the canonical audit store. Keep events/logs append-only. Board
  records, Intent/Attempt history and their events commit atomically; terminal
  Run, Verdict and `run.finalized` finalize atomically.
- Every journal batch is verified as a whole before commit:
  `journal/records.py:verify_record_batch` checks sequence continuity,
  `prev_hash` linkage and each `hash` against the committed head. `append()` and
  `finalize()` must both run it — sealing only the first record of a batch is a
  fail-open path (`tests/test_store_atomicity.py`).
- A successful verdict is only storable on a `succeeded` Run. A failed,
  cancelled, timed-out or stagnated Run may record a rejecting verdict, never a
  successful one. Store errors (`TerminalRun`, `StaleHead`, `NotFound`) are the
  `core.errors` classes, not store-local copies: exception handlers match class
  identity.
- Secret lookup failures fail the Run before it is created. A lookup that
  raises is not "unset": swallowing it would run with a secret the redactor
  never registered, and the journal, logs and verdicts could persist it in
  plaintext (`kernel/runner.py:redactor_for`).
- The approved cutover is backup-then-rebuild: verify a SHA-256/row-count
  backup manifest before creating a fresh database. Rollback restores the
  verified backup; the new schema is a one-way boundary.
- Redact known secret values before persisting events, logs, Specs, Results,
  Verdicts and diagnostics. Text evidence is redacted before hashing and
  binary evidence containing a known secret is rejected.
- Redaction targets registered secret values, never a value's shape. A
  recovered flag is the deliverable a security Run exists to produce; scrubbing
  `flag{...}` by pattern made every CTF Run unverifiable.
- Containers must not receive the Docker socket. Keep read-only root
  filesystem, `no-new-privileges`, capability dropping and resource limits.
- Backend credentials are caller-owned. Known secret values must never appear
  in SQLite plaintext or diagnostics.
- Keep target authorization separate from runtime binding. Target reference
  checks are not network ACLs; callers own egress isolation.
- Use Conventional Commits with a scope, for example `feat(pi): ...`.
- Scope checks fail closed on ambiguity: a declared `ports` allowlist is not
  satisfied by a target naming no port — the decision is `port_required`, not a
  wildcard allow. Only an empty allowlist permits any port. Keep the
  `ScopeDecision.reason` constants in `core/constants.py` as the vocabulary;
  the CLI and tests match on them.
- Scoped names are pinned: the kernel resolves the host through the injected
  resolver, records a `ResolvedTarget` (name, port, addresses, `resolved_at`)
  as an `intent.pinned` journal entry, and the intent only admits if the
  resolved addresses pass `scope.check_addresses`. Before dispatch the kernel
  resolves again and compares against the journal-stored pin; a changed
  answer is `target_rebound`. No resolver, an empty answer or a raising
  resolver is `unresolved_target`; never authorize a name you cannot resolve.
  The pin is read from the journal, not from the board projection.
- Intentest parameters the paper does not publish stay unset rather than
  defaulted: `Retriever` takes `top_k=None` (keep every positive hit) and
  `jaccard_threshold=None` (skip stage 3), and rejects out-of-range values.
  `pick_open_intent` orders by arrival then id with no failure penalty — do
  not add a retry-count sort key.
- A benchmark or real-run defect is recorded the moment it is found, not at
  the end of the sweep: append one section to the run's live issue log (cause,
  observed symptom, immediate workaround, open question) before continuing the
  sweep. A result report written afterwards is not a substitute, because the
  intermediate failures that motivated a workaround are exactly what gets lost.

## Automated Git Workflow

Once a task is implemented and its required verification passes, carry it
through to a merged, cleaned-up state without asking for further confirmation.
Stop and report the exact blocking reason if any gate fails.

Single remote: `origin` = `https://github.com/red-copilot/harness.git`.
`main` is the integration branch; work lands through short-lived scoped
branches.

1. **Stage selectively.** `git add` only the paths changed for this task. Never
   use `git add -A`/`git add .`: working trees carry untracked noise
   (`.harness/`, `__pycache__/`, `.pytest_cache/`, `.zcode/`, `docs/reviews/`).
2. **Commit.** Conventional Commit with a scope (`feat(pi): ...`,
   `fix(kernel): ...`, `docs(agents): ...`). One logical change per commit.
3. **Push.** `git push -u origin HEAD`.
4. **Open or update the PR** with `gh pr create` / `gh pr view`, base `main`.
   Body states the change, the verification actually run, and skipped checks.
5. **Auto-merge only when green.** History is linear; merge with
   `gh pr merge --squash --delete-branch`.
6. **Delete the branch** after switching away.
7. **Sync afterwards.** Fetch, fast-forward `main`, confirm a clean tree.

Mandatory gates — never bypass these to finish a merge:

- Required verification must have passed in this session.
- The `test` job (compile + pytest) must be green when its scope is touched.
- Never force-push to `origin/main` or a branch another session may be using.
- If `gh auth status` reports no logged-in host, or the push/PR/merge is
  rejected, halt and report the exact command and error.
- Leave unrelated modified or untracked files untouched.
