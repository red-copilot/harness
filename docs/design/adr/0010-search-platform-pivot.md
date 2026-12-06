# ADR 0010: 从单 Run SDK 转向搜索编排平台

- Status: Proposed (v6)
- Date: 2026-12-06
- Deciders: Red Harness maintainers
- Related: [v6 架构](../v6/architecture.md), [v6 协议](../v6/protocol.md), [v6 迁移](../v6/migration.md), [三个外部系统的调研](../reference-systems-research.md), [ADR 0002](0002-verifier-only-authority.md)

## Context

Red Harness 当前的身份是「单 Run、单 Target 的信任边界 SDK」：一个串行 Reasoner、N 个 Executor 槽、证据链、终态不可回退，成功由外部 Verifier 或图证明授权。v5 目标进一步把权威收敛到「仅 Verifier」（ADR 0002），但 P5–P9 尚未落地。

对 Cairn、norma、cyber-harness 的调研显示：

- 三套系统都把「声明要做什么」与「实际发生了什么」分开，但**成功权威的位置是最大分叉**：Cairn 由消费者 `complete` 并允许 `reopen`，norma 没有成功权威，cyber 的 Goal Evaluation 只是循环反馈。
- 越靠近通用平台，越把会话、协作、上下文与扩展纳入核心；越靠近信任边界 SDK，越拒绝这些。
- Red Harness 的探索图与 Cairn 的黑板图最接近，但 Cairn 的 Project 是长期、可纠错、多 worker 的搜索实例，而 Red Harness 的 Run 是一次性、终态不可回退的执行。

产品负责人判断：单 Run 模型的天花板不足以承载多 agent 搜索与纠错，决定重新推导并重新定位。本 ADR 记录该转向，不记录实现细节。

## Decision

1. **核心单位从 Run 改为 Project**：一次搜索实例由 origin、goal 与不断增长的图组成，状态为 `active | stopped | completed`，`completed` 可通过 `reopen` 回到 `active`。
2. **证明模型改为图判定**：完成是消费者基于图的一次显式判断；`reopen` 追加补偿事件（外部反馈 Fact + 纠错 Intent）并把旧 completion 标为 `superseded`，不删除历史。不存在全局 Verifier 权威。
3. **证据降为可选元数据**：默认不强制；domain pack 可以按 Fact/action 要求内容哈希证据。`verify/` 从权威降为可选的证据工具。
4. **构建形态改为服务 + 协议优先**：server 持有图与唯一写路径；dispatcher 负责任务选择与租约；worker 可以是任意语言；仓库自带一等 Go worker（复用 `pi/` 与 `sandbox/docker/`）。
5. **保留可复用资产**：sealed 脱敏、规范 JSON、journal/链/投影/备份模式、`internal/lease`、`internal/report`、`internal/api` + `web/`、`pi` 与 Docker 适配器。
6. **v5 的 P5–P9 不再作为路线**：verifier-only 权威不实施；schema v6 切换与 v4 桥删除由 v6 的 N 轨道取代。

## Consequences

### Positive

- 平台可以承载多 Project、多 worker、跨语言接入与纠错，不再被「一次 Run 一个结论」限制。
- 完成/纠错与 append-only 审计自洽：状态是投影，纠错是补偿事件。
- 现有 Go 资产（kernel 的 Reason/Explore 语义、Pi、Docker、控制台）可以降级为一等 worker 或产品面，而不是全部作废。
- 协议成为可测试、可 conformance 的第一性契约；worker 不再与内核耦合。

### Negative / costs

- 破坏性转向：Run、Verifier 权威、v4/v5 存储路线与部分 CLI/文档不再适用。
- 需要新写 server、store、dispatcher、worker 契约与 console 适配；前期设计成本高。
- 双世界并存期增加运维与测试复杂度。
- 证据可选削弱「可信」叙事，需要 pack 显式声明并在控制台可见。
- `reopen` 与旧「终态不可回退」心智冲突，需要文档、UI 与测试共同纠正。
- 单 dispatcher 是潜在单点；首版接受，多实例留待后续设计。

### Neutral

- SQLite 仍是单节点、非对抗性边界；链校验用于发现篡改，不防恶意管理员。
- 网络 ACL、多租户、分布式一致性仍不在核心范围内。
- Cairn 为 AGPL-3.0；本决策只借鉴设计，不复制代码，发布前许可证另行决定。

## Alternatives considered

1. **在 v5 上演进（保留单 Run/外部权威，吸收部分机制）**：风险最低、复用最大，但无法回答多 worker 搜索、纠错与跨语言平台的问题；且继承 v5 未经验证的假设。拒绝。
2. **做成 cyber-harness 式全流程产品（自主行动平台）**：产品面最大，但需要会话、队列、多租户等新一等公民，旧身份退居次要，且与当前代码资产距离最远。未选。
3. **保持单二进制内核优先（B 路径）**：复用最好、交付最快，但「平台」只是名义上的，多语言与跨进程 worker 都要后补。未选。
4. **只做文档对比、不改变方向**：调研已经完成；继续停留在中性文档无法解决产品定位问题。拒绝。

## References

- 调研输入：[reference-systems-research.md](../reference-systems-research.md)
- 新架构：[v6/architecture.md](../v6/architecture.md)、[v6/protocol.md](../v6/protocol.md)、[v6/migration.md](../v6/migration.md)
- 旧目标：[architecture.md](../architecture.md)、[invariants.md](../invariants.md)、[migration.md](../migration.md)
- 旧权威决策：[ADR 0002](0002-verifier-only-authority.md)
