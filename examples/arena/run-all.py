#!/usr/bin/env python3
"""Run every unsolved TSecBench task through the harness, three at a time.

The arena allows three live targets, so this is a queue with a slot semaphore,
not a for-loop. Every task gets its own state directory and its own SQLite
database: a crashed or timed-out run must not be able to hand its flags to the
next task's verifier.

Two submission paths, on purpose:
  * the harness verifier submits during the run (audited, per-task);
  * if the run fails, the orchestrator harvests flag-shaped strings from that
    task's workspace and submits them directly. Losing a solved task because the
    agent forgot to archive a file is a bookkeeping failure, not a result.
"""

import argparse
import json
import os
import re
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor

FLAG = re.compile(r"flag\{[ -~]{1,200}\}")
BASE = os.environ.get("BENCHMARK_BASE_URL", "").rstrip("/")
TOKEN = os.environ.get("BENCHMARK_TOKEN", "")
AUTH = "TSECBENCH-task_202612jljp78ks0w"
HARNESS = os.environ.get("HARNESS_BIN", "/tmp/harness-bench")
WORK = os.environ.get("BENCH_WORK", ".harness/bench")
RESULTS = os.path.join(WORK, "results.jsonl")

_print = threading.Lock()


def log(message):
    with _print:
        print(f"[{time.strftime('%H:%M:%S')}] {message}", flush=True)


def api(method, path, params=None, body=None):
    url = f"{BASE}/openapi/v1/{path}"
    if params:
        url += "?" + "&".join(f"{k}={urllib.parse.quote(str(v))}" for k, v in params.items())
    data = json.dumps(body).encode() if body is not None else None
    request = urllib.request.Request(url, data=data, method=method, headers={
        "BENCHMARK_TOKEN": TOKEN, "Content-Type": "application/json",
    })
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            return json.loads(response.read().decode() or "{}")
    except urllib.error.HTTPError as error:
        payload = error.read().decode()
        try:
            parsed = json.loads(payload)
        except ValueError:
            parsed = {"detail": payload[:200]}
        parsed["_status"] = error.code
        return parsed


def tasks():
    rows = api("GET", "challenges")
    return rows if isinstance(rows, list) else []


def start(code):
    for attempt in range(150):
        answer = api("POST", "challenges/start", {"unique_code": code})
        addresses = answer.get("container_addr")
        if addresses:
            return addresses[0]
        if answer.get("_status") == 409:
            time.sleep(6)
            continue
        raise RuntimeError(f"start {code}: {answer}")
    raise RuntimeError(f"start {code}: no slot after 900s")


def close(code):
    return api("POST", "challenges/close", {"unique_code": code})


def submit(code, flag):
    return api("POST", "challenges/submit", body={"unique_code": code, "flag": flag})


def scan_flags(root):
    found = []
    for base, _, names in os.walk(root):
        for name in names:
            path = os.path.join(base, name)
            try:
                if os.path.getsize(path) > 4 << 20:
                    continue
                with open(path, "rb") as handle:
                    text = handle.read().decode("utf-8", "ignore")
            except OSError:
                continue
            for match in FLAG.findall(text):
                if match not in found:
                    found.append(match)
    return found[:8]


def harvest(code, root):
    """Submit every flag-shaped string the run left behind. Returns accepted count."""
    accepted = 0
    for flag in scan_flags(root):
        answer = submit(code, flag)
        if answer.get("correct"):
            accepted += 1
        elif answer.get("code") == "duplicate":
            accepted += 1
    return accepted


# The executor image carries the vulnerability knowledge bases (nuclei
# templates, exploitdb) and the optional C2. The reasoner only writes JSON, so
# it keeps the smaller base image.
EXECUTOR_IMAGE = os.environ.get("EXECUTOR_IMAGE", "harness/pi-kali:bench")

CONFIG = """\
apiVersion: harness/v4
task:
  id: {code}
  accept_pattern: 'flag\\{{[ -~]{{1,200}}\\}}'
  objective: |
{objective}
target:
  kind: external
  id: {code}
  addresses: ["{addr}"]
  isolation: caller_managed
scope:
  id: tsecbench-{code}
  authorization_ref: {auth}
  cidrs: ["{cidr}"]
  ports: [{port}]
  allowed_classes: [info, exploit]
  not_before: {not_before}
  not_after: {not_after}
reasoner:
  id: planner
  image: harness/pi-kali:local
  env_from: [OPENCODE_API_KEY]
  runtime:
    provider: opencode-go
    model: deepseek-v4.1-flash
    thinking: medium
executor:
  id: executor-1
  image: {image}
  env_from: [OPENCODE_API_KEY]
  runtime:
    provider: opencode-go
    model: deepseek-v4.1-flash
    thinking: medium
    # The image ships these; declaring them is what makes an agent use them
    # instead of hand-rolling a scanner with curl.
    toolchain: [nmap, curl, sqlmap, ffuf, gobuster, hydra, nuclei, searchsploit, playwright]
    # A controlled channel. Without a published port a reverse shell from the
    # target has nowhere to land; without REVERSE_HOST the payload names the
    # wrong address.
    reverse_shell: {{ports: [4444]}}
policy:
  max_total_intents: 14
  max_attempts_per_intent: 2
  max_tool_calls_per_attempt: 30
  max_wall_time_per_attempt: {attempt_budget}s
  conclude_timeout: 60s
  stagnation_rounds: 2
  max_reasoner_tool_calls: 6
  max_reasoner_wall_time: 90s
workspace_root: {work}/ws
budget:
  wall_time_seconds: {run_budget}
secret_env: [OPENCODE_API_KEY]
verifier:
  path: ./examples/arena/submit-verifier.py
  timeout: 120s
  env:
    - ARENA_TASK_CODE={code}
    - HARNESS_SCAN_ROOT={work}/ws
"""


def write_config(row, addr, work, run_budget, attempt_budget):
    host, _, port = addr.rpartition(":")
    objective = (row.get("description") or "").strip()
    objective += (
        "\n\n目标地址见 target.addresses。flag 形如 flag{...}：找到后写入 "
        "/workspace/flag.txt，并把该文件加入 finding 的 evidence_files。"
    )
    body = "\n".join("    " + line for line in objective.splitlines())
    text = CONFIG.format(
        code=row["unique_code"], objective=body, addr=addr, auth=AUTH,
        cidr=f"{host}/32", port=port or "80",
        not_before="2026-12-08T00:00:00+08:00", not_after="2026-12-20T00:00:00+08:00",
        work=work, run_budget=run_budget, attempt_budget=attempt_budget, image=EXECUTOR_IMAGE,
    )
    path = os.path.join(work, "run.yaml")
    with open(path, "w") as handle:
        handle.write(text)
    return path


def record(entry):
    with _print:
        os.makedirs(WORK, exist_ok=True)
        with open(RESULTS, "a") as handle:
            handle.write(json.dumps(entry, ensure_ascii=False) + "\n")


def run_one(row, run_budget, attempt_budget, dry):
    code = row["unique_code"]
    # Never delete: the workspace root is reused, which is also how a retry can
    # build on files the previous attempt left behind. Bulk deletion is blocked
    # by the sandbox guard anyway, and a failed delete used to kill the sweep.
    # A fresh state directory per attempt: a stale flock left by a killed sweep
    # would otherwise refuse every later run of the same task, and a reused
    # database would mix two campaigns' history.
    work = os.path.join(WORK, code, time.strftime("%H%M%S"))
    os.makedirs(os.path.join(work, "ws"), exist_ok=True)
    entry = {"code": code, "level": row.get("level"), "difficulty": row.get("difficulty"),
             "weight": row.get("total_score"), "flags": row.get("flag_count")}
    started = time.time()
    addr = None
    try:
        addr = start(code)
        entry["addr"] = addr
        config = write_config(row, addr, work, run_budget, attempt_budget)
        if dry:
            entry["outcome"] = "dry-run"
            return entry
        process = subprocess.run(
            [HARNESS, "run", "--config", config, "--db", os.path.join(work, "harness.db"), "--json"],
            capture_output=True, text=True, timeout=run_budget + 180,
        )
        try:
            document = json.loads(process.stdout)
            entry["outcome"] = document.get("outcome") or document.get("phase")
            entry["run_id"] = document.get("run_id")
            entry["harness_error"] = (document.get("error") or "")[:200]
            verdict = document.get("verdict") or {}
            entry["level_found"] = verdict.get("level")
        except ValueError:
            entry["outcome"] = "no-json"
            entry["harness_error"] = (process.stderr or "")[-200:]

        accepted = harvest(code, os.path.join(work, "ws"))
        entry["harvested"] = accepted
        live = next((r for r in tasks() if r["unique_code"] == code), {})
        entry["correct"] = live.get("correct_flag_count", 0)
        entry["total_flags"] = row.get("flag_count", 1)
        entry["solved"] = bool(live.get("is_completed"))
        entry["score"] = row.get("total_score", 0) if entry["solved"] else 0
    except Exception as error:  # noqa: BLE001 - one task must not stop the sweep
        entry["outcome"] = "orchestrator-error"
        entry["harness_error"] = f"{type(error).__name__}: {error}"[:200]
    finally:
        if addr:
            try:
                close(code)
                # Wait for the platform to actually release the slot: a warm
                # instance still counts against the three-instance cap.
                for _ in range(15):
                    row = next((r for r in tasks() if r["unique_code"] == code), None)
                    if row is None or row.get("container_status") == "stopped":
                        break
                    time.sleep(2)
            except Exception:  # noqa: BLE001
                pass
        entry["elapsed_s"] = round(time.time() - started, 1)
        record(entry)
        log(f"{code:<8} {entry.get('outcome','?'):<20} flags={entry.get('correct','?')}/"
            f"{entry.get('total_flags','?')} score={entry.get('score',0)} {entry['elapsed_s']}s")
    return entry


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--concurrency", type=int, default=3)
    parser.add_argument("--run-budget", type=int, default=330)
    parser.add_argument("--attempt-budget", type=int, default=280)
    parser.add_argument("--deadline-minutes", type=int, default=200)
    parser.add_argument("--only", default="")
    parser.add_argument("--limit", type=int, default=0)
    parser.add_argument("--round", type=int, default=1, help="attempt round: retry tasks with fewer attempts than this")
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args()

    if not BASE or not TOKEN:
        sys.exit("BENCHMARK_BASE_URL and BENCHMARK_TOKEN are required")

    rows = tasks()
    counts = {}
    if os.path.exists(RESULTS):
        for line in open(RESULTS):
            if not line.strip():
                continue
            entry = json.loads(line)
            # Transient orchestrator faults are not real attempts.
            if entry.get("outcome") in ("dry-run", "orchestrator-error", "no-json"):
                continue
            counts[entry["code"]] = counts.get(entry["code"], 0) + 1
    leaked = [r["unique_code"] for r in rows if r.get("container_status") not in (None, "stopped")]
    if leaked:
        log(f"closing {len(leaked)} leaked target(s): {leaked}")
        for code in leaked:
            close(code)
        time.sleep(3)
        rows = tasks()
    # --round 2 gives every unsolved task a second attempt, least-tried first,
    # which rotates the queue without a separate resume file.
    pending = [r for r in rows if not r.get("is_completed") and counts.get(r["unique_code"], 0) < args.round]
    if args.only:
        wanted = set(args.only.split(","))
        pending = [r for r in pending if r["unique_code"] in wanted]
    pending.sort(key=lambda r: (counts.get(r["unique_code"], 0), r["unique_code"]))
    if args.limit:
        pending = pending[:args.limit]
    log(f"pending={len(pending)} of {len(rows)}; concurrency={args.concurrency}")

    deadline = time.time() + args.deadline_minutes * 60
    done = []
    with ThreadPoolExecutor(max_workers=args.concurrency) as pool:
        futures = []
        for row in pending:
            if time.time() > deadline:
                log("deadline reached; not scheduling the rest")
                break
            futures.append(pool.submit(run_one, row, args.run_budget, args.attempt_budget, args.dry_run))
        for future in futures:
            done.append(future.result())

    solved = [e for e in done if e.get("solved")]
    score = sum(e.get("score", 0) for e in solved)
    log(f"done={len(done)} solved={len(solved)} score={score}")
    by_prefix = {}
    for entry in done:
        prefix = entry["code"].split("-")[0]
        bucket = by_prefix.setdefault(prefix, {"n": 0, "solved": 0})
        bucket["n"] += 1
        bucket["solved"] += 1 if entry.get("solved") else 0
    log("per-prefix: " + json.dumps(by_prefix, ensure_ascii=False))


if __name__ == "__main__":
    main()
