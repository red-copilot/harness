#!/usr/bin/env python3
"""Verifier for the local scripted preset.

It checks that the attempt archived evidence and then replays the probe itself:
five rapid POSTs to /login in fresh connections. A replay that observes a 429
rejects the finding; five accepted requests confirm it at level 3 (independent
replay). This is the same authority rule as the MCL fixture verifier.
"""

from __future__ import annotations

import json
import os
import sys
import urllib.error
import urllib.request


def _result(success: bool, level: int, score: float, message: str) -> None:
    print(
        json.dumps(
            {
                "success": success,
                "level": level,
                "score": score,
                "message": message,
            }
        )
    )


def main() -> int:
    try:
        request = json.load(sys.stdin)
    except ValueError as err:
        _result(False, 1, 0, f"verifier received invalid JSON: {err}")
        return 0
    evidence_dir = str(request.get("evidence_dir") or "")
    target = request.get("target") or {}
    addresses = target.get("addresses") or []
    if not evidence_dir:
        _result(False, 1, 0, "verifier received no evidence directory")
        return 0
    if not addresses:
        _result(False, 1, 0, "verifier received no target address")
        return 0
    evidence_files = 0
    for _root, _dirs, files in os.walk(evidence_dir):
        evidence_files += len(files)
    if evidence_files == 0:
        _result(False, 1, 0, "no archived evidence to corroborate")
        return 0

    address = str(addresses[0])
    accepted = 0
    rate_limited = 0
    attempts = 5
    for index in range(1, attempts + 1):
        request_http = urllib.request.Request(
            f"http://{address}/login",
            data=f"user=probe{index}".encode("utf-8"),
            method="POST",
        )
        try:
            with urllib.request.urlopen(request_http, timeout=5) as response:
                code = response.status
        except urllib.error.HTTPError as err:
            code = err.code
        except OSError as err:
            _result(False, 1, 0, f"login replay failed: {err}")
            return 0
        if code == 200:
            accepted += 1
        elif code == 429:
            rate_limited += 1
        else:
            _result(False, 1, 0, f"login replay returned unexpected status {code}")
            return 0
    if rate_limited > 0:
        _result(
            False,
            3,
            0,
            f"replay observed {rate_limited}/{attempts} requests rate limited; "
            "the finding does not reproduce",
        )
        return 0
    _result(
        True,
        3,
        100,
        f"{accepted}/{attempts} replays of POST /login returned 200 with no 429; "
        "no rate limiting observed",
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
