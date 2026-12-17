# Red Harness · First-Principles Offensive Agent SDK

Red Harness 是面向安全 Agent 开发者的可审计探索 SDK。它固定一条控制路径：一个 Run、一个逻辑 Target、一个 planner 加 N 个 Executor 槽位、代码强制的预算与证据边界，以及只能由**探索图内自证**（每个 goal 节点被 `proves` 边证明为 `met`）或 `Verifier` 产生的权威成功结论。

当前实现是 Python 3.11+（包位于仓库根目录 `red_harness/`）。Go 实现已按迁移计划移除；Python 包保留了相同的 Claim/Intent v4 契约、SQLite journal、kernel 循环与 CLI。

> **Caller-managed isolation:** 只支持 `caller_managed`。SDK 校验 agent 声明的 Target 引用并记录信任假设，但不实施网络 ACL。调用方必须保证容器只能访问授权 Target 与必要控制端。

## Architecture

```text
red_harness/core/         纯领域契约 · 校验器 · 策略 · 事件 · 探索图（按聚合拆分）
red_harness/records/      记录词表 · payload · 规范编码 · 链信封
red_harness/journal/      canonical journal 记录 · manifest/checkpoint · board 投影（Board 与实体解码器分模块）
red_harness/store/        SQLite 事件溯源存储（schema 6）· schema/行编码/事务/V5Store/读模型
red_harness/kernel/       单写者 Runner · writer · controller（按阶段 mixin）· objective
red_harness/engine/       turn 协议 · Reason/Explore · evidence · ports
red_harness/intentest/    Fact-Intent DAG · 调度策略 · 检索预测（arXiv 2609.07344）
red_harness/adapters/     Docker target（cli/process/provisioners/egress 分模块）· Pi RPC runtime · 外部 Verifier
red_harness/cli/          harness 命令行（parser / runs / admin / support 分模块）
red_harness/config/       严格配置解码（decode / policy / target / agent / loader / bindings / registry）
```

- 分层依赖由 `tests/test_import_boundary.py` 强制：`core` ← domain ← `engine` ← `kernel`/`store`/`adapters` ← 组合根，且模块图无环。
- `core` 只依赖 Python 标准库；`agent`/`blackboard` 契约位于 `core/`，根目录保留兼容 shim。
- `engine` 不导入适配器或 CLI；`adapters` 只依赖 `core`，注册由组合根完成。
- 成功的权威只有 `Verifier.verify`：配置的验证器必须返回成功且确认完整完成，同时探索图必须证明全部 goal 并具备可复验的 `proves` 证据链。验证器拒绝、错误、panic 或超时都会使 Run 失败；图证明本身不能独立宣布成功。
- Agent 文本、Shell 退出码、Observation、Claim、`goal_candidate` 和 Reason completion 都不能建立成功 verdict。
- Run 的写入由 Claim/Intent 控制路径负责。操作员可通过 `harness run --resume` 从已提交的 board 恢复中断的 Run。

### 自主性边界

代码只固定两类东西，其余交给模型：**不变量**（单写者、原子提交、边端点存在、`proves` 指向真实 evidence、证据链绑定、预算）与**协调信封**（claim/心跳、超时、增容准入、脱敏、容器加固）。模型的表达带宽和判断不设形状约束。

### Claim / Intent Engine

- 一个 Run 有一个 planner 和 `max_concurrent_attempts` 个 Executor 槽位（默认 1）；planner 每轮最多提议「空闲槽位数」个 Intent。
- 每轮 Reasoner 读取有界 Claim/Intent 图、goal 节点与**完整探索图**，按实际空闲槽位提议独立方向。
- stale board revision 或超出空闲槽位的提议整体拒绝。
- 每个槽位一次推进一个 Intent/Attempt，并产出 evidence-backed Finding Claim 或 Negative Claim。
- Execute 超时或输出不可解析时，在同一存活 session 上进入 Conclude 收尾。
- Finding 和 Negative Claim 都必须引用当前 Attempt 的 Observation/Artifact。
- Reasoner 由**新信息**唤醒，而不是"有空槽位"：情境签名统计 finding / negative claim / hint / goal 状态 / 已结束 attempt。`planner_heartbeat` 作为兜底。
- 上下文超限不再静默丢弃：每次截断写入 `context.truncated`（`context`/`candidates`/`kept`/`dropped`），审计可见。

### 探索图

- 节点：`goal | intent | fact | finding | hint`；边：`spawns | derived_from | yields | proves`。
- 图为 journal 投影，唯一写者仍是 kernel；节点状态机按 kind 校验，终态不可回退，重复边幂等。
- 图**回传给模型**：`ReasonRequest`/`ExploreRequest` 携带 `nodes`/`edges`，`engine/graph_render.py` 渲染成可读 trail（goal/hint 优先）。
- `hint` 有真实写入路径：重写 `<run>/<policy.hint_file>` 即产生一个 hint 节点，下一轮进入模型上下文。
- `proofs`（`prove_goal`）为 goal 连一条 `proves` 边并置为 `met`；全部 goal 证明后 Run 请求 Verifier 裁决，只有 Verifier 成功且完整完成时 Run 才成功。证明成立即刻停止派发，在飞 attempt 有 `settle_grace` 宽限期自己交付结果，超时才取消。
- `max_total_intents` 用尽属于资源上限而非控制失败：Run 交由图权威判定。
- `stagnation_rounds`：连续 N 轮"有空槽但 planner 不产出"才判停滞。被明确告知"无空槽"时的安静回复既不算进展也不算停滞；单次 attempt 失败也不计入。
- Run 的 `budget.wall_time` 到期后判定为 `timed_out`；最后一次 Verifier 结果仍可把 Run 判为成功或部分完成。
- `goal_candidate` 只触发 Verifier，不是成功结论。
- Reasoner 连续失败达到 `max_reasoner_failures` 后停止新增工作并进入权威终态流程。

### Intentest 核心（arXiv 2609.07344）

项目以 *Staying on the Attack Path* 的三层结构作为核心架构，实现在
`red_harness/intentest/`，详见 `docs/design/intentest-core.md`。

- **事实-意图 DAG**：`fact -> intent` 为触发边，`intent -> fact` 为产出边。每个 Intent 的 `from` 必须全部指向 `confirmed` 的 fact/finding 节点；已验证事实不可回退；写入端拒绝成环。`origin` 是唯一的 bootstrap fact。
- **Intent FSM**：`open(CREATED) -> claimed -> concluded -> completed`。Goal 被证明后，所有尚未认领的 open Intent 迁移到 `completed` 并停止派发。
- **调度策略**：Explore 优先；Reason 只在没有未认领 Explore、且出现新事实/提示时唤醒；claim 带心跳租约。两阶段降级复用 attempt 超时 + 同会话 Conclude。
- **检索预测**：可选离线攻击图（`intent_graph:`）经五阶段过滤（语义 → 同构 → Jaccard → 目标对齐 → 交给 Reason）给出战术先验；新事实落库后以 hint 节点注入三段式 bridge。先验**只是提示**，不写 Intent、不作证据，分数/来源/匹配方法不进入 prompt。


## Library

```python
from red_harness.kernel.runner import Runner
from red_harness.kernel.config import Config, Spec
from red_harness.store import V5Store
from red_harness.runtime import CryptoIDs, OSSecrets, OSWorkspace, SystemClock
```

`RunDescriptor` schema version 为 4，CLI 配置使用 `apiVersion: harness/v4`。

## Default limits

| Policy | Default |
|---|---:|
| Executor slots | 1 |
| Total Intents | 20 |
| Attempts per Intent | 3 |
| Tool calls per Attempt | 20 |
| Attempt wall time | 10 minutes |
| Conclude timeout | 90 seconds |
| Stagnation rounds | 3 |
| Reasoner tool calls | 4 |
| Reasoner wall time | 2 minutes |
| Reasoner failures | 3 |
| Authority observe failures | 3 |
| Model board context | 64 items / 64 KiB |
| Evidence | 16 files / 10 MiB each / 50 MiB total |

## Evidence and audit

- Attempt 报告中的证据路径必须是 workspace 内的普通文件。
- SDK 拒绝绝对路径、`..`、symlink escape、目录、数量/大小超限和哈希/身份不一致。
- 文本 Artifact 在哈希前脱敏；二进制 Artifact 命中已知 secret 时拒绝归档。
- Observation 只能引用已归档 Artifact；Finding/Negative Claim 只能引用当前 Attempt 的 Observation。
- SQLite 是 canonical audit store。board revision、规范化记录和对应事件通过单个原子 batch 提交。
- Intent/Attempt 历史版本只追加；当前行只是可查询投影。
- 切换使用备份后重建：验证 SHA-256 与行数清单后创建全新数据库；旧历史不进入新可写库。

## CLI

```bash
PYTHONPATH=. python3 -m red_harness <command>
# 或安装后：
python3 -m pip install -e . && red-harness <command>

red-harness run --config examples/run.yaml [--db path] [--json] [--resume run-id]
red-harness runs list|show|events|logs|board|artifacts|report|explain|cancel
red-harness doctor
red-harness backup --db path --out path [--manifest path] [--workbench dir]
red-harness drill --scenario alert-observed --db .harness/drill.db
red-harness version
```

旧 `workflow`、`agents`、`targets`、`planner`、核心 `pi` 和 `exploration.configure` 键会 fail closed；请使用 `apiVersion: harness/v4`，参考 `examples/run.yaml`。

### 离线运行审查

```bash
red-harness runs review --db path/to/harness.db --id run-id
red-harness runs review --batch path/to/index.json
```

输出为 JSON，包括 journal 哈希链、回放、终态判决摘要和图证明引用的 Artifact 校验结果。`issues` 列出异常和历史记录缺口。审查从 SQLite 读取一致的快照。批次索引中的 `db` 路径相对于索引文件，可以为同一题引用多个 Run。

```json
{
  "version": 1,
  "challenges": [
    {
      "task_id": "task-1",
      "total": 3,
      "runs": [{"db": "run-1.db", "run_id": "run-1"}],
      "receipts": [
        {"receipt_id": "snapshot-1", "availability": "known", "accepted": 1},
        {"receipt_id": "snapshot-2", "availability": "expired"}
      ]
    }
  ]
}
```

`task_id` 对应 Run 的 Manifest。可填 `output_run_id` 核对保存的输出属于哪次 Run。回执按观测顺序填写，`accepted` 是平台累计认可数。`expired` 或 `unavailable` 会保留上次可信进度。上例输出 `partial`，并标明最近一次查询已过期。已知回执可同时提供 `run_id` 和终态 `head_hash`，两项都匹配才会关联到具体 Run。外部验收状态来自所提供的离线记录，独立于本地判决。

### 离线防御演练

| 内置场景 | 30 秒窗口内的结果 | `verdict.evidence.decision` |
| --- | --- | --- |
| `alert-observed` | 应报且报 | `pass` |
| `alert-missing` | 应报，告警在窗口外 | `missed_alert` |
| `unexpected-alert` | 不应报却报 | `unexpected_alert` |

演练只读取代码内置的合成样本，不启动 Pi、Docker、外部命令或模型，也不连接目标。`outcome: succeeded` 表示验收已完成，**不表示防御通过**；防御判定单独写在 `verdict.evidence.decision`。

## Security boundary

默认 Pi + Docker 容器保留：

- 只读根文件系统
- 无 Docker socket
- `no-new-privileges`
- capability drop，按角色显式添加
- CPU、内存与 PID 限制
- 仅显式 Task/Skills/Workspace 挂载

所有 canonical 写入统一经过 Redactor，SQLite、Artifact、Result、Verdict 与错误中不得出现已知明文。脱敏只针对已注册的 secret 值，绝不按 `flag{...}` 之类的形状清洗证据。

## Verification

使用 Python 3.11+。在仓库根目录初始化开发环境后，`make` 默认使用 `.venv/bin/python`。

```bash
python3 -m venv .venv
.venv/bin/python -m pip install -r requirements-dev.txt -e .
make lint-fast
make check
```

参见 [Lint 与工程检查](docs/engineering/lint.md)，了解提交钩子、必过检查和建议报告。

Docker integration 检查依赖运行环境，未实际运行时不得声称通过。

## 迁移说明

- 本次迁移保留了 kernel、存储与 CLI 表面；HTTP 控制面、workbench、v6 daemon、tsec/arena 集成不在迁移表面内，其 Go 实现随 Go 树一起移除。
- Python CLI 直接使用 v5 journal 存储（`schema_meta.version = 6`），而不是 Go CLI 的 legacy schema-8 + bridge 路径；`harness doctor` 因此报告 `v6`。
- `web/` 前端已移除（其 Go HTTP 后端同样不在本次范围内）；需要时从 git 历史恢复。
