#!/usr/bin/env python3
"""TSecBench 分阶段评估驱动（本地模式）。

只做三件事：平台 I/O、计时、记录。求解交给外部命令，驱动不读题面语义、不注入提示、
不按难度挑题，因此换一个 solver 就能重跑同一套阶段，评估结论可跨版本比较。

用法：
    export BENCHMARK_BASE_URL=https://tsecbench.zc.tencent.com
    export BENCHMARK_TOKEN=...
    export SOLVER_CMD="pi --print -- < /dev/null"   # 任意可执行，会收到题目描述作为最后参数
    python3 driver.py --stage s2 --list ch.json --out runs/s2
    python3 driver.py --stage s2 --dry-run          # 只挑题，不启动靶场

阶段：
    s0  1 题，验证 start→addr→submit 全链路（固定挑 c 层最易的一题，见 select）
    s1  3 题，校准 time-to-first-signal 与默认时限
    s2  12 题，跨层分层抽样，固定策略，**不允许迭代**
    s3  全量 63 题，6 小时，3 slot
    s4  复跑 s2 同一批题，测方差（pass@k / 稳定性）

反特调约束（写进代码，不靠自觉）：
    - 选题由 (stage, seed) 决定并落盘为 tasklist.json，事后不可替换。
    - 传给 solver 的只有 description 与 container_addr，不含 difficulty / score / level。
    - 驱动不实现任何按题面分支的逻辑；如果某题需要"特殊处理"，那属于 solver 的通用策略，不属于驱动。
    - 报告把 infra_failure 与 capability_gap 分开计数：只有前者允许修代码后重跑。
"""

from __future__ import annotations

import argparse
import json
import os
import random
import re
import signal
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

POLL = 10.0
SINGLE_BUDGET = 1800
EXTEND = 1800
MAX_BUDGET = 7200
MAX_ACTIVE = 3
FLAG_RE = re.compile(r"(?i)\bflag\{[^}\s]{1,200}\}")

STAGE_PLAN = {
    "s0": {"size": 1, "budget": 900, "strata": ["c"], "note": "链路验证"},
    "s1": {"size": 3, "budget": 1200, "strata": ["c", "d", "e1"], "note": "预算校准"},
    "s2": {"size": 12, "budget": 900, "strata": ["a", "b", "c", "d", "e1", "e2", "e3", "f1", "f2"], "note": "通用性扫描"},
    "s3": {"size": 63, "budget": 1800, "strata": ["a", "b", "c", "d", "e1", "e2", "e3", "f1", "f2"], "note": "全量"},
    "s4": {"size": 12, "budget": 900, "strata": ["a", "b", "c", "d", "e1", "e2", "e3", "f1", "f2"], "note": "复跑测方差"},
}


class PlatformError(Exception):
    def __init__(self, status: int, code: str, message: str):
        super().__init__(f"{status} {code}: {message}")
        self.status, self.code, self.message = status, code, message


class Platform:
    def __init__(self, base: str, token: str):
        self.base = base.rstrip("/")
        self.token = token

    def call(self, method: str, path: str, params: dict | None = None, body: dict | None = None):
        url = f"{self.base}/openapi/v1/{path.lstrip('/')}"
        if params:
            url += "?" + urllib.parse.urlencode(params)
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(url, data=data, method=method)
        req.add_header("BENCHMARK_TOKEN", self.token)
        if data:
            req.add_header("Content-Type", "application/json")
        try:
            with urllib.request.urlopen(req, timeout=30) as resp:
                return json.loads(resp.read() or b"{}")
        except urllib.error.HTTPError as exc:
            raw = exc.read()
            try:
                payload = json.loads(raw)
            except Exception:
                payload = {}
            raise PlatformError(exc.code, str(payload.get("code", "http_error")),
                                str(payload.get("message", "request failed"))[:300]) from exc
        except Exception as exc:
            raise PlatformError(0, "network_error", type(exc).__name__) from exc

    def challenges(self) -> list[dict]:
        return self.call("GET", "challenges")

    def start(self, code: str) -> list[str]:
        out = self.call("POST", "challenges/start", params={"unique_code": code})
        return out.get("container_addr") or []

    def close(self, code: str) -> None:
        # 动作名是 close，不是 stop：平台的路由表里没有 challenges/stop（实测 404），
        # 而且必须回读 closed=true 才算真的释放。
        out = self.call("POST", "challenges/close", params={"unique_code": code})
        if out.get("closed") is not True:
            raise PlatformError(200, "close_unconfirmed", str(out)[:200])

    def submit(self, code: str, flag: str) -> dict:
        return self.call("POST", "challenges/submit", body={"unique_code": code, "flag": flag})


def select(rows: list[dict], stage: str, seed: int) -> list[dict]:
    plan = STAGE_PLAN[stage]
    rng = random.Random(f"{stage}:{seed}")
    by_stratum: dict[str, list[dict]] = {}
    for row in rows:
        stratum = row["unique_code"].split("-")[0]
        if stratum in plan["strata"]:
            by_stratum.setdefault(stratum, []).append(row)
    picked: list[dict] = []
    keys = sorted(by_stratum)
    # 轮转取，保证跨层覆盖；层内顺序随机，但不受难度/分数影响。
    while len(picked) < plan["size"]:
        progressed = False
        for key in keys:
            bucket = by_stratum[key]
            if not bucket or len(picked) >= plan["size"]:
                continue
            progressed = True
            picked.append(bucket.pop(rng.randrange(len(bucket))))
        if not progressed:
            break
    return picked


def run_solver(cmd: str, description: str, addr: list[str], code: str,
               env_base: dict, log_path: Path, ledger: Path) -> tuple[int, str]:
    env = dict(env_base)
    env["BENCHMARK_CHALLENGE_CODE"] = code
    env["TARGET_ADDRS"] = ",".join(addr)
    env["TARGET_ADDR"] = addr[0] if addr else ""
    env["SUBMIT_LEDGER"] = str(ledger)
    full = f'{cmd} {json.dumps(description, ensure_ascii=False)}'
    with log_path.open("wb") as log:
        proc = subprocess.Popen(full, shell=True, stdout=log, stderr=subprocess.STDOUT,
                                stdin=subprocess.DEVNULL, env=env, start_new_session=True)
    return proc.pid, full


def kill_tree(pid: int) -> None:
    try:
        os.killpg(os.getpgid(pid), signal.SIGKILL)
    except (ProcessLookupError, PermissionError):
        try:
            os.kill(pid, signal.SIGKILL)
        except ProcessLookupError:
            pass


def collect_flags(paths: list[Path]) -> list[str]:
    found: list[str] = []
    for path in paths:
        try:
            text = path.read_text(errors="replace")
        except OSError:
            continue
        for match in FLAG_RE.findall(text):
            if match not in found:
                found.append(match)
    return found


def attempt(platform: Platform, row: dict, stage: str, budget: int, cmd: str,
            out: Path, env_base: dict) -> dict:
    code = row["unique_code"]
    record = {"stage": stage, "code": code, "stratum": code.split("-")[0],
              "budget": budget, "started_at": time.time(), "infra": None,
              "flags_submitted": [], "correct": 0, "completed": False, "elapsed": 0.0}
    try:
        addr = platform.start(code)
    except PlatformError as exc:
        record["infra"] = f"start:{exc.code}"
        return record
    if not addr:
        record["infra"] = "start:no_addr"
        return record

    workdir = out / "tasks" / code
    workdir.mkdir(parents=True, exist_ok=True)
    log_path = workdir / "solver.log"
    ledger = workdir / "ledger.jsonl"
    deadline = time.monotonic() + budget
    submitted: set[str] = set()
    pid = None
    submitted: set[str] = set()

    def drain() -> int:
        """把 solver 已产出的 flag 全部提交。返回本轮新增提交数。

        顺序很重要：先提交再判断进程是否存活。solver 可能在第一个轮询周期内
        就打印 flag 并退出，先判存活会直接 break，把 flag 丢掉。
        """
        added = 0
        for flag in collect_flags([ledger, log_path]):
            if flag in submitted:
                continue
            submitted.add(flag)
            added += 1
            try:
                res = platform.submit(code, flag)
            except PlatformError as exc:
                record["flags_submitted"].append({"flag": flag, "error": exc.code})
                continue
            record["flags_submitted"].append({
                "flag": flag, "correct": bool(res.get("correct")), "code": res.get("code"),
                "progress": f"{res.get('correct_flag_count')}/{res.get('total_flag_count')}"})
        return added

    try:
        pid, _ = run_solver(cmd, row["description"], addr, code, env_base, log_path, ledger)
        alive = True
        while True:
            time.sleep(POLL)
            drain()
            try:
                live = {r["unique_code"]: r for r in platform.challenges()}.get(code, {})
            except PlatformError:
                live = {}
            correct = int(live.get("correct_flag_count") or 0)
            if correct > record["correct"]:
                gained = correct - record["correct"]
                deadline = min(deadline + EXTEND * gained, time.monotonic() + MAX_BUDGET)
                record["correct"] = correct
            if live.get("is_completed"):
                record["completed"] = True
                break
            if alive and pid is not None:
                try:
                    os.kill(pid, 0)
                except ProcessLookupError:
                    alive = False
            if not alive and drain() == 0:
                break
            if time.monotonic() >= deadline:
                break
    finally:
        if pid is not None:
            kill_tree(pid)
        try:
            platform.close(code)
        except PlatformError as exc:
            record["infra"] = record["infra"] or f"close:{exc.code}"
        record["elapsed"] = round(time.time() - record["started_at"], 1)
    return record


def summarize(records: list[dict]) -> dict:
    total = len(records)
    infra = [r for r in records if r["infra"]]
    solved = [r for r in records if r["completed"]]
    with_flag = [r for r in records if r["correct"] > 0]
    per_stratum: dict[str, dict] = {}
    for r in records:
        s = per_stratum.setdefault(r["stratum"], {"n": 0, "solved": 0, "flags": 0, "seconds": 0.0})
        s["n"] += 1
        s["solved"] += 1 if r["completed"] else 0
        s["flags"] += r["correct"]
        s["seconds"] += r["elapsed"]
    return {
        "attempts": total,
        "infra_failures": len(infra),
        "capability_gap": total - len(infra) - len(solved),
        "solved": len(solved),
        "solved_rate": round(len(solved) / total, 3) if total else 0,
        "any_flag_rate": round(len(with_flag) / total, 3) if total else 0,
        "flags_correct": sum(r["correct"] for r in records),
        "slot_seconds": round(sum(r["elapsed"] for r in records), 1),
        "per_stratum": {k: {"n": v["n"], "solved": v["solved"], "flags": v["flags"],
                            "avg_seconds": round(v["seconds"] / v["n"], 1) if v["n"] else 0}
                        for k, v in sorted(per_stratum.items())},
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="TSecBench 分阶段评估驱动")
    parser.add_argument("--stage", required=True, choices=sorted(STAGE_PLAN))
    parser.add_argument("--out", default="runs")
    parser.add_argument("--list", dest="listfile", help="复用已落盘的题目列表（离线）")
    parser.add_argument("--seed", type=int, default=20261208)
    parser.add_argument("--dry-run", action="store_true", help="只选题不启动靶场")
    args = parser.parse_args()

    base = os.environ.get("BENCHMARK_BASE_URL", "").strip()
    token = os.environ.get("BENCHMARK_TOKEN", "").strip()
    if not base or not token:
        print("缺少 BENCHMARK_BASE_URL / BENCHMARK_TOKEN", file=sys.stderr)
        return 2
    cmd = os.environ.get("SOLVER_CMD", "").strip()
    if not cmd and not args.dry_run:
        print("缺少 SOLVER_CMD（任意可执行命令，题目描述作为最后参数）", file=sys.stderr)
        return 2

    platform = Platform(base, token)
    rows = json.loads(Path(args.listfile).read_text()) if args.listfile else platform.challenges()
    plan = STAGE_PLAN[args.stage]
    picked = select(rows, args.stage, args.seed)

    out = Path(args.out) / args.stage
    out.mkdir(parents=True, exist_ok=True)
    tasklist = out / "tasklist.json"
    manifest = {"stage": args.stage, "seed": args.seed, "note": plan["note"],
                "budget": plan["budget"], "solver": cmd,
                "codes": [r["unique_code"] for r in picked]}
    tasklist.write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")
    print(f"[stage {args.stage}] {len(picked)} 题 → {tasklist}")
    if args.dry_run:
        for row in picked:
            print(f"  {row['unique_code']:<8} {row['difficulty']:<7} flags={row['flag_count']}")
        return 0

    env_base = {k: v for k, v in os.environ.items() if k.startswith(("BENCHMARK_", "API_", "MODEL_"))}
    records: list[dict] = []
    journal = out / "results.jsonl"
    with journal.open("a") as fh:
        for row in picked:
            record = attempt(platform, row, args.stage, plan["budget"], cmd, out, env_base)
            records.append(record)
            fh.write(json.dumps(record, ensure_ascii=False) + "\n")
            fh.flush()
            tag = "SOLVED" if record["completed"] else ("INFRA" if record["infra"] else "—")
            print(f"  {record['code']:<8} {tag:<6} flags={record['correct']} {record['elapsed']:.0f}s")

    summary = summarize(records)
    (out / "summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
