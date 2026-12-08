# 修复设计：判定、多 flag、真相采集、归因

> 输入：`docs/research/tsecbench-sweep-report.md`（63 题两轮：32 解，其中 **16 题被 harness 误判为失败**）。
> 本文只设计修复，不改行为。每个改动都标了代码位置、不变量与验收指标。
> 首要 KPI 不是分数，是**判定一致率**：`harness.outcome == platform.solved` 的比例。当前在已解样本上是 **16/32 = 50%**，目标 ≥95%。

---

## 0. 四个修复，顺序不可换

| 序 | 修复 | 影响 | 工期 | 为什么必须在这个位置 |
|---|---|---|---|---|
| **A** | 错误优先级 | 让 80% 的失败可归因 | 半天 | 不做这个，后面三个改动的效果无法测量 |
| **B** | 目标完成度（多 flag） | **+4200 分**（b 类 3 题） | 1–2 天 | 收益最大，但依赖 A 提供的失败信号 |
| **C** | 真相采集入内核 | 把一半的分数从"外挂脚本"变成正式路径 | 半天 | 依赖 B 的完成度语义 |
| **D** | 归因（`runs explain`） | 让 c 类 9 题从"全灭"变成"可解释" | 1 天 | 最后做，因为它消费 A/B/C 产生的事件 |

---

## 1. 根因（都落到行）

| 缺口 | 现象 | 位置 | 机制 |
|---|---|---|---|
| 失败不可归因 | 80% 失败只剩 `abort session ... pi exited` | `controller.go:1610` `setControlError(err)` ← `cleanupSessions()`；`decide():1633` 先读 controlError | **清理错误被当成控制错误**，优先级高于实质原因 |
| 多 flag 不可达 | 拿到第 1 个 flag 就收工 | `loop():453` `len(active)==0 && (stopped \|\| goalCandidate)` → return；及 `:462` 起停止派发 | `goalCandidate` 是**布尔**，没有"部分完成"这个状态 |
| 成功判定靠外挂 | 16/32 由编排器扫工作区救回 | `run-all.py::harvest`；内核无对应阶段 | 验证器只看归档工件，工作区里的答案对系统不可见 |
| c 类全灭无解释 | 9 题 0 解，无分类 | 无 `explain`，只有原始 journal | 缺失败分类学 |

---

## 2. 修复 A：错误优先级（先做，最小改动）

### 2.1 设计

把"清理失败"从控制错误里摘出来，单独记，且**永不改变结果**。

```go
// controller.go
type activeRun struct {
    ...
    cleanupErr error   // 新增：收尾阶段的噪声，不是判定依据
    cleanupMu  sync.Mutex
}

func (r *activeRun) finish() error {
    r.stopWork()
    // 不再 setControlError
    if err := errors.Join(r.cleanupSessions(), r.cleanupTarget()); err != nil {
        r.setCleanupError(err)
    }
    ...
}
```

`decide()` 的顺序改为**实质原因优先**，清理错误只在没有任何实质原因时兜底：

```go
func (r *activeRun) decide() (core.Outcome, *core.Verdict, string, error) {
    if err := r.controlError(); err != nil { return ... }   // 真控制故障，保留最高优先级
    if err := r.budgetError(); err != nil { return ... }
    if err := r.ctx.Err(); err != nil { return ... }
    if r.stagnated { return ... }
    if r.goalCandidate { return r.verify() }        // 实质路径
    if err := r.cleanupError(); err != nil {        // 兜底：只有在没别的原因时
        return core.OutcomeFailed, nil, err.Error(), err
    }
    return core.OutcomeFailed, nil, "run ended without a goal candidate", nil
}
```

要点：`controlError` 的优先级不变（真控制故障该压住一切），变的是**清理错误不再写进它**。

同时新增事件 `run.cleanup_failed`（payload: `sessions []string`, `error string`），让"容器没清干净"可查但不污染判定。

### 2.2 为什么不是"把 abort 错误吞掉"

吞掉会丢信息：容器泄漏是真问题，在比赛里会占掉 3 个 slot 之一（本次实跑就踩了）。所以不是丢弃，是**降级为观测**。

### 2.3 不变量

- I-A1：`run.finalized.error` 必须是**第一个实质原因**；清理错误只出现在 `run.cleanup_failed` 里。
- I-A2：清理失败不改变 `outcome`。已有测试 `TestCleanupFailureDoesNotMaskVerdict` 需要新增。

### 2.4 验收

复跑 5 个在 sweep 中"只有 abort 噪声"的题（a-05/a-07/a-09/a-13/a-18），要求 100% 出现可读原因（`attempt.failed: <具体>` 或 `verifier rejected` 或 `stagnated`）。

---

## 3. 修复 B：目标完成度（多 flag）

### 3.1 问题本质

`goalCandidate` 是布尔：图证明了 goal 就是"完成"。但 b 类题目有 **4–6 个 flag**，平台按 flag 计分，且**首个 flag 提交后 +1800s**——平台在设计上就鼓励继续。我们的语义里没有"部分完成"。

### 3.2 设计：把"完成度"变成一等状态

**B1. `Verdict` 增加完成度（指针，保持兼容）**

```go
type Verdict struct {
    ...
    // Complete 报告目标是否被完全满足。nil = 验证器未表态，
    // 走旧路径（success 即完成），所有既有验证器无需改动。
    Complete *bool  `json:"complete,omitempty"`
    // Progress 是人类可读的 "1/4"，仅用于报告与提示词。
    Progress string `json:"progress,omitempty"`
}
```

**B2. `activeRun` 增加目标状态**

```go
type objective struct {
    checked   bool
    complete  bool
    accepted  int
    total     int
    rounds    int      // 已验证过的部分完成轮次
    sinceRev  uint64   // 上次验证时的 board revision
}
```

**B3. 主循环终止条件从 `goalCandidate` 改为 `objective.complete`**

```go
// loop()
if len(r.active) == 0 && !r.reasonInFlight &&
   (r.stopped || (r.objective.checked && r.objective.complete)) {
    return nil
}
```

`goalCandidate` 降级为"该验证了"的触发器，不再是终点：

```go
if r.goalCandidate && r.settlingDone() {
    if err := r.checkObjective(); err != nil { return err }
    // complete → 继续走今天的 finish 路径
    // partial  → 清除 goalCandidate，继续派发
}
```

**B4. 部分完成时如何避免原地打转**

三个保护，缺一不可：

1. **revision floor**：`objective.sinceRev = board.Revision`；只有当 `board.Revision > sinceRev`（有新证据）才允许再次触发验证，防止"goal 仍为 met → 立刻再次 candidate → 死循环"。
2. **轮次上限**：`policy.Exploration.MaxPartialRounds`（默认 3）。超过即按 `partial` 收尾，不再消耗预算。
3. **预算检查**：`remainingBudget > minAttemptBudget` 才继续；否则立刻收尾。

**B5. 规划器必须知道还差几个**

```go
type ReasonRequest struct {
    ...
    Objective *ObjectiveStatus `json:"objective,omitempty"`
}
type ObjectiveStatus struct {
    Accepted int  `json:"accepted"`
    Total    int  `json:"total"`
    Complete bool `json:"complete"`
}
```

提示词新增一段（与 `RecentFailures` 同区）：

> `Objective 1/4 accepted. The goal already has a proof: do not re-describe it. Propose Intents that obtain the remaining flags, and treat every new flag as a separate finding.`

**B6. 验证器桥接同步改**

`submit-verifier.py` 已经能提交多个候选，改为返回完成度：

```json
{"success": true, "complete": false, "progress": "1/4", "level": 3, "score": 400}
```

判定：`accepted == total` → `complete: true`。`duplicate` 也算 accepted（本次实跑已按此处理）。

### 3.3 兼容性

- `Verdict` 只在 `run.finalized` 里以摘要形式持久化，新增 `omitempty` 字段不改变已有记录的摘要；旧 journal replay 不受影响。
- `MaxPartialRounds` **不能**直接加进 `ExplorationPolicy`：它是值结构且 `RunPolicy` 现有字段都没有 `omitempty`，新增字段会改变 manifest 的 canonical 编码，**破坏所有历史 run 的 replay**。
- 做法沿用已有的 `Scope *ScopeManifest` 先例：加**指针块**，缺省不出现。

```go
type RunPolicy struct {
    ...
    // Partial is nil unless the caller wants partial-credit continuation.
    Partial *PartialPolicy `json:"partial,omitempty"`
}
type PartialPolicy struct {
    MaxRounds int `json:"max_rounds,omitempty"` // 0 → 1
}
```

> 这条约束来自 `AGENTS.md` 的 digest 不变量，本次实跑已验证它不是纸面规则：`core/manifest_compat_test.go` 用 pinned 旧 manifest 看护。

### 3.4 不变量

- I-B1：`outcome=succeeded` 当且仅当 `objective.complete`。
- I-B2：部分完成不得写入 `run.finalized` 的 `success=true`。
- I-B3：同一 revision 不得重复验证（防止提交风暴）。
- I-B4：部分完成的轮次上限一旦触顶，必须收尾为 `partial`（新 outcome 值？不改枚举，用 `failed` + message `partial 2/4`，避免动 schema）。

### 3.5 验收

- b-01/b-02/b-03 三题（4/6/4 flags）：目标 ≥2 题拿到 ≥2 个 flag，且 `objective.progress` 出现在报告里。
- 单测：`TestPartialCreditContinues`（1/2 → 继续 → 2/2 → succeeded）、`TestPartialCreditRespectsRoundLimit`、`TestSameRevisionNotReverified`。

---

## 4. 修复 C：真相采集入内核

### 4.1 为什么现在必须做

sweep 里 **16/32 的分数来自编排器的工作区扫描**。这条路径有两个问题：不在审计链里（无法归因），且依赖外部脚本（比赛镜像里不一定有）。它不是"脏 hack"，它反映了一个真需求：**验证器应当能看到地面真相，而不只是模型登记的工件**。

### 4.2 设计：终态前的 harvest 阶段

```go
// Task 增加可选的产物模式（omitempty，守 digest 不变量）
type Task struct {
    ID       string
    Objective string
    // AcceptPattern 是目标产物的形态（如 `flag\{[ -~]{1,200}\}`）。
    // 空表示不采集：没有声明的模式不能猜。
    AcceptPattern string `json:"accept_pattern,omitempty"`
}
```

`finish()` 在 `decide()` 之前执行：

```
harvestWorkspace():
  1. 仅当 Task.AcceptPattern 非空
  2. 遍历本次 Run 的每个 session 工作区（限制 4MB/文件，跳过二进制）
  3. 命中 → 写 temp 文件 → 走与正常证据相同的 archiveEvidence（脱敏、哈希、审计）
  4. 追加 observation（Kind="harvest"）+ finding claim（Description 注明来源文件）
  5. 记事件 evidence.harvested{pattern, files, matches}
```

关键点：**采集只是"把文件变成证据"，判定权仍在验证器**。它不会让系统"自己宣布成功"。

### 4.3 不变量

- I-C1：没有 `AcceptPattern` 就不采集（不能靠猜）。
- I-C2：harvest 产生的 claim 必须与普通 claim 走同一个验证器；`Verdict.Level` 不得因来源不同而提升。
- I-C3：harvest 命中的文件必须进 artifact 存储，报告里能点到原始字节（本次的 `flag.txt` 就应当可回溯）。

### 4.4 验收

拿 e1-01（sweep 中被误判的那道）复跑：`outcome=succeeded`，且 `runs report` 的 finding 证据链指向 `flag.txt` 的 artifact，而不是靠外部脚本。

---

## 5. 修复 D：归因（`runs explain`）

### 5.1 分类学（固定九类，不自由发挥）

| 类 | 判据（来自 journal） | 处置建议 |
|---|---|---|
| `scope_denied` | 存在 `intent.denied` | 检查 scope 声明与目标地址 |
| `no_intent` | `reason.completed` 但 `intent.proposed=0` | 规划器空转：看 FreeSlots / 提示词 |
| `attempt_failed` | `attempt.failed` 且带 error 前缀 | 按前缀细分：`fact_provenance` / `no_claim` / `tool_budget` |
| `no_claim` | `attempt.concluded` 无 claim | 探索策略产出问题 |
| `verifier_rejected` | `verifier.completed` 且 verdict 为否 | 判分口径或证据不足 |
| `partial` | `objective.partial`（B 之后才有） | 继续追剩余 flag |
| `budget` | `budget.exceeded` / `run.finalized` 时间到 | 加预算或换策略 |
| `stagnated` | `run.stagnated` | 循环检测（见 §7） |
| `cleanup` | 只有 `run.cleanup_failed` | 基础设施问题，不计入能力 |

### 5.2 输出

```
$ harness runs explain --id <run-id>
run   1d352185...
class attempt_failed:fact_provenance
why   fact 1 cites "recon/waf_matrix.txt" which is not evidence of this observation
ev    seq 11460 attempt.failed · seq 11459 observation.created · seq 11458 artifact.stored
next  archive the file in the same observation, or drop the fact (lenient mode keeps the claim)
```

批量：

```
$ harness runs explain --db .harness/bench/x.db --all
class                     n
attempt_failed:no_claim   9
stagnated                 4
verifier_rejected         2
```

### 5.3 验收

c 类 9 题全灭后，`explain --all` 必须能把这 9 题分到 ≤3 个类别，且每类给出可执行 next step。**分不出来就说明事件不够，先补事件而不是先猜。**

---

## 6. 不变量与兼容性（一次说清）

| 项 | 约束 |
|---|---|
| Manifest digest | `Task`/`RunPolicy` 新字段必须 `omitempty` 或指针；`core/manifest_compat_test.go` 必须继续通过 |
| SQLite schema | 不 bump。`objective.partial` / `evidence.harvested` / `run.cleanup_failed` 都是新事件，投影可忽略 |
| 旧 journal replay | 必须通过。B 的 `Complete=nil` 走旧路径；A 只改错误来源；C 只在 `AcceptPattern` 非空时触发 |
| 验证权威 | 不变：只有验证器/图能宣布成功；harvest 只提供证据 |
| 失败关闭 | 不变：validate 失败仍然是拒绝，不是"猜一个" |

---

## 7. 顺带修一个真问题：工具级循环

sweep 里 `stagnated` 只出现 1 次，但失败题普遍是"打满预算"。run 级停滞判定看不到"连续 5 次同样的 curl"。设计保持最小：

- 在 ACI 层记录最近 N 次 `(tool, args_hash)`；
- 连续 3 次相同 → **软提醒**：在工具结果尾部追加 "you have run this exact command 3 times; change approach"；
- 连续 5 次 → **硬拦截**：直接返回 `blocked: repeated action`，不执行；
- 只加事件 `loop.detected{level, tool}`，不改预算逻辑。

对应证据：ctf-agent 的 LoopDetector（warn/break 两级）与 CHYing 复盘的"重复失败操作"。这条不放进本轮四个修复，单独排期。

---

## 8. 分阶段与验收

| 阶段 | 内容 | 验收 |
|---|---|---|
| **P1（半天）** | A 错误优先级 + `run.cleanup_failed` | 5 个"只有 abort 噪声"的题 100% 有可读原因；`go test ./...`、`-race` 绿 |
| **P2（1–2 天）** | B 完成度 + 桥接改造 | b 类 3 题 ≥2 题拿到 ≥2 flag；判定一致率（在已解样本上）从 50% → ≥90% |
| **P3（半天）** | C harvest 阶段 | e1-01 复跑 succeeded 且证据链完整；删除 `run-all.py` 的 harvest 分支后分数不下降 |
| **P4（1 天）** | D explain | c 类 9 题被分到 ≤3 类，每类有 next step |

**总验收指标**

1. 判定一致率 ≥95%（今天 50%）。
2. `runs report` 里 confirmed finding 的证据链 100% 可回溯到 artifact。
3. 在不使用编排器兜底的前提下，复跑原 63 题，分数不低于 10600。

第 3 条是关键：它证明这些修复把"外挂救回的分数"变成了"系统自己拿到的分数"。

---

## 9. 明确不做

1. **不为多 flag 新开一种 outcome 枚举**（会动 schema 与报告契约），用 `failed + message "partial 2/4"`。
2. **不让 harvest 直接宣布成功**——那会把"验证器权威"这条唯一可靠的防线拆掉。
3. **不按题型写分支**（c 类失败不写成 `if prefix == "c"`）。c 类要么被 explain 解释成通用原因，要么补通用能力。
4. **不在本轮加 per-task 预算账本**（P1 的活），避免一次改两个不变量。
5. **不追 f2 类的专用适配**：它是能力缺口（15% vs a 类 61%），要用模型/策略实验回答，不是代码分支。

---

## 10. 实施状态

| 项 | 状态 | 关键改动 | 测试 |
|---|---|---|---|
| **A 错误优先级** | ✅ | `cleanupErr` 与 `controlErr` 分离；`decide()` 把清理错误降为兜底；新增 `run.cleanup_failed` 事件 | `TestCleanupFailureDoesNotMaskTheVerdict`、`TestCleanupFailureIsTheFallbackReason` |
| **B 目标完成度** | ✅ | `Verdict.Complete/Progress`；`objectiveState` + `checkObjective()`；`loop()` 以 `objective.complete` 收尾；三道闸门（revision / 轮次 / 预算）；`objective.partial` 事件；`ReasonRequest.Objective` + 提示词段；**超时前 `judgeOnTimeout()` 给验证器最后一次判定** | `TestPartialCreditKeepsWorkingUntilRoundsRunOut`、`TestCompleteVerdictEndsImmediately` |
| **C 真相采集** | ✅ | `Task.AcceptPattern`；`harvestObjective()` 挂在 `finish()`；走同一 `archiveEvidence` 与同一验证器；证据挂到最后一个真实 attempt（不伪造 intent） | `TestObjectiveArtefactIsHarvested`、`TestNoPatternMeansNoHarvest` |
| **D 归因** | ✅ | `internal/report.Explain`（九类）；`harness runs explain --id\|--all` | `TestExplainNamesTheFailureNotTheTeardown` 等 4 项 |
| 工具级循环检测 | ⏸ | 见 §7，单独排期 | — |

### 实施中与设计的偏差（都是被真机逼出来的）

1. **验证器会被调用两次**：`checkObjective()` 与 `finish()→verify()` 各一次。修法是缓存 `cachedVerdict`，让收尾复用完成度检查的结论（`TestKernelLifecycleSucceedsOnlyFromVerifier` 抓住的）。
2. **超时路径不判定**：原设计只在 `goalCandidate` 时验证，而超时先返回 `timed_out`。真机 b-01 就是这样"拿到 1/4 flag 却记 timed_out"。新增 `judgeOnTimeout()`：有 artifact 且配了验证器时，用 `WithoutCancel` 的上下文再问一次。
3. **采集不能凭空造 attempt**：board 拒绝"observation 指向不存在的 intent"，所以 harvest 必须挂到最后一个真实 attempt；没有 attempt 就不采集。
4. **`MaxPartialRounds` 用常量而非 policy**：`ExplorationPolicy` 是值结构，加字段会动 manifest 摘要。先固定 2 轮，等 `PartialPolicy` 指针块与其迁移一起做。

### 真机验证（b-01，4 flag）

修复前：`0/4`，判 `failed`。
修复后：**`1/4`，跑到 410s 墙钟才停**——即"拿到第一个 flag 后没有收工，继续找了 7 分钟"。这正是设计要的行为。剩余 3 个 flag 属于能力问题，不是记账问题。
