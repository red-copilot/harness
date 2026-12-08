#!/usr/bin/env bash
# End-to-end v6 product demo: init, serve, dispatch, complete, verify, reopen, export.
set -euo pipefail

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
ROOT_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/../.." && pwd)
TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/red-harness-v6-demo.XXXXXX")
BIN_DIR="$TMP_DIR/bin"
TOKEN_FILE="$TMP_DIR/tokens.json"
ADMIN_TOKEN_FILE="$TMP_DIR/admin-tokens.json"
CONSUMER_TOKEN_FILE="$TMP_DIR/consumer-tokens.json"
DISPATCH_TOKEN_FILE="$TMP_DIR/dispatch-tokens.json"
DB_FILE="$TMP_DIR/platform-v6.db"
SERVER_LOG="$TMP_DIR/harnessd.log"
SERVER_PID=""

cleanup() {
  status=$?
  trap - EXIT INT TERM
  if [[ -n "$SERVER_PID" ]] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  if [[ $status -ne 0 && -f "$SERVER_LOG" ]]; then
    echo "--- harnessd log ---" >&2
    tail -n 40 "$SERVER_LOG" >&2 || true
    echo "--------------------" >&2
  fi
  rm -rf -- "$TMP_DIR"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

need_command() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "error: required command not found: $1" >&2
    exit 1
  fi
}

json_field() {
  local file=$1
  local field=$2
  python3 - "$file" "$field" <<'PY'
import json
import sys
with open(sys.argv[1], "r", encoding="utf-8") as handle:
    value = json.load(handle)
field = sys.argv[2]
if field not in value:
    raise SystemExit(f"missing JSON field: {field}")
print(value[field])
PY
}

finding_id() {
  local file=$1
  python3 - "$file" <<'PY'
import json
import sys
with open(sys.argv[1], "r", encoding="utf-8") as handle:
    facts = json.load(handle)
for fact in facts:
    if fact.get("kind") == "finding":
        print(fact["id"])
        raise SystemExit(0)
PY
}

health_ready() {
  python3 - "$SERVER_URL/healthz" <<'PY' >/dev/null 2>&1
import sys
import urllib.request
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
with opener.open(sys.argv[1], timeout=1) as response:
    if response.status != 200:
        raise SystemExit(1)
PY
}

choose_port() {
  python3 - <<'PY'
import socket
with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
    sock.bind(("127.0.0.1", 0))
    print(sock.getsockname()[1])
PY
}

need_command go
need_command python3

if [[ -n "${HARNESS_DEMO_PORT:-}" ]]; then
  PORT=$HARNESS_DEMO_PORT
  if ! [[ "$PORT" =~ ^[0-9]+$ ]]; then
    echo "error: HARNESS_DEMO_PORT must be an integer between 1 and 65535" >&2
    exit 1
  fi
  PORT=$((10#$PORT))
  if (( PORT < 1 || PORT > 65535 )); then
    echo "error: HARNESS_DEMO_PORT must be an integer between 1 and 65535" >&2
    exit 1
  fi
else
  PORT=$(choose_port) || {
    echo "error: could not choose a free loopback port" >&2
    exit 1
  }
fi
ADDR="127.0.0.1:$PORT"
SERVER_URL="http://$ADDR"

echo "==> Building harnessd, harnessctl, and harness-worker"
mkdir -p "$BIN_DIR"
(
  cd "$ROOT_DIR"
  CGO_ENABLED=0 go build -trimpath -o "$BIN_DIR/harnessd" ./cmd/harnessd
  CGO_ENABLED=0 go build -trimpath -o "$BIN_DIR/harnessctl" ./cmd/harnessctl
  CGO_ENABLED=0 go build -trimpath -o "$BIN_DIR/harness-worker" ./cmd/harness-worker
)

echo "==> Initializing tokens and starting harnessd on $ADDR"
"$BIN_DIR/harnessctl" init --token-file "$TOKEN_FILE" --db "$DB_FILE" --addr "$ADDR" >/dev/null
python3 - "$TOKEN_FILE" "$ADMIN_TOKEN_FILE" "$CONSUMER_TOKEN_FILE" "$DISPATCH_TOKEN_FILE" <<'PY'
import json
import os
import sys
source, admin_path, consumer_path, dispatch_path = sys.argv[1:]
with open(source, "r", encoding="utf-8") as handle:
    document = json.load(handle)
by_role = {}
for token in document["tokens"]:
    by_role.setdefault(token["role"], []).append(token)
for path, roles in (
    (admin_path, ("admin",)),
    (consumer_path, ("consumer",)),
    (dispatch_path, ("admin", "planner", "worker")),
):
    selected = [token for role in roles for token in by_role.get(role, [])]
    if len(selected) != len(roles):
        raise SystemExit(f"init did not create required roles for {path}: {roles}")
    with open(path, "w", encoding="utf-8") as handle:
        json.dump({"tokens": selected}, handle, indent=2)
        handle.write("\n")
    os.chmod(path, 0o600)
PY

"$BIN_DIR/harnessd" \
  --db "$DB_FILE" \
  --addr "$ADDR" \
  --token-file "$TOKEN_FILE" \
  --web "" \
  >"$SERVER_LOG" 2>&1 &
SERVER_PID=$!

STARTED=false
for ((attempt = 0; attempt < 100; attempt++)); do
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    break
  fi
  if health_ready; then
    STARTED=true
    break
  fi
  sleep 0.1
done
if [[ "$STARTED" != true ]]; then
  echo "error: harnessd failed to become healthy on $ADDR; port $PORT may already be in use" >&2
  exit 1
fi
echo "    healthz: $SERVER_URL/healthz"

ADMIN_CTL=("$BIN_DIR/harnessctl" --server "$SERVER_URL" --token-file "$ADMIN_TOKEN_FILE" --json)
CONSUMER_CTL=("$BIN_DIR/harnessctl" --server "$SERVER_URL" --token-file "$CONSUMER_TOKEN_FILE" --json)
DISPATCH_CTL=("$BIN_DIR/harnessctl" --server "$SERVER_URL" --token-file "$DISPATCH_TOKEN_FILE" --json)

echo "==> Creating pentest project"
"${ADMIN_CTL[@]}" project create \
  --origin "authorized local v6 demo" \
  --goal "produce a reviewable finding for the authorized target" \
  --target-id demo-target \
  --target-description "synthetic local target; no network access" \
  >"$TMP_DIR/create.json"
PROJECT_ID=$(json_field "$TMP_DIR/create.json" project_id)
echo "    project: $PROJECT_ID"

WORKER_COMMAND="$BIN_DIR/harness-worker --mode demo"
FINDING_ID=""
for ((pass = 1; pass <= 12; pass++)); do
  echo "==> Dispatch pass $pass"
  if ! "${DISPATCH_CTL[@]}" dispatch \
    --once \
    --worker-command "$WORKER_COMMAND" \
    --worker-capability reason \
    --worker-capability pentest \
    --project "$PROJECT_ID" \
    >"$TMP_DIR/dispatch-$pass.out" \
    2>"$TMP_DIR/dispatch-$pass.err"; then
    echo "error: dispatch pass $pass failed" >&2
    cat "$TMP_DIR/dispatch-$pass.err" >&2 || true
    exit 1
  fi
  "${ADMIN_CTL[@]}" project facts --project "$PROJECT_ID" >"$TMP_DIR/facts.json"
  FINDING_ID=$(finding_id "$TMP_DIR/facts.json")
  if [[ -n "$FINDING_ID" ]]; then
    echo "    finding: $FINDING_ID"
    break
  fi
done
if [[ -z "$FINDING_ID" ]]; then
  echo "error: no finding fact appeared after 12 dispatch passes" >&2
  exit 1
fi

"${ADMIN_CTL[@]}" project show --project "$PROJECT_ID" >"$TMP_DIR/show.json"
REVISION=$(json_field "$TMP_DIR/show.json" revision)

echo "==> Completing project as consumer"
"${CONSUMER_CTL[@]}" project complete \
  --project "$PROJECT_ID" \
  --cited-fact "$FINDING_ID" \
  --reason "demo consumer accepted the worker finding" \
  --command-id demo-complete \
  --expected-revision "$REVISION" \
  >"$TMP_DIR/complete.json"
REVISION=$(json_field "$TMP_DIR/complete.json" revision)

echo "==> Verifying immutable event chain"
"${CONSUMER_CTL[@]}" project verify --project "$PROJECT_ID" >"$TMP_DIR/verify.json"
python3 - "$TMP_DIR/verify.json" <<'PY'
import json
import sys
with open(sys.argv[1], "r", encoding="utf-8") as handle:
    result = json.load(handle)
if not result.get("valid"):
    raise SystemExit("project verification did not report valid=true")
print(f"    verified revision {result.get('revision')} at {result.get('head_hash', '')}")
PY

echo "==> Reopening project as consumer"
"${CONSUMER_CTL[@]}" project reopen \
  --project "$PROJECT_ID" \
  --feedback "demo correction keeps the original completion in history" \
  --reason "demonstrate append-only correction" \
  --command-id demo-reopen \
  --expected-revision "$REVISION" \
  >"$TMP_DIR/reopen.json"

echo "==> Exporting project"
"${CONSUMER_CTL[@]}" project export --project "$PROJECT_ID" --format json >"$TMP_DIR/export.json"
python3 - "$TMP_DIR/export.json" <<'PY'
import json
import sys
with open(sys.argv[1], "r", encoding="utf-8") as handle:
    export = json.load(handle)
project = export["project"]
print(f"    status={project['status']} reopen_count={project['reopen_count']} facts={len(export['facts'])} events_head={export['head_seq']}")
PY

echo "==> Demo complete: finding persisted, completion verified, reopen preserved history, export succeeded"
