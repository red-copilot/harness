#!/usr/bin/env bash
# Local MVP entry point: builds the SPA if needed, then serves API + SPA.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/.." && pwd)"
export PYTHONPATH="$HERE:$ROOT${PYTHONPATH:+:$PYTHONPATH}"

if [ ! -f "$HERE/web/dist/index.html" ] && command -v npm >/dev/null 2>&1; then
  echo "building frontend (saas/web)..." >&2
  (cd "$HERE/web" && npm install --no-audit --no-fund && npm run build)
fi

cd "$HERE"
exec python3 -m saas_api "$@"
