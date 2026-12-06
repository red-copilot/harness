# 三个外部 Agent 系统的架构调研：Cairn / norma / cyber-harness

> **状态：调研（非规范）。** 本文不构成 v5 设计决策，不改变任何不变量，也不对采纳与否拍板。它面向团队阅读与后续讨论。
>
> **外部仓库（固定 commit，检索日期 2026-12-06）：**
>
> - `oritera/Cairn@8e7e0ea67552383851dfcabfba0c4e9c8d007878`
> - `Autumn-27/norma@d79faab3c2ae4dd27484f7f9934449edd3196bf5`
> - `chainreactors/cyber-harness@9767f94737daa6f0e742f6ae067207ee14373472`（默认分支是 `master`）
>
> **本地基线：** Red Harness `fb39a7304be66c693d35cf05aacb9ed5c21bd711`，另有工作树未提交改动（`internal/drill/`、kernel finalize guard、CLI/README）。
>
> **证据等级：** L1 = 代码/测试；L2 = 仓库内规范/设计文档；L3 = README/宣传材料。无法从固定 commit 确认的结论标 `[待验证]`。

---

## 1. 摘要：四个系统回答的是不同问题

| 系统 | 一句话定位 | 主要读者 |
|---|---|---|
| **Cairn** | 用黑板图表达“从起点到终点”的状态空间搜索，Dispatcher 负责调度与协议写回 | 想理解图式协作与 claim/lease 的人 |
| **norma** | 通用、可嵌入的 Go agent runtime，宿主掌握 prompt、工具与权限 | 想理解 agent loop 与工具安全边界的人 |
| **cyber-harness** | “一切皆扩展”的单二进制安全 agent 框架，内核之上有产品化控制面 | 想理解扩展装配与安全产品化的人 |
| **Red Harness** | 单次 Run、单个逻辑 Target 的可审计探索内核，证据与终态是核心 | 本仓库读者 |

跨系统观察（只描述，不排名）：

1. **都把“想做什么”和“实际发生了什么”分开。** Cairn 用 Intent 与 Fact 分开声明与结论；norma 用 `tool_use` 与 `tool_result` 配对；cyber-harness 用 Turn 与 AOP 事实流分开控制与记录；Red Harness 用 Intent/Attempt 与 Observation/Claim 分开探索与证据。
2. **都收敛到某种“单一写者/单一真相源”，但位置不同。** Cairn 是 Dispatcher；norma 是持有 Session 的进程；cyber-harness 是 Router 与 Session runtime；Red Harness 是 `kernel.Controller`。
3. **成功权威的位置是最大分叉。** Cairn 由消费者调用 `complete` 声明完成，并允许 `reopen` 纠错；norma 没有外部成功权威，只有终止原因；cyber-harness 的 Goal Evaluation 是循环反馈，不是外部事实；Red Harness 当前接受图证明或 Verifier，v5 目标计划收敛到“仅 Verifier”。
4. **扩展性是一条连续谱。** Cairn 固定三种任务类型 + prompt；norma 用 Go 接口、工具工厂与依赖注入；cyber-harness 用扩展图（`Define/Add`、`Provide/Use`）；Red Harness 用窄端口 + 静态构造注册表，刻意不做插件系统。
5. **越靠近“通用框架/产品”，越把上下文、技能、会话与协作纳入核心；越靠近“信任边界 SDK”，越拒绝这些。** 这不是成熟度差异，而是优化目标差异。

本文不比较性能与成本，不给出采纳建议。需要决策时，应另开 ADR。

---

## 2. 研究方法与证据基线

### 2.1 选样理由

- **Cairn** 代表“图即真相、调度与执行分离”的黑板搜索路线，而且它的图原语与 Red Harness 的探索图最接近。
- **norma** 代表“通用 agent runtime”路线，把 provider、工具、权限、压缩、技能、子 agent 做成可组合包，适合对照 Red Harness 的 agent 适配层。
- **cyber-harness** 代表“扩展图 + 安全产品化”路线，适合对照 Red Harness 的 ports、组合根、workbench 与多产品交付方式。

三者分别覆盖：**协作协议**、**执行运行时**、**产品化装配**。这正好是 Red Harness 的三大相邻层。

### 2.2 证据等级与引用约定

| 等级 | 含义 | 典型来源 |
|---|---|---|
| L1 | 代码或测试可直接确认 | `.go` / `.py` 实现、测试、类型定义 |
| L2 | 仓库内规范/设计文档的明确声明 | `docs/specs/*`、`docs/design/*`、README 的设计章节 |
| L3 | README、宣传材料或口头描述 | 项目介绍、路线图 |

引用格式：

- 外部：`repo@commit path:line` 或 `repo@commit path §section`。行号只在核对过时给出；否则用章节名。
- 本地：`path:line`（相对仓库根）。
- 证据不足：`[待验证：需读 X]`；不要用推测填空。

### 2.3 版本与许可证快照

| 仓库 | commit | 默认分支 | 许可证 | 主要语言 |
|---|---|---|---|---|
| `Autumn-27/norma` | `d79faab3c2ae4dd27484f7f9934449edd3196bf5` | `main` | Apache-2.0 | Go 1.23+ |
| `oritera/Cairn` | `8e7e0ea67552383851dfcabfba0c4e9c8d007878` | `main` | AGPL-3.0 | Python |
| `chainreactors/cyber-harness` | `9767f94737daa6f0e742f6ae067207ee14373472` | `master` | AGPL-3.0 | Go |
| Red Harness（本地） | `fb39a7304be66c693d35cf05aacb9ed5c21bd711` | `main` | **仓库根未声明 LICENSE** | Go |

许可证只影响“复制代码”的边界，不影响“阅读设计”。Cairn 与 cyber-harness 是 AGPL-3.0；norma 是 Apache-2.0。Red Harness 当前没有 LICENSE 文件，也无 README/AGENTS/CLAUDE 中的许可证声明。

### 2.4 术语映射（防止误读）

同名术语在四个系统里含义不同。阅读第 3、4 节时以本表为准。

| 术语 | Cairn | norma | cyber-harness | Red Harness |
|---|---|---|---|---|
| Run | 近似 Project 的一次完整探索 | 一次性 `Run` = 单次 `Prompt` | 无直接等价；`Turn` 是外部提交单位 | 一次受控执行，终态不可回退 |
| Project | 有起点与终点的图实例 | 无 | 无（产品层有任务/会话） | 无（一个 Run 一个 Target） |
| Session | 消费者/worker 的运行周期 | 长会话，可多次 `Prompt` | 长会话 + 身份 + 队列 | Reasoner/Executor 的 live agent 会话，不是对话历史 |
| Turn | 无 | 循环内模型轮次 | 外部提交形成 Turn | 一次 Reason 或 Explore 尝试 |
| Query | 无 | 流式 agent loop 的入口 | 无 | 无 |
| Intent | 图上的边/动作记录，可 claim 与 conclude | 无 | 无 | 图节点，表示待探索方向 |
| Claim | 无 | 无 | JEV 中的 `type+context+options` 判断元组 | 证据支撑的断言（finding/negative） |
| Fact | 不可变、只有 description 的图节点 | 无 | 无 | 图节点，有 candidate/confirmed 状态 |
| Hint | 图外人类判断 | 无 | 无（Inbox 消息可近似） | 图节点（hint） |
| Observation | 无 | 工具结果（tool_result） | AOP 观察到的事实 | 由 artifact 支撑的观察 |
| Artifact | 无 | 无 | Web 归档的原始产物 / loot | 带 SHA-256 的证据文件 |
| Verdict | 无（complete 即完成） | 无 | 无（Goal Evaluation 是反馈） | 成功/失败结论，含 authority |
| Lease | Intent/reason 心跳租约 | 无 | 无（SQLite 排他锁、任务租约） | 存储写者 lease；workbench lease |
| Journal | 无（Server 用 SQLite 持久化图） | JSONL transcript | AOP 事件流 | per-run 记录哈希链 |
| Blackboard | 是（Fact/Intent/Hint 图） | 无 | 无 | 是（Board + 图投影） |
| Inbox | 无 | 无 | Router 的持久输入队列 | 无 |
| Extension | 无 | Go 包 + 接口 + DI | `Extension`/`Set`/`Scope` | 端口实现 + 静态注册表 |
| Reflex | 无 | 无 | JEV 学到的可复用流程 | 无 |

---

## 3. 三个参照系统解剖

每个小节按同一组问题展开：定位、工作单元、数据模型、控制流、协调、执行边界、成功判定、恢复、扩展、已知限制，最后列 2–3 条与 Red Harness 的结构差异。

### 3.1 Cairn：以黑板协议表达搜索空间

**定位。** Cairn 自述是“通用 AI 状态空间搜索引擎，先在自主渗透测试上验证”：给定 origin 与 goal，在未知状态空间中搜索路径。渗透测试只是其中一个实例。[L3 `README`]

**工作单元。** `Project` 是探索实例，状态为 `active | stopped | completed`，`completed` 可通过 `reopen` 撤销。`bootstrap_enabled` 控制初始态是否允许一次“直接尝试解决”的推进。[L2 `docs/specs/server-protocol.md` §Project]

**数据模型。**

- `Fact`：已确认的客观事实，只有 `description`，只增不改；`origin` / `goal` 是创建时写入的两个特殊 Fact。[L2 `server-protocol.md` §Fact]
- `Intent`：图上的一条边/动作记录。`from[]` 可包含多个 Fact（超边语义），`to=null` 表示尚无结论；`creator` 创建时写入且不可变，`worker` 表示当前认领者，`last_heartbeat_at` 用于超时；已结论的 Intent 不可修改。[L2 `server-protocol.md` §Intent]
- `Hint`：图外输入，可表达人工策略或“当前态势评估”；`active`、`stopped`、`completed` 都允许补充。[L2 `server-protocol.md` §Hint]
- `Project.reason`：项目级协调状态，不属于图，表示“当前有人正在对整个项目做一次 reason 判断”。[L2 `server-protocol.md` §Project.reason]

**控制流。** Dispatcher 是唯一协议写者：Agent 不 claim、不 heartbeat、不直调 Cairn API，只接收渲染好的 prompt 并返回结构化 JSON；Dispatcher 解析后再写回 Server。任务收敛为三类主任务 `bootstrap`、`reason`、`explore`，其中 `bootstrap` 只在项目初始态运行；`bootstrap` 与 `explore` 另有同 session 的收尾形态 `bootstrap_conclude`、`explore_conclude`。[L2 `docs/specs/dispatcher-design.md` §设计要点]

**协调与并发。**

- Intent 生命周期：声明（可同时认领）→ heartbeat 续约 → conclude 产出 Fact，或 release 放弃；超时无心跳则清空 `worker`，等待重新认领。[L2 `server-protocol.md` §Intents]
- 项目级 `reason` lease：同一项目同一时刻最多一个；claim/heartbeat/release 都需要 `worker` 身份。[L2 `server-protocol.md` §Projects]
- 项目切到 `stopped` 时，Server 立即清空所有未结论 Intent 的 `worker` 与 `project.reason`，这是硬停止信号；消费者应取消本地任务并停止容器。[L2 `server-protocol.md` §PUT /projects/{id}/status]
- Dispatcher 当前按单实例设计，不支持多个 Dispatcher 共同调度同一 Server。[L2 `dispatcher-design.md` §设计要点]

**执行边界。** 默认每个项目一个容器；`local` 模式让 worker 直接在 Dispatcher 宿主上以子进程运行，复用本机已登录的 CLI，但没有 Docker 沙箱。`bootstrap` 与 `explore` 支持“先执行、超时/解析失败后同 session 进入 conclude 收尾”的两阶段模式。[L2 `dispatcher-design.md`]

**成功判定。** Server 不做推理，只维护图一致性。消费者在判断若干 Fact 共同满足 goal 后调用 `POST /projects/{id}/complete`，原子地创建一条 `from=[facts]`、`to=goal` 的已结论 Intent，并把项目置为 `completed`。[L2 `server-protocol.md` §complete] 如果外部验证发现判断有误，`reopen` 会删除完成边、把纠错说明写成新 Fact，并追加一条 `external_feedback` 的已结论 Intent，再回到 `active`。[L2 `server-protocol.md` §reopen]

**恢复与可观测性。** Server 用 SQLite 持久化图，默认路径 `~/.local/share/cairn/cairn.db`；表包含 `projects`、`facts`、`intents`、`intent_sources`、`hints` 与 `settings`。[L1 `cairn/src/cairn/server/db.py`] 通过 heartbeat 超时回收 claim；`export?format=yaml` 提供 prompt 所需的图快照，`export?format=timeline` 提供时间线。[L2 `server-protocol.md` §导出] 已知限制：Intent 只保存当前 `worker`，不保存历史；项目 `stopped` 后无法从图上看出“最后是谁在推进”。[L2 `server-protocol.md` §PUT /projects/{id}/status] 重启恢复与并发事务的具体语义未在规范中展开，标 `[待验证]`。

**扩展方式。** 固定任务类型 + prompt 组 + worker driver（如 `claudecode`、`codex`、`mock`）；`dispatch.yaml` 只描述运行期参数。[L2 `dispatcher-design.md` §配置模型]

**与 Red Harness 的结构差异。**

1. Cairn 的 Intent 是“边 + 认领生命周期”，与 Fact 同图；Red Harness 的 Intent 是图节点，Attempt 另有独立生命周期与 Observation/Artifact 证据链。Cairn 的结论是文本 Fact，不要求归档证据；Red Harness 的 finding/negative Claim 必须引用 Observation 与 Artifact。
2. Cairn 的完成是消费者的一次写操作（`complete`）+ 可 `reopen` 的外部纠错；Red Harness 当前要求图证明（`GoalsMet` + 合法 `proves` 边）或 Verifier，v5 目标进一步收敛到仅 Verifier。
3. Cairn 面向多消费者/多 worker 的共享 Server；Red Harness 是一个 Run 内串行 Reasoner + N 个 Executor 槽，单写者在 kernel 内。

### 3.2 norma：可组合的通用 agent runtime

**定位。** norma 是“general-purpose Agent Harness SDK in Go”：把语言模型变成自主 agent，通过流式循环让模型检查、执行、推理，同时宿主保留 prompt、工具与权限控制。SDK 不内置系统提示词。[L3 `README`；L1 `agentcore/agentcore.go:1-6`]

**工作单元。** `Session` 是长生命周期会话，`Prompt` 可重复调用，消息与 usage 跨调用保留；`Run` 是一次性便捷入口。一次 `Query` 是最小 agent loop。[L1 `agentcore/agentcore.go`；`harness/query.go`]

**数据模型。** `llm.Message` / `ContentBlock` / `StreamEvent` 是统一消息层；Anthropic 与 OpenAI 适配器都归一到同一种 Anthropic 风格 content-block 模型。工具调用与结果显式配对；被拒绝或中止的调用会生成合成 `tool_result`，避免消息协议断裂。[L1 `llm/`；`harness/query.go`；L3 `README`]

**控制流。** `Query` 返回 `iter.Seq2[Event, error]`，最终事件是 `KindResult`，携带 `Terminal`（终止原因、错误、usage、turn 数、完整消息快照、最终文本）。终止原因包括 `completed`、`max_turns`、`timeout`、`model_error`、`prompt_too_long`、`stop_hook_prevented` 等。[L1 `harness/event.go:34-72`]

**工具与调度。**

- `CoreTool` 接口自描述：名称、描述、JSON-Schema、`IsReadOnly`、`IsConcurrencySafe`、`CheckPermissions`、`Call`。[L1 `tool/tool.go:89-99`]
- `Build` 对未声明的行为应用 fail-closed 默认：非只读、非并发安全、需要审批。[L1 `tool/tool.go:101-129`]
- 调度器对只读工具并行、对变更工具串行；`Registry` 保持注册顺序，`Schemas()` 生成 provider 侧工具定义。[L1 `harness/`；`tool/registry.go`]
- 延迟工具（deferred tools）先隐藏 schema、按需发现，控制上下文占用。[L3 `README`；L1 `tool/deferred.go`]

**权限管线。** `permission` 包建模 `allow / deny / ask`，六种模式（`default`、`acceptEdits`、`bypassPermissions`、`plan`、`dontAsk`、`auto`），allow/deny 规则列表与 deny-priority。`Evaluate` 是四阶段管线：工具自检、规则、模式、宿主回调；显式 deny 规则优先于任何模式，包括 bypass。[L1 `permission/permission.go:49-55`、`Evaluate`]

**上下文生命周期。** `compaction` 提供 MicroCompact（清理陈旧工具结果）、AutoCompact（在 token 阈值处摘要并保留完整历史）、Reactive（prompt-too-long 时强制一次并重试）。压缩是非破坏性的：发给模型的只是边界之后的视图；被调用的 skill 文本会在压缩后重新注入。[L1 `compaction/compaction.go:1-30`]

**组合式能力面。**

- `hook`：八个生命周期回调点（`PreToolUse`、`PostToolUse`、`PostToolUseFailure`、`UserPromptSubmit`、`SessionStart`、`SessionEnd`、`Stop`、`SubagentStart`），可阻断、改写工具输入、注入上下文或门控 Stop。[L1 `hook/hook.go:18-26`]
- `subagent`：复用同一 loop 的隔离子 agent，带递归深度保护，以 `Agent` 工具暴露给父会话。[L1 `subagent/subagent.go:1-12`]
- `coordinator`：顶层 agent 分解工作；既支持 LLM 通过 Agent 工具动态派发，也支持 `RunParallel` 程序化扇出。[L1 `coordinator/coordinator.go:1-10`]
- `mcp`：stdio JSON-RPC 与进程内 server，把远程工具暴露为 `mcp__<server>__<tool>`。[L1 `mcp/`]
- `plan`：只读探索 → 计划审批（`ExitPlanMode`）→ 权限模式翻转。[L1 `plan/plan.go:1-10`]
- `memory`：Markdown + YAML frontmatter 的持久记忆，`MEMORY.md` 索引，按相关性召回。[L1 `memory/memory.go:1-10`]
- `skill`：`SKILL.md` + frontmatter 的指令包，按需注入，可解锁声明的 MCP 工具。[L1 `skill/skill.go:1-10`]

**成功判定。** norma 没有“外部验证器”或“图证明”这一层；循环结束只说明模型停止或某个预算/错误触发，`Terminal.Reason` 不是成功结论。README 的定位也是“宿主控制”，没有内建成功权威。[L1/L3；未穷举，标 `[待验证]`：是否存在宿主侧验证示例]

**恢复。** append-only JSONL transcript；`Session.Resume` 重建消息历史与累计 usage，并清理崩溃时未落盘结果的悬空 tool_use。[L1 `agentcore/agentcore.go`、`transcript/`]

**与 Red Harness 的结构差异。**

1. norma 是“通用的执行内核”，成功与否交给宿主；Red Harness 是“信任边界内核”，成功由证据与权威强制。Red Harness 最可对照的是 norma 的工具/权限/压缩层，而不是它的成功语义。
2. norma 的会话与上下文是一等公民；Red Harness 的 agent 会话是 Reasoner/Executor 的运行载体，模型可见工具由 Pi/容器镜像提供。
3. norma 用 Go 接口与依赖注入组合能力；Red Harness 用窄端口 + 静态构造注册表，并在架构测试中禁止 kernel 触碰 I/O。

### 3.3 cyber-harness：以扩展图为中心的产品框架

**定位。** cyber-harness 是“single binary for pentest, red team, bug bounty”的通用 agent harness：`cyber-scan`（扫描 + 代理 + IOA + 浏览器）、`cyber-audit`（源码/二进制审计）、`cyber-harness`（profile-neutral Web Hub）、`agent`（最小本地 agent）由构建期 editions 组合。[L3 `README`；L2 `docs/architecture.md` §应用结构]

**扩展装配。** 核心口号是“everything is an extension”。

- `harness.BaseExtensions` 返回有序基础扩展；`harness.New` 在其上构造工具宿主或会话 Agent；`Config.Session` 为 nil 时是纯工具宿主。[L1 `pkg/harness/harness.go`、`pkg/harness/base.go`]
- `extension.New(a, b, c)` 显式组合，按声明顺序加载、逆序关闭；Set 不推导依赖图，也不靠 import 副作用发现插件。[L1 `core/extension/extension.go`；L2 `docs/developer/extensions.md`]
- `Define[T]` / `Add[T]` 用于“多个条目汇入贡献点”（工具、命令、知识）；`Provide[T]` / `Use[T]` 用于“一个能力供后续扩展借用”。类型本身就是键；借用不能指向自身或后面的扩展。[L1 `core/extension/scope.go`；L2 `docs/developer/extensions.md`]
- 加载成功后注册表冻结；失败从失败扩展开始逆序回滚；`ErrCloseIncomplete` 或关闭超时会保留当前及更早依赖，供宿主用新 context 重试。[L1 `core/extension/extension.go`；L2 `docs/developer/extensions.md`]

**工作单元与运行时。** `Session` 持有对话、队列与身份；一次外部提交形成 `Turn`，Turn 内执行 Agent Run。标准循环依次：解析 system prompt / `BeforeRun` → 排空 Inbox 并按窗口压缩 → 请求 Provider → 校验并执行工具（同一响应内可并行，默认上限 16）→ 检查停止条件。停止原因包括 `completed`、`terminated`、`stopped`、`budget`、`canceled`、`error`。[L2 `docs/architecture.md` §Agent 运行时、§停止条件]

**协调与持久化。**

- Inbox/Router：每个 inbox Profile 一个 Router，每个执行 Session 自己持有 mailbox；Router 只拥有 `inbox_route`，按消息、存活 Session 与持久任务目录选择 `new_task` / `task_id` / `session_id`。[L2 `docs/architecture.md` §Inbox 与后台生产者]
- SQLite WAL + `FULL` 同步保存消息、路由确认、任务历史、输入、执行记录、IOA outbox 与游标；状态目录有独占所有权锁；重启恢复任务进度，不恢复 OS 进程。[L2 `docs/architecture.md` §Inbox 与后台生产者]
- 幂等/去重：消息按 origin/sender/source_session/id 去重；peer 的 `task.result` 用应用协议稳定 ID 作为同一 sender/source_session 内的结果身份；已完成回执可重启恢复。[L2 `docs/architecture.md`]

**工具与命令。**

- Tool Registry 提供模型可见的结构化工具；Command Registry 提供 CLI 能力；两者有独立贡献点与执行契约，共用撤销与排空机制。[L2 `docs/architecture.md` §工具与命令的执行链]
- `bash` 用 `mvdan.cc/sh/v3/interp` 处理变量、builtin、重定向、管道；已注册 Command 优先于 PATH 同名程序。[L2 `docs/architecture.md`]
- Guardrail 在 `tool.before` 检查参数：`record` 继续，`review` / `block` 在 auto 下再判断后果、在 safe 下等待人工审批；审批事件重启后不恢复。[L2 `docs/architecture.md` §工具准入；`docs/user/tools.md` §工具准入与审批]
- 网络出口由 proxy 扩展发布稳定 `egress.Endpoint`，内置客户端借用，外部程序通过代理与 CA 环境变量接入；关闭 MITM 保留路由但停止解密。[L2 `docs/architecture.md` §网络出口]

**上下文与知识。** Prompt 扩展按顺序接受具名 section；system prompt 在一次 Run 的 `BeforeRun` 前解析，运行期间不变。Skill 正文来自扩展 Bundle 与本地目录，同名按来源优先级覆盖（Bundle、`.cyber/skills/`、`.agent/skills/`、CLI paths）；`cyber://skills/` 是虚拟文件位置。OKF 把较大的知识集合组织为索引、概念、引用与历史。压缩是有损的，精确证据应保存在文件或 Artifact 中。[L2 `docs/architecture.md` §上下文与知识；`docs/user/knowledge.md`]

**成功判定。** cyber-harness 有 Goal Evaluation：一次 Run 后通过独立模型请求检查轨迹摘要、结果和此前反馈，返回 `pass` / `continue` / `reason` / `feedback`；未通过但可继续时把反馈作为下一次输入；`--eval-rounds` 默认硬上限 20。它是**循环控制**，不是外部成功权威；最终仍由停止原因与宿主判断。[L2 `docs/architecture.md` §Goal Evaluation；`docs/agent.md` §Goal Evaluation]

**事件与可观测性。** AOP（Agent Operation Protocol）是事实事件流，覆盖 Session/Turn、operation、LLM 请求、工具、命令、PTY、压缩、评估、Guardrail 等；`core/events.Stream` 记录事实，`core/eventbus` 做域内类型化通知。`exts/otel` 消费 AOP 并投影为 OTel trace/log/metric，业务侧不引入 OTel SDK。[L2 `docs/architecture.md` §事件与数据；`docs/observability.md`]

**JEV / Reflex。** 每次判断使用 `type + context + options` 的 Claim；编译 Agent 依据真实证据与提交代码生成可复用 Reflex，发布前做语法、schema、原生契约、轨迹与回放检查；默认关闭接管，`mode: auto` 启用，`learning: frozen` 只复用不学习。[L2 `docs/architecture.md` §JEV 与 Reflex]

**与 Red Harness 的结构差异。**

1. cyber-harness 的扩展图是**静态装配机制**（编译期 import + 显式 Set），不是运行期动态插件市场；Red Harness 的 ports + 静态注册表在精神上更接近，但 cyber 把“贡献点/借用”做成了类型化 API。
2. cyber-harness 把会话、Inbox、持久任务、多节点协作放进运行时；Red Harness 刻意把跨 Run 编排留给 workbench/调用方，kernel 只做单 Run。
3. cyber-harness 的 Goal Evaluation 是模型反馈回路；Red Harness 的成功只由图证明或 Verifier 授权，模型输出永远只是提案。

---

## 4. 对比矩阵

轴的选择原则：能区分系统、可从固定 commit 观察、与后续决策相关、可被证伪。每格尽量给“机制 + 一个可验证事实”，不追求穷尽。

| # | 轴 | Cairn | norma | cyber-harness | Red Harness（当前代码） |
|---|---|---|---|---|---|
| 1 | 优化目标 | 状态空间搜索与多消费者调度 | 通用、可嵌入的 agent runtime | 单二进制安全 agent 产品框架 | 单次 Run 的信任边界 SDK |
| 2 | 工作单元与生命周期 | Project：长期，可 stop/reopen/complete | Query/Turn；Session 可续；one-shot Run | Session 持久 + Turn；产品级多 Run | 一个 Run、一个 Target；终态不可回退 |
| 3 | 状态真相源 | Server 中的 Fact/Intent/Hint 图；SQLite（`server/db.py`） | 内存会话 + append-only JSONL transcript | Session 状态 + SQLite WAL state dir | per-run journal；默认经 V4Bridge 落 schema 8 |
| 4 | 写路径与并发控制 | Dispatcher 唯一协议写者；Agent 只回 JSON | 单进程拥有 Session；工具调度串行变更 | Router 拥有 `inbox_route`；runtime 拥有 Session | `kernel.Controller` 单写者 + head CAS |
| 5 | 协调机制 | stigmergy 黑板 + claim/heartbeat + reason lease | loop + permission pipeline + coordinator | Inbox/Router + Goal Evaluation | 串行 Reasoner + N Executor 槽 + 情境签名唤醒 |
| 6 | 并行/扇出 | 每 Project 多 worker，scheduler 选人 | 只读工具并行；coordinator/subagent | 工具最多 16 路并行；subagent | `MaxConcurrentAttempts` 默认 1、上限 8；Reasoner 串行 |
| 7 | 执行边界 | container-per-project 或 local backend | 进程内库 + 本地工具 + MCP | 单二进制 + shell/proxy + subagent session | caller-managed Pi 会话 + Docker Target；无网络 ACL |
| 8 | 工具/命令表面 | 是否由 Agent 自带 `[待验证]` | 显式 tool registry + deferred tools | Tool Registry 与 Command Registry 分离 | 无模型可见工具注册表；工具来自 Pi/容器镜像 |
| 9 | 扩展机制 | 固定 task 类型 + prompt 组 + driver | Go 接口/DI + tool factory + hooks/MCP | 扩展图 `Define/Add`、`Provide/Use` | 窄端口 + 静态构造注册表；无插件系统 |
| 10 | 上下文/知识 | 黑板 + Hint + prompt；压缩 `[待验证]` | 非破坏性 compaction + memory + skill | prompt sections + skills 优先级 + OKF + compaction | 图 trail 回传 + 有界 board + skills 目录 + `context.truncated` |
| 11 | 成功/权威 | 消费者 `complete`；可 `reopen` 纠错 | 无外部成功权威，只有终止原因 | 模型 Goal Evaluation（反馈，不是权威） | 当前：图证明或 Verifier；v5 目标：仅 Verifier |
| 12 | 恢复/所有权/幂等 | heartbeat 超时；单 Dispatcher；重启 `[待验证]` | transcript resume | SQLite WAL 排他锁、重启恢复、去重 | Replay + lease + Interrupt；Target 由调用方管理 |
| 13 | 可观测/审计 | 协议 API + export yaml/timeline | 流式事件 | AOP 事件 + OTel 投影 + Artifact/Loot | journal 哈希链 + API 链校验 + workbench + `doctor` 审计链 |
| 14 | 交付形态 | Python Dispatcher + Server | Go library + examples | 多产品/多 edition 单二进制 | Go SDK + CLI + server/workbench + React |

补充轴（放表后，避免主表过宽）：

| 轴 | Cairn | norma | cyber-harness | Red Harness |
|---|---|---|---|---|
| 许可证/治理 | AGPL-3.0 | Apache-2.0 | AGPL-3.0 | 仓库根未声明 |
| 模型供应商耦合 | 通过 prompt/JSON，较中立 | Anthropic/OpenAI 双 adapter | openai/anthropic wire 协议 | 经 Pi adapter；无 provider 抽象层 |
| 安全加固责任 | 容器 + 调用方 | 权限管线 + 宿主 | 代理/审批/subagent 隔离提示 | 明确不做网络 ACL；caller_managed |

**设计家族聚类（不排名）：**

- **黑板搜索家族**：Cairn、Red Harness。共享“图是工作记忆 + 单一写者”，但对证据与权威的要求不同。
- **通用 runtime 家族**：norma。核心是 loop、工具、权限、上下文；没有领域图。
- **扩展图产品家族**：cyber-harness。核心是装配与产品化；运行时服务于多个产品入口。
- **信任边界 SDK**：Red Harness。核心是证据、终态与可审计性；刻意缩小运行时职责。

---

## 5. Red Harness 当前基线（以代码为准）

### 5.1 版本矩阵（不要混写）

| 名称 | 值 | 位置 |
|---|---|---|
| Manifest schema | 5 | `core/manifest.go:13` |
| RunDescriptor schema | 4 | `core/run.go:129` |
| live SQLite schema | 8 | `store/sqlite/store.go:19` |
| v5 目标 SQLite schema | 6 | `store/sqlite/v5_schema.go:3` |
| 默认磁盘写入 | v5 语义 → `V4Bridge` → schema 8 | `store/sqlite/v4_bridge.go:37-42` |
| 原生 v5 store | 已存在，尚未成为默认 | `store/sqlite`（`OpenV5Writer` 等） |

`migration.md` 明确：P4 已落地，P5（仅 verifier 权威）与 P9（切默认库、删 v4 桥）尚未完成。[L2 `docs/design/migration.md:3`、`:22`、`:26`]

### 5.2 控制循环

- `engine/kernel/controller.go` 是唯一控制循环；`engine/kernel/config.go:19` 的 `Store` 类型是 `engine.V5Store`。
- 一个串行 Reasoner + `MaxConcurrentAttempts` 个 Executor 槽；默认 1、上限 8。`engine/kernel/runner.go:358` 读取该策略，`controller.go:300-322` 创建 `executor-1..N`。[L1]
- Planner 由新信息唤醒：`situationSignature` 统计 finding/negative/hint/goal 状态/已结束 attempt；签名变化才唤醒，`PlannerHeartbeat` 兜底。[L1 `controller.go:1028-1074`]
- Explore 超时或输出不可解析时，同一 session 进入 Conclude 收尾。[L1 `engine/explore.go:79-139`]
- 情景签名长时间不变 → `stagnated`；预算/上下文/取消/清理失败分别映射到非成功结果。

### 5.3 成功权威：当前代码 vs v5 目标

| 维度 | 当前代码（P4 已落地） | v5 目标（P5/P9 未落地） |
|---|---|---|
| 成功来源 | 图证明（`GoalsMet` + 合法 `proves` 边）或外部 Verifier | 仅 `Verifier.Verify` |
| `core.ValidateSuccessVerdict` | 接受 `verifier` 与 `graph`，拒绝 `backend`（`core/state.go:164-176`） | 只接受 `verifier` |
| Verifier 角色 | 可选；配置后是“必需的反向检查”，拒绝/错误/超时使 Run 失败（`controller.go:1571-1582`、`:1690-1693`） | 必填 |
| graph 成功 verdict | `controller.go:1556-1558` 生成 `VerdictAuthorityGraph` | 删除 |
| 目标文档 | `docs/design/invariants.md:10`、`verification-redaction.md` 写“仅 Verifier” | 与目标一致 |

**结论：** 不能把“仅 Verifier”当成现状；也不能把“graph 或 Verifier”当成最终目标。文档与代码的差异主要来自 P5 尚未实施，而不是单纯文档腐化。

### 5.4 边界、扩展与产品面

- 集成靠窄端口：`engine/ports.go`（`AgentRuntimeFactory`、`Verifier` 等）与 `engine/store_v5.go`（`V5Journal` / `V5Reader` / `V5Recovery` / `V5ArtifactWriter` / `V5LogWriter` / `V5Store`）。[L1]
- 适配器是 `pi/`、`sandbox/docker/`、`verify/`、`store/sqlite/`；构造注册表是静态的 `internal/config/registry.go`（`targetBackends`、`agentRuntimes`），未知 kind fail closed。[L1]
- 工具由 Pi runtime/容器镜像提供；Skill 是目录约定：`pi/session.go:221-234` 扫描子目录中的 `SKILL.md`，`HARNESS_SKILLS_DIR` 传入会话。[L1]
- 产品面：`internal/api`（默认只读，`--control` 增加认证写路由）、`internal/workbench`（lease 保护的 supervisor/queue/sidecar/auth）、`web/`、`internal/report`；CLI 有 `run`、`runs`、`serve`、`doctor`、`backup`（工作树另有未提交的 `drill`）。[L1]
- 工作树未提交：`internal/drill/`（离线防御演练）、`engine/kernel/controller.go` 的 finalize 守卫、`internal/cli` 与 README 的 drill 入口。本文只把它们标为“工作树未提交”，不当作已发布能力。

### 5.5 当前代码 vs 目标文档对照

| 文档声明 | 当前代码 | 性质 |
|---|---|---|
| `docs/design/architecture.md:7`：“一个 Executor 槽位”“外部 Verifier 给出权威结论” | `MaxConcurrentAttempts` 默认 1、上限 8；图或 Verifier 均可成功 | 目标文档 vs 当前代码；P5 未落地 |
| `docs/design/invariants.md:10` I2：“成功当且仅当 Verifier” | `ValidateSuccessVerdict` 接受 graph | P5 未落地 |
| `CLAUDE.md`：v4 循环文件、`finalizing`、固定单槽 | 文件已删除；phase 无 `finalizing`；N 槽 | 过期描述 |
| `README.md:3,23,33`：planner + N 槽；图或 Verifier 双权威 | 与代码一致 | 现状描述 |
| `docs/design/migration.md:3`：P4 已落地，默认 schema 8 | 与代码一致 | 现状描述 |

---

## 6. 机制专题对照

每节按“各系统怎么做 / 保护了什么 / 代价 / 是否可迁移”四段写。迁移判断只针对机制，不代表采纳。

### 6.1 状态、真相与写路径

- **Cairn**：Server 是图真相源，Dispatcher 是唯一协议写者；Agent 只读 prompt、只回 JSON。[L2]
- **norma**：Session 拥有消息与 usage；工具结果追加到会话；transcript 是 append-only 恢复源。[L1]
- **cyber-harness**：Session runtime 拥有执行状态，Router 拥有 `inbox_route`，AOP 记录事实；SQLite 是持久状态。[L2]
- **Red Harness**：`kernel.Controller` 是唯一 board/state 写者；每次状态变更是一次带 `ExpectedHead` 的原子 append，`Journal.Finalize` 独占终态。[L1]

保护的性质：审计唯一性、可回放性、失败不冒充成功。代价：单写者可能成为吞吐瓶颈；跨进程协作需要额外的 lease/协议。可迁移性：Cairn 的“协议写者与执行者分离”与 Red Harness 的单写者同构，但 Red Harness 不需要多消费者 Server。

### 6.2 协调：黑板 / 队列 / 租约 / 唤醒

- **Cairn**：Intent claim + heartbeat + timeout + reason lease；stopped 时清空 claim，作为硬停止。[L2]
- **norma**：无共享黑板；协调发生在单进程内，靠工具调度与 coordinator/subagent。[L1]
- **cyber-harness**：Inbox/Router 做持久路由与准入；SQLite 排他锁保证单宿主；任务按最早待处理输入调度。[L2]
- **Red Harness**：串行 Reasoner，Planner 由情境签名唤醒；Executor 槽位按 open intent 填充；`PlannerHeartbeat` 兜底。[L1]

保护的性质：避免“有空槽才唤醒”的死锁；避免多写者。代价：心跳/租约需要时钟与超时语义；Red Harness 把时钟留在 runtime/适配器，kernel 保持无时钟。可迁移性：Cairn 的 reason lease 与“新信息唤醒”可对照，但 Red Harness 的 planner 是单实例，不需要项目级 lease。

### 6.3 工作单元与并行

- **Cairn**：Project 长期存在，可 stop/reopen；每 Project 多 worker 并行。[L2]
- **norma**：Session 可多次 Prompt；工具只读并行、变更串行；coordinator 可程序化扇出。[L1]
- **cyber-harness**：Session 持久，Turn 串行；同一响应的工具调用可并行（默认上限 16）；subagent 可异步。[L2]
- **Red Harness**：一个 Run 一个 Target；Reasoner 串行，Executor 槽可并行（默认 1、上限 8）；一个槽一次一个 Attempt。[L1]

保护的性质：并行不破坏因果与证据归属。代价：并发越高，预算、取消与证据归属越复杂。可迁移性：norma 的“只读并行/变更串行”是工具级策略，与 Red Harness 的 Executor 槽正交，可放在 Pi 适配器内部评估。

### 6.4 执行边界与工具

- **Cairn**：container-per-project 或 local；worker 是外部 CLI，工具面由 CLI/镜像决定 `[待验证]`。[L2]
- **norma**：进程内工具集（文件、shell、搜索、网络、后台任务、MCP），权限管线在调用前拦截。[L1]
- **cyber-harness**：单二进制；Tool/Command 双注册表；bash 解释器；Guardrail 审批；proxy 出口。[L2]
- **Red Harness**：`caller_managed` 是唯一隔离模式；Target 供应在 Docker 适配器；工具来自 Pi/容器镜像；kernel 不做进程/文件/网络 I/O。[L1/L2]

保护的性质：执行能力与信任边界分离。代价：工具越丰富，审批与审计面越大。可迁移性：norma/cyber 的工具审批与 fail-closed 默认可以在适配器层借鉴，不必进入 kernel。

### 6.5 扩展点设计

- **Cairn**：固定任务类型 + prompt 组 + worker driver；扩展靠替换 driver 与 prompt。[L2]
- **norma**：Go 接口 + 构造函数注入 + tool factory + hooks/MCP；扩展是编译期组合。[L1]
- **cyber-harness**：扩展图 `Define/Add`、`Provide/Use`；类型即键；加载后冻结；失败回滚。[L1]
- **Red Harness**：窄端口 + 适配器 + 静态注册表；无插件系统；架构测试强制依赖方向。[L1]

保护的性质：可组合性与可测试性；避免隐式全局状态。代价：静态组合需要重新编译；动态插件会扩大信任边界。可迁移性：cyber 的 `Provide/Use` 类型键模型适合对照 Red Harness 的构造注册表，但 Red Harness 的“kernel 不依赖适配器”约束更强。

### 6.6 上下文、记忆与技能

- **Cairn**：黑板是主要上下文；Hint 提供外部判断；压缩未在规范中说明 `[待验证]`。[L2]
- **norma**：非破坏性压缩 + 边界摘要 + skills 重注入；memory 文件 + 索引；skill 按需注入。[L1]
- **cyber-harness**：prompt sections 顺序；skills 多来源优先级与虚拟路径；OKF；压缩有损、证据留在文件/Artifact。[L2]
- **Red Harness**：图 trail 回传给模型；board 有界；skills 目录约定；`context.truncated` 记录压缩事件。[L1]

保护的性质：长任务可继续，又不把全部历史塞进请求。代价：摘要有损，可能丢失证据；技能注入会占用上下文。可迁移性：norma 的“压缩后重注入技能”与 cyber 的多来源技能优先级，都可在 Pi 适配器/workspace 层评估。

### 6.7 成功判定与权威

- **Cairn**：消费者 `complete` 声明完成；`reopen` 接受外部纠错。[L2]
- **norma**：无外部权威；`Terminal.Reason` 只说明循环为何停止。[L1]
- **cyber-harness**：Goal Evaluation 是模型反馈回路；停止原因不是成功证明。[L2]
- **Red Harness**：当前图证明或 Verifier；v5 目标仅 Verifier。`goal_candidate` 只是触发验证，不是成功结论。[L1/L2]

保护的性质：模型输出是提案，成功不可伪造。代价：必须维护证据链与最终验证；验证器成为外部依赖。可迁移性：Cairn 的 `reopen` 思路涉及“完成后再纠错”，与 Red Harness 的“终态不可回退”直接冲突，不能照搬；Goal Evaluation 只能作为 hint/建议，不能改变 outcome。

### 6.8 恢复、所有权与幂等

- **Cairn**：heartbeat 超时回收；单 Dispatcher；SQLite 持久化；Server 重启行为 `[待验证]`。[L1/L2]
- **norma**：JSONL transcript resume；清理悬空 tool_use。[L1]
- **cyber-harness**：SQLite WAL + 排他锁；重启恢复任务进度；消息/结果幂等与去重；明确“不承诺 exactly-once 副作用”。[L2]
- **Red Harness**：Replay + lease + Interrupt；`Journal` 链校验；默认经 `V4Bridge` 写 v8；P9 才切默认 v5 库。[L1/L2]

保护的性质：崩溃后可判断“做过什么、没做什么”。代价：恢复需要显式所有权与不完整的副作用语义。可迁移性：cyber 的幂等键与去重对 workbench 队列有参考价值；transcript resume 与 Red Harness 的 journal 恢复是不同层，不能混用。

### 6.9 可观测性与产品面

- **Cairn**：协议 API + export yaml/timeline；没有专门的可观测层。[L2]
- **norma**：流式事件；宿主自行消费。[L1]
- **cyber-harness**：AOP 事实流 + OTel 投影 + Web Hub + Artifact/Loot 归档。[L2]
- **Red Harness**：journal 哈希链 + 只读 API + workbench（图、证据、时间线、报告）+ `doctor` 审计链。[L1]

保护的性质：可审计、可复核、可交付。代价：事件模型与产品面会反向约束运行时。可迁移性：cyber 的“AOP 事实流 + 独立投影”与 Red Harness 的 journal/API 分层相近，但 Red Harness 的链哈希是更硬的审计约束。

---

## 7. 对 Red Harness 的启示（中性分层）

### 7.1 判定框架

每条候选机制都回答五个问题：

1. 触及哪条不变量（I1–I10）或哪条 v5 非目标？
2. 边界成本：只改适配器 / 改端口 / 改 kernel / 改核心语义？
3. 最小验证实验：能否用测试或离线命令验证，而不改生产路径？
4. 可逆性：能否以独立端口或 feature flag 引入？
5. 决策问题：一句话交给后续 ADR，不写“应该”。

### 7.2 A 组：与 v5 不变量直接兼容

这些机制可以放在适配器或产品层评估，不要求改变 kernel 权威。

| 候选机制 | 来源 | 映射层 | 兼容理由 | 决策问题 |
|---|---|---|---|---|
| 工具审批 fail-closed 默认 | norma `tool/tool.go:101-129` | Pi 适配器 / 容器 | 不触碰 kernel 权威；默认拒绝比默认允许安全 | 是否在适配器层统一默认拒绝，而不是依赖镜像配置？ |
| deny/abort 合成 tool_result | norma `harness/` | Pi 适配器 | 保持会话协议完整，不影响 journal | Pi 中断时是否需要补结构化结果？ |
| 非破坏性压缩 + 技能重注入 | norma `compaction/`；cyber skills | Pi 适配器 / workspace | 摘要若经 `core.Redactor`，不改变成功判定 | 压缩边界能否作为 `context.truncated` 的补充审计记录？ |
| 结构化 hint / 态势评估 | Cairn `Hint` | core 图 / CLI | Red Harness 已有 hint 节点与文件入口 | hint 是否需要更明确的结构化字段？ |
| 队列幂等/去重 | cyber Router | workbench sidecar | 属于产品层，不改 kernel | 队列幂等键是否进入 sidecar 审计？ |
| provider 中立消息模型 | norma `llm/` | Pi 适配器 | 属于 adapter 内部，不改 core 类型 | Pi 是否需要显式的 provider 归一化测试？ |

### 7.3 B 组：兼容但需要边界变更

| 候选机制 | 来源 | 需要的边界变更 | 决策问题 |
|---|---|---|---|
| 跨 Run 持久 Session/Inbox | cyber Inbox/Router | 与“一个 Run 一个 Target”冲突；需要产品层或新端口 | 是否把跨 Run 会话放在 workbench，而不是 kernel？ |
| subagent / coordinator 扇出 | norma、cyber | 需要新的生命周期、证据归属与槽位语义 | 子 agent 的产出如何绑定到唯一 Attempt/Observation？ |
| LLM Goal Evaluation | cyber `docs/agent.md` | 若参与成功判定，违反“成功只来自图或 Verifier” | 能否只作为 hint/建议，永不改变 outcome？ |
| 动态扩展图 / 插件 registry | cyber `core/extension/` | 当前静态注册表是有意设计；动态加载引入信任边界 | 扩展点是否只允许在 `runtime` 组合根，不进入 kernel？ |
| deferred tools / MCP | norma `tool/deferred.go`、`mcp/` | 工具目前由 Pi/镜像拥有；需要新工具端口 | 工具发现是否留在 Pi，SDK 只记录调用审计？ |
| transcript 级 resume | norma `transcript/` | 与“只从 journal/manifest 恢复”冲突 | 能否仅作为 adapter 内部会话恢复，不参与 Run 恢复？ |
| 多 Project 黑板服务 | Cairn Dispatcher/Server | 与单 Run 模型冲突；需要产品层 | workbench 是否拥有跨 Run 视图，而 kernel 保持单 Run？ |

### 7.4 C 组：与 v5 非目标冲突

这些不是“坏设计”，而是与 Red Harness 当前边界不兼容。作为调研结论记录，不代表最终决策。

| 候选/做法 | 来源 | 冲突点 | 文档表述 |
|---|---|---|---|
| 第二条可写探索路径 | 三者皆有 | v5 明确“不提供第二个可写探索路径” | 会破坏单写者与审计唯一性；只能作为适配器内部非权威事件 |
| 模型自评/自报作为成功 | cyber Goal Evaluation；norma stop reason | 成功只来自图或 Verifier | 可作为 hint，不可改变 outcome |
| 跨 Run 全局状态为真相 | Cairn Project；cyber Session | v5 要求 per-run journal | 会破坏 per-run 链与恢复边界 |
| kernel 内做进程/文件/网络 I/O | cyber 单二进制；norma 内置工具 | v5 非目标 + I10 | 会破坏可测试性与纯度 |
| 动态插件/工具注册进 kernel | cyber 扩展图；norma registry | v5 明确不做通用框架/插件系统 | 扩大信任边界；扩展点应留在组合根/适配器 |
| 网络 ACL / 出网代理作为 SDK 职责 | cyber proxy egress；Cairn 容器 | v5 明确不做网络 ACL | 属于调用方/部署层；SDK 只校验 Target 身份 |
| 多租户/多用户控制面进核心 | cyber Web Hub；Cairn Server | v5 是单 Run SDK | 产品面可留在 workbench，核心不引入 |

### 7.5 证据不足，暂不判断

- Cairn 的 Project 完成判定之外，是否还有自动验证；Server 的持久化后端与重启语义。
- norma 是否存在宿主侧验证/成功权威示例（仓库结构与 README 未显示）。
- cyber-harness JEV/Reflex 的成熟度、默认开关与生产使用证据。
- 三者的真实性能、成本与大规模运行数据；本次未做基准测试。

**中性写法示例：**

> 机制 X 在 Cairn 中用于 Y，保护的性质是 Z。迁移到 Red Harness 需要改动 A 边界，并与不变量 I1 交互。是否值得引入，取决于后续对 B 的实验结果；本文不给出结论。

---

## 8. 证据缺口与待验证清单

| 声明 | 当前证据 | 需读文件 | 预期确认点 |
|---|---|---|---|
| Cairn Server 的重启恢复与并发事务 | L1/L2 | `cairn/src/cairn/server/{db,services}.py` | 事务边界、锁、重启恢复 |
| Cairn worker 的工具来源 | L3 | `dispatcher/runtime/`、容器镜像 | CLI/工具集由谁提供 |
| Cairn completed 之外的验证 | L2 | `server-protocol.md`、`dispatcher/tasks/reason.py` | 是否只有消费者判断 |
| norma 的成功权威 | L1/L3 | `README.md`、`examples/` | 是否有宿主侧 verifier 示例 |
| norma 的 license 兼容性 | L1 | `LICENSE` | Apache-2.0 的 NOTICE/归属要求 |
| cyber JEV/Reflex 成熟度 | L2 | `exts/jev/`、测试 | 默认开关、回放覆盖、生产证据 |
| cyber 扩展失败回滚 | L1 | `core/extension/`、测试 | 部分初始化/Close 语义 |
| Red Harness 许可证 | L1 | 仓库根 | 当前无 LICENSE 文件 |

---

## 9. 术语表（本文用法）

| 术语 | 本文含义 |
|---|---|
| Run | Red Harness 的一次受控执行；Cairn 近似 Project；norma 的一次 `Run` 是单次 Prompt |
| Session | 长会话（norma/cyber）或 live agent 会话（Red Harness） |
| Turn | 一次模型轮次（norma/cyber）或一次 Reason/Explore 尝试（Red Harness） |
| Intent | 探索方向；Cairn 是边/动作记录，Red Harness 是图节点 |
| Claim | Red Harness 的证据断言；cyber JEV 的判断元组；两者不同 |
| Fact | Cairn 的不可变事实；Red Harness 的图节点 |
| Hint | 图外人类判断（Cairn）或图节点（Red Harness） |
| Observation | 证据观察（Red Harness）或工具结果/AOP 事实 |
| Artifact | 带哈希的证据文件（Red Harness）或归档产物（cyber） |
| Verdict | Red Harness 的成功/失败结论与 authority |
| Lease | 写者/claim 的所有权凭证；不同系统边界不同 |
| Journal | Red Harness 的 per-run 记录链 |
| Transcript | norma 的 append-only JSONL 会话记录 |
| Blackboard | Cairn 的共享图；Red Harness 的 Board/图投影 |
| Inbox | cyber 的持久输入队列 |
| Extension | cyber 的装配单元；Red Harness 的端口适配器 |
| Reflex | cyber JEV 学到的可复用流程 |

---

## 10. 参考资料

### 10.1 外部

**Cairn**（`oritera/Cairn@8e7e0ea67552383851dfcabfba0c4e9c8d007878`）

- `README.md`
- `docs/specs/server-protocol.md`
- `docs/specs/dispatcher-design.md`
- `cairn/src/cairn/dispatcher/scheduler/loop.py`
- `cairn/src/cairn/dispatcher/scheduler/worker_select.py`
- `cairn/src/cairn/dispatcher/tasks/`
- `cairn/src/cairn/dispatcher/runtime/`
- `cairn/src/cairn/dispatcher/protocol/client.py`
- `cairn/src/cairn/dispatcher/prompts/default/`
- `cairn/src/cairn/server/{db,models,services}.py`

**norma**（`Autumn-27/norma@d79faab3c2ae4dd27484f7f9934449edd3196bf5`）

- `README.md`
- `llm/`
- `harness/{query,streaming,tools,event}.go`
- `permission/permission.go`
- `tool/{tool,registry,schema,files,bash,deferred}.go`
- `compaction/compaction.go`
- `hook/hook.go`
- `subagent/subagent.go`
- `coordinator/coordinator.go`
- `mcp/`、`plan/plan.go`、`memory/memory.go`、`skill/skill.go`
- `agentcore/agentcore.go`、`transcript/`
- `examples/`

**cyber-harness**（`chainreactors/cyber-harness@9767f94737daa6f0e742f6ae067207ee14373472`）

- `README.md`
- `docs/architecture.md`、`docs/concepts.md`、`docs/agent.md`
- `docs/developer/extensions.md`、`docs/developer/hosting.md`、`docs/developer/ioa-harness.md`
- `docs/user/{knowledge,sessions,tools,web}.md`
- `docs/observability.md`、`docs/configuration.md`、`docs/integration.md`
- `pkg/harness/{harness,base}.go`
- `core/extension/{extension,scope,func}.go`
- `exts/{agent,session,subagent,inbox,otel}/`
- `Makefile`、`editions.env`

### 10.2 本地

- `core/graph.go`、`core/types_blackboard.go`、`core/types_evidence.go`、`core/board.go`、`core/state.go`、`core/types_policy.go`、`core/manifest.go`、`core/run.go`
- `engine/kernel/{config,controller,runner,writer}.go`
- `engine/ports.go`、`engine/store_v5.go`、`engine/explore.go`
- `store/sqlite/{store,v4_bridge,v5_schema}.go`
- `internal/config/registry.go`、`pi/session.go`
- `docs/design/{architecture,invariants,state-machine,migration,verification-redaction}.md`
- `docs/design/workbench-*.md`
- `README.md`、`CLAUDE.md`、`AGENTS.md`

---

## 附录 A：Red Harness 版本矩阵与当前/目标对照

见第 5.1、5.3、5.5 节。要点：

- Manifest 5 / RunDescriptor 4 / live SQLite 8 / v5 目标 SQLite 6 是四个不同版本号。
- 默认磁盘仍由 `V4Bridge` 写 schema 8；原生 v5 store 已存在但未切换。
- 当前代码接受 graph 或 verifier 权威；P5 才收敛到仅 verifier。
- `CLAUDE.md` 仍描述已删除的 v4 循环与 `finalizing` 阶段，不能作为现状依据。

## 附录 B：许可证与复用边界

| 仓库 | 许可证 | 对复用的含义 |
|---|---|---|
| Cairn | AGPL-3.0 | 阅读设计可以；复制/修改代码受 AGPL 约束，分发需评估 |
| norma | Apache-2.0 | 允许较宽松复用，需保留版权/NOTICE |
| cyber-harness | AGPL-3.0 | 同 Cairn |
| Red Harness | 未声明 | 当前没有明确的对外许可；对外发布前需要单独决策 |

本文只描述机制，不复制代码。任何实际借鉴代码的决定都应先做许可证审查。

## 附录 C：未验证声明清单

- [ ] Cairn Server 的重启恢复与并发事务语义（SQLite 后端已确认）
- [ ] Cairn worker 的工具来源与隔离细节
- [ ] Cairn 是否存在 `complete` 之外的自动验证
- [ ] norma 是否存在宿主侧成功权威示例
- [ ] norma LICENSE 的 NOTICE/归属要求
- [ ] cyber-harness JEV/Reflex 的生产成熟度
- [ ] cyber-harness 扩展失败回滚与关闭超时的完整测试覆盖
- [ ] Red Harness 的许可证选择
