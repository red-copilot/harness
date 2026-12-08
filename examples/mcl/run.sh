#!/usr/bin/env bash
# MCL fixture driver.
#
#   ./examples/mcl/run.sh --check   static + verifier check, no model, no docker
#   ./examples/mcl/run.sh           full closed loop (needs docker and a model key)
#
# The --check mode is the part that must pass on any machine: it proves the
# fixture config parses, the authorization envelope covers the target, the
# service answers, and the verifier replays and reports a level. It deliberately
# does not need a model, because the closed loop's correctness is not the model's
# correctness.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
port=18080
address="127.0.0.1:$port"
app_log=$(mktemp)
cleanup() {
	if [ -n "${app_pid:-}" ] && kill -0 "$app_pid" 2>/dev/null; then
		kill "$app_pid" 2>/dev/null || true
		wait "$app_pid" 2>/dev/null || true
	fi
	rm -f "$app_log"
}
trap cleanup EXIT

cd "$root"

echo "==> starting fixture app on $address"
MCL_ADDR="$address" go run ./examples/mcl/app >"$app_log" 2>&1 &
app_pid=$!
ready=0
for _ in $(seq 1 60); do
	if curl -fsS --max-time 1 "http://$address/healthz" >/dev/null 2>&1; then
		ready=1
		break
	fi
	sleep 0.25
done
if [ "$ready" != "1" ]; then
	echo "fixture app did not become healthy; log:" >&2
	cat "$app_log" >&2
	exit 1
fi

evidence=$(mktemp -d)
printf 'POST /login returned 200 five times with no delay\n' >"$evidence/probe.txt"

echo "==> verifier replay"
payload=$(printf '{"run_id":"check","target":{"target_id":"mcl-local","addresses":["%s"]},"evidence_dir":"%s","claims":[]}' "$address" "$evidence")
verdict=$(printf '%s' "$payload" | ./examples/mcl/verify.sh)
rm -rf "$evidence"
echo "    $verdict"
case "$verdict" in
*'"success":true'*) ;;
*)
	echo "verifier rejected the fixture; the fixture is broken, not the agent" >&2
	exit 1
	;;
esac
case "$verdict" in
*'"level":3'*) ;;
*)
	echo "verifier did not report an independent replay level" >&2
	exit 1
	;;
esac

echo "==> config and fixture contract"
go test ./internal/cli -run TestMCLFixture -count=1

if [ "${1:-}" = "--check" ]; then
	echo "==> check passed: config, scope, service and verifier agree"
	exit 0
fi

if ! command -v docker >/dev/null 2>&1; then
	echo "docker is required for a full run (agent sessions run in containers)" >&2
	exit 1
fi
if [ -z "${OPENCODE_API_KEY:-}" ] && [ ! -f .env ]; then
	echo "OPENCODE_API_KEY (or a .env file) is required for a full run" >&2
	exit 1
fi

echo "==> full run"
rm -f /tmp/mcl.db
go run ./cmd/harness run --config examples/mcl/mcl.yaml --db /tmp/mcl.db --json | tee /tmp/mcl-result.json

echo "==> report"
run_id=$(sed -n 's/.*"run_id":"\([^"]*\)".*/\1/p' /tmp/mcl-result.json | head -1)
if [ -n "$run_id" ]; then
	go run ./cmd/harness runs report --db /tmp/mcl.db --id "$run_id"
fi
