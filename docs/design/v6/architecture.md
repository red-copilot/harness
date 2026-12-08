# Red Harness v6 目标架构：搜索编排平台

> **状态：v6 目标设计（提案）。** N1–N5 的领域、协议、存储、server、dispatch、worker、pentest pack 与 console 已在独立包中落地；生产 CLI 仍运行 P4 kernel，直到 N6 完成接线。本文描述目标架构；实现轨道见 [migration.md](migration.md)。本设计由[三个外部系统的架构调研](../reference-systems-research.md)与第一性原理推导得出；决策记录见 [ADR 0010](../adr/0010-search-platform-pivot.md)。

## 1. 系统边界

Red Harness v6 是一个**搜索编排平台**：给定一个已授权的起点与一个目标条件，让异构 worker 在未知状态空间中并行推进，共享一份只增不改、可回放的事实与动作记录；消费者可基于该记录声明完成，外部纠错可以重开搜索而不丢失历史。

- 一个 **Project** 是一次搜索实例：一个授权起点、一个目标条件、一份图。一个 server 可以托管多个 Project；每个 Project 在创建时固定一个 domain pack。
- **server** 持有图与真相，是唯一协议写者。
- **dispatcher** 负责任务选择、租约与 worker 监督；它只通过协议客户端与 server 交互。
- **worker** 执行具体动作，可以是任意语言的进程；它只提交结构化提案，不接触 server。
- **domain pack** 提供动作本体、prompt、goal 判定、证据策略、target 授权与脱敏规则。

v6 明确不做：

- 不实施网络 ACL。target 授权是声明与绑定校验，不是网络隔离；调用方对容器网络负责。
- 不是多租户托管服务。认证与角色是部署层能力，核心不建模租户。
- 不做分布式一致性或多节点共识。首版是单节点 SQLite；协议保留将来扩展的余地，但不承诺。
- 不在 server 内加载动态插件。pack 在编译期静态注册。
- 不用模型自评决定完成。完成是消费者对图的显式判断，可被外部反馈推翻。
- 不保留 Run 作为核心单位。旧 Run 只作为兼容读取或一次性只读导入。

## 2. 第一性原理推导

推导顺序固定为：不可约目标 → 必须永远为真的性质 → 能保证这些性质的最小组件 → 其余一律视为可替换实现。

### 2.1 不可约目标

> 给定一个已授权的起点与一个目标条件，在未知状态空间中让异构 worker 并行推进、互不重复，共享一份只增不改、可回放的事实与动作记录；消费者可基于该记录声明完成，外部纠错可重开搜索而不丢失历史。

### 2.2 必须永远为真的性质

每条性质至少有一个结构性执行点；文档承诺不算执行点。

| ID | 不变量 | 结构性执行点 |
|---|---|---|
| P1 | 每个 Project 一个命令执行器，持有 SQLite 写者租约；所有变更经协议；无旁路写路径 | `platform/server` 单写者 service；`internal/lease` |
| P2 | Fact 创建后不可变；无 update/delete 路径；纠错产生新 Fact | 只插不改；DB 触发器拒绝 `UPDATE`/`DELETE` |
| P3 | Intent 是 `from[] → to?` 的边；`open → claimed(fence) → concluded`；release 可回到 `open`（requeue）或以 `released` 终止（abandon）；claim 单调 fence；conclude/heartbeat 携带 `(worker, lease_token, fence)`，原子匹配否则 409 | `core.Intent` 状态机；fencing 校验 |
| P4 | 完成是消费者判断：只有 `consumer` 或 `admin`（非 worker）可 `complete`，且必须引用已存在 Fact；pack 的 goal rule 必须接受该集合 | 角色鉴权；goal rule；单事务 |
| P5 | reopen 只追加：`project.reopened` + 纠错 Fact + 补偿结论 Intent；completion edge 标 `superseded`，不删除；状态回 `active` | 补偿事件；投影关系 |
| P6 | 命令幂等：`command_id` 唯一；先去重后校验；同事务返回旧结果 | `command_log` 唯一约束 |
| P7 | 事件是审计真相：per-project 哈希链；事实、Intent、Hint 表是可重建投影 | `project_events`；replay；verify |
| P8 | worker 不可信：不能选 ID、写图、改状态、complete；输出只是 schema 校验过的提案 | worker 契约；server 校验 |
| P9 | stop 是硬停止：`project.stopped` + 对所有在飞 claim 递增 fence；旧 fence 的 heartbeat/conclude 一律失败 | fence bump；单事务 |
| P10 | 脱敏先于持久化：保留 sealed 类型；写入口只接受 sealed payload | `core/redact*.go`；端口签名 |
| P11 | 确定性与 pack 固定：domain 逻辑无 I/O；Project 创建时固定 pack ID/version，不可更换 | 纯函数接口；project 字段 |
| P12 | 恢复：重启不丢事件；启动时使在飞 claim 失效（requeue 或递增 fence）；过期 claim 可回收；同一数据目录单写者 | SQLite 事务；文件锁；启动恢复 |
| P13 | 单个 Intent 的 requeue 有上限（3）；超限由写入者改写成 `released`，客户端不能靠重排队延长一条方向的生命。**恢复（`Recover`）写入的系统 requeue 不计配额** | `core.MaxIntentRequeues`；`requeueCounts` 跳过 `system` 事件；`release`/`reap` 同事务 |
| P14 | 不权威的前提不能锚定方向：`from[]` 拒绝 `negative`（已证伪）与 `goal_candidate`（worker 自报） | `createIntent` 前置校验 |
| P15 | planner 是不可信提议者：只能 `intents.propose`，kind 限 explore/reason、priority ≤ 上限、pending 方向去重、禁用保留 action、body 严格解码；提案只是 `open` Intent，不构成执行授权 | `RolePlanner` 权限表；`proposeIntent` 校验；`DisallowUnknownFields` |
| P16 | 下发给 worker 的 prompt 是**切片**而非全图：pack 声明相关性（可选 `ContextSlicer`），dispatcher 强制条数与**字节**上限；来源数受 `MaxIntentSources` 限制，使必留集合永远装得下 | `domain.SliceContext` + `BoundedContext`；`DefaultContextLimits.Bytes`；来源上限 |
| P17 | 可执行知识是**编译期嵌入、按内容寻址**的 pack 制品：条目命令由库现算 SHA-256，`knowledge` 引用必须严格解码且 `sha256` 匹配。**校验点在 server 的 `claim` 事务内**，dispatcher 的预检只是快路径；知识不产生 Fact、不改变完成权威 | `domain.KnowledgeBase`/`CheckKnowledgePin`；`Registry.CheckIntent`；`//go:embed` + fail-closed 加载 |
| P18 | 规划提案不权威：worker 只能在结果中携带 ≤4 条 `explore` 提案；dispatcher 以 **planner 角色**提交 `intents.propose`，server 在单事务内校验 `from[]` 必须是可锚定 Fact、action 由 pack 声明、priority ≤ 上限并去重；提案不 claim、不执行、不完成，`plan` Fact 本身也不能作为 `from[]` | `contract.IntentProposal`；`dispatch.proposeIntents`；`store.proposeIntent`；`intentFrom` |

### 2.3 完成与纠错的事件形状

完成与纠错是本设计最容易自相矛盾的地方：既要“完成”，又要“可纠错”，还要“历史不可改”。解法是把**状态**当投影、把**纠错**当补偿事件：

- `project.created`：genesis，含 origin、goal、target、pack id/version 与 pack digest。
- `project.completed`：携带 `completion_intent` 与 `cited_facts`；同时存在一条 `from=cited_facts → goal` 的结论 Intent，其 `action` 固定为 `complete`。
- `project.reopened`：携带 `feedback_fact`、`superseded_completion_intent`、`correction_intent`；旧 completion Intent 的投影状态变为 `superseded`，图不删除任何节点或边。
- Project 状态、`completion_intent` 与 `reopen_count` 都由事件投影得出；`verify` 同时校验哈希链与投影一致性。

反向规则：

- 没有 `project.completed` 事件就没有 `completed` 状态；投影不能先行。
- `reopen` 不能删除、重写或“修正”旧 completion 事件的 payload；它只能追加新事件并标记 `superseded`。
- 任何校验、持久化或链校验失败都不得产生 `completed`。

### 2.4 被拒绝的偶然实现

以下做法在旧系统中出现过，但不是 v6 的本质：

- Run 作为终态不可回退的单位。
- 全局 Verifier 作为唯一成功权威。
- 规范化实体表作为唯一真相（而非事件投影）。
- v4 存储桥与双 schema 并存。
- 根 facade 与跨包类型别名。
- 单进程内核同时承担调度、执行与协议写入。
- server 内的动态插件或工具注册表。
- 用空槽可用性唤醒 planner；用模型自评改变完成状态。

## 3. 领域模型

### 3.1 实体

| 实体 | 字段要点 | 不可变性 |
|---|---|---|
| Project | `id`、`origin_fact`、`goal_fact`、`pack`/`pack_version`、`target`、`status`、`completion_intent?`、`revision`、`reopen_count`、时间戳 | 字段由投影维护；历史由事件保证 |
| Fact | `id`、`project_id`、`kind`、`description`、可选 `payload`、`evidence_refs[]`、`asserted_by`、`created_at` | 创建后不可变 |
| Intent | `id`、`project_id`、`from[]`、`to?`、`kind`、`action`、`payload`、`state`、`creator`、`claimed_by`、`lease_token`、`fence`、`heartbeat_at`、`expires_at`、`concluded_at`、`reason` | 结论 payload 不可变；状态可由补偿事件投影为 `superseded` |
| Hint | `id`、`project_id`、`author`、`body`、`state` | 不是图节点；只追加 |
| Worker | `id`、`kind`、`capabilities[]`、`last_seen`、`status` | 注册信息可更新 |
| Event | `project_id`、`seq`、`type`、`schema_version`、`at`、`payload`、`command_id`、`prev_hash`、`hash` | append-only |

Fact 的 `kind` 在核心中是开放的字符串，由 pack 的 Ontology 约束；核心至少识别 `origin`、`goal`、`finding`、`negative`、`external_feedback`、`plan`。`plan` 是规划轮次留下的决策记录：它可审计、可被 prompt 引用，但不是 finding、不是证据、不是完成权威，也不能作为新 Intent 的 `from[]`。Intent 的 `kind` 至少识别 `bootstrap`、`reason`、`explore`、`complete`、`correction`。

### 3.2 状态机

```text
Project:  active --complete--> completed --reopen--> active
          active|completed --stop--> stopped --resume--> active

Intent:   open --claim--> claimed --conclude--> concluded --reopen--> superseded
          claimed --release(target=open)|expire--> open
          open|claimed --release(target=released)--> released

Hint:     active --withdraw--> withdrawn
```

- `intents.release` 携带 `target=open|released`：`open` 表示 requeue，Intent 可再次认领；`released` 表示 abandon，方向终止且必须带 reason。
- `stopped → active` 允许显式 resume，并在同一事务里递增所有未结论 claim 的 fence。
- `completed → active` 只能经 `reopen`，不能经 resume。
- Intent 的 `superseded` 只由 `project.reopened` 的补偿事件驱动；它不是普通 conclude。
- `abandoned` 与 `released` 的区别：`abandoned` 表示方向被判定为无效并留下原因；`released` 表示租约主动放弃，Intent 仍可被再次认领。

### 3.3 完成与 reopen 的语义

**complete**：

1. 调用者必须是 `consumer` 或 `admin`；worker 永远不能。
2. `cited_facts` 必须全部属于该 Project 且已存在。
3. pack 的 `GoalRule` 必须接受 `cited_facts`（纯图谓词，只检查存在性、类型、引用与哈希，不检查证据语义）。
4. 单事务内：追加一条 `from=cited_facts → goal` 的 `complete` Intent、追加 `project.completed` 事件、更新投影。
5. 若 `expected_revision` 不匹配，返回 `stale_revision`，不写任何事件。

**reopen**：

1. 调用者必须是 `consumer` 或 `admin`。
2. 追加一条 `external_feedback` Fact。
3. 追加一条纠错 Intent（`kind=correction`）。它的 `from[]` 是 typed reference，可同时引用 `feedback_fact` 与 completion Intent；该 Intent 只由 `projects.reopen` 创建，普通 `intents.create` 的 `from[]` 仍然只接受 Fact ID。
4. 追加 `project.reopened` 事件，携带被推翻的 completion Intent。
5. 旧 completion Intent 投影为 `superseded`；Project 回到 `active`；`reopen_count` 加一。
6. 历史事件不删除、不重写。

## 4. 组件与职责

| 组件 | 职责 | 不负责 |
|---|---|---|
| `platform/protocol` | 线协议 DTO、命令/事件枚举、错误码、schema 版本 | 领域校验、存储 |
| `core` | Project/Fact/Intent/Hint/Event 类型、状态机、校验、链哈希、sealed 脱敏 | I/O、网络、存储、时钟 |
| `platform/domain` | DomainPack 接口与静态注册表 | 具体领域语义 |
| `platform/store` | Store 接口；SQLite journal、投影、replay、lease、artifact、backup | 协议、调度 |
| `platform/server` | 单写者命令执行器、HTTP/SSE、auth、惰性过期与 reaper | 任务选择、prompt、执行 |
| `platform/dispatch` | 唤醒、claim、prompt 渲染、worker 监督、停滞判定 | 直接写 store |
| `worker/*` | 任务/结果信封；`pi` 与 `docker` 适配；外部 worker 契约 | 图状态、完成判定 |
| `domains/pentest` | 动作本体、prompt、goal rule、target、redaction、evidence | 平台协议与存储 |
| `console/` + `web/` | 只读与受控控制台、图、证据、时间线、报告 | 第二条图写路径 |

## 5. 控制流

```text
consumer: projects.create(origin, goal, target, pack)
  -> server: project.created (genesis)

dispatcher:
  bootstrap Intent -> worker -> facts.create
  loop:
    reason Intent (claimed) -> plan Fact + intent_proposals
    dispatcher (planner role) -> intents.propose -> open explore Intent
    claim explore Intent (fence, lease_token)
    worker executes -> result proposal
    intents.conclude(fence, lease_token) -> conclusion Fact
    heartbeat / release / reap
  stagnation: revision 不变且无 open 工作 -> project.stagnated（非成功）

consumer: projects.complete(cited_facts)
  -> server: project.completed + complete Intent

external correction: projects.reopen(feedback)
  -> server: project.reopened + external_feedback Fact + correction Intent
  -> Project 回到 active；旧 completion 标 superseded
```

关键点：

- 每次变更都是单事务：追加事件 + 更新投影；不存在 `Get + Update + Append` 三步。
- server 是唯一写者；dispatcher、worker、console 都不能绕开协议。
- 完成与纠错都是显式命令；状态由事件投影得出，不能先写状态再补证据。

## 6. 并发、调度与恢复

### 6.1 租约与 fencing

- `intents.claim` 返回 `fence`（单调递增）与 `lease_token`（随机、一次性）。
- `heartbeat`、`release`、`conclude` 必须同时携带 `worker_id`、`lease_token`、`fence`；server 原子比对，不匹配返回 `409 stale_fence`。
- fence 由 server 递增，不依赖客户端时钟；TTL 以 server 时间为准。
- 过期 claim 可由 dispatcher 显式 `intents.reap`，也可由 server 在任意命令上惰性回收；单个 dispatcher 崩溃不会卡死项目。

### 6.2 调度

- 唤醒来自 SSE（`fact.created`、`intent.created`、`intent.released`、`project.status`）或心跳 tick；按图 revision 去抖。
- 选择 open Intent 时按优先级与年龄排序，再按 pack 与 worker capability 过滤。
- 每 worker、每 Project 有并发上限；cap 由 dispatcher 配置，pack 可声明更严格的默认值。
- `reason` 本身是一条被 claim 的 Intent，产出新 Intent 或 Fact；`bootstrap` 在空图上运行一次。
- 停滞是“无新信息”信号，不是失败终态：追加 `project.stagnated` 元数据与 reason Intent，永不转成 `completed`。

### 6.3 恢复

- server 启动时取得数据目录写者租约，重放事件或从 checkpoint 恢复投影。
- 对所有未结论 claim 递增 fence，使崩溃前的 worker 无法提交陈旧结果。
- 链损坏的项目进入只读 fail-closed 状态；不得“修复”历史后继续写。
- worker 的外部副作用是 at-least-once；协议只保证提交幂等，不保证外部动作只执行一次。worker 必须携带幂等键，预算与并发由 pack 与 dispatcher 约束。

## 7. 信任与安全边界

- **consumer 与 worker 角色分离**：只有 `consumer` 可以 `complete/reopen`；worker 永远不能。这是防止“执行者自证成功”的结构性约束。
- **worker 不可信**：server 校验 project 作用域、引用存在性、载荷大小与脱敏；`asserted_by` 记录主张者。
- **规划与执行分离**：worker 的 `intent_proposals` 只是建议；dispatcher 以 planner 角色提交，server 逐条校验后才成为 `open` Intent。提案不 claim、不执行、不完成，`plan` Fact 不能作为新方向的锚点。
- **证据可选但可要求**：默认不强制；pack 的 `EvidencePolicy` 可以要求某些 Fact/action 必须带内容哈希证据。证据引用必须可解析。
- **goal rule 是纯图谓词**：只做结构判断；一旦需要检查证据内容语义，它就已经变成 verifier，必须拒绝。
- **target 授权**：Project 创建时绑定 target 声明；Fact/Intent 的引用必须落在该 Project 内。核心不做网络 ACL。
- **脱敏**：保留 `core` 的 sealed 类型；所有写入口只接受 sealed payload。pack 可以提供额外规则，但不能绕过密封边界。

## 8. 包布局与依赖方向

```text
github.com/red-copilot/harness
├── core/                 纯领域：project/fact/intent/hint/event/chain/state/validate/redact（仅标准库）
├── platform/
│   ├── protocol/         线协议 DTO、命令/事件、错误码、schema_version
│   ├── domain/           DomainPack 接口 + 静态注册表
│   ├── store/            Store 接口 + sqlite/（journal、投影、replay、lease、artifact、backup）
│   ├── server/           命令执行器、HTTP/SSE、auth、reaper
│   └── dispatch/         调度、claim 循环、prompt 渲染、worker 监督
├── worker/
│   ├── contract/         任务/结果信封
│   ├── pi/               Pi 会话适配器（迁移自 pi/）
│   └── docker/           Target 供应（迁移自 sandbox/docker/）
├── domains/pentest/      动作、prompt、goal rule、target、redaction、evidence
├── console/              只读 API + 控制台（改造 internal/api）
├── web/                  UI
├── internal/lease/       文件租约（复用）
├── internal/report/      报告（复用）
├── cmd/harnessd/         server
├── cmd/harness/          CLI：project / dispatch / worker
└── docs/specs/           协议规范（版本化）
```

依赖方向：

| 包 | 允许依赖 | 禁止 |
|---|---|---|
| `core` | 标准库 | 任何第三方、I/O、时钟 |
| `platform/protocol` | `core` + 标准库 | 存储、server、dispatch |
| `platform/store/sqlite` | `core`、`platform/protocol`、SQLite 驱动 | server、dispatch、具体 pack |
| `platform/server` | `core`、`protocol`、`store` | dispatch、具体 pack、worker 实现 |
| `platform/dispatch` | `core`、`protocol`、`domain` 接口、`worker/contract`（调度对象契约） | 具体 pack、server 内部、store 实现 |
| `domains/*` | `core`、`protocol`、`domain` 接口、`worker/contract` | server、store、其他 pack |
| `worker/*` | `core`、`protocol`、标准库、第三方 | server、store、具体 pack |
| `console` | server 的只读接口或 store 读模型 | 任何写路径 |
| `cmd/*` | 全部 | —（唯一组合根） |

N5 的 `console/` 只做 handler 组合：`/v1` 转发到 v6 server，`/api` 转发到既有 Run API，其余路径服务静态资源并回退 SPA。认证仍由被转发 handler 负责；console 不解析 token，也不改变任一 API 的方法或只读契约。

arch test 必须覆盖 `platform` 与 `worker`；旧测试只 glob `engine/*.go`，这是已知缺口。当前 `platform/architecture_test.go` 只覆盖 `worker/contract`、`worker/process` 与 `domains/pentest`，`platform/domain`、`platform/dispatch` 仍未纳入，补覆盖前不得把该表当作已验证事实。

## 9. 现有资产：保留与退场

**保留并迁移**：

- `pi/session.go`、`sandbox/docker/{backend,runtime}.go` → `worker/`。
- `store/sqlite/{v5_journal,v5_schema,v5_replay,commit,backup}.go` 的 journal/链/投影/备份模式 → `platform/store/sqlite`。
- `core/redact*.go`、`core/record.go` 的规范 JSON 与密封模式。
- `runtime/workspace.go`、`internal/lease`、`internal/report`。
- `internal/api/{server,security,stream}.go` + `web/` → `console/`。
- `verify/command.go` 降为 pack 的 optional evidence tool，不再有权威。
- `internal/drill`（工作树未提交）可作为合成 domain 的 E2E 参考；不得作为已发布能力依赖。

**退场**：

- `engine/kernel/{controller,runner,writer}.go` 作为平台内核。
- `engine/ports.go` 的 `Backend`/`CompletionSource`/`Verifier` 权威。
- `core/state.go` 的 `Phase/Outcome/ValidateSuccessVerdict`。
- `core/graph.go` 的 Node/Edge 模型与 `core/types_blackboard.go` 的 Claim/Intent/Attempt 模型。
- `store/sqlite/v4_bridge.go`、根 `harness.go` facade、`engine/core_aliases.go`。
- `harness/v4` 配置映射、`core/run.go` 与 `internal/cli/runs.go` 的 Run 中心语义、verifier-only 文档。

## 10. 非目标与边界声明

- 本地 SQLite 不是对抗性信任边界：拥有文件读写权限的人可以改库；v6 提供 append-only、per-project 链与 `verify` 用于发现篡改，不承诺防恶意管理员。
- 脱敏只保证“已知 secret 值不落盘”，不保证识别所有敏感信息。
- `caller_managed` 式隔离仍是调用方责任；target 授权不是网络 ACL。
- 发布版本、模块路径与许可证在 v6 设计阶段不决定；Cairn 为 AGPL-3.0，本设计只做设计级借鉴，不复制代码。

## 11. 文档关系

- 协议契约：[protocol.md](protocol.md)
- 迁移与阶段：[migration.md](migration.md)
- 决策记录：[ADR 0010](../adr/0010-search-platform-pivot.md)
- 调研输入：[reference-systems-research.md](../reference-systems-research.md)
- 旧 v5 目标（历史）：[../architecture.md](../architecture.md)、[../invariants.md](../invariants.md)、[../migration.md](../migration.md)
