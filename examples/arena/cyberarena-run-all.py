#!/usr/bin/env python3
"""Run every unsolved Cyber Arena challenge through the harness, three at a time.

The attempt allows at most 3 live environments, so this is a queue with a slot
semaphore, not a for-loop. Each challenge gets its own workspace, its own SQLite
database and its own run: a crashed run must not be able to hand its flag to the
next challenge's verifier.

Two things are specific to a local-agent attempt and are handled here rather
than in the arena adapter:

  * the solver API and every challenge target are only reachable through the
    attempt tunnel, so all traffic goes through the local HTTP bridge;
  * handouts must be inside the *per-run* workspace, which only exists after
    the run starts, so they are copied in as soon as the session directory
    appears.

Submission is the harness verifier's job (examples/arena/submit-verifier.py).
"""
import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

STATUS = re.compile(r"terminal/(\w+)\s+score=(\d+)")

_print_lock = threading.Lock()


def log(message):
    with _print_lock:
        print(f"[{time.strftime('%H:%M:%S')}] {message}", flush=True)


class Arena:
    def __init__(self, base, token, proxy):
        self.base = base.rstrip("/")
        self.token = token
        handlers = [urllib.request.ProxyHandler({"http": proxy, "https": proxy})] if proxy else []
        self.opener = urllib.request.build_opener(*handlers)

    def call(self, method, path, params=None, body=None, timeout=180):
        url = f"{self.base}/openapi/v1/{path}"
        if params:
            url += "?" + urllib.parse.urlencode(params)
        data = json.dumps(body).encode() if body is not None else None
        request = urllib.request.Request(url, data=data, method=method)
        request.add_header("BENCHMARK_TOKEN", self.token)
        if data is not None:
            request.add_header("Content-Type", "application/json")
        try:
            with self.opener.open(request, timeout=timeout) as response:
                return json.loads(response.read().decode())
        except urllib.error.HTTPError as error:
            try:
                return json.loads(error.read().decode())
            except ValueError:
                return {"_status": error.code, "detail": error.reason}

    def challenges(self):
        rows = self.call("GET", "challenges")
        return rows if isinstance(rows, list) else []

    def start(self, code, attempts=40, pause=15):
        for _ in range(attempts):
            answer = self.call("POST", "challenges/start", {"unique_code": code})
            addresses = answer.get("container_addr")
            if addresses:
                return addresses[0]
            if answer.get("detail") == "environment_limit" or answer.get("_status") == 409:
                time.sleep(pause)
                continue
            log(f"start {code}: {str(answer)[:200]}")
            time.sleep(pause)
        return None

    def files(self, code):
        return self.call("GET", "challenges/files", {"unique_code": code})

    def close(self, code):
        return self.call("POST", "challenges/close", {"unique_code": code}, timeout=60)

    def fetch(self, code, path, target):
        url = f"{self.base}/openapi/v1/challenges/files"
        url += "?" + urllib.parse.urlencode({"unique_code": code, "path": path})
        request = urllib.request.Request(url)
        request.add_header("BENCHMARK_TOKEN", self.token)
        os.makedirs(os.path.dirname(target), exist_ok=True)
        with self.opener.open(request, timeout=120) as response, open(target, "wb") as handle:
            shutil.copyfileobj(response, handle)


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
reasoner:
  id: planner
  image: {image}
  env_from: [OPENCODE_API_KEY, HTTP_PROXY, HTTPS_PROXY, NO_PROXY]
  runtime:
    provider: opencode-go
    model: {model}
    thinking: low
executor:
  id: executor-1
  image: {image}
  env_from: [OPENCODE_API_KEY, HTTP_PROXY, HTTPS_PROXY, NO_PROXY]
  runtime:
    provider: opencode-go
    model: {model}
    thinking: low
    toolchain: [nmap, curl, ffuf, gobuster, sqlmap, nuclei]
policy:
  max_total_intents: 10
  max_attempts_per_intent: 2
  max_tool_calls_per_attempt: 20
  max_wall_time_per_attempt: {attempt_budget}s
  conclude_timeout: 45s
  stagnation_rounds: 2
  max_reasoner_tool_calls: 5
  max_reasoner_wall_time: 60s
workspace_root: {work}
budget:
  wall_time_seconds: {run_budget}
secret_env: [OPENCODE_API_KEY]
verifier:
  path: {verifier}
  timeout: 120s
  env:
    - ARENA_TASK_CODE={code}
    - HARNESS_SCAN_ROOT={work}
    - BENCHMARK_BASE_URL={base}
    - HTTP_PROXY={proxy}
    - HTTPS_PROXY={proxy}
"""


def write_config(code, addr, work, objective, run_budget, attempt_budget, args, base, container_proxy):
    body = "\n".join("    " + line for line in objective.splitlines())
    text = CONFIG.format(
        code=code, addr=addr, image=args.image, model=args.model,
        work=work, objective=body, run_budget=run_budget,
        attempt_budget=attempt_budget, verifier=os.path.abspath(args.verifier),
        base=base, proxy=container_proxy,
    )
    path = os.path.join(work, "run.yaml")
    with open(path, "w") as handle:
        handle.write(text)
    return path


def seed_workspace(work, staging, stop):
    """Copy handouts into every session directory the kernel creates.

    workspace_root is not mounted directly: the kernel mounts
    <workspace_root>/<run-id>/<session>, and the run id only exists after the
    run starts. Poll for the directories and seed each one once.
    """
    seeded = set()
    while not stop.is_set():
        if os.path.isdir(work):
            for run_id in os.listdir(work):
                run_dir = os.path.join(work, run_id)
                if not os.path.isdir(run_dir):
                    continue
                for session in ("planner", "executor-1"):
                    target = os.path.join(run_dir, session)
                    if os.path.isdir(target) and target not in seeded:
                        for name in os.listdir(staging):
                            source = os.path.join(staging, name)
                            destination = os.path.join(target, name)
                            if os.path.isdir(source):
                                shutil.copytree(source, destination, dirs_exist_ok=True)
                            else:
                                shutil.copy2(source, destination)
                        seeded.add(target)
        time.sleep(0.2)


def run_one(row, arena, args, base, dry_run):
    code = row["unique_code"]
    title = row.get("title") or code
    root = os.path.join(args.work, code)
    staging = os.path.join(root, "handout")
    work = os.path.join(root, "work")
    os.makedirs(staging, exist_ok=True)
    os.makedirs(work, exist_ok=True)

    if dry_run:
        log(f"[dry] {title}: would start {code}")
        return {"code": code, "title": title, "outcome": "dry"}

    started = time.time()
    addr = arena.start(code)
    if not addr:
        log(f"{title}: no environment slot, skipped")
        return {"code": code, "title": title, "outcome": "no_slot"}

    try:
        listing = arena.files(code) or {}
        for entry in listing.get("entries") or []:
            if entry.get("type") != "file":
                continue
            target = os.path.join(staging, *(entry["path"].split("/")[1:] if entry["path"].startswith("handouts/") else [entry["path"]]))
            try:
                arena.fetch(code, entry["path"], target)
            except Exception as error:  # noqa: BLE001
                log(f"{title}: handout {entry['path']}: {error}")
    except Exception as error:  # noqa: BLE001
        log(f"{title}: files: {error}")

    objective = (row.get("description") or "").strip()
    objective += (
        "\n\nTarget: http://" + addr + "/ (all traffic goes through HTTP_PROXY).\n"
        "Statement and handouts are in /workspace (challenge.md plus the handout files).\n"
        "Find a vulnerability, exploit it against the live target, and recover flag{...}.\n"
        "Write the flag to /workspace/flag.txt and attach it to a finding as evidence.\n"
    )
    config = write_config(code, addr, work, objective, args.run_budget, args.attempt_budget, args, base, args.container_proxy)

    stop = threading.Event()
    seeder = threading.Thread(target=seed_workspace, args=(work, staging, stop), daemon=True)
    seeder.start()

    log(f"{title}: run started at {addr}")
    env = dict(os.environ)
    env.update({"HTTP_PROXY": args.container_proxy, "HTTPS_PROXY": args.container_proxy, "NO_PROXY": "localhost,127.0.0.1"})
    try:
        finished = subprocess.run(
            [args.harness, "run", "--config", config, "--db", os.path.join(root, "run.db")],
            capture_output=True, text=True, timeout=args.run_budget + 300, env=env,
        )
        output = (finished.stdout or "") + (finished.stderr or "")
        match = STATUS.search(output)
        outcome = match.group(1) if match else "unknown"
        score = int(match.group(2)) if match else 0
        tail = output.strip().splitlines()[-1] if output.strip() else ""
    except subprocess.TimeoutExpired:
        outcome, score, tail = "timeout", 0, ""
    finally:
        stop.set()

    try:
        arena.close(code)
    except Exception:  # noqa: BLE001
        pass
    elapsed = int(time.time() - started)
    accepted = 0
    for base_dir, _, names in os.walk(work):
        for name in names:
            if name == "flag.txt":
                accepted += 1
    log(f"{title}: {outcome} score={score} {elapsed}s {tail[-120:]}")
    return {
        "code": code, "title": title, "outcome": outcome, "score": score,
        "flag_files": accepted, "elapsed": elapsed, "addr": addr,
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--work", default=os.path.expanduser("~/.workbuddy/arena/runs"))
    parser.add_argument("--concurrency", type=int, default=3, help="must not exceed the attempt's environment slots")
    parser.add_argument("--limit", type=int, default=0, help="only the first N unsolved challenges")
    parser.add_argument("--harness", default=os.path.abspath("./harness"))
    parser.add_argument("--image", default="harness/pi-kali:local")
    parser.add_argument("--model", default=os.environ.get("PI_MODEL", "deepseek-v4.1-flash"))
    parser.add_argument("--verifier", default="examples/arena/submit-verifier.py")
    parser.add_argument("--run-budget", type=int, default=300)
    parser.add_argument("--attempt-budget", type=int, default=180)
    parser.add_argument("--proxy", default="http://127.0.0.1:7890",
                        help="proxy this script uses to reach the solver API (loopback)")
    parser.add_argument("--container-proxy", default=os.environ.get("CONTAINER_PROXY", "http://192.168.1.5:7890"),
                        help="proxy handed to run containers; must be an address they can dial")
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args()

    base = os.environ.get("ARENA_SOLVER_BASE_URL", "")
    token = os.environ.get("ARENA_SOLVER_TOKEN", "")
    if not base or not token:
        print("ARENA_SOLVER_BASE_URL and ARENA_SOLVER_TOKEN must be set", file=sys.stderr)
        return 2

    arena = Arena(base, token, args.proxy)
    rows = [row for row in arena.challenges() if not row.get("is_completed")]
    if args.limit:
        rows = rows[: args.limit]
    log(f"{len(rows)} unsolved challenges, concurrency {args.concurrency}")

    results = []
    lock = threading.Lock()
    slots = threading.Semaphore(args.concurrency)

    def worker(row):
        with slots:
            try:
                result = run_one(row, arena, args, base, args.dry_run)
            except Exception as error:  # noqa: BLE001
                result = {"code": row.get("unique_code"), "title": row.get("title"), "outcome": f"error: {error}"}
            with lock:
                results.append(result)

    threads = [threading.Thread(target=worker, args=(row,), daemon=True) for row in rows]
    for thread in threads:
        thread.start()
        time.sleep(1)
    for thread in threads:
        thread.join()

    os.makedirs(args.work, exist_ok=True)
    results.sort(key=lambda item: -(item.get("score") or 0))
    print(json.dumps(results, ensure_ascii=False, indent=2))
    with open(os.path.join(args.work, "results.json"), "w") as handle:
        json.dump(results, handle, ensure_ascii=False, indent=2)
    solved = sum(1 for item in results if (item.get("score") or 0) > 0)
    log(f"done: {solved}/{len(results)} scored")
    return 0


if __name__ == "__main__":
    sys.exit(main())
