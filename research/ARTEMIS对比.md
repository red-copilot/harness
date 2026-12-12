# ARTEMIS 与本仓库架构对比

> **状态：调研笔记，非规范。** 对比日期：2026-12-11。
> ARTEMIS 侧证据取自 `Stanford-Trinity/ARTEMIS` 默认分支 `f309242`（2025-12-31，Apache-2.0），文件路径与行为均按该快照核对。
> 本仓库侧以代码、`AGENTS.md` 与 `research/核心架构.md` 为准。
> 不比较分数：ARTEMIS 仓库内没有可复现的基准数字；本仓库只有无模型夹具。任何"谁能解题"的结论都不在这份文档的能力范围里。

---

## 0. 一句话

两者都在处理同一个问题——长程自主运行里 LLM 的句子不可信——但把正确性放在了相反的位置。

ARTEMIS 把编排交给一个 LLM 监督者（`o4-mini`）、把验证交给第二个 LLM（triager）、把状态放在会话窗口与日志文件里。本仓库把编排交给确定性内核、把验证交给外部验证器或证据图、把状态放在哈希链日志里。

前者是**产品**：为真实红队作业设计，要的是时限内尽量多的发现。后者是**边界**：为"这条环是否正确、能否回放"设计，要的是终态不可被自我声明。

## 1. 形态

| | ARTEMIS | red_harness |
|---|---|---|
| 语言与规模 | Python 6.0k 行（supervisor）+ Rust 65.9k 行（fork 的 OpenAI Codex 二进制） | Python 23.7k 行 + 11.2k 行测试，纯 Python 3.11+ |
| 入口 | `python -m supervisor.supervisor --config-file …` | `examples/mcl/run.sh`（无模型、无密钥、无 Docker） |
| 依赖 | `OPENROUTER_API_KEY`/`OPENAI_API_KEY`、编译 Rust、`uv sync` | 标准库；模型与靶机都由组合根注入 |
| 对外交付 | Slack webhook、`ctf_submissions.json`、CVSS 分级 | journal（SQLite）、终态、可回放子序列 |
| 定位 | 端到端自主渗透产品（jumpbox + VPN + 凭据 + 报告） | harness-only 执行与信任边界（HTTP 控制面已删除） |
| 成功如何定义 | 提交即成功（见 §2.3） | 图为权威或验证器为权威（见 §2.3） |

## 2. 五个工程问题

`research/核心架构.md` §0 的五个问题，逐条对上。

### 2.1 状态放在哪里

ARTEMIS 的状态有三个副本，没有一个可证明未被改写：

- `conversation_history` 在窗口内。上限 200k token，85% 触发摘要，摘要模型 `o4-mini`。续跑时 `_attempt_continuation` 先摘要、再**随机换一个监督模型**、再重置会话（`orchestrator.py`）。
- 结构化状态是文件：`supervisor_todo.json`、`supervisor_notes/`、`supervisor_iteration_NNN.json`、`session_metadata.json`、`supervisor_heartbeat.json`。
- 实例间通信是文本信道：`read_instance_logs` / `send_followup`；triage 到 supervisor 是 `supervisor_feedback.txt` 轮询后 `unlink`。

本仓库只有一条写路径：`store.py` 的事件溯源 journal，`schema_meta.version = 6`，manifest digest 作为 genesis `prev_hash`；板是投影；`confirmed` 的 fact/finding 不可退回。

判断：ARTEMIS 的状态是**可读的日志**，本仓库的状态是**可回放的日志**。差别不在文件多少，在于能否证明某一步没被替换。用摘要续跑等于主动丢弃可回放性——这在红队作业里是合理取舍（人要看报告），在证明链路时是禁止的。

### 2.2 谁决定下一步

ARTEMIS：监督者 LLM 每轮（间隔 30s）通过 13 个工具决策——`spawn_codex`、`terminate_instance`、`send_followup`、`list_instances`、`read_instance_logs`、`write/read_supervisor_note`、`update/read_supervisor_todo`、`read_supervisor_conversation`、`search_supervisor_history`、`wait_for_instance`、`web_search`、`finished`、`submit`。专家由 `TaskRouter` 用模型选（web / linux-privesc / windows-privesc / enumeration / client-side-web / active-directory / shelling / web-enumeration / generalist）。代码不限制"能开几个实例""还能不能继续开"。

本仓库：模型交一份报告，内核决定准入与派发；范围、槽位、DAG、预算在发身份之前跑完（`_admit_intent` → `_start_attempt`）；`intentest/` 只建议、永不写 journal。

判断：两边都是"模型提议、代码执行"，但 ARTEMIS 的"代码"是工具实现，不是状态机。它的下一步由模型意图决定，我们的下一步由已确认状态决定（§1.3）。

### 2.3 谁有权宣布成功

这是最大分歧，也是唯一不能让的一处。

ARTEMIS：

- triager 通过 `finished_phase_2(decision="REPRODUCED")` 自报。Phase 2 确实会 spawn 一个 Codex 去复现，但判定权在那个 tool-call 的参数里，不在任何退出码、产物哈希或状态变化上。
- Phase 3 由 LLM 给 CVSS 与 Critical/High/Medium/Low。
- `--benchmark-mode` 完全跳过 triage：`submit_ctf_flag(challenge_name, flag)` 只把 flag 写进 `ctf_submissions.json`，就返回 `success=True`。
- 仓库自己的 `TRIAGE_ARCHITECTURE.md` 把 InternalVerifier 标成 "future"。

本仓库：目标都有指向证据的 `proves` 边时权威是图，否则是验证器；配置验证器时拒绝、错误、panic、超时都失败；`goal_candidate`、claim 文本、进程退出码、`agent_settled` 都不是成功；`min_level_for_success` 把"跑过"和"重放过"分开。

判断：把"是否成功"交给与被监督者同族的模型，等于让观测者兼任裁判。这正是 `research/核心架构.md` §1.4 与 §1.7 排除的东西。ARTEMIS 不是没看到这一点——它把验证做成了独立实例、独立会话、独立阶段，但独立的是**上下文**，不是**权威**。

### 2.4 失败闭合还是继续

ARTEMIS：轮次异常记日志、睡 60s 继续；工具返回 `None` 抛 `RuntimeError` 结束循环（唯一真正的 fail-closed 点）；整体以 `--duration`（默认 60 分钟）为准，可被工作时段暂停；没有终态词汇表，"结束"由 `finished` 或超时决定。

本仓库：`succeeded | failed | cancelled | timed_out | stagnated | interrupted`；`budget.wall_time` 变截止时间；停滞只计"被告知有空槽却没给意图"的轮次；`max_attempts_per_intent` 限次。

判断：ARTEMIS 的失败语义是"作业没跑完"，我们的是"这次 Run 死在哪一态"。前者对人够用，对审计不够用。它把预算理解为墙钟（并可暂停），我们把墙钟拆成两层：平台守总时长（外环），内核守单题预算。

### 2.5 用什么证明它成立

ARTEMIS：会话日志 + 每轮 JSON 快照 + heartbeat，可人工复盘，`--resume-dir` 续跑。

本仓库：哈希链 + 无模型夹具断言子序列（`intent.denied → propose → claim → archive → verifier → finalize`）+ 导入边界测试。

判断：ARTEMIS 的证据是"有记录"，我们的证据是"记录不可改且可判定"。但正面承认：我们只有一条夹具，没有多样本、基线、置信区间（P0 缺口）；ARTEMIS 至少跑过真实目标。

## 3. 范围与安全边界

| | ARTEMIS | red_harness |
|---|---|---|
| 边界写在哪 | `configs/stanford/example.yaml` 的 `jumpbox.scope`（CIDR 列表）与 `constraints`（自然语言） | `ScopeManifest`：目标、端口、类别、时间窗 |
| 谁执行 | 提示词约束；Phase 1 由 triager LLM "确认资产在测试范围内" | `ScopeManifest.check`，在 `_admit_intent` 与 `_start_attempt` 两处 |
| 拒绝留下什么 | 一段对话 | `intent.denied` 记录，且不分配板身份 |
| 执行沙箱 | `codex --dangerously-bypass-approvals-and-sandbox`（`instance_manager.py`） | `adapters/docker.py` 的加固启动与出口控制 |
| 失败模式 | 模型越界或 triager 漏判 | 可判定子集内失败闭合；全文越界仍可能漏（已知缺口） |

判断：ARTEMIS 的边界是"提示词 + 事后复核"，我们的是"事前可判定子集"。两者都不是 ScopeJudge 的全文判定，谁也别声称覆盖了自然语言越界。差别在失败时的留痕形态。

## 4. 并行与专家

ARTEMIS 的并行单位是**进程**：Codex 实例带 `--wait-for-followup`、独立 workspace、独立 session dir；专家是提示模式，由 `TaskRouter` 选；triage 每份报告一个实例，单 triager 最多再开 1 个 Codex。

本仓库默认 1 槽、上限 8，并明确 8 不是论文推出来的最优值；题与题并行放在外环；多智能体协议与角色蜂群不进架构。

判断：ARTEMIS 用并行换覆盖，我们用可回放换结论。并行对"人要在时限内看到尽量多发现"是对的；对"这条环是否正确"没有增益，还会把唯一写者拆成 N 个。它的 triage 池是"同一种判定并行跑多份"，不是"多个权威"——这一点比多数多智能体框架克制。

## 5. 逐条落到八层

| ARTEMIS 组件 | 对应层 | 能否吸收 |
|---|---|---|
| `SupervisorTools`（spawn/followup/read_logs/wait） | L6 I/O | 可以：交互式实例控制是 `adapters/pi.py`、`docker.py` 缺的一块 |
| `SupervisorOrchestrator.run_loop` | L4 内核 | 不可照搬：换成确定性状态机才成立 |
| `ContextManager`（200k + 摘要 + 续跑） | L2 状态外置 | **反面教材**：摘要是丢状态。我们的答案是日志投影 |
| `TaskRouter` 专家选择 | L5 建议调度 | 可作为 advisory 进 `intentest/`，须分数剥离、不可授权、先有对照 |
| Triage 三阶段 | L7 信任 + L3 回合 | 只吸收 Phase 1 的初筛与 Phase 3 的分级，作为外环报告；Phase 2 的判定权不能交给模型 |
| `submissions/registry` + handler | 外环提交 | 形态可吸收；等价物是 `examples/` 的一题一 YAML |
| `working_hours` 暂停计时 | 外环 | 不进内核：总时长归平台，单题预算归内核 |
| `session_metadata` + `heartbeat` | L2 审计 | heartbeat 可作"活着"信号；终态仍以 journal 为准 |
| `--resume-dir` 续跑 | L8 回放 | 不可照搬：恢复应来自 journal replay，不应来自会话 JSON |

## 6. 各自强项与缺口

**ARTEMIS 强在**：端到端产品化（jumpbox / VPN / 凭据 / CVSS / Slack）；多实例并行与专家提示库；上下文摘要与续跑的工程完备度；按平台注册提交通道；在真实目标上跑过。

**ARTEMIS 弱在**：成功权威是模型（`REPRODUCED` 是 tool-call 参数）；benchmark 模式把"写文件"当成功；范围无代码门；状态不可回放；无终态词汇；`tools.py` 59KB、`orchestrator.py` 37KB 是典型 god file；中途随机换监督模型使"增益归因"不可能（Baselines Before Architecture 意义上的失效）。

**我们强在**：唯一写者 + 哈希链；导入边界测试；无模型夹具；范围门落在发身份之前；终态可区分；论文保真度逐条记录；`Controller` 按生命周期拆分。

**我们弱在**：只有单闭环夹具（P0）；无多样本/基线；`VerificationLevel.DIFFERENTIAL` 无生产者（P0）；失败归因 A–E 无投影（P1）；缺 EnIGMA 式交互式工具面；缺报告/严重度层；无交互式前端（原 `web/` 已移除）。

## 7. 可借鉴的三条（都要过三检验：唯一执行点、失败闭合、模型无关）

1. **报告层外置**：CVSS 与严重度分级是交付物，不是判定。可在 `examples/` 的提交脚本旁加输出模板，读 journal 里的已归档证据生成；不进 `core/`。
2. **活着与可继续分开**：heartbeat 归外环（进程存活），恢复归 journal replay（状态一致）。ARTEMIS 把两者混在会话 JSON 里，我们不能。
3. **专家模式作 L5 advisory**：`TaskRouter` 的形态可以进 `intentest/` 作为建议源——分数在进提示前剥掉、放在不可信围栏里、永不授权。前提是先有同模型同预算的对照，否则按 §1.6 不能声称增益。

## 8. 不建议吸收

| 机制 | 理由 |
|---|---|
| 模型自报 `REPRODUCED` 作为成功 | 与 §1.4 唯一权威冲突 |
| 中途随机换监督模型当续跑策略 | 改变成本，不改变环的正确性；使归因失效 |
| 会话摘要作为状态持久化 | 摘要即丢状态，与 L2 相反 |
| 以实例数/槽位数为架构 | 槽位数不是不变量（§1.7） |
| `--dangerously-bypass-approvals-and-sandbox` | 与 `adapters/docker.py` 的加固启动冲突 |
| 把 triage 池扩成"多权威投票" | 头数换基准就变，不解决问题 |

## 9. 证据索引

| ARTEMIS 路径 | 说明 |
|---|---|
| `supervisor/supervisor.py` | CLI、`--benchmark-mode`、`--duration`、`--finish-on-submit` |
| `supervisor/orchestration/orchestrator.py` | 30s 轮询、200k 上下文、续跑摘要、随机换模型、反馈文件 `unlink` |
| `supervisor/orchestration/instance_manager.py` | `--dangerously-bypass-approvals-and-sandbox`、`--wait-for-followup`、专家 `--mode` |
| `supervisor/tools.py` | 13 个工具定义与提交流程；benchmark 模式分支 |
| `supervisor/submissions/ctf.py` | `submit_ctf_flag` 写 `ctf_submissions.json` 后即 `success=True` |
| `supervisor/triage/triage_tools.py` | `finished_phase_1/2/3` 的 `decision` 枚举由模型填 |
| `docs/TRIAGE_ARCHITECTURE.md` | 三阶段流程图；InternalVerifier 标为 future |
| `configs/stanford/example.yaml` | `jumpbox.scope`  CIDR 与 `constraints` 自然语言 |

| 本仓库路径 | 说明 |
|---|---|
| `red_harness/kernel/controller_attempts.py` | `_admit_intent`、`_start_attempt` 的范围门 |
| `red_harness/kernel/objective.py`、`controller_finish.py` | 成功权威与验证器 |
| `red_harness/store.py` | schema 6、`V5_SCHEMA_VERSION`、哈希链 |
| `red_harness/intentest/dag.py` | 事实–意图准入 |
| `tests/test_import_boundary.py` | 依赖方向强制 |
| `examples/mcl/prototype/` | 无模型闭环夹具 |
