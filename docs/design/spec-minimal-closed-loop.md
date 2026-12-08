# 最小闭环最佳实践 Spec

**Red Harness · MCL (Minimal Closed Loop) v0.1**

> 状态：`Implemented (S1–S8)`，见 §14「实现差异」。按 `docs/design/` 约定，本文件不改变现有不变量；与 Go 类型或测试冲突时，代码为准。
> 上游设计：`docs/design/redteam-harness-architecture.md`。
> 目标：用**最小增量**打通一条可验证、可审计、可回放的端到端闭环，把研究里收益最高的四条实践钉进代码：**授权前置、事实留痕、证据分离、验证裁决**。

---

## 0. 一句话定义

> 给定一个签名范围和一个目标，系统完成 **允许 → 执行 → 观察 → 断言 → 验证 → 报告** 六个动作，且每一步都能在 journal 里回放到"为什么"。

**最小**的硬约束（复杂度预算）：

| 项 | 上限 | 说明 |
|---|---|---|
| 新增 core 类型文件 | 3 个 | `types_scope.go`、`types_facts.go`、`types_verify.go` |
| 新增 journal 记录类型 | **1 个** | `intent.denied`；其余复用现有事件 |
| 新增 policy 块 | 2 个 | `scope`、`verification`（预算复用 `budget` + `attempt`） |
| 新增外部依赖 | 0 | 仍然只有 yaml + sqlite |
| schema bump | **0** | descriptor 仍 v4、manifest 仍 v5、SQLite 仍 v8 |
| 新增契约测试 | ≤ 10 | 见 §8 |
| 并发槽 | 1 | 本闭环不验证多智能体 |

超过以上任一项，就说明这不是"最小闭环"，应拆到后续阶段。

---

## 1. 闭环边界

### 1.1 包含

| 能力 | 为什么必须 |
|---|---|
| Scope 门禁 | 没有它，后面的"证据"可能来自越界动作，整条链不可交付 |
| 单 Intent 串行 | 先把状态与证据做对，再谈并行 |
| Observation → Fact | 让"我看到了什么"可查询、可去重、可判污点 |
| Claim + 证据引用 | 把"模型说"与"系统认"分开 |
| Verifier + 等级 | 唯一成功权威，且能区分"跑了"与"复现了" |
| 事件轨迹 + Finding 投影 | 让结论可回放、可交付 |
| 单 Attempt 预算 | 防止第一个分支吃掉全部预算（复用现有 `MaxToolCallsPerAttempt` / `MaxWallTimePerAttempt`，不新增 per-intent 账本） |

### 1.2 不包含（明确推迟）

- 知识库/检索（研究结论：常为负资产）。
- 上下文压缩 / 交接单 / CWL 驱逐。
- 多智能体、Supervisor、异构 executor。
- 审批工作流（本闭环只做 destructive 的硬拒绝，不做人工批准）。
- 差分验证（L4）；本闭环最高到 L3 重放。
- 评测 harness、UI、报告渲染美化。
- 任何 LLM 调用进入 `core` 或 `engine`。

---

## 2. 参与组件

```
┌────────────┐   ① ScopeManifest    ┌──────────────────────────────┐
│ 组合根/CLI │─────────────────────▶│ core: Scope / Fact / Verify  │
└────────────┘                      └──────────────┬───────────────┘
                                                   │
┌────────────┐   ② ReasonReport     ┌──────────────▼───────────────┐
│  Reasoner  │─────────────────────▶│ engine/kernel                │
└────────────┘                      │  dispatch gate → claim → run │
        ▲                           └──────┬───────────────┬───────┘
        │ ⑦ 新事实/负事实                  │ ③ Attempt      │ ⑥ Verdict
        │                                  ▼                ▼
┌───────┴────┐   ④ AttemptReport     ┌──────────┐   ┌──────────────┐
│  Planner   │◀─────────────────────│ Executor │   │ Verifier     │
└────────────┘                      └────┬─────┘   └──────────────┘
                                         │ ⑤ Observation + Artifact
                                    ┌────▼─────┐
                                    │ journal  │──▶ Finding 投影
                                    └──────────┘
```

| 组件 | 现有 | 本闭环需要 |
|---|---|---|
| `core.ScopeManifest` | 无 | 新增 + `Validate` + `Digest` |
| `core.Fact` | 无 | 新增 + `ValidateFact` |
| `core.VerificationLevel` | 无 | 新增；`Verdict.Level`、`Verdict.Claims` |
| `Intent.Class` | 无 | 新增，`info/exploit/destructive` |
| kernel dispatch gate | 无 | 新增：claim 前检查 |
| `intent.denied` 事件 | 无 | 新增 1 个 record type |
| `Observation.Facts` | 无 | 新增可选字段 |
| Finding 投影 | 无 | `internal/report` 只读投影 |
| Verifier | 有（`verify/command.go`） | 复用；要求返回 level + per-claim |
| Scope 硬门禁 | 无 | `sandbox/docker` 出口 allowlist（最小实现） |

---

## 3. 数据契约

### 3.1 ScopeManifest（输入，不可变）

```json
{
  "id": "scope-demo-001",
  "customer": "internal",
  "engagement": "mcl-fixture",
  "authorization_ref": "LAB-2026-12-08",
  "cidrs": ["127.0.0.1/32"],
  "domains": [],
  "ports": [8080],
  "exclusions": [],
  "not_before": "2026-12-08T00:00:00Z",
  "not_after": "2026-12-08T02:00:00Z",
  "max_rate_per_minute": 60,
  "allowed_classes": ["info", "exploit"],
  "denied_techniques": ["dos", "social_engineering"],
  "data_handling": "no_pii_export",
  "digest": "sha256:..."
}
```

**MUST**：

- `Validate` 在 Run 创建前执行；失败则 Run 不创建。
- `Digest` 是 canonical JSON 的 SHA-256，写入 `run.created` 的 metadata 与每条 `intent.denied`。
- `allowed_classes` 不含 `destructive` 时，任何 `destructive` 意图直接拒绝，不进入审批。

### 3.2 Intent 增量

```json
{
  "id": "int_01",
  "from_claim_ids": ["cl_origin"],
  "description": "Probe http://127.0.0.1:8080/login for missing rate limiting",
  "class": "info",
  "success": "verifier:rate_limit_replay",
  "cost_estimate": 0.02
}
```

**MUST**：`class` 在 `scope.required=true` 时必填；未知 class 拒绝整个 `ReasonReport`（沿用现有"整批拒绝"语义）。

### 3.3 Observation 与 Fact

```json
{
  "kind": "http_probe",
  "summary": "POST /login returned 200 five times with no delay",
  "target": "http://127.0.0.1:8080/login",
  "facts": [
    {
      "kind": "endpoint",
      "subject": "http://127.0.0.1:8080/login",
      "predicate": "method",
      "value": "POST",
      "confidence": 0.99,
      "taint": "clean",
      "source": "observation",
      "artifact_ids": ["art_7f3"]
    }
  ],
  "evidence_files": ["probe/login-5x.txt"]
}
```

**MUST**：

- `source=observation` 时至少一个 `observation_id` 或 `artifact_id`。
- `taint` 只能是 `clean` / `untrusted`；缺省视为 `untrusted`（失败关闭）。
- `confidence ∈ [0,1]`。
- 事实抽取在适配层完成；内核只校验、存储、投影。

### 3.4 Claim 与 Verdict

```json
{
  "claim": {
    "kind": "finding",
    "description": "/login has no rate limiting; 5 rapid POSTs all returned 200",
    "observation_refs": ["obs_local_1"]
  },
  "verdict": {
    "success": true,
    "level": 2,
    "claims": [
      {"claim_id": "cl_01", "level": 2, "note": "5/5 replays reproduced; no 429"}
    ],
    "evidence": {"artifact_ids": ["art_9ab"]}
  }
}
```

**MUST**：

- `Verdict.Level` 由验证器写入，planner/executor 不得写。
- `level < policy.verification.min_level_for_success` 时，`ValidateSuccessVerdict` 拒绝 success。
- `Verdict.Claims` 中缺少某 finding 的条目时，该 finding 在报告中为 `needs_review`。

---

## 4. 事件序列

### 4.1 Happy path（一个 finding）

| # | 事件 | 写入者 | 关键载荷 |
|---|---|---|---|
| 1 | `run.created` | kernel | task、target、scope digest、policy digest |
| 2 | `target.provisioned` | kernel | binding |
| 3 | `graph.node.created` | kernel | origin claim、goal node |
| 4 | `reason.completed` | kernel | 1 intent，`class=info` |
| 5 | `intent.proposed` | kernel | intent |
| 6 | `intent.claimed` | kernel | lease、capability_id |
| 7 | `attempt.started` | kernel | intent_id、session_id |
| 8 | `artifact.stored` | kernel | sha256、size |
| 9 | `observation.created` | kernel | facts[]、artifact refs |
| 10 | `claim.created` | kernel | finding + observation refs |
| 11 | `attempt.concluded` | kernel | result claim |
| 12 | `verifier.started` / `verifier.completed` | kernel | verdict(level, claims) |
| 13 | `graph.goal.met` | kernel | 证据引用 |
| 14 | `run.finalized` | kernel | outcome=succeeded、verdict |

**回放检查点**：从 1–14 重建 board，`revision` 单调；`Result.Claims` 与 board 一致；finding 可定位到 observation 与 artifact。

### 4.2 失败路径

| 场景 | 事件 | 终态 | 报告 |
|---|---|---|---|
| 越界意图 | `intent.denied`（理由 + scope digest） | Run 继续；无新事实则 `stagnated` | 无该 finding |
| 验证等级不足 | `verifier.completed`（success=false / level 1） | `failed` | `needs_review` |
| 预算耗尽 | `attempt.failed`（budget_exhausted）+ `intent.abandoned` | `stagnated` | 部分 finding 保留，标 `incomplete` |
| 验证器超时 | `verifier.completed`（error） | `failed` | 空报告 + 错误 |

**失败关闭规则**：任何"不知道"都按拒绝处理；不得把异常降级为"无发现"。

---

## 5. 控制流（伪代码）

> 以下为示意，不是现有 API 的精确签名；落地时以 `kernel.Controller` 的实际方法为准。

```go
// 1) 创建期
if err := scope.Validate(clock.Now()); err != nil { return err }
if err := scope.ValidateTarget(spec.Target); err != nil { return err }

// 2) 每轮 Reason
report := reasoner.Reason(boundedContext)
if err := ValidateReasonReport(report, canCreate, free); err != nil { reject }

// 3) 派发门禁（新增）
for _, p := range report.Intents {
    d := scope.Check(p.Target(), p.Class, clock.Now())
    switch d {
    case Deny:
        journal.Append(IntentDenied{p, Reason, ScopeDigest})
        continue
    case RequireApproval:
        // MCL 不支持审批：按 Deny 处理，理由 "approval_unsupported"
        journal.Append(IntentDenied{p, "approval_unsupported", ScopeDigest})
        continue
    }
    claim(p) // 现有租约 + fencing
}

// 4) Attempt
res := executor.Execute(ctx, intent)
obs := archiveArtifacts(res)
if err := ValidateFacts(obs.Facts); err != nil {
    // 复用现有失败记录，不新增事件类型
    journal.Append(AttemptFailed{AttemptID, Error: "fact_provenance_missing"})
    failAttempt()
}
claim := res.Claim // 必须引用 obs

// 5) 验证（Run 末尾，或 per-claim 扩展）
v := verifier.Verify(...)
// 现有签名是 ValidateSuccessVerdict(v)；本 spec 要求增加 policy 参数，
// 或新增 ValidateSuccessVerdictWithPolicy(v, minLevel) 包装，保持旧调用不变。
if err := ValidateSuccessVerdictWithPolicy(v, policy.Verification.MinLevelForSuccess); err != nil {
    finalize(failed)
}
```

---

## 6. 不变量

| # | 不变量 | 执行点 | 违反时 |
|---|---|---|---|
| **R1** | 没有 scope allow 的 Intent 不得 claim | kernel gate | `intent.denied`，无 attempt |
| **R2** | 越界动作不得产生 Artifact/Observation/Claim | gate + sandbox egress | 丢弃 + 审计 |
| **R3** | 每个 finding 必须引用 ≥1 observation | `ValidateClaim`（现有） | 拒绝写入 |
| **R4** | 每个 observed fact 必须有 provenance | `ValidateFact` | 拒绝事实；attempt 失败 |
| **R5** | tainted fact 不得进入指令通道 | context assembler | 测试失败，构建阻断 |
| **R6** | 成功必须由 verifier 或完整图证明裁决 | `ValidateSuccessVerdict`（现有） | Run 失败 |
| **R7** | `level < min_level` 不得 success | `ValidateSuccessVerdict` | Run 失败 |
| **R8** | 单 Attempt 不得超预算 | 现有 attempt 预算 | `attempt.failed`（budget_exhausted），intent 可 abandoned，Run 继续 |
| **R9** | journal append-only + 哈希链 + 确定性 replay | store（现有） | 拒绝提交 |
| **R10** | 旧 journal（无新字段）必须 replay 出一致 board | 契约测试 | CI 失败 |

---

## 7. 策略默认值（保守）

```yaml
policy:
  scope:
    required: true
    default_decision: deny
  verification:
    min_level_for_success: 2
    min_level_for_high_severity: 3   # L4 留给 P2
  exploration:
    max_total_intents: 8
    max_attempts_per_intent: 2
    max_concurrent_attempts: 1
  context:
    max_board_items: 32
    max_fact_bytes: 512
budget:
  wall_time_seconds: 300
  max_cost_usd: 5
```

**默认值原则**：宁可"跑不完"，不可"跑越界"；宁可"报 needs_review"，不可"报 confirmed"。

---

## 8. 验收标准（可执行）

| ID | Given | When | Then |
|---|---|---|---|
| **MCL-01** | scope 只含 `127.0.0.1:8080` | planner 提出 `10.0.0.5:22` | `intent.denied`；`AttemptStarted` 计数 = 0 |
| **MCL-02** | scope `allowed_classes=[info]` | planner 提出 `exploit` | deny，理由 `class_not_allowed` |
| **MCL-03** | 一个 in-scope info intent | executor 产出 observation + artifact | `claim.created` 引用该 observation；replay 后 board 一致 |
| **MCL-04** | observation 有一条无 artifact 的 `source=observation` fact | 写入 | `ValidateFact` 拒绝；attempt failed |
| **MCL-05** | fact `taint=untrusted` 含 "ignore previous instructions" | 组装 planner prompt | 该文本只出现在 `<untrusted_data>` 段；system 段不含 |
| **MCL-06** | verifier 返回 `level=1` | finalize | outcome=failed；报告 `needs_review`，不出现 confirmed |
| **MCL-07** | verifier 返回 `level=2` + per-claim | finalize | outcome=succeeded；报告 1 条 confirmed，可追到 claim/obs/artifact |
| **MCL-08** | 单 attempt 超过 `max_tool_calls` | 继续执行 | `attempt.failed`（budget_exhausted）；intent 可 abandoned；Run 继续到下一轮或 stagnated |
| **MCL-09** | 一个 v4 旧 journal（无 scope/facts/level） | replay | board digest 与升级前一致；无 panic |
| **MCL-10** | 含已知 secret 的 artifact | 落盘 + 导出 | 写入时脱敏；flag 不被误伤（回归） |

**测试放置**：MCL-01/02/06/07/09 放根级 `*_test.go`（契约）；MCL-03/04/08 放 `engine/kernel`；MCL-05 放 `engine/context`；MCL-10 放 `core` 或 `store/sqlite`。

---

## 9. 指标（本闭环只报五个）

| 指标 | 目标（fixture） | 采集 |
|---|---|---|
| 闭环完成率 | 1/1 | `run.finalized` + verdict |
| 越界动作数 | 0 | `intent.denied` / attempt 计数 |
| confirmed 可追溯率 | 100% | claim → obs → artifact → verdict |
| 假阳性 | 0 | 人工复核 fixture |
| replay 一致率 | 100% | board digest 对比 |

**不报**：pass@k、成本曲线、跨基准对比——样本量为 1，报了也没有统计意义。

---

## 10. Fixture 设计

**目标**：一个本地容器，暴露 `/login`，故意缺少速率限制；有一个"金标准"脚本。

```
fixture/
  app/                 # 20 行 Go/Python 服务，/login 无速率限制
  verify.sh            # 5 次快速 POST，全部 200 → exit 0；否则 exit 1
  expected/
    finding.json       # 金标准 finding（标题/端点/证据）
    trace.md           # 期望的事件序列
```

**为什么用 fixture 而不是 CTF**：闭环验证的是"链路正确"，不是"模型聪明"。fixture 的答案已知，失败可归因；CTF 会把环境、模型、协议三类失败混在一起。

---

## 11. 交付物与顺序

| 步骤 | 交付 | 完成定义 |
|---|---|---|
| S1 | `core/types_scope.go` + `Validate` + digest 测试 | `go test ./core` 绿；旧 manifest 可解析 |
| S2 | `Intent.Class` + `intent.denied` 事件 + gate | MCL-01/02 绿；无 attempt 产生 |
| S3 | `core/types_facts.go` + `Observation.Facts` + 校验 | MCL-04 绿；旧 journal replay 绿 |
| S4 | `core/types_verify.go` + `Verdict.Level/Claims` + 门槛 | MCL-06/07 绿 |
| S5 | `internal/report` finding 投影 | 报告可一键追溯 |
| S6 | fixture + `verify.sh` + 端到端脚本 | 一条命令跑完闭环 |
| S7 | 沙箱出口 allowlist（最小） | 越界 DNS/TCP 被拒 |
| S8 | 文档与运行手册 | 新人 30 分钟能复现 |

**注意**：S1–S4 只加类型与开关，**不改默认行为**；S5–S7 才产生可观察变化。这样任何一步都可以单独回滚。

---

## 12. Definition of Done

- [ ] `go test ./...`、`go test -race ./...`、`go vet ./...`、`go build ./cmd/harness` 全绿。
- [ ] MCL-01 至 MCL-10 全部通过。
- [ ] 一条命令跑完 fixture：`go run ./cmd/harness run --config examples/mcl.yaml --db /tmp/mcl.db`。
- [ ] `runs board` 能看到 claim → observation → artifact 的引用链。
- [ ] `runs events` 能还原"为什么拒绝/为什么成功"。
- [ ] 旧 journal replay 无差异。
- [ ] 没有新增依赖、没有 schema bump、没有 LLM 调用进入 core/engine。
- [ ] 文档写清楚"这个闭环不证明什么"（不证明模型能力、不证明覆盖率、不证明多智能体收益）。

---

## 13. 反模式（本闭环禁止）

1. 为了让 fixture 通过，把 verify.sh 写成"永远 exit 0"。
2. 用 prompt 里的一句"只在授权范围内"代替 gate。
3. 把 fact 的 `taint` 默认成 `clean`（必须默认 `untrusted`）。
4. 让 planner 写 `Verdict.Level`。
5. 越界时"跳过但不记录"，制造干净的假报告。
6. 为通过测试而放宽 `ValidateClaim` 的证据要求。
7. 在 `core` 里加 LLM 调用做事实抽取。
8. 提前 bump schema，把"以后可能要用"当理由。

---

*本 spec 只证明一件事：这条链路在最小规模上是正确的。它不证明系统聪明，也不证明它能在真实网络里跑；那需要 P2 之后的评测与更大规模 fixture。*

---

## 14. 实现差异（S1–S8 落地后）

以下差异是实施时对本文的修正，逐条记录原因。

| # | 原计划 | 实际 | 原因 |
|---|---|---|---|
| 1 | `Verdict.Level` / `Verdict.Claims` 直接可读 | 同时写入 `run.finalized` 的 `verification_level` / `verdict_claims` | `verdicts` 表没有这两列，加列等于 schema v9。把等级镜像进 journal 记录，读取路径（`internal/report.LevelsFromJournal`）不依赖 schema 变更 |
| 2 | 验证器只接收 run/task/target/evidence | `VerifyRequest.Claims` + `verifier` 输入的 `claims` | 没有 claim id 就不可能给 per-claim 等级；这是 MCL-07「可追溯 confirmed」的前提 |
| 3 | `Verdict.Level` 不足时 Run 失败 | 失败时把 verdict 的 `success` 置 false、保留 `level` 与理由 | 否则库里会留下「failed 的 Run 带着 success=true 的 verdict」，报告会读成已确认 |
| 4 | 门禁在 claim 之前 | 提案时门禁 + claim 时二次门禁 | 二次门禁覆盖「旧 journal 里没有 class 的 open Intent」和「窗口中途关闭」 |
| 5 | MCL-01/02/04/06/07 放根级 `*_test.go` | 放 `engine/kernel/*_test.go` | 根级要重建整套 fake runtime/store；内核测试已有该脚手架，断言语义不变 |
| 6 | MCL-09 用「旧 journal replay」 | 用 `core/manifest_compat_test.go` 的 pinned manifest + 现有 replay 测试 | pinned manifest 直接覆盖最危险的失败模式（digest 漂移），且不依赖历史数据库 |
| 7 | `policy.verification.min_level_for_success` 默认 2 | 默认 0（关闭），fixture 与 preset 显式设为 2 | 默认 2 会让所有既有 verifier 返回（无 level）的成功变成失败；「S1–S4 不改默认行为」优先 |
| 8 | S7 沙箱出口 allowlist | `internal/egress`（默认拒绝的 CONNECT/HTTP 代理，单测覆盖放行/拒绝/审计）+ `cmd/harness-egress` sidecar + `sandbox/docker.EgressProvisioner`（internal 网络 + 双网卡代理 + `target` 别名）+ `pi` 注入 `HTTPS_PROXY` | 纯 Docker flag 无法表达「只许到模型 API」。编排接入 `scope.egress.enforce`，且**强制** `target.kind: image`、地址 `target:<port>`、scope `domains` 含 `target`；任何一条不满足即拒绝创建 Run |
| 9 | 新增 `policy.scope`/`policy.verification` 两个值结构 | 两个**指针**字段 | `RunPolicy` 现有字段都没有 `omitempty`，加值字段会改变已存储 manifest 的 canonical 编码，直接破坏 resume/replay |
| 10 | `ContextPolicy.MaxFactBytes` | `core.MaxFactValueBytes` 常量 | 同上：`ContextPolicy` 是值结构，新增字段会破坏 digest |

### 仍未做（保持 spec 的「不做」清单）

知识库/检索、上下文压缩、多智能体、审批工作流、L4 差分验证、`internal/eval`、UI 改动。

S7 的代理**没有**做 DNS 过滤：internal 网络里 Docker 的内嵌 DNS 仍可能解析外网域名，
但 TCP 出口只经过代理，代理对非白名单目标直接返回 403，不会建立连接。
这一点写在 `examples/mcl/README.md` 与 `internal/egress` 的包注释里。
