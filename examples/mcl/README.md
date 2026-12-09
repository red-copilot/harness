# MCL：最小闭环 fixture

这条 fixture 只回答一个问题：**给定一个签名范围和一个目标，系统能否走完
允许 → 执行 → 观察 → 断言 → 验证 → 报告，且每一步都能在 journal 里回放到"为什么"。**

它不回答"模型有多聪明"。目标是一个答案已知的服务，验证器是确定性的，
两个 agent session 是脚本。失败归因到链路，而不是模型。

- 架构：`research/核心架构.md` §7
- 设计依据：`docs/design/spec-minimal-closed-loop.md`
- 期望轨迹：`expected/trace.md`，金标准结论：`expected/finding.json`

## 复现

前置：Python 3.11+、PyYAML、`curl`。不需要模型、Docker 或 Go。

```bash
# 无模型闭环。--check 与无参数是同一条环。
./examples/mcl/run.sh
./examples/mcl/run.sh --check

# 行为 oracle：成功路径，以及「同一证据 + 拒绝的验证器 = failed」
PYTHONPATH=. python3 -m unittest tests.test_mcl_prototype
```

退出码 0 只在这些同时成立时出现：`succeeded`、验证等级 3、权威是 `verifier`、
日志子序列与 `examples/mcl/prototype/script.py` 里的 `EXPECTED` 一致、
拒绝理由是 `out_of_scope`、恰好一条事实。

读某次留下的库（`./examples/mcl/run.sh --db /tmp/mcl.db`）：

```bash
PYTHONPATH=. python3 -m red_harness runs events --db /tmp/mcl.db --id <run-id>
PYTHONPATH=. python3 -m red_harness runs report --db /tmp/mcl.db --id <run-id>
```

## fixture 里有什么

| 文件 | 作用 |
|---|---|
| `prototype/app.py` | 被测服务：`POST /login` 永远 200，无速率限制 |
| `prototype/prototype.yaml` | 签名范围（`127.0.0.1/32:18080`）+ `scope.required` + `min_level_for_success: 2` |
| `prototype/script.py` | 真实 kernel / store / 范围门 / 验证器；只把两个 session 换成脚本 |
| `prototype/verify.sh` | 验证器：检查已归档证据，并独立重放 5 次 `/login`，返回 `level: 3` |
| `run.sh` | 从仓库根调用 `prototype/script.py` |
| `mcl.yaml` | 带模型运行时的声明式配置。本闭环不使用它 |
| `expected/trace.md` | 期望事件子序列。`intent.denied` 必须出现 |

## 三个默认值，都是失败关闭

1. `intent.denied` 而不是"跳过"：越界意图没有 board 身份、没有 attempt、没有证据。脚本故意先提议 `10.255.255.1`，所以这条记录必须出现。
2. `taint` 缺省 `untrusted`：目标页面的文本默认不可信，只能出现在 `<untrusted_data>` 段。
3. `min_level_for_success: 2`：命令跑过（L1）不算成功。fixture 的验证器给 L3；拒绝的验证器使 Run 失败。

## 常见失败

| 现象 | 归因 |
|---|---|
| fixture 起不来 | `127.0.0.1:18080` 被占用 |
| 没有 `intent.denied` | 范围门没有挡住第一条越界提议 |
| `attempt.failed` + `fact_provenance_missing` | executor 给 fact 编了不存在的 evidence 文件 |
| `run.finalized` 是 failed，错误含 `below the required` | 验证器没有真重放，level 低于 2；这正是该拦的 |
| `runs report` 显示 `needs_review` | verdict 没有该 claim 的 `claims[]` 条目，或等级不足 |

## 不该据此下的结论

- 不证明模型能力：两个 session 是脚本。换模型后这条轨迹说明不了解题率。
- 不证明覆盖率：一个端点、一个漏洞类。
- 不证明多智能体收益：`max_concurrent_attempts: 1` 是刻意的。
