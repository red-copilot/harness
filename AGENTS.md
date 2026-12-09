# Repository Guidelines

## Status and Direction

This is a standalone Python SDK (Python 3.11+, package `red_harness` under
`red-harness-py/`) for the Red Harness execution and trust boundary. The Go
implementation was removed after the Python port reached parity on the kernel,
storage and CLI surface. Do not reintroduce Go code.

Claim/Intent v4 is the current implementation; it uses descriptor schema `4`
and the v5 journal SQLite schema (`schema_meta.version = 6`, see
`red-harness-py/red_harness/store.py`). The released Go single-session
exploration path is historical context only and must not be reintroduced.

The repository is deliberately harness-only: the kernel, its adapters and the
CLI remain. The HTTP projection/control plane, workbench supervisor, v6 daemon,
TSec, sweeps, arena integration and Bootstrap were removed with the Go tree.
`web/` (React + TypeScript) is kept as a separate artifact but has no Python
HTTP backend in this repository.

## Layout and Boundaries

- `red-harness-py/red_harness/core/`: pure domain contracts, policy,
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
- `kernel/`: single-writer Run lifecycle (`runner.py`, `writer.py`,
  `controller.py`), objective/harvest/evidence helpers and budgets. The
  controller is split by lifecycle phase into `controller_{setup,loop,attempts,
  reason,finish}.py` mixins over shared `controller_types.py` /
  `controller_support.py`; `Controller` composes them.
- `engine/`: runtime-neutral turn protocol, Reason/Explore strategies, graph
  rendering, evidence archiving and consumer-owned ports. It imports `core`
  and the standard library only; no adapters.
- `intentest/`: the paper's three layers (arXiv 2609.07344) — `dag.py`
  (fact-intent invariants and admission gate), `scheduler.py` (task priority,
  Reason gate, leases), `retrieval.py` (offline intent graph, five-stage filter,
  async bridge). Pure and advisory: it never writes the journal.
- `adapters/`: `docker.py` (target provisioners, hardened process starter,
  egress), `pi.py` (Pi RPC session), `verify.py` (external command verifier),
  `naming.py` (shared identifier rules). Adapter factories are registered by
  the composition root (`config.install_builtin_adapters`); adapters never
  import `config`.
- Dependency direction is enforced by `tests/test_import_boundary.py`: `core`
  ← domain ← `engine` ← `kernel`/`store`/`adapters` ← composition. `store` and
  `adapters` must not import `kernel`; `adapters` may import only `core`; the
  module graph must stay acyclic (function-local imports count).
- `runtime.py`: production clock, IDs, secrets and the confined OS workspace.
- `config.py`: strict run/preset decoding plus adapter registries (`image`,
  `compose` target kinds; the `pi` runtime is the default).
- `report.py` / `explain.py` / `backup.py`: operator projections and the
  verified SQLite backup.
- `cli/main.py`: the `harness` command surface; `__main__.py` adds `journal`
  and `drill` compatibility helpers.
- `tests/`: `unittest` cases run under `pytest`; they are the behavioural
  oracle, including an end-to-end kernel lifecycle test.

Root-level `pyproject.toml` lives in `red-harness-py/`. Run tests from that
directory with `PYTHONPATH=.`.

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
cd red-harness-py
PYTHONPATH=. python3 -m red_harness run --config ../examples/run.yaml [--db path] [--json] [--resume run-id]
PYTHONPATH=. python3 -m red_harness runs list [--db path] [--limit n] [--json]
PYTHONPATH=. python3 -m red_harness runs show|events|board|artifacts|report|explain --db path --id run-id
PYTHONPATH=. python3 -m red_harness runs logs --db path --id run-id [--tail n]
PYTHONPATH=. python3 -m red_harness runs cancel --db path --id run-id
PYTHONPATH=. python3 -m red_harness drill --scenario id [--db path]
PYTHONPATH=. python3 -m red_harness doctor [--db path]
PYTHONPATH=. python3 -m red_harness backup --db path --out path [--manifest path] [--workbench dir]
PYTHONPATH=. python3 -m red_harness version
```

- Configs must declare `apiVersion: harness/v4`; legacy keys are rejected
  (`tests/test_config.py`). An optional top-level `intent_graph:` path enables
  the Intentest retriever; it is resolved beside the config file and is never
  part of the manifest digest.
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

CI (`.github/workflows/ci.yml`) has three jobs:

- `lint`: `ruff check red_harness tests`; `mypy red_harness/core` (strict,
  blocking); `mypy red_harness` (advisory); `bandit -c pyproject.toml -r
  red_harness -q -ll`.
- `test`: `compileall` and `pytest --cov=red_harness` (coverage is reported,
  not thresholded).
- `web`: lint / typecheck / test / build.

Docker integration checks are environment-dependent; do not present them as
passing unless they were actually run.

For documentation-only changes, at minimum run `git diff --check` and verify
links and code symbols; do not claim the full suite was run.

## Lint and Static Analysis

`pytest` is the test runner, not a linter. The toolchain is Ruff (lint +
formatter), mypy (type check), Bandit (security) and pytest-cov, pinned in
`red-harness-py/requirements-dev.txt`; runtime dependencies stay in
`pyproject.toml` (`PyYAML` only).

```bash
python3 -m pip install -r red-harness-py/requirements-dev.txt
```

Run from `red-harness-py/`:

```bash
ruff check red_harness tests                 # I/E4/E7/E9/F (pyproject.toml), blocking
mypy red_harness/core                        # strict, blocking
mypy red_harness                             # advisory
bandit -c pyproject.toml -r red_harness -q -ll   # Medium+ blocking
PYTHONPATH=. pytest tests -q --cov=red_harness --cov-report=term-missing
```

Local pre-commit gate (fast, changed files); CI runs the same checks in full:

```bash
pre-commit install
pre-commit run --all-files
pre-commit run ruff-format --all-files --hook-stage manual  # opt-in formatting
```

Status and expectations:

- `ruff check` selects `I,E4,E7,E9,F` and is clean. The
  `[tool.ruff.lint.per-file-ignores]` entries cover package `__init__`
  re-exports and the `agent.py` / `blackboard.py` compatibility shims; do not
  silence other findings wholesale. Add rule groups in separate PRs (`B`,
  `UP`, `SIM`, `RUF` are the next candidates).
- `mypy` is strict and blocking for `core/`; the rest of the package is
  advisory (several hundred pre-existing errors, including mixin attribute
  inference in `kernel/controller.py`). Do not add blanket ignores; fix types
  in code you touch and tighten modules one at a time.
- `bandit` is blocking at Medium and above. The seven Medium findings
  (`B608` internal SQL identifiers in `store.py`/`backup.py`, `B108`
  container-internal `/tmp` in `adapters/docker.py`) carry a per-line
  `# nosec Bxxx` with the reason on the line above; the 27 Low findings are
  reported but not gated. Do not suppress without a reason.
- `ruff format` would rewrite most files. It runs only as the manual
  pre-commit hook; never reformat the tree inside an unrelated change.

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
- SQLite schema, backup and rollback: `store.py`, `backup.py`,
  `tests/test_backup.py`.
- Run/board contract: `core/` types are the contract; CLI is a projection.
- Design history in `docs/` is non-normative; the Python types are authoritative.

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
- The `test` job (compile + pytest) and the `web` job must be green when their
  scope is touched.
- Never force-push to `origin/main` or a branch another session may be using.
- If `gh auth status` reports no logged-in host, or the push/PR/merge is
  rejected, halt and report the exact command and error.
- Leave unrelated modified or untracked files untouched.
