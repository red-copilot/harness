只读审查完成；未修改文件，未运行测试。以下只按代码行为与执行路径判断。

## 问题清单（按严重级别）

### 严重

1. **EvidencePolicy/Ontology 只在 dispatcher 执行，server 可被直接绕过**
   - `platform/dispatch/schedule.go:257-259,320-337` 才调用 `validateResultEvidence`。
   - `platform/store/sqlite/commands.go:542-578` 的 `intents.conclude` 直接接收 `FactProposal`，只做形状校验后写 Fact；`platform/store/sqlite/commands.go:278-292` 的 `facts.create` 也没有调用 pack 的 EvidencePolicy 或事实 kind/ontology 校验。
   - `domains/pentest/pack.go:156-183` 的 goal rule 只检查 `finding`/`negative` kind，不检查对应 Fact 是否真有证据。worker 可用自己的 worker token 直接 `claim` 任意 open Intent，再直接 `conclude` 一个无证据的 `finding`；不需要 dispatcher，也不需要 worker 返回值经过 `validateResultEvidence`。
   - `evidence_refs` 本身也只是字符串；`platform/protocol/commands.go:444-460` 和非空/去重检查并未把引用解析到 artifact，和协议中“证据引用必须可解析”的约束不一致。
   - 违反 P8/P10/P4，并使“worker 只是 proposal、成功由证据/Fact/Verifier 决定”的信任边界失效。修法：把 pack 的 EvidencePolicy、Fact ontology 和证据引用解析统一放进 `Store`/server 的单写事务，`facts.create` 与 `intents.conclude` 都必须在 `appendEvent` 前完成校验；直接 worker 路径也必须被同一校验覆盖。

2. **P17 knowledge pin 仅写在 dispatcher，worker 可直接 claim 绕过**
   - `platform/dispatch/schedule.go:52-64` 才调用 `verifyKnowledgePin`；`platform/store/sqlite/commands.go:444-470` 的 `claim` 只检查 Intent 状态和 worker 身份，不检查 action、capability 或 `knowledge.sha256`。
   - `platform/protocol/commands.go:719-722` 明确允许 worker 调用 `intents.claim`，server 也没有一个“必须由 dispatcher claim”的独立凭证。因此一个持有 worker token 的客户端可以直接 claim 未通过 pin 校验的 Intent；`Payload` 中的 knowledge 引用随后可由它自行使用。
   - 另外 `schedule.go:52-55` 在 `verifyKnowledgePin` 之前先 `FindAction` 并 `continue`，未知 action 的坏 pin 永远不会被 abandon，会永久留在 open 状态。
   - 违反 P17/P8。修法：在 server 的单写者 `claim` 事务中校验 pack action、knowledge id/digest 和 capability；或把 claim 限制为 dispatcher 专用授权，禁止普通 worker token 直接走 claim。不能把唯一执行点留在 dispatcher。

### 高

3. **P1/P6 存在第二个写入面：公共 DB handle 和直接 Reap/Recover**
   - `platform/store/sqlite/schema.go:118-126` 的 `Database.DB()` 公开返回 `*sql.DB`，任何调用者都可以直接 `INSERT/UPDATE/DELETE` journal 或 projection，绕过 `appendEvent`、command envelope 和角色校验。
   - `platform/store/sqlite/store.go:507-570` 的 `Store.Reap`/`Recover` 直接构造 `execution` 并调用 `appendEvent`；`platform/server/executor.go:60-68` 和 `platform/server/stream.go:100-102` 又直接暴露/调用它们。表面上事件和投影仍在同一事务，但没有 `command_log`、`command_id` 幂等记录或协议主体，绕过 P1 的单协议入口。
   - `cmd/harnessd/main.go:128-133` 才持有文件租约；`platform/server.New` 和 `sqlite.NewStore` 本身不要求租约，嵌入式调用可以启动多个 writer。
   - 修法：隐藏 `DB()`（改为仅测试包可用的 helper，或放到独立 fault-injection package）；从公共 `Store`/`Executor` 写接口移除 Reap/Recover，改为内部受信任命令；将 lease handle 作为 `Store`/server 构造前置条件并在生命周期内持有。

4. **worker 可用空身份 `intents.release` 终止任意 open Intent**
   - `platform/protocol/commands.go:399-430` 对 `target=released` 不要求 worker/lease/fence。
   - `platform/store/sqlite/commands.go:496-500` 在 `WorkerID == ""` 时跳过 `authorizeWorker`；`525-532` 允许 open Intent 直接转 `released`。
   - worker 角色可以调用 `intents.release`，所以任意 worker token 都能用空身份 abandon 一个尚未被 claim 的方向，绕过 admin-only 的 `intents.abandon`。
   - 违反 P8 和角色/策略边界。修法：open Intent 的 `released` 只能由 admin 执行；worker 的 release 必须要求 claimed 状态、完整 lease 身份和 fence。或者删除 worker 的空身份 release 路径，统一走 `intents.abandon`。

### 中

5. **P14 门禁只覆盖 `createIntent`/`proposeIntent`，多个 server-authored Intent 路径绕过**
   - `platform/store/sqlite/commands.go:156-174` 的 `projects.stagnate` 只检查 Fact 存在，直接把请求的 `From` 转成 reason Intent；它不调用 `createIntent`，所以可以用 `negative` 或 `goal_candidate` 作为 `from[]`。
   - `platform/store/sqlite/commands.go:186-230` 的 `projects.complete` 直接从 `CitedFacts` 构造 complete Intent，也没有经过 `intentFrom`。generic pack 的 goal rule 接受 `negative`，因此该路径可以完成一个以已证伪事实为前提的完成 Intent。
   - `platform/store/sqlite/commands.go:396-400` 只按精确字符串拒绝 `negative`/`goal_candidate`，但 `FactKind` 没有规范化，也没有 pack ontology 校验；大小写或空白变体可绕过精确比较。
   - `platform/dispatch/dispatcher.go:253-260` 自动 reason 时使用 `projection.FactIDs()` 全量作为来源；一旦图里有 `negative`/`goal_candidate`，`createIntent` 会拒绝整个 reason 创建，`scheduleProject` 会持续失败，形成新的停滞路径。
   - 违反 P14/P8。修法：抽出唯一的 `resolveIntentSources`，由 create/propose/stagnate/complete 共用；对 correction 的 typed Intent reference 走显式例外；在入站统一 canonicalize/校验 FactKind；自动 reason 只选择可权威引用的 Fact，而不是全量后让 server 拒绝。

6. **P13 的 system-level requeue 与 retry 无法区分，系统回收会消耗配额**
   - `platform/store/sqlite/commands.go:593-622` 的 `requeueCount` 把所有 `intent.released` 且 `target=open` 的事件都算作 requeue。
   - `platform/store/sqlite/commands.go:657-676` 的 `requeueClaims` 写出的也是同样的 `target=open` payload；`Store.Recover` 在 `store.go:535-570` 调用它。因此重启恢复产生的系统 requeue 会被后续 `release`/`reap` 计数，连续几次恢复后可能把正常方向提前改成 `released`。
   - 文档说 stop/resume 的系统 requeue 不消耗配额，但 `projectAction` 在 `commands.go:129-140` 只是 fence bump，没有调用 `requeueClaims`；实际 `requeueClaims` 只被 Recovery 使用。无论预期是 stop/resume 还是 recovery 例外，当前实现都不能满足文档。
   - 违反 P13 的配额边界和 P12 的恢复语义。修法：在 `IntentReleasedPayload` 增加向后兼容的 `requeue_cause`/`system` 字段（omitempty），只对真实 retry cause 计数；恢复/运维事件明确标记为 system；同时补 stop/resume 的实际行为测试。

7. **P16 的“必留 origin/goal/本次 from[]”在来源数超过预算时被破坏**
   - `platform/domain/context.go:73-92` 先添加 origin、goal 和 `from[]`，但 `add` 在 `len(ordered) >= limit` 时直接返回；因此 `from[]` 超过 62 个时，部分前提会被静默丢掉。
   - `platform/protocol/commands.go:330-334` 对 `From` 只做非空/去重，没有数量上限；合法 Intent 可以创建出无法完整注入 prompt 的来源集合。
   - 违反 P16 文档中“必留”的保证，也会让 worker 在缺少自身前提的情况下执行。修法：server 拒绝 `len(from)+mandatory` 超过 context 上限的 Intent，或让 mandatory set 独立于可裁剪预算并加显式截断审计；补一个超过上限的负向测试。

8. **P15 `rationale` 被接收但完全丢弃，action 也没有按 pack 校验**
   - `platform/protocol/commands.go:315-323` 定义了 `Rationale`，但 `platform/store/sqlite/commands.go:375-380` 构造 `domain.Intent` 时没有保存它；CLI 在 `cmd/harnessctl/project.go:406` 说“rationale recorded in the event”，实际事件中没有该字段。
   - `platform/store/sqlite/commands.go:339-365` 只校验 action 非空；`platform/dispatch/schedule.go:52-55` 遇到未声明 action 直接跳过。因此 planner 可以创建大量永远不可派发的 open Intent，且 CLI 帮助中“action declared by the domain pack”的约束并不存在。
   - 违反 P15 的“提案经过校验/可审计提议”语义，并留下半成品输入字段。修法：把 `rationale` 放入 `IntentCreatedPayload` 或 `Intent` 的 omitempty 字段；propose 时通过 pack resolver 校验 action；未声明 action 返回 `invalid_argument`，不要静默跳过。

### 低

9. **分层规则与架构测试有缺口**
   - `docs/design/v6/architecture.md:247` 规定 `platform/dispatch` 只能依赖 `core`、`protocol`、`domain`，但 `platform/dispatch/schedule.go:13-16`、`config.go:10-11`、`dispatcher.go:13-16` 直接导入 `worker/contract`。
   - `platform/architecture_test.go:91-113` 只检查 worker contract/process 和 `domains/pentest`，没有把 `platform/domain`、`platform/dispatch` 放入 allowed map，无法捕获上述依赖或未来的越界。
   - `platform/domain` 生产代码确实只依赖 core+stdlib；`domains/pentest` 生产代码只依赖 core/v6+platform/domain，这两个目标本身未发现越界。修法：将 dispatch 的 worker DTO 通过允许的 protocol/domain 接口传入，或明确更新架构允许表；同时补齐 architecture test。

10. **测试主要覆盖 happy path，关键绕过路径没有测试**
    - `platform/dispatch/knowledge_test.go:97-...` 只测 dispatcher 路径，没有测试 worker 直接 `claim` 坏 pin。
    - `platform/store/sqlite/commands_policy_test.go:147-180` 只测试 `createIntent` 的 negative/goal_candidate，没有测试 `stagnate`/`complete` 路径。
    - `platform/store/sqlite/commands_policy_test.go:72-142` 没有覆盖 system requeue 不计入 P13 配额。
    - `platform/domain/context_test.go` 没有覆盖 `from[]` 超预算。
    - 这些都是当前安全/边界绕过，而不是单纯覆盖率问题。

## 已核对未发现的问题

- **P2**：`facts` 表有 `facts_no_update`/`facts_no_delete` 触发器（`platform/store/sqlite/schema.go:336-339`），生产命令路径没有发现 Fact update/delete。
- **P7 协议命令路径**：`appendEvent` 在 `platform/store/sqlite/commands.go:705-729` 同事务写事件和投影，`persistEvent` 也在同一事务；新增 `intents.abandon`/`intents.propose` 没有绕过这套路径。
- **持久化兼容**：`Manifest.Scope`、`RunPolicy.Scope/Verification` 使用指针，`Task.AcceptPattern`、`Verdict` 新增字段、`Observation.Facts` 等均带 `omitempty` 或指针；`core/manifest_compat_test.go:22-48` 固定了旧 manifest 的 canonical encoding。静态核对未发现新的 old Project/event canonical encoding 漂移。

## 文档说了但代码没做

- `docs/research/pentest-agent-architecture-fusion.md:237` 说 `requeueClaims` 是 stop/resume 的运维动作且不消耗配额；代码中 stop/resume 只 bump fence，`requeueClaims` 实际只由 `Recover` 调用（`platform/store/sqlite/store.go:535-570`）。
- `docs/research/pentest-agent-architecture-fusion.md:253` 说角色矩阵测试覆盖 19 条命令；当前 `CommandTypes()` 有 20 条（`platform/protocol/schema.go:62-84`），测试是动态遍历而非固定 19 条。
- `docs/research/pentest-agent-architecture-fusion.md:260` 明确说 planner 唤醒条件和 LLM planner worker 尚未实现；代码也没有自动 actor，只有 CLI `project propose` 通道。这是文档诚实地标注的未完成项，不应被当成已完成能力。
- `docs/research/pentest-agent-architecture-fusion.md:269` 说 origin/goal/`from[]` 必留；`platform/domain/context.go:73-92` 在超过预算时会丢弃部分 `from[]`。
- `docs/research/pentest-agent-architecture-fusion.md:287` 说 pin 不符的 Intent “worker 看不到”；只有 dispatcher 路径如此，worker 直接 claim 的路径没有被 server 阻断。
- `cmd/harnessctl/project.go:406` 说 `rationale` 会记录在事件中；`platform/store/sqlite/commands.go:375-380` 实际丢弃该字段。
- `docs/research/pentest-agent-architecture-fusion.md:292` 已承认 worker 可用空身份 release open Intent；当前代码仍保留该缺口，没有把“待办”变成结构性拒绝。
- `internal/v6config/token_init.go:18` 和 `cmd/harnessctl/main.go:173` 仍声称 init 只创建三类 token；实际 `token_init.go:36-42` 创建 admin、consumer、planner、worker 四类。