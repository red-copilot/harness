# 智能体工程：研究原型架构

> **状态：研究提案，非规范。** 与 Go 类型或测试冲突时，代码为准。本文不取代 [v6 搜索编排平台](v6/architecture.md)，也不实施 [ADR 0010](adr/0010-search-platform-pivot.md)。能跑评测的路径仍是 `engine/kernel`。默认配置下的行为不得因本文而改变。

## 1. 不可约目标

给定一个已授权的起点和一个可裁决的目标，完成一次探索，并且事后能回答三个问题：

1. 下一步是谁提出的。
2. 是谁决定执行它，而不是另一条。
3. 执行之后，图有没有因此改变。

智能体工程要分开的是这三问。它们现在被压进同一次 Reason 调用。

## 2. 推导

顺序固定：必须为真的性质 → 保住这些性质的最小分割 → 其余视为可替换实现。

| 性质 | 为什么不可妥协 | 现状 |
|---|---|---|
| 提议不是提交 | 模型文本不能改图、不能授权、不能宣布成功 | kernel 单写者；`Artifact → Observation → Claim`；scope 在 claim 前拒绝 |
| 选择不是生成 | 给定候选和图，谁先执行是确定性的；新战术才是判断 | **未分开。** `ValidateReasonReport` 在 `len(intents) > freeSlots` 时整批拒绝。`MaxConcurrentAttempts` 默认 1，模型每轮只交 1 条 |
| 失败不是成功 | 超时、解析失败、越权、终态写失败都不能变成通过 | 图证明或 Verifier；预算；停滞只计「空槽却零提案」 |
| 恢复状态，不重演动作 | 外部副作用至少一次；没有回执不等于没有发生 | journal 回放 + lease。本原型不碰 |

代码拥有不变量和协调信封：单写者、原子提交、revision、预算、scope、红action 只打已登记的 secret 值。模型拥有形状和判断：目标怎么拆、写回什么、何时认为做完。代码不替模型做它没有信息的判断。模型也不做代码已经有信息的判断。

被拒绝的偶然实现：

- 第二张计划图。Intent 已经是 `from[] → 描述` 的边。
- 另一个 Agent 框架，或把 v6 切换当成实验前提。
- 用模型自评、退出码或 `goal_candidate` 宣布成功。
- 把可执行知识和排序绑在同一次改动里。两者的失效模式不同，绑在一起无法解释结果。

## 3. 职责

```text
操作员     范围、预算、停止条件。Hint 是建议，不是证据，也不是权限。
模型       只生成候选。每条是一条 Intent：从哪些已有 claim 出发、要验证什么、class。
kernel     校验后排序，只放行 freeSlots 条。其余丢弃并记原因，不记 reasoner 失败。
执行器     只跑被放行的那条。产出 Observation + Artifact。
权威       每个 goal 有 proves 边，或 Verifier。二者之外没有成功。
```

并发槽位在本实验中保持 1。提高 `MaxConcurrentAttempts` 会把「排序」和「并行」混在一次测量里。

## 4. 唯一的机制

一个默认关闭的策略字段：`exploration.max_proposals`。

- 类型是 `int`，必须带 `omitempty`。`RunPolicy` 的规范编码是 journal 的 genesis `prev_hash`；无 `omitempty` 的新值字段会使已存储的 Run 全部对不上。`0` 表示关闭，行为与今天相同。
- 打开时取值必须 `>= 1` 且 `<=` 一个小上限（建议 4）。未知键仍然拒绝。
- 关闭时，`FreeSlots` 仍是一份报告能提议的条数上限，`ValidateReasonReport` 的整批拒绝不变。
- 打开时，报告最多 `max_proposals` 条，即使 `freeSlots == 1`。条数超过 `max_proposals`、结构非法、class 未知、revision 对不上、与 `goal_candidate` 或 `proofs` 冲突，仍然整批拒绝。
- 合法则排序，放行 `min(freeSlots, 候选数)` 条。未放行的候选不进入 board，没有 attempt，没有 claim。

未放行的候选复用 `intent.denied`。这条记录本来就是「提案从未成为 board Intent」。`reason` 取值：

| reason | 含义 |
|---|---|
| 现有 scope 拒绝 | 不变 |
| `not_admitted:rank` | 合法，但排序后没有槽 |
| `not_admitted:repeat` | 同一 `from[]` 上的尝试次数已达 `MaxAttemptsPerIntent` |

不新增 record type，不提升 descriptor 或 SQLite schema。

排序是 `core` 里的纯函数。同一 board、同一候选列表，输出顺序必须相同。词典序，前者优先：

1. **新状态使能。** `from` 引用了上一轮 situation signature 之后才出现的 finding 或 fact。signature 的定义与 planner 唤醒相同：findings、negative claims、hints、goal state、settled attempts。不把 open→claimed 算进去。
2. **证据，而不是 hint。** `from` 里有 evidence 节点，且没有只靠 hint 锚定的候选排在只靠 hint 的前面。
3. **尝试更少。** 同一 `from[]` 上已 concluded 或 failed 的 attempt 数更小者优先。数字只读 `MaxAttemptsPerIntent` 已经在计的账，不新开账本。
4. **稳定顺序。** 其余保持模型给出的顺序。

排序不读模型自报的优先级数字。那个数字是判断，不是图上的事实。

## 5. 不变量（原型打开时仍然成立）

| ID | 陈述 | 执行点 |
|---|---|---|
| R1 | 默认 `max_proposals=0` 时，提案条数上限仍是 `freeSlots`，超量整批拒绝 | `ValidateReasonReport`；一条关闭路径的契约测试 |
| R2 | 结构非法仍整批拒绝，不在非法报告里挑「看起来合法」的条目 | 现有整批拒绝测试，加上超量但字段缺失的用例 |
| R3 | 未放行的候选不写 Intent、不占 `max_total_intents`、不记 reasoner 失败 | `intent.denied` 且 board 无对应 Intent |
| R4 | 放行条数不超过当时展示给 planner 的 `freeSlots` | 与完成时的槽位数无关，沿用 `reasonResult.freeSlots` |
| R5 | 排序无 I/O、无时钟、无随机 | `core` 纯度；固定输入的黄金顺序测试 |
| R6 | 成功权威不变 | 不新增裁决路径 |

## 6. 怎么证伪

固定一组已经跑过的题，只打开 `max_proposals`，其它 policy 不动。预测在跑之前写下：

- 重复踩同一条已 negative 的 `from[]` 应变少。
- 到达第一条 finding 的轮次应下降或持平。
- stall round（空槽且本轮零提案）不应上升。未放行的候选不是 stall，也不是 reasoner 失败。

三条都不成立，假设错误：删掉该 policy，不接着做知识层。成功标准不是 flag 变多。flag 变多但 `intent.denied` 对不上排序键，算失败。

每轮只需要四列，都已经在 journal 里或可由 journal 算出：提案数、被放行者的排序键、该 attempt 的结局（finding / negative / 解析失败 / 超时）、situation signature 是否变化。

## 7. 明确不做

- **可执行知识。** 它是下一次实验：编译期嵌入、按摘要钉住、在 claim 时核对。本文不规定命令内容，不把知识检索放进排序键。
- **上下文切片。** 图已经在 journal 里。整图塞回 prompt 是排序实验成立之后的浪费，不是本原型的机制。
- **v6 切换、第二张图、多 agent、改权威位置。** ADR 0010 仍是提案。原型两边都复用现有裁决：图证明或 Verifier。
- **提高默认并发。** 见 §3。

## 8. 与现有代码的对应

| 本文 | 代码 |
|---|---|
| 条数上限 | `core.ValidateReasonReport`（`core/types_blackboard.go`） |
| 槽位 | `engine/kernel` 的 `freeSlots`，校验用 planner 被展示的那个数 |
| 唤醒与停滞 | situation signature + `planner_heartbeat`；停滞只计「展示了空槽却零提案」 |
| 尝试上限 | `ExplorationPolicy.MaxAttemptsPerIntent`，默认 3 |
| 未执行的提案 | `IntentDeniedRecord` / `intent.denied` |
| 新字段的编码 | `ExplorationPolicy` 上的新字段必须 `omitempty`，见 `core/manifest_compat_test.go` |

实现时先写失败测试：关闭时超量仍整批拒绝；打开时合法超量被截断且 board 上只有被放行的 Intent；非法报告在打开时仍整批拒绝。测试红了再改 `ValidateReasonReport` 和 prompt。prompt 只在 policy 打开时告诉模型可以交 `max_proposals` 条。
