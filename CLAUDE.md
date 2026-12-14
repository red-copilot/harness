# CLAUDE.md

This file provides guidance when working in this repository.

## What this repository is

Red Harness is a Python SDK (package `red_harness`, at the repository root)
for an auditable Claim/Intent exploration kernel. It fixes one control path:
one Run, one logical Target, one planner plus N Executor slots, code-enforced
budgets and evidence boundaries, and success only from the exploration graph
(every goal `met` with a `proves` edge) or a `Verifier` verdict.

The Go implementation was removed after the Python port reached parity on the
kernel, storage and CLI surface. Do not reintroduce Go code. `AGENTS.md` is the
authoritative repository guide; keep the two files consistent. Its authority
order is: papers state a mechanism, first principles decide what enters the
architecture, the MVP prototype (`examples/mcl/prototype/`) is the direction,
layers are the structure, and a new responsibility does not land in a god file.

## Layout

```text
red_harness/
  core/          domain contracts by aggregate (state, graph, board, facts,
                 scope, policy, contracts, manifest, target, redact)
  records/       record vocabulary, payloads, codec, envelope
  events.py      audit event vocabulary
  blackboard.py  compatibility shim; contracts in core/blackboard.py
  journal/       canonical records, manifest/checkpoint, board projection
                 (projection.py holds Board; decoders.py holds the entity decoders)
  store/         SQLite event-sourced store (schema 6): schema, rows,
                 transactions, v5 (V5Store), projection
  redaction.py   value redaction and sealing before hashing
  agent.py       compatibility shim; contracts in core/agent.py
  runtime.py     clock, IDs, secrets, confined workspace
  config/        strict config decoding (decode, policy, target, agent,
                 loader, bindings, registry)
  report.py      Run report projection
  explain.py     failure taxonomy
  backup.py      verified SQLite backup
  engine/        turns, reason/explore, graph render, evidence, ports
  intentest/     fact-intent DAG, scheduler policy, retrieval (arXiv 2609.07344)
  kernel/        Runner, single-writer journal, controller
  adapters/      docker/ (cli, process, provisioners, egress),
                 pi/ (errors, config, rpc, session), verifier, naming
  cli/           harness command surface (main, parser, runs, admin, support)
tests/           pytest/unittest behavioural oracle
```

The HTTP control plane, workbench, v6 daemon, TSec and arena integration were
removed with the Go tree. There is no frontend in this repository.

## Commands

```bash
PYTHONPATH=. pytest tests -q
python3 -m compileall -q red_harness
PYTHONPATH=. python3 -m red_harness --help
```

Configs use `apiVersion: harness/v4`. Published `RunDescriptor` schema is 4;
the v5 journal SQLite schema is 6.

## Invariants to preserve

- Model output is a proposal. Success comes only from the graph or a verifier.
- An Intent's `from` sources must all be confirmed facts/findings; verified
  facts are immutable; the fact-intent graph stays acyclic. The retrieval
  layer's predictions are prompt context, never Intents or evidence.
- `Artifact -> Observation -> Claim` provenance is mandatory.
- The kernel loop is the only board writer; commits are atomic; stale board
  revisions and malformed reports fail closed.
- A configured verifier is a required negative check: rejection, error, panic
  or timeout fails the Run.
- Redaction targets registered secret values, never a value's shape; a
  recovered `flag{...}` must survive to the verifier.
- Containers never receive the Docker socket and keep read-only rootfs,
  `no-new-privileges`, capability dropping and resource limits.
- Keep target authorization separate from runtime binding.
- Do not add a second writable exploration path or Branch/Knowledge writes.

## Workflow

Follow `AGENTS.md`: selective staging, Conventional Commits with a scope,
push, PR against `main`, squash-merge with branch deletion only when CI is
green, and halt with the exact error if authentication or permissions fail.
