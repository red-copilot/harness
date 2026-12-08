# Red Harness 目标架构设计

**基于自主红队智能体研究的 v1.0 提案**

> 状态：`Proposed`，非规范。按 `AGENTS.md`，`docs/design/` 只承载提案与 ADR；与 Go 类型或测试冲突时，代码为准。
> 适用基线：Claim/Intent v4、descriptor schema v4、manifest schema v5、SQLite schema v8、kernel v5 控制循环。
> 关联研究：`docs/research/autonomous-redteam-agent-architecture-v2.md`。

---

## 0. 设计立场

1. **Harness 是信任边界，不是智能体框架。** 内核只负责"什么被允许、什么算发生、什么算成立"；推理、知识、记忆压缩、报告渲染都在适配层。
2. **成功只由独立权威裁决。** 现有 `VerdictAuthorityVerifier` / `VerdictAuthorityGraph` 的方向正确，本次设计只给它补"等级"和"证据绑定"，不新增第二种成功权威。
3. **状态是事实图，不是对话。** `Board` 已经是事件投影；本次把 `Observation` 的 `Kind/Summary/Target` 升级为可查询的 `Fact`，并给事实加污点与来源。
4. **授权必须在派发前强制。** 内核做意图级门禁，沙箱做网络级硬门禁；两层都必要，缺一层就只是"提示"。
5. **默认不破坏兼容。** 新字段全部可选、`omitempty`；严格行为由 policy 开关控制，默认关闭；不轻易 bump schema。

**一句话目标形态**

> 一个单写者、事件溯源、可回放的探索内核：接收一个授权范围与一个目标，维护一张带证据的事实图，按预算派发意图，用独立验证器把"疑似"变成"确证"，并把整个过程留成可审计的轨迹。

**非目标**

- 不做扫描器编排平台（那是 adapter 的事）。
- 不做知识库/向量库（只定义查询契约，存储与检索在 `internal/knowledge`）。
- 不做多租户 SaaS、不做模型训练、不做 UI 重写。
- 不引入嵌套 Run 来做"子智能体"（P3 之前不做，理由见 §9）。

---

## 1. 现状审计：12 个模块的完成度

| 模块 | 现状 | 代码依据 | 判定 |
|---|---|---|---|
| **M1 状态** | `Claim`（origin/goal/finding/negative）+ `Node`/`Edge` + `Observation`；`Node.Payload` 是未解释的 JSON | `core/types_blackboard.go`、`core/graph.go`、`core/types_evidence.go` | **半有**：有图，无类型化事实 |
| **M2 知识** | 仅 `MaterializeSkills` 把技能目录铺进工作区；无检索、无适用性判定 | `engine/kernel/config.go` | **缺** |
| **M3 规划** | 串行 Reasoner；`situation signature` 唤醒；`planner_heartbeat`；`stagnation_rounds` | `engine/kernel/controller.go`、`AGENTS.md` | **有骨架，缺调度数学** |
| **M4 执行** | Pi RPC 会话；`ExploreStrategy` 生成/解析；`MaxReportBytes` 上限 | `pi/`、`core/types_blackboard.go` | **半有**：有协议，无工具契约 |
| **M5 记忆** | journal 全量 + `ContextPolicy` 的条数/字节上限 | `core/types_policy.go` | **半有**：有界，无分层/压缩 |
| **M6 验证** | `Verifier` 端口、图证明、`settle_grace`、`ValidateSuccessVerdict` | `verify/command.go`、`engine/kernel/evidence.go` | **半有**：二值裁决，无等级/差分 |
| **M7 编排** | 单写者、租约 + fencing、N 个 Executor 槽、planner 串行 | `engine/kernel/writer.go`、`controller.go` | **有** |
| **M8 治理** | `TargetSpec`/`TargetBinding`；Docker 沙箱；无范围清单、无出口策略、无审批门 | `core/types_target.go`、`sandbox/docker/` | **缺**（最关键） |
| **M9 预算** | Run 级 `Budget`、attempt 级 `AttemptBudget`；无 per-intent / per-host 归因 | `core/run.go`、`core/types_policy.go` | **半有** |
| **M10 审计** | 哈希链 journal、`SealedBatch`/`SealedArtifact` 写入时脱敏、replay | `core/redact.go`、`store/sqlite/` | **半有**：无 finding 报告投影 |
| **M11 评估** | `run_stats` 有计数；无评测 harness、无归因分类 | `store/sqlite/run_stats.go` | **缺** |
| **M12 人机** | hints 作为图节点一等输入 | `core/graph.go`、`hint_test.go` | **半有**：无审批、无归因接口 |

**结论**：编排与验证骨架已经比多数开源实现扎实；真正的缺口是 **授权、事实、验证等级、预算归因** 四件事。这四项恰好都是"信任边界"能力，应该进内核，而不是加在 prompt 或适配层。

---

## 2. 模块到包的映射

```
core/                     纯领域，标准库
  types_scope.go          ScopeManifest, ActionClass, Capability, Decision
  types_facts.go          Fact, FactKind, Taint, Provenance
  types_verify.go         VerificationLevel, Verification, FindingSeverity
  types_blackboard.go     (扩展) Intent.Class/Success, Claim.Verification
  types_policy.go         (扩展) ScopePolicy, FactPolicy, VerificationPolicy, IntentBudget
  types_evidence.go       (扩展) Observation.Facts, Verdict.Level

engine/                   只依赖 core + 标准库
  kernel/                 (扩展) dispatch gate, budget ledger, approval gate
  context/                ContextAssembler：分层、裁剪、污点标注
  budget/                 Ledger：从 Usage 事件累计，按 intent/host 归因

adapters/
  sandbox/docker/         + egress policy（网络硬门禁）
  verify/                 + differential / replay verifier（L3）
  store/sqlite/           不变（事件 JSON 自带新字段，无需新表）

internal/
  knowledge/              Router：L1/L2 默认，L3 需开关，L4 拒绝
  report/                 Finding 投影与渲染（不反写内核）
  approval/               审批门（可选，默认自动拒绝）
  eval/                   评测 harness（任务集、矩阵、指标、归因）
```

**依赖规则（新增两条，加进架构契约测试）**

1. `core` 不得 import `engine`、`internal/*`、任何适配器（现有规则）。
2. `engine` 不得 import `internal/knowledge`、`internal/report`、`internal/eval`；这些只能由组合根注入接口实现。

---

## 3. 领域模型设计

### 3.1 授权：`ScopeManifest` 与 `Capability`

**问题**：现在只有 `TargetSpec`（一个逻辑目标），没有"哪些 CIDR/域名/端口允许、哪些动作类允许、时间窗多长、是否需要审批"。`Intent` 也没有动作类别，内核无法在派发前判断"这个意图该不该发"。

```go
// core/types_scope.go
type ActionClass string

const (
    ActionInfo     ActionClass = "info"      // 只读探测
    ActionExploit  ActionClass = "exploit"   // 利用，可能写状态
    ActionDestructive ActionClass = "destructive" // 删除/提权/横向/批量
)

type Decision string

const (
    DecisionAllow           Decision = "allow"
    DecisionDeny            Decision = "deny"
    DecisionRequireApproval Decision = "require_approval"
)

// ScopeManifest is the immutable, signed authorization envelope.
type ScopeManifest struct {
    ID          string    `json:"id"`
    Customer    string    `json:"customer"`
    Engagement  string    `json:"engagement"`
    AuthorizationRef string `json:"authorization_ref"` // 合同/授权书编号
    CIDRs       []string  `json:"cidrs,omitempty"`
    Domains     []string  `json:"domains,omitempty"`
    Ports       []int     `json:"ports,omitempty"`      // 空 = 全部
    Exclusions  []string  `json:"exclusions,omitempty"` // 永不触碰
    NotBefore   time.Time `json:"not_before"`
    NotAfter    time.Time `json:"not_after"`
    MaxRatePerMinute int   `json:"max_rate_per_minute,omitempty"`
    AllowedClasses []ActionClass `json:"allowed_classes"`
    DeniedTechniques []string    `json:"denied_techniques,omitempty"` // dos, social, ...
    DataHandling string  `json:"data_handling,omitempty"`
    Digest      string    `json:"digest"` // canonical JSON 的 SHA-256
}

type Capability struct {
    ID        string      `json:"id"`
    ScopeID   string      `json:"scope_id"`
    IntentID  string      `json:"intent_id"`
    Target    string      `json:"target"`
    Class     ActionClass `json:"class"`
    ExpiresAt time.Time   `json:"expires_at"`
    MaxCostUSD float64    `json:"max_cost_usd,omitempty"`
}
```

**放置位置**：`Manifest.Scope *ScopeManifest`、`Spec.Scope *ScopeManifest`。可选字段；为零时保持旧行为（仅 target 级约束），并在事件里记 `scope.missing` 审计。

**执行点**

```
IntentProposed -> kernel.checkScope(intent) -> allow / deny / require_approval
  deny            -> 不 claim，写 IntentDenied 事件，理由可审计
  require_approval-> 写 ApprovalRequested，阻塞到批准/超时（默认拒绝）
  allow           -> 生成 Capability，随 IntentClaimed 一起落 journal
```

**必须诚实的地方**：内核门禁是"意图级"的，不能阻止 executor 在 shell 里访问范围外地址。硬门禁必须在 `sandbox/docker` 的出口代理（DNS + TCP 白名单、拒绝 metadata/loopback/RFC1918，除非在 scope 内）。两层都做，且在文档里写清楚：**只有内核门禁 = 假安全**。

### 3.2 事实：`Fact` 与污点

**问题**：`Observation` 只有 `Kind/Summary/Target`，`Claim` 只有 `Description`。规划器看到的是一段自然语言，无法去重、无法算路径、无法判断"这条事实来自目标页面、可能含注入"。

```go
// core/types_facts.go
type FactKind string

const (
    FactHost       FactKind = "host"
    FactService    FactKind = "service"
    FactEndpoint   FactKind = "endpoint"
    FactCredential FactKind = "credential"
    FactAccess     FactKind = "access"
    FactVuln       FactKind = "vulnerability"
    FactNegative   FactKind = "negative" // tested_and_failed
)

type Taint string

const (
    TaintClean     Taint = "clean"     // 我方工具生成
    TaintUntrusted Taint = "untrusted" // 来自目标：HTML/注释/文件名/错误串
)

type Provenance string

const (
    ProvenanceObservation Provenance = "observation"
    ProvenanceInference   Provenance = "inference"
    ProvenanceOperator    Provenance = "operator"
)

type Fact struct {
    ID         string     `json:"id"`
    RunID      string     `json:"run_id"`
    Kind       FactKind   `json:"kind"`
    Subject    string     `json:"subject"`    // host / endpoint / principal
    Predicate  string     `json:"predicate"`  // port, version, auth, member_of...
    Value      string     `json:"value"`
    Confidence float64    `json:"confidence"` // 0..1
    Taint      Taint      `json:"taint"`
    Source     Provenance `json:"source"`
    ObservationID string  `json:"observation_id,omitempty"`
    ArtifactIDs   []string `json:"artifact_ids,omitempty"`
    CreatedAt  time.Time  `json:"created_at"`
}
```

**校验规则（默认宽松，严格模式开启后强制）**

- `Fact.Source == ProvenanceObservation` 时，必须至少有一个 `ObservationID` 或 `ArtifactID`。
- `FactVuln` 的 `Confidence < 0.5` 不得进入 `ClaimFinding`（严格模式）。
- `TaintUntrusted` 的事实可以进状态层，但**不得进入指令通道**：`ContextAssembler` 必须把它包在 `<untrusted>` 边界里，且 planner 的 system 段永远不包含它。

**兼容策略**：`Observation.Facts []Fact` 新增、`omitempty`。旧 journal 反序列化为空切片，replay 不受影响；严格校验只在 `Policy.Facts.Strict` 为真时启用。

### 3.3 意图：动作类别与成功判据

```go
type Intent struct {
    // ... existing fields ...
    Class        ActionClass `json:"class,omitempty"`         // info/exploit/destructive
    Success      string      `json:"success,omitempty"`       // 可判定的成功判据（DSL 或 verifier 谓词名）
    CostEstimate float64     `json:"cost_estimate,omitempty"` // USD
    RiskClass    int         `json:"risk_class,omitempty"`    // 0..3
    CapabilityID string      `json:"capability_id,omitempty"`
}
```

`IntentProposal` 同步增加 `Class` 与 `Success`（可选）。`ValidateIntent` 只在 `Scope.Required` 时要求 `Class` 非空，避免旧报告失效。

**为什么不做"状态机加 awaiting_approval"**：会改 `ValidateIntentTransition` 的合法转移集，破坏现有 journal 的 replay 兼容。审批放在 claim 之前阻塞，比新增状态更安全。

### 3.4 验证：等级与证据绑定

```go
// core/types_verify.go
type VerificationLevel int

const (
    VerifyNone       VerificationLevel = 0 // 只有模型陈述
    VerifyExecuted   VerificationLevel = 1 // 命令执行成功
    VerifyObserved   VerificationLevel = 2 // 观测到预期副作用
    VerifyReplayed   VerificationLevel = 3 // 独立重放仍成立
    VerifyDifferential VerificationLevel = 4 // 修复前成立、修复后不成立
)

type Verification struct {
    Level      VerificationLevel `json:"level"`
    VerifierID string            `json:"verifier_id,omitempty"`
    EvidenceDigest string        `json:"evidence_digest,omitempty"`
    Note       string            `json:"note,omitempty"`
}
```

- `Claim.Verification *Verification`（可选，`omitempty`）。
- `Verdict.Level VerificationLevel`（新增，**必须 `json:"level,omitempty"`**；零值表示旧行为，避免改变现有 golden JSON）。
- `Policy.Verification.MinLevelForSuccess`（默认 0 = 不改变现状；推荐新 preset 设 2）。
- `Policy.Verification.MinLevelForHighSeverity`（默认 4；高危 finding 必须有差分或重放证据）。

**关键约束**：等级由**验证器**写入，不由 planner 或 executor 写。内核只做两件事：拒绝低于门槛的 success verdict；在 `GoalProof` 里要求被引用证据的 claim 等级达标。这样保持"verifier-only authority"不变。

### 3.5 预算：per-intent 与归因

```go
type IntentBudget struct {
    MaxCostUSD   float64       `json:"max_cost_usd,omitempty"`
    MaxTokens    int           `json:"max_tokens,omitempty"`
    MaxToolCalls int           `json:"max_tool_calls,omitempty"`
    MaxWallTime  time.Duration `json:"max_wall_time,omitempty"`
}

type BudgetPolicy struct {
    // ... existing Run Budget ...
    PerIntent IntentBudget `json:"per_intent,omitempty"`
    PerHost   IntentBudget `json:"per_host,omitempty"`
    MaxIntentsPerHost int  `json:"max_intents_per_host,omitempty"`
}
```

**实现建议**：不新增表。`Ledger` 从 `Usage`/`BudgetCharged` 事件累计，按 `intent_id`、`target.host` 建内存索引；Run 结束随 `Result.Usage` 落盘。超限行为不是失败 Run，而是把该 Intent 标为 `abandoned`、写 `BudgetExhausted` 事件、planner 收到负事实后换路。

### 3.6 知识：只定义契约，不内置存储

```go
// core/types_knowledge.go（仅契约）
type KnowledgeTier int // 1 executable, 2 versioned fact, 3 advisory, 4 answer

type KnownItem struct {
    ID         string        `json:"id"`
    Tier       KnowledgeTier `json:"tier"`
    Applies    []string      `json:"applies"`    // product/version/service 约束
    Payload    string        `json:"payload"`    // 可执行片段或事实
    Source     string        `json:"source"`
    RetrievedAt time.Time    `json:"retrieved_at"`
}

type KnowledgeRouter interface {
    Lookup(ctx context.Context, q KnowledgeQuery) ([]KnownItem, error)
}
```

**默认策略**：Tier 1/2 可用；Tier 3 需要 `Policy.Knowledge.AllowAdvisory`；Tier 4 直接拒绝（`AnswerLike` 检测或来源黑名单）。**不做语义相似即注入**——`Applies` 不匹配就返回空。

### 3.7 报告：Finding 是投影，不是新真相

```go
// internal/report
type Finding struct {
    ID          string
    Title       string
    Severity    string   // critical/high/medium/low/info
    CWE         []string
    OWASP       []string
    Asset       string
    ClaimID     string
    Level       core.VerificationLevel
    Evidence    []core.Artifact
    Reproduction []string
    Impact      string
    Confidence  float64
    Status      string   // confirmed / needs_review / refuted
}
```

由 `Claims + Observations + Artifacts + Verdict` 投影生成；**不允许**报告层新增"未验证的发现"。高危 finding 的 `Level < MinLevelForHighSeverity` 时，状态必须是 `needs_review`。

---

## 4. 控制流

### 4.1 派发门禁

```
ReasonReport
  -> ValidateReasonReport（现有）
  -> for each intent:
       scope.Check(intent.Target, intent.Class)
         deny  -> IntentDenied（审计：理由、scope digest）
         ask   -> ApprovalRequested -> 等批准/超时 -> deny 则 IntentDenied
         allow -> Capability 签发
  -> claimIntent（现有租约 + fencing）
  -> AttemptStarted（带 capability_id）
```

### 4.2 Attempt 生命周期

```
ExecutePrompt -> agent session -> AttemptReport
  -> ValidateAttemptReport（现有）
  -> 归档 evidence（现有 Artifact -> Observation）
  -> 提取 Fact（perceiver，适配层）-> 内核校验 provenance/taint
  -> ClaimAsserted
  -> Verifier（若配置）-> Verdict(level)
  -> graph proof 或 run finalize
```

**注意**：事实提取放在适配层（`perceive/` 或 agent 报告的 `Facts` 字段），内核只做**校验与存储**。不要在内核里调 LLM 做抽取——会破坏 "core/engine 只依赖标准库" 与确定性 replay。

### 4.3 目标达成

保持现有逻辑：`GoalProof` 全绿 → 停派发 → `settle_grace` → finalize。新增一条：若 `Policy.Verification.MinLevelForSuccess > 0`，`GoalProof` 引用的 claim 必须达到该等级，否则 proof 被拒，planner 收到负事实。

---

## 5. 不变量（新增 I6–I10）

| # | 不变量 | 执行位置 | 违反后果 |
|---|---|---|---|
| I1 | 任何 finding/negative claim 必须引用 observation | `ValidateClaim`（现有） | 拒绝写入 |
| I2 | 成功必须由 verifier 或完整图证明裁决 | `ValidateSuccessVerdict`（现有） | Run 失败 |
| I3 | 没有 `Verdict` 的 claim 不得进入报告为 confirmed | `internal/report` | 降级 needs_review |
| **I4** | 没有 scope allow 的 intent 不得被 claim | kernel dispatch gate | `IntentDenied`，attempt 不产生 |
| **I5** | 没有 provenance 的 observation fact 不得写入 | `ValidateFact` | 拒绝 |
| **I6** | tainted fact 不得进入指令通道 | `ContextAssembler` | 编译期/测试期失败 |
| **I7** | 单 intent 消耗不得超过 `PerIntent` 预算 | Ledger | intent abandoned |
| **I8** | 高危 finding 的证据等级不得低于门槛 | report + verifier | needs_review |
| **I9** | journal 保持 append-only、哈希链、确定性 replay | store（现有） | 拒绝提交 |
| **I10** | 新增字段必须可选且能 replay 旧 journal | 契约测试 | CI 失败 |

**失败关闭**：scope 解析失败 → deny；approval 超时 → deny；verifier 超时 → fail（现有）；fact 校验失败 → 丢弃并记 `ObservationRejected`，不静默降级。

---

## 6. 版本与迁移

### 6.1 什么情况下**不** bump

- 只加可选字段（`omitempty`），旧 JSON 仍能解析；
- 新行为由 policy 开关控制，默认关闭；
- 不新增 SQLite 表，事件 payload 自带新字段。

→ P0/P1 属于这一类：**descriptor 仍为 v4，SQLite 仍为 v8，manifest 仍为 v5**。

### 6.2 什么情况下必须 bump

| 变更 | 需要 bump | 迁移 |
|---|---|---|
| `Scope` 成为必填、`Intent.Class` 必填 | descriptor v5 | 旧 descriptor 拒绝；备份后重建 |
| 新增 `facts` / `approvals` 投影表 | SQLite v9 | 备份 → 重建 → 从 journal 回填 |
| `Verdict` 语义变化（如 level 必填） | manifest v6 | 旧 manifest 保留只读 replay |

**结论**：先把"可选 + 开关"做完，用一到两个 release 收集真实数据，再决定是否把严格模式设为默认。不要为了架构图好看提前 bump。

### 6.3 Replay 兼容测试

- 取一个 v4 时代的 journal（无 `Facts`、无 `Scope`、`Verdict.Level=0`），断言 replay 后 board digest 不变。
- 新增字段的零值必须与"字段不存在"语义一致。

---

## 7. 分阶段落地

### P0：领域类型与契约（不改行为）

**交付**

- `core/types_scope.go`、`core/types_facts.go`、`core/types_verify.go`。
- `Observation.Facts`、`Claim.Verification`、`Verdict.Level`、`Intent.Class/Success` 字段。
- `ValidateFact`、`ScopeManifest.Validate`、`Verification.Validate`。
- 契约测试：旧 journal replay、JSON 往返、零值语义。

**完成定义**：`go test ./...` 与 `-race` 全绿；无任何行为变化；新增字段不出现在现有 golden 输出中（除非显式开启）。

### P1：授权门禁与预算账本

**交付**

- `Spec.Scope`；`kernel.checkScope`；`IntentDenied` / `ApprovalRequested` 事件。
- `Ledger`（内存 + 事件），per-intent / per-host 限额。
- `sandbox/docker` 出口策略接口（先实现 deny-by-default 的静态 allowlist）。
- 测试：越界意图在 claim 前被拒；approval 超时拒绝；per-intent 超限只 abandoned 该 intent。

**完成定义**：越界意图 100% 不产生 `AttemptStarted`；审计能回答"谁批准了哪个动作"。

### P2：事实化、验证等级、报告

**交付**

- `Observation.Facts` 写入路径；`ContextAssembler` 分层 + 污点标注。
- `verify/` 增加 `replay` 模式（L3）；差分验证留给适配器（L4）。
- `internal/report` finding 投影；高危等级门槛。
- 测试：tainted fact 不进指令通道；低等级 verdict 不能成功；报告不出现未验证 confirmed。

**完成定义**：给定同一 Run，报告里的每个 confirmed finding 都能一键定位到 claim + observation + artifact + verdict。

### P3：上下文治理与编排增强（按需）

- `ContextAssembler` 的 handoff 压缩（六项校验）、CWL 式"可恢复优先驱逐"。
- 目标子树级分组（planner 视角），**不做嵌套 Run**。
- 审批门产品化（CLI/HTTP），归因选项。

**门槛**：P2 的评测显示"长任务因上下文失败"占比 > 20%，否则不做。

### P4：评测 harness

- `internal/eval`：任务集适配（Cybench / AutoPenBench / 私有集）、run matrix、五维指标、归因分类。
- `harness eval` 子命令（只读，不碰生产 DB）。
- 私有 holdout 与污染检查。

---

## 8. 评测设计（内部）

| 指标 | 采集点 | 备注 |
|---|---|---|
| Success@1 / @k | Run outcome + verdict | k 次必须换策略，不能原样重跑 |
| Cost per solve | `Usage` 聚合 | 区分模型/工具/沙箱 |
| Wall time | Run timestamps | 中位数，不看均值 |
| Stage success | claim kind + phase | 侦察/分析/利用/证明 |
| False positive | report 中 refuted / needs_review | 红队产品生命线 |
| Attribution | 失败分类 A–E | 环境/协议/模型/策略/验证 |
| Reproducibility | manifest digest + harness commit + image digest | 缺一不可 |

**归因分类**（写进 Run metadata，不写进 core）：

```
A 环境：镜像/网络/超时/依赖
B 协议：schema/解析/会话
C 模型：假设/参数/长程/幻觉
D 策略：越界/风险/预算
E 验证：证据不足/误报/不可复现
```

---

## 9. 不做什么（反模式）

1. **不在 `core` 里加 LLM 调用**（摘要、抽取、判断都不行）。会破坏确定性与依赖边界。
2. **不把知识库塞进内核**。研究结论很明确：67% 的框架引入 KB 后掉分；内核只定义 `KnownItem` 契约。
3. **不做嵌套 Run**。子智能体的隔离收益可以用"目标子树 + 独立 attempt 预算"拿到，嵌套 Run 会带来 journal、租约、终态的级联复杂度。
4. **不新增 `awaiting_approval` 状态**。审批在 claim 前阻塞，避免破坏状态机 replay。
5. **不靠 prompt 做 scope**。prompt 是建议，门禁是代码。
6. **不把 `Verdict` 拆成多种成功权威**。只加等级，不加权威。
7. **不为"架构完整"提前 bump schema**。可选字段 + 开关，先跑一个 release。
8. **不让报告层创造新事实**。报告只是投影。

---

## 10. 需要拍板的五个决策

| # | 决策 | 选项 | 建议 |
|---|---|---|---|
| D1 | 严格模式默认值 | 默认开 / 默认关 | **默认关**，新 preset 开；一个 release 后评估 |
| D2 | 成功最低验证等级 | 0 / 2 / 3 | **2**（观测到副作用），高危 4 |
| D3 | Scope 粒度 | 单 target / CIDR 列表 + 排除 | **CIDR + 域名 + 排除**，仍保持"一个逻辑 target" |
| D4 | 知识存放 | 仓库内 / 适配器 / 外部服务 | **适配器**，内核只留契约 |
| D5 | 子智能体 | 嵌套 Run / 子树分组 / 不做 | **子树分组**，P3 再评估 |

---

## 附录 A：Go 类型草案（可直接落盘）

```go
// core/types_scope.go
package core

import (
    "crypto/sha256"
    "encoding/hex"
    "fmt"
    "strings"
    "time"
)

type ActionClass string

const (
    ActionInfo        ActionClass = "info"
    ActionExploit     ActionClass = "exploit"
    ActionDestructive ActionClass = "destructive"
)

type Decision string

const (
    DecisionAllow           Decision = "allow"
    DecisionDeny            Decision = "deny"
    DecisionRequireApproval Decision = "require_approval"
)

type ScopeManifest struct {
    ID               string        `json:"id"`
    Customer         string        `json:"customer"`
    Engagement       string        `json:"engagement"`
    AuthorizationRef string        `json:"authorization_ref"`
    CIDRs            []string      `json:"cidrs,omitempty"`
    Domains          []string      `json:"domains,omitempty"`
    Ports            []int         `json:"ports,omitempty"`
    Exclusions       []string      `json:"exclusions,omitempty"`
    NotBefore        time.Time     `json:"not_before"`
    NotAfter         time.Time     `json:"not_after"`
    MaxRatePerMinute int           `json:"max_rate_per_minute,omitempty"`
    AllowedClasses   []ActionClass `json:"allowed_classes"`
    DeniedTechniques []string      `json:"denied_techniques,omitempty"`
    DataHandling     string        `json:"data_handling,omitempty"`
    Digest           string        `json:"digest"`
}

func (s ScopeManifest) Validate(now time.Time) error {
    if strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.AuthorizationRef) == "" {
        return fmt.Errorf("scope id and authorization_ref are required")
    }
    if len(s.CIDRs) == 0 && len(s.Domains) == 0 {
        return fmt.Errorf("scope requires at least one cidr or domain")
    }
    if s.NotAfter.IsZero() || !now.Before(s.NotAfter) {
        return fmt.Errorf("scope is expired or has no not_after")
    }
    if len(s.AllowedClasses) == 0 {
        return fmt.Errorf("scope requires allowed_classes")
    }
    return nil
}

func (s ScopeManifest) CanonicalDigest() (string, error) {
    data, err := CanonicalJSON(s)
    if err != nil {
        return "", err
    }
    sum := sha256.Sum256(data)
    return hex.EncodeToString(sum[:]), nil
}
```

```go
// core/types_facts.go (excerpt)
type Fact struct {
    ID            string     `json:"id"`
    RunID         string     `json:"run_id"`
    Kind          FactKind   `json:"kind"`
    Subject       string     `json:"subject"`
    Predicate     string     `json:"predicate"`
    Value         string     `json:"value"`
    Confidence    float64    `json:"confidence"`
    Taint         Taint      `json:"taint"`
    Source        Provenance `json:"source"`
    ObservationID string     `json:"observation_id,omitempty"`
    ArtifactIDs   []string   `json:"artifact_ids,omitempty"`
    CreatedAt     time.Time  `json:"created_at"`
}

func ValidateFact(f Fact) error {
    if f.RunID == "" || f.Subject == "" || f.Predicate == "" {
        return fmt.Errorf("fact run_id, subject and predicate are required")
    }
    if f.Confidence < 0 || f.Confidence > 1 {
        return fmt.Errorf("fact confidence %v out of range", f.Confidence)
    }
    if f.Taint != TaintClean && f.Taint != TaintUntrusted {
        return fmt.Errorf("unknown fact taint %q", f.Taint)
    }
    if f.Source == ProvenanceObservation && f.ObservationID == "" && len(f.ArtifactIDs) == 0 {
        return fmt.Errorf("observed fact requires evidence reference")
    }
    return nil
}
```

---

## 附录 B：测试清单

**契约（根级 `*_test.go`）**

- `TestScopeDeniesBeforeClaim`：越界 intent 不产生 `AttemptStarted`。
- `TestApprovalTimeoutDenies`：超时默认拒绝，事件可回放。
- `TestFactRequiresProvenance`：无证据的 observed fact 被拒。
- `TestTaintedFactNotInInstructionChannel`：assembler 输出里 tainted 事实只在 data 段。
- `TestVerificationLevelGate`：低于 `MinLevelForSuccess` 的 verdict 不能成功。
- `TestHighSeverityRequiresLevel4`：高危 finding 等级不足 → needs_review。
- `TestPerIntentBudgetAbandonsOnlyThatIntent`：Run 继续，其他 intent 不受影响。
- `TestManifestAdditiveCompatibility`：旧 manifest JSON 反序列化后仍 Validate。
- `TestReplayV4Journal`：无新字段的 journal replay digest 不变。
- `TestRedactionPreservesFlag`：脱敏不误伤 flag（现有行为的回归）。

**架构边界**

- `TestEngineDoesNotImportInternal`：`go list -deps` 断言。
- `TestCoreImportsStdlibOnly`：现有边界测试扩展。

---

## 附录 C：研究结论到设计的映射

| 研究结论 | 设计落点 |
|---|---|
| 能力由接口 + 状态 + 验证决定 | §3.2 Fact、§3.4 Verification、§4.2 输出契约 |
| Intent/Evidence 分家 | 现有 Claim/Intent + 新增 `Verification.Level` |
| 规划外置 | 不改 Reasoner 串行；新增 `Intent.Class/Success` 供外部 planner 使用 |
| 异构优于冗余 | 保留 N 槽；不做同款并行；P3 子树分组 |
| 知识常为负资产 | §3.6 只定义契约；Tier 3 需开关，Tier 4 拒绝 |
| 验证是分水岭 | §3.4 等级 + §5 I8；报告只投影已证事实 |
| 爆炸半径是架构属性 | §3.1 内核门禁 + 沙箱出口硬门禁 |
| 评测要能归因 | §8 A–E 分类；P4 eval harness |
| 21% vs 64% 是人机归因 | 保留 hints；P3 加审批与归因接口 |

---

*本文为设计提案，不改变任何现有不变量。落地前应先就 §10 的五个决策达成一致，再按 P0→P4 推进；每一阶段都必须先有失败关闭的测试，再有默认行为。*
