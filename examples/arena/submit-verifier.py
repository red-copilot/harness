#!/usr/bin/env python3
"""Submit flag-shaped strings from the run workspace to the arena.

This is a stopgap, and it exists to expose a design gap: the kernel's verifier
is a local command while the score lives behind an arena API. Until the arena
is wired in as a verifier authority, the bridge has to live outside the kernel.

Contract: read the VerifyRequest JSON on stdin, print a Verdict JSON on stdout,
exit non-zero only when the bridge itself is broken.
"""

import glob
import json
import os
import re
import sys
import urllib.error
import urllib.request

FLAG = re.compile(r"(?i)\bflag\{[^}\s]{1,200}\}")
MAX_CANDIDATES = 8


def placeholder(flag):
    """True for a shape that describes the format instead of matching it.

    Objectives and prompts contain ``flag{...}``/``FLAG{...}``, and an agent
    that echoes the objective into a report must not turn that text into a
    submission (f2-01 did exactly that). A real flag carries entropy: it is
    longer and mixes character classes or embeds a UUID.
    """
    body = flag[flag.index("{") + 1 : -1]
    if not body:
        return True
    if set(body) <= set(".xX*_ -<>=#"):
        return True
    if body.lower() in ("flag", "your_flag", "here", "redacted", "example"):
        return True
    if len(body) < 8 and not any(ch.isdigit() for ch in body):
        return True
    return False


def scan(roots):
    seen = []
    for root in roots:
        if not root or not os.path.exists(root):
            continue
        for path in glob.iglob(os.path.join(root, "**", "*"), recursive=True):
            if not os.path.isfile(path) or os.path.getsize(path) > 4 << 20:
                continue
            try:
                with open(path, "rb") as handle:
                    text = handle.read().decode("utf-8", "ignore")
            except OSError:
                continue
            for match in FLAG.findall(text):
                if match not in seen and not placeholder(match):
                    seen.append(match)
    return seen[:MAX_CANDIDATES]


def submit(base, token, code, flag):
    body = json.dumps({"unique_code": code, "flag": flag}).encode()
    request = urllib.request.Request(
        f"{base.rstrip('/')}/openapi/v1/challenges/submit",
        data=body,
        headers={"BENCHMARK_TOKEN": token, "Content-Type": "application/json"},
        method="POST",
    )
    with urllib.request.urlopen(request, timeout=20) as response:
        return json.loads(response.read().decode())


def main():
    payload = json.load(sys.stdin)
    task_id = os.environ.get("ARENA_TASK_CODE") or payload.get("task", {}).get("id", "")
    roots = [payload.get("evidence_dir", "")]
    root = os.environ.get("HARNESS_SCAN_ROOT")
    if root:
        roots.extend(glob.glob(os.path.join(root, "*", "executor-*")))
        roots.extend(glob.glob(os.path.join(root, "*", "planner")))
    candidates = scan(roots)
    if not candidates:
        print(json.dumps({
            "authority": "verifier",
            "success": False,
            "level": 0,
            "message": f"no flag-shaped string found in {len(roots)} workspace roots",
        }))
        return

    base = os.environ.get("BENCHMARK_BASE_URL", "")
    token = os.environ.get("BENCHMARK_TOKEN", "")
    if not base or not token:
        print(json.dumps({
            "authority": "verifier",
            "success": False,
            "level": 0,
            "message": "arena bridge is missing BENCHMARK_BASE_URL or BENCHMARK_TOKEN",
        }))
        return

    accepted = 0
    awarded = 0.0
    total = 0
    for flag in candidates:
        try:
            answer = submit(base, token, task_id, flag)
        except (urllib.error.URLError, TimeoutError, ValueError) as error:
            print(json.dumps({
                "authority": "verifier",
                "success": False,
                "level": 0,
                "message": f"submit failed: {type(error).__name__}",
            }))
            return
        total = int(answer.get("total_flag_count") or total or 0)
        if answer.get("correct"):
            accepted += 1
            awarded += float(answer.get("awarded") or 0)

    if accepted:
        # Multi-flag tasks are common: submit every candidate before judging so
        # one accepted flag does not hide the next one.
        # Complete is what lets the kernel keep working a multi-flag task
        # instead of closing on the first accepted artefact.
        complete = total > 0 and accepted >= total
        print(json.dumps({
            "authority": "verifier",
            "success": True,
            "level": 3,
            "score": awarded,
            "complete": complete,
            "progress": f"{accepted}/{total or accepted}",
            "message": f"arena accepted {accepted} of {len(candidates)} candidate(s), awarded={awarded:g}",
        }))
        return

    print(json.dumps({
        "authority": "verifier",
        "success": False,
        "level": 0,
        "message": f"submitted {len(candidates)} candidate(s); arena rejected all",
    }))


if __name__ == "__main__":
    main()
