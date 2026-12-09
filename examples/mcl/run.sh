#!/usr/bin/env bash
# MCL closed loop. No model, no Docker, no Go.
#
#   ./examples/mcl/run.sh
#   ./examples/mcl/run.sh --check
#
# Both forms run the same loop: the real kernel, store, scope gate and
# verifier, with the two agent sessions scripted. --check is accepted so
# older instructions still invoke that loop. A model is not involved,
# because this fixture proves the chain, not a model.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
cd "$root"

if [ "${1:-}" = "--check" ]; then
	shift
fi

export PYTHONPATH="$root${PYTHONPATH:+:$PYTHONPATH}"
exec python3 examples/mcl/prototype/script.py "$@"
