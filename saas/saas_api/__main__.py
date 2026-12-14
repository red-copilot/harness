"""Run the SaaS API with uvicorn: ``python -m saas_api`` from ``saas/``."""

from __future__ import annotations

import os
import sys


def main() -> int:
    try:
        import uvicorn
    except ImportError:
        print(
            "error: uvicorn is not installed; run "
            "'pip install -r saas/requirements.txt'",
            file=sys.stderr,
        )
        return 1
    host = os.environ.get("HARNESS_SAAS_HOST", "127.0.0.1")
    port = int(os.environ.get("HARNESS_SAAS_PORT", "8000"))
    uvicorn.run(
        "saas_api.app:create_app",
        factory=True,
        host=host,
        port=port,
        log_level=os.environ.get("HARNESS_SAAS_LOG_LEVEL", "info"),
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
