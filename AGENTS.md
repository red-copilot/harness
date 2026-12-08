# Repository Guidelines

## Status and Direction

This is a standalone Go SDK (`github.com/red-copilot/harness`, Go 1.24) for the
Red Harness execution and trust boundary. It does not depend on Python or the
legacy `red-copilot` runtime.

Claim/Intent v4 is the current implementation (work happens on
`refactor/harness-v4`; `main` is a merge target); it uses descriptor schema v4
and SQLite schema v8. The released `main@0bbee5e` single-session exploration
path is historical context only and must not be reintroduced or extended.

The repository is deliberately harness-only: the Go kernel, its adapters, the
read-only/control HTTP projection and the operator UI remain. TSec, sweeps and
Bootstrap stay removed. Hints are a first-class operator input to the existing
graph. `CLAUDE.md` contains overlapping guidance; keep both files consistent
when architecture rules change.

## Layout and Boundaries

The Claim/Intent v4 architecture is defined by the Go types and the code. The
tracked `docs/design/` tree holds non-normative design proposals and ADRs
(including the workbench design); where it disagrees with the Go types or
tests, the code wins.

- `core/`: pure domain contracts, policy, validators and typed events; standard
  library only.
- `engine/`: single-writer Run lifecycle, Claim/Intent board and exploration
  graph, a planner plus N Executor slots (`MaxConcurrentAttempts`), budgets,
  authority arbitration and persistence ports; imports only `core` and the
  standard library.
- Root `harness`: thin façade over common `core`/`engine` entry points.
- Adapters: `pi/` (Pi RPC session and hardened command construction),
  `sandbox/docker/` (Docker process starter, external/image/Compose target
  backends), `verify/` (external command verifier), `store/sqlite/` (canonical
  SQLite event/log/result persistence).
- `internal/naming/`: identifier rules shared by adapters that hand names to
  Docker and the Pi RPC process.
- `internal/api/`: HTTP projection of the audit store. Default mode is strictly
  read-only; authenticated write routes exist only under explicit `--control`
  and delegate every Run mutation to `internal/workbench`.
- `internal/workbench/`: control-plane supervisor, bounded Run queue, sidecar
  targets/presets/run-index/operator-audit, auth/session and recovery. It builds
  a `kernel.Runner`; API handlers never call journal write methods.
- `internal/config/`, `internal/cli/`, `cmd/harness/`: strict configuration and
  composition roots. `harness serve` starts the read-only API by default and
  the lease-protected control plane with `--control`.
- `web/`: React + TypeScript operator UI (Vite) over `internal/api`, with a
  signed session and control actions when the server is in workbench mode.
  Built with `npm --prefix web run build`; served by `--static web/dist`.
- `examples/`: run config and verifier example.

The current implementation has one writable exploration path. Every Run uses a
serialized Reasoner and `Exploration.MaxConcurrentAttempts` Executor slots
(default 1; the planner may fill any idle slot per round). Branch/Knowledge are
removed and must not regain a writable control path.

Root-level `*_test.go` files are `harness_test` contract tests covering package
boundaries, engine semantics and failure paths; adapter tests live beside their
packages.

## Toolchain and Dependencies

- Go 1.24; only `gopkg.in/yaml.v3` and `modernc.org/sqlite` (pure Go, no cgo —
  keep it that way so release binaries cross-compile).
- SQLite schema version is `8` (`store/sqlite/store.go`); `RunDescriptor`
  schema version is `4` (`core.CurrentSchemaVersion`). Neither is bumped
  casually; the cutover is backup-then-rebuild as described below.
- Persisted-struct compatibility rule: the manifest digest is the journal's
  genesis `prev_hash` and `loadManifestTx` recomputes it on every read, so **any
  new field on `Manifest`, `RunPolicy`, `ContextPolicy`, `EvidencePolicy` or
  `Checkpoint` must be a pointer or carry `omitempty`**. A value field without
  omitempty changes the canonical encoding of every stored Run and breaks
  resume, report and replay with `ErrCorruptJournal`.
  `core/manifest_compat_test.go` pins a pre-scope manifest and fails if this
  drifts. MCL-specific types live in `core/types_scope.go`,
  `core/types_facts.go` and `core/types_verify.go`; the closed loop is specified
  in `docs/design/spec-minimal-closed-loop.md` and demonstrated by
  `examples/mcl/`.

## CLI and Configuration

```bash
go run ./cmd/harness run --config examples/run.yaml [--db path] [--json] [--resume run-id]
go run ./cmd/harness runs list [--db path] [--limit n] [--json]
go run ./cmd/harness runs show|events|board|artifacts --db path --id run-id
go run ./cmd/harness runs logs --db path --id run-id [--tail n]
go run ./cmd/harness runs cancel --db path --id run-id
go run ./cmd/harness serve [--db path] [--addr 127.0.0.1:8080] [--static web/dist]
go run ./cmd/harness serve --control --db path --auth-token-file tokens.yaml [--tls-cert cert --tls-key key]
go run ./cmd/harness doctor [--db path]
go run ./cmd/harness backup --db path --out path [--manifest path] [--workbench dir]
go run ./cmd/harness version
```

- Configs must declare `apiVersion: harness/v4`; v1 and legacy keys are
  rejected (see `internal/cli/config_v1_test.go`).
- The CLI auto-loads a `.env` from the working directory (no `godotenv`
  dependency); `.env` and `*.ovpn` are gitignored and must never be committed.
- Default database is `.harness/harness.db`; the CLI binary built at the repo
  root (`./harness`) is gitignored.
- `--control` requires authentication, holds `<db>.lock` for the process
  lifetime and opens an independent read-only SQLite connection for GETs. The
  control plane accepts only `preset_id`, `target_id`, objective and a bounded
  policy override; execution configuration stays server-authored in
  `<workbench-dir>/presets.yaml`.
- Non-loopback control requires TLS unless the explicit insecure development
  escape hatch is used. Tokens are hashed in the auth file and are never logged.

## Build and Test

CI (`.github/workflows/ci.yml`) runs these Go checks:

```bash
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/harness
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...
```

Prefer `-race` for anything touching the engine loop, board revisions,
budgets or the runner.

Focused CLI smoke checks use `go run ./cmd/harness <command>`; see
`examples/run.yaml` and `examples/verify.sh`.

Docker integration checks are environment-dependent and skipped unless the
variable is set; do not present them as passing unless they were actually run:

```bash
HARNESS_DOCKER_TESTS=1 go test ./sandbox/docker
```

The `web` job in `ci.yml` builds the tracked `web/` operator UI (`npm ci
--prefix web`, then lint / typecheck / test / build). It must pass before
merging a UI-touching change. If `web/` is ever absent again, treat that job as
known-broken and say so rather than editing CI to go green.

Frontend checks (run from the repo root):

```bash
npm --prefix web ci
npm --prefix web run lint
npm --prefix web run typecheck
npm --prefix web run test
npm --prefix web run build
```

For documentation-only changes, at minimum run `git diff --check` and verify
links, commit references and code symbols; do not claim the full Go matrix was
run.

## Run Flow

```text
queued -> provisioning -> running -> finalizing -> verifying -> terminal
outcome: succeeded | failed | cancelled | timed_out | stagnated | interrupted
```

- The Reasoner reads a bounded Claim/Intent graph, the goal nodes and the whole
  exploration graph (`Nodes`/`Edges`), and proposes at most one Intent per free
  Executor slot; proposals beyond the free slot count, stale-revision reports
  and malformed reports are rejected wholesale. `exploration.max_proposals`
  opts into a frontier: that many valid Intents are stored `open`, only free
  slots are claimed, and Reason does not run again until the frontier is empty.
  Zero keeps the slot ceiling.
- The planner is woken by new information, not by an idle slot: the situation
  signature counts findings, negative claims, hints, goal state and settled
  attempts. Waking on "a slot is free" deadlocked the loop, because attempts
  stay claimed for their whole turn, so evidence arriving while every slot was
  busy could never be proven. `planner_heartbeat` adds a fallback wake so a
  board whose signature stopped changing is still re-judged.
- A proven goal stops dispatch immediately and gives in-flight attempts
  `settle_grace` to land their own result before cancelling them, so late
  evidence is kept while a turn that never settles cannot hold the verdict.
- Hitting `max_total_intents` is a resource limit, not a control failure: the
  Run hands the decision to the graph authority instead of failing outright.
- `stagnation_rounds` bounds consecutive rounds where the planner returned no
  Intent while a slot was shown free. A quiet round the planner was told to
  produce (no free slot) is neither progress nor a stall and is not counted. A
  failed attempt is not a stall round either: `max_attempts_per_intent` already
  bounds that, so counting both double-bounded the same signal.
- The planner's proposals are validated against the slot count it was shown, not
  the count at completion, because attempts finish while it thinks.
- Explore advances one Intent/Attempt per slot, also sees the whole graph, and
  must emit an evidence-backed finding claim or negative claim bound to the
  current Attempt's Observation and archived Artifact.
- Operator guidance: rewriting `<run>/<policy.hint_file>` records a `hint` node
  once per distinct content; it reaches the next planner and worker turn.
- Context bounding is auditable: a dropped claim writes `context.truncated`
  with candidates/kept/dropped, never a silent omission.
- Execute timeout or unparseable output triggers the same-session Conclude
  fallback (the session stays alive).
- A `goal_candidate` requests verification; a `proofs` entry (`prove_goal`)
  marks a goal met. Neither is a success on its own — success requires the whole
  graph proven or a passing Verifier.
- Reasoner failures reaching `max_reasoner_failures` stop new work and enter the
  authority-terminal flow.
- Backend terminal completion outranks a Verifier. Final `Observe` errors fail
  closed; watcher `Observe` errors are tolerated up to
  `max_authority_observe_failures`.
- Crash recovery is explicit: `NewRunner` marks non-terminal Runs interrupted
  after consulting `Config.RecoveryGuard`; `Runner.Resume` replays the newest
  `board_commits` snapshot via `Store.RestoreBoardState`, returns claimed
  intents to open and re-provisions sessions. A damaged or revision-mismatched
  snapshot fails closed. `harness run --resume run-id` is the operator entry.
- Process isolation is a `flock` on `<db>.lock` held for the run lifetime
  (`internal/cli/recovery_guard.go`); a second process refuses rather than
  clobbers. `runs cancel` only finalizes a Run it can prove has no live owner.
- Target backends and agent runtimes are registries
  (`internal/cli/registry.go`); unknown kinds fail closed. Add a backend by
  registering it, not by editing the switch.

## Coding Conventions

- Return wrapped errors with `fmt.Errorf("...: %w", err)`; no panic on
  malformed external input — fail closed with an error.
- Keep package doc comments in the idiom already used (`// Package x ...`).
- Engine and core must stay deterministic and side-effect free outside declared
  ports; adapters own all I/O, process and clock interaction.
- New policy knobs need defaults in `core`, a distinct CLI test proving
  independent defaults, and rejection of unknown keys.

## Read Before Changing Sensitive Areas

- Package boundaries: `import_boundary_test.go`
  (`TestCoreImportsStdlibOnly`, `TestEngineDoesNotImportAdaptersOrSurfaces`,
  `TestAdaptersDoNotImportSurfaces`) and the target/evidence contract tests in
  `architecture_contract_test.go`.
- Engine semantics: the `engine/` package and the root-level contract tests.
- Pi RPC framing and completion: `pi/` (`session.go`) and its tests.
- SQLite schema, backup/cutover and rollback: `store/sqlite/store.go`,
  `store/sqlite/backup.go` and the `backup` CLI subcommand.
- Run/board contract: the Go types in `core` are the contract; HTTP is a
  projection/control surface and must not become a second writable path.
- Design history (non-normative, untracked local scratch): `docs/superpowers/`
  and `docs/reviews/` may exist in a working tree but are not tracked. The Go
  types in `core` are authoritative; do not implement a plan from those
  directories without re-checking it against current code.

## Engineering Rules

- Keep the public library usable without the CLI.
- Never let agent messages, tool exits or benchmark prose establish success.
  Success comes from exactly one of two authorities: the exploration graph
  (every goal node `met`, each with a `proves` edge to an evidence node) or a
  `Verifier` verdict. Claims, Reason completion, `goal_candidate` and
  `agent_settled` are observations, not success. A configured `Verifier` is a
  required negative check: a rejection, error, panic or timeout fails the Run.
- Preserve the v4 trust invariants:
  model output is a proposal; `Artifact -> Observation -> Claim` provenance is
  mandatory for both finding and negative claims; the engine loop is the only
  board writer; canonical commits are atomic; stale board revisions and
  malformed reports fail closed.
- The exploration graph (`core/graph.go`) is a journal projection, not a second
  writable path: nodes are `goal|intent|fact|finding|hint`, edges are
  `spawns|derived_from|yields|proves`, and only the kernel writes them. Node
  kind/state pairing is validated, terminal states cannot be re-entered, and
  duplicate edges are idempotent.
- Do not introduce a second writable exploration path. Do not reintroduce
  Branch/Knowledge writes. They are removed; all new records use Claim/Intent.
- Pi RPC uses strict LF JSONL framing and `agent_settled` for completion.
  `agent_end` is not completion.
- SQLite is the canonical audit store. Keep events/logs append-only. Board
  records, Intent/Attempt history and their events commit atomically; terminal
  Run, Verdict and `run.finalized` finalize atomically.
- The approved cutover is backup-then-rebuild: verify a SHA-256/row-count backup
  manifest before creating a fresh v4 database. Never upgrade the production
  database in place as if old Runs were v4 history. Rollback restores the
  verified backup; the new schema is a one-way boundary.
- Redact known secret values before persisting events, logs, Specs, Results,
  Verdicts and diagnostics. Text evidence is redacted before hashing and
  binary evidence containing a known secret is rejected.
- Redaction targets registered secret values, never a value's shape. A recovered
  flag is the deliverable a security Run exists to produce, so it reaches
  evidence, claims and the Verifier verbatim; scrubbing `flag{...}` by pattern
  made every CTF Run unverifiable.
- Containers must not receive the Docker socket. Keep read-only root filesystem,
  `no-new-privileges`, capability dropping and resource limits.
- Backend credentials are caller-owned. A runtime may read explicitly configured
  secrets inside its container, but known secret values must never appear in
  SQLite plaintext or diagnostics.
- Keep target authorization separate from runtime binding. A provisioner may
  create addresses and container details, but must not change the authorized
  Target identity. Target reference checks are not network ACLs; callers own
  egress isolation.
- Add tests first; include negative/fail-closed cases for malformed input,
  stale revisions, evidence escape, cancellation, process exit, persistence
  failure, verification errors and cleanup.
- Use Conventional Commits with a scope, for example `feat(pi): ...`.

## Automated Git Workflow

Once a task is implemented and its required verification passes, carry it
through to a merged, cleaned-up state without asking for further confirmation.
Stop and report the exact blocking reason if any gate fails.

Single remote: `origin` = `https://github.com/red-copilot/harness.git`.
`main` is the integration branch; work lands through short-lived scoped
branches such as `refactor/harness-v4` or `feat/board-revision-guard`.

1. **Stage selectively.** `git add` only the paths changed for this task. Never
   use `git add -A`/`git add .`: working trees here carry untracked noise
   (`node_modules/`, `gui-test-screenshots/`, `docs/reviews/`,
   `docs/superpowers/`, `.zcode/`, `.harness/`) that must not be swept in.
2. **Commit.** Conventional Commit with a scope (`feat(pi): ...`,
   `fix(engine): ...`, `docs(agents): ...`). One logical change per commit.
3. **Push.** Push the current branch to its upstream, setting it when absent:
   `git push -u origin HEAD`.
4. **Open or update the PR** with `gh pr create` / `gh pr view`, base `main`.
   Body states the change, the verification actually run, and any checks
   deliberately skipped.
5. **Auto-merge only when green.** History is linear (no merge commits), so
   merge with squash and delete the branch in the same step:
   `gh pr merge --squash --delete-branch`. Do not add a merge commit and do not
   rebase-merge.
6. **Delete the branch.** `--delete-branch` removes the remote branch; also
   delete the local one after switching away. Never delete `main` or a branch
   that has unmerged work.
7. **Sync afterwards.** Fetch, fast-forward `main`, and confirm the working
   tree is clean before starting the next task.

Mandatory gates — never bypass these to finish a merge:

- Required verification must have passed in this session. Do not merge on a
  guess, a partial run, or a claim that checks "should" pass.
- The `test` job in `.github/workflows/ci.yml` (Go test, `-race`, vet, build)
  and the tracked `web` job (lint, typecheck, test, build) must be green when
  their scope is touched.
- Never force-push (`--force`, `--force-with-lease`) to `origin/main` or to any
  branch another session may be using.
- Never merge `main` into a feature branch as a "fix" for conflicts when a
  rebase is possible; resolve conflicts explicitly and re-run verification.
- If `gh auth status` reports no logged-in host, or the push/PR/merge is
  rejected by permissions, halt at that step, leave the branch pushed, and
  report the exact command and error. Do not work around authentication.
- Leave unrelated modified or untracked files untouched; do not stash, reset,
  or clean them to make a merge easier.
