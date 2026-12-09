# Red Harness — Python port

This directory holds the Python implementation of the Red Harness execution and
trust boundary. It is a behaviour-preserving port of the Go SDK; the Go tree is
the reference until the port reaches parity and is removed.

## Layout

```text
red_harness/
  core.py            domain contracts, policy, validators, redaction, graph
  records.py         journal record vocabulary and payload codec
  events.py          audit event vocabulary and payload codec
  blackboard.py      Reason/Explore requests and strategies
  journal.py         canonical journal records, board projection, checkpoints
  store.py           SQLite event-sourced store (schema 6), replay and read model
  redaction.py       value redaction and sealing before hashing
  agent.py           runtime-neutral turn types and process contract
  result.py          RunResult projection
  runtime.py         clock, IDs, secrets, confined OS workspace
  env.py             .env loader
  config.py          strict run-config decoding and adapter registries
  report.py          Run report projection (Markdown/JSON)
  explain.py         fixed-taxonomy failure explanation
  backup.py          verified SQLite backup and workbench sidecar
  engine/            report parsing, turns, reason/explore, evidence, ports
  kernel/            Runner, single-writer journal, controller
  adapters/          Docker targets, Pi RPC runtime, external verifier
  v6/                v6 event/projection vocabulary
  cli/main.py        the `harness` command surface
```

## Trust invariants

The port keeps the Go invariants unchanged:

- model output is a proposal; success comes only from the exploration graph or
  a verifier verdict;
- `Artifact -> Observation -> Claim` provenance is mandatory;
- the engine loop is the only board writer and commits atomically;
- stale revisions and malformed reports fail closed;
- redaction targets registered secret values, never a value's shape;
- containers never receive the Docker socket and keep the hardened sandbox
  flags.

## Development

```bash
python3 -m pip install -e .
PYTHONPATH=. pytest tests -q
python3 -m red_harness version
python3 -m red_harness runs list --db .harness/harness.db
```

CLI surface:

```text
harness run --config run.yaml [--db path] [--json] [--resume run-id]
harness drill --scenario id [--db path]
harness runs list|show|events|logs|board|artifacts|report|explain|cancel
harness doctor [--db path]
harness backup --db path --out path [--manifest path] [--workbench dir]
harness version
```

The default database is `.harness/harness.db`. The single-writer flock is
`<db>.lock`, held for the process lifetime. `.env` is auto-loaded without
overriding values already in the environment and is gitignored.
