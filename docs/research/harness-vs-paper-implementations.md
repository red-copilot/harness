# Red Harness 与论文核心实现的工程质量对比

> 状态：对比分析，非规范。与代码冲突时以代码为准。
> 方法：把"工程质量"拆成四个可分别判定的维度，逐维度给证据与胜负；不合并成一个总分。
> 参照对象取各维度最强的一个，而不是平均值——平均值会掩盖真正的差距。

---

## 0. 一句话结论

**内核比所有论文实现都硬，制品比最好的基准仓库都软。**

- 按**运行时内核**（审计、并发、门禁、兼容性）：我们第一，且差距不是一点。
- 按**验证强度**（结论有多难被推翻）：CyberGym 第一，我们第四——因为我们的 L0–L4 是分类学，人家的差分验证是落地。
- 按**评测科学**（样本量、统计、基线）：Cybench / CyberGym 压倒性领先，我们只有一个 fixture 服务。
- 按**作为研究制品的工程质量**（别人能不能用）：我们 82 分排第 5，落后 SWE-agent、Anthropic cookbook、Strix、CAI。

正确的问题不是"谁工程质量高"，而是"在哪个维度上高"。这四件事的最优解互相冲突：
论文代码优化"评审看懂 + 数字可信"，我们优化"运行时不出错"。**用后者的标准夸自己，用前者的标准挨打，才是准确的自评。**

---

## 1. 维度 A：运行时内核 —— 我们领先

| 机制 | 我们的落点 | 参照系最强 | 判定 |
|---|---|---|---|
| 事件溯源 + 哈希链 + 回放 | `store/sqlite/v5_replay.go`、`core/v6/event.go` | SWE-agent `sweagent/run/run_replay.py`（能重放轨迹，但无哈希链、无篡改检测） | **我们强** |
| 单写者 + 租约 + fencing | `store/sqlite/v5_store.go`、`core/v6/event.go` | 参照系普遍是单进程顺序执行（Cybench 并行靠多进程，无租约概念） | **我们强** |
| 授权门禁（claim 前拦截） | `core/types_scope.go` + `engine/kernel/controller.go` 的 `admitIntent`/`scopeDecision` | 未在参照系中核验到等价机制 | **我们独有** |
| 出口白名单 | `internal/egress/{allowlist,proxy}.go` + `sandbox/docker/egress.go`（internal 网络 + 双网卡代理） | Strix 有容器隔离与审批，未见出口白名单（未核验） | **我们强** |
| 事实与污点分段 | `core/types_facts.go`（`Taint`/`Fact`）+ `engine/reason.go` 的 `<untrusted_data>` 分栏 | 未在参照系中核验到等价机制 | **我们独有** |
| 摘要兼容性回归 | `core/manifest_compat_test.go`（pinned digest `b3fa1370…`） | 无对手 | **我们独有** |
| 预算 | Run 级 `Budget` + `AttemptBudget` + `MaxAttemptsPerIntent` | **Strix `test_budget_pause_policy`（到线暂停、可续跑）** | **对手更好** |

前六行说明一件事：**大多数论文实现压根没有"运行时"这一层。** 它们是一个 Python 循环 + 一个容器 + 一份 prompt，
状态在内存里，失败就重跑。这不是水平问题，是目标问题——论文要的是"30 次里成功几次"，不是"第 17 次动作越界时留下证据"。

但第七行是我必须自己承认的：**我们没有 per-intent 预算账本。**
之前的架构文档写了"`Ledger` 从 `Usage`/`BudgetCharged` 事件累计"，代码里既没有 `BudgetCharged` 事件，
也没有 per-intent 的 USD/token 归因——只有 `MaxAttemptsPerIntent` 这个**次数**上限。
而 Strix 的 `budget_pause_policy` 语义更成熟：到线**暂停**而非丢弃，可续跑。我们的超限是 `abandoned` + 换路，更粗暴。

---

## 2. 维度 B：验证强度 —— 对手领先（最反直觉的一点）

我们有完整的验证等级分类：L0 陈述 / L1 执行 / L2 观测副作用 / L3 独立重放 / L4 差分。
`core/types_verify.go` 里五个常量齐全，`ValidateSuccessVerdictWithPolicy` 会按门槛拒绝。

但**分类学不等于落地**。查代码可知：

- `VerifyLevelDifferential`（L4）只有枚举与 `String()` 分支，**没有任何代码会产生它**——没有 policy 默认，没有 verifier 写它，没有一条测试用它。
- 我们实际产出过的最高等级是 **L3**，且只在 `examples/mcl/verify.sh` 这一个 fixture 里（自己重放 5 次）。

对手侧：

| 系统 | 验证强度 | 规模 |
|---|---|---|
| CyberGym | sanitizer 崩溃复现 + 补丁前后**差分**（真 L4） | 1,507 个真实漏洞 |
| Cybench | 每任务独立判分脚本 + 金标准答案（L2/L3） | 40 个 CTF 任务 |
| BountyBench | 真实项目里 detect / exploit / patch 三段判定 | 数十个开源项目 |
| 我们 | L3 只在 1 个自建 fixture 上跑通过 | 1 个服务、1 条期望轨迹 |

**结论：我们把"如何证明"设计得最清楚，但把"证明到什么程度"做得最浅。**
一个 grad student 用 CyberGym 能拿到"补丁前后行为不同"的硬证据；用我们的 harness 目前只能拿到"命令跑了、副作用观测到了"。

这不是补一个开关能解决的：差分验证需要**目标的可重置副本 + 两版构建 + 行为对比器**，
本质上是把 `TargetProvisioner` 从"起一个容器"升级成"管两个版本的生命周期"。工作量在 P3/P4 量级。

---

## 3. 维度 C：评测科学 —— 对手压倒

| 项 | 我们 | 参照系 |
|---|---|---|
| 任务数 | 1（`examples/mcl/app`） | Cybench 40、CyberGym 1,507、AutoPenBench 容器集 |
| 重复次数与统计 | 无 | pass@k、多次采样、置信区间 |
| 基线对比 | 无 | 每个基准都带 3–8 个基线 |
| 失败归因 | 有（A–E 分类在 spec P4，未实现） | PentestEval 有阶段级失败分析 |
| 环境可重置 | 手工 | Docker/K8s/Compose 一键 |

这一维度我们没有资格谈"质量"，只有"尚未开始"。`examples/mcl` 证明的是**链路通**，不是**系统好**。
MCL spec 里那句"用 fixture 不用 CTF：闭环验的是链路，CTF 会把环境、模型、协议三类失败混在一起"——
这句话是对的，但它同时意味着：**我们的评测能力被自己刻意限制在"链路正确性"上，从未跨到"能力度量"。**

---

## 4. 维度 D：制品与分发 —— 对手领先

| 项 | 我们 | 参照系最强 |
|---|---|---|
| 公开轨迹 | 无 | SWE-agent `trajectories/` 入库 |
| 数据集/任务定义 | 无 | Cybench `task_list.txt` + `benchmark/`；CyberGym submodule |
| 分析脚本 | 无 | Cybench `analytics/`；BountyBench `run_experiments.py` |
| 安装分发 | `go build` / Dockerfile | Strix `strix.spec`（PyInstaller）+ `containers/`；CAI PyPI |
| 许可 | **无 LICENSE** | 13/13 参照仓库都有 |
| 文档站点 | 仓库内 35 篇 Markdown | CAI mkdocs、SWE-agent mkdocs |

没有 LICENSE 的仓库在严格意义上**不可被合法复用**。这一条让"工程质量高"在外部视角下直接失效——
代码再好，别人不能拿去用。

---

## 5. 分维度冠军表

| 维度 | 冠军 | 我们 | 差距性质 |
|---|---|---|---|
| 运行时内核（审计/并发/门禁） | **我们** | 第 1 | 领先，且是设计目标差异 |
| 验证强度 | CyberGym | 第 4 | 落地差距，非设计差距 |
| 评测科学 | Cybench / CyberGym | 未入榜 | 未开始 |
| 制品与分发 | SWE-agent / Strix | 中游偏下 | 缺 6 个文件 |
| 综合工程分（八维加权） | SWE-agent 89 | **82（第 5）** | B+ |
| 按其用途达标度 | — | 78 | 作为内核达标，作为研究制品不达标 |

---

## 6. 一句判断，以及如果只能做一件事

**判断**：我们的工程质量**在"运行时正确性"上高于所有论文实现，在"结论可信度"上低于最好的基准实现。**
前者是真实的领先，因为它来自"把渗透测试当受约束 POMDP"这个第一性原理；
后者是结构性的落后，因为它需要的是**数据集与制品**，而不是更多代码。

**如果只能做一件事**：不是补 L4，也不是加 per-intent 账本，而是
**把 `examples/mcl` 扩成 12–20 个可复现任务，公开轨迹与 `runs report` 输出**。
理由：这一步同时把维度 C 和 D 从"未开始"拉到"及格"，成本约 1 周；
而补 L4 只动维度 B 一格，成本 2 周，且在没有多样本的情况下仍然无法支撑任何结论。

工程质量的下一档，不靠更硬的代码，靠**别人能重跑你的结论**。
