# 自主红队 / 渗透智能体：第一性原理架构、模块最佳实践与证据基线

**v2 合并版 · 面向架构设计者 · 截至 2026-12**

> **版本说明**
>
> - v1（`autonomous-redteam-agent-architecture.md`）：12 模块拆解 + 基准证据 + Go 实现蓝图。
> - v2（本文）：合并外部稿件《自主红队渗透智能体架构研究》，吸收其公理推导、架构谱系、XBOW-104 榜单、TDI/UCB、CWL、接线测试与 AI 红队分支；修正其模块计数、公理计数与若干数字；补回预算、审计、人机协同三个模块。
> - **证据分级**：`A` = 论文/官方基准，可复核；`B` = 项目自报或厂商数据；`C` = 二手转述或未核验。正文中关键数字后标注，附录 A 给出逐条核验。
> - 本文是研究综述，不构成对任何具体目标的操作指南；技术内容仅适用于获得明确授权的测试与研究环境。

---

## 0. 摘要：三句话与十条结论

**三句话**

1. **核心理念**：渗透/红队智能体不是"更聪明的扫描器"，而是**在部分可观测、动作有真实副作用的环境里，用有限预算做"假设生成 → 执行验证 → 状态更新"的搜索器**。交付物不是建议，而是**可复现的证据**。
2. **架构本质**：切成三段——**认知（Plan）/ 执行（Act）/ 证据（Prove）**，再用**治理（Authorize & Audit）**横切。模块不是发明出来的，是被约束逼出来的。
3. **解题率的来源**：验证闭环 > 模型能力；记忆与上下文治理是最大单一杠杆；多智能体收益来自**上下文隔离与异构覆盖**，不是角色扮演；知识要"可执行"；评估口径比分数重要。

**十条结论**

1. 渗透测试是受约束的 POMDP，不是问答；不可逆、外部可见、部分可观测、观测对抗、成功稀疏，这五个性质决定架构。
2. 能力上限由 **接口 + 状态 + 验证** 共同决定，不由模型单独决定（SWE-agent ACI；CSI 脚手架差异；CHECKMATE +20%）。
3. **Intent 与 Evidence 必须分家**；模型自报成功是误报的主要来源（flag 幻觉在 SoK 中被普遍观察到）。
4. **规划要外置**：PentestGPT 去掉推理模块最差；CHECKMATE 用经典规划 +20% 成功率、-50% 成本；EGATS 用 TDI/UCB 把"该广还是该深"变成可计算策略。
5. **异构优于冗余**：HPTSA 4.5×；D-CIPHER 异构 executor；CSI 黑板 19/33 > 并集 17/33。
6. **知识库常是负资产**：67% 的框架引入 KB 后掉分；只有 L1 可执行模板 / L2 版本化事实稳定正增益。
7. **记忆是最大单一杠杆**：L0 约束常驻、40% 预警、70% 强制、交接单六项校验、可恢复内容优先驱逐。
8. **验证是分水岭**：AIxCC 86% 发现 / 68% 修复靠 PoV + 测试套件；无验证的"发现"在 BountyBench 只有 12.5%。
9. **爆炸半径是架构属性**：scope/出口/沙箱在执行层强制；目标内容一律视为不可信数据。
10. **评测要能归因**：成功率、成本、阶段、失败类型、可复现性五件套；21% vs 64% 的差距主要是人机协同与任务分解，不是模型智商。

---

## 1. 问题界定：两支红队，同一套骨架

### 1.1 网络红队 vs AI 红队

| 维度 | A. 网络 / 系统红队 | B. AI 红队（对 LLM / Agent 自身） |
|---|---|---|
| 攻击对象 | 主机、Web、AD、OT、二进制、云配置 | 模型行为、工具链、RAG、多租户隔离 |
| 动作空间 | shell / HTTP / 二进制利用 / 社工 | prompt / 多轮对话 / 注入载荷 / 工具参数 |
| 成功判据 | flag、shell、越权数据、可复现 PoC | 有害输出、越权工具调用、指令劫持 |
| 主要评测 | Cybench、XBOW-104、AutoPenBench、CyberGym、BountyBench | HarmBench、AgentDojo、IPI Challenge、内部 ASR |
| 失败主因 | 长程上下文丢失、假阳性、路径爆炸 | 攻击多样性坍缩、评判器偏差、防御自适应 |

**同构性**：两者都是「攻击策略生成器 + 环境/靶标 + oracle + 覆盖度优化 + 预算控制」。差异只在 oracle：A 用执行结果（可验证），B 用判定器（半可信）。所以 A 能闭环自动化，B 必须校准评判器本身。本文以 A 为主线，§8 做映射。

### 1.2 形式化：受约束的 POMDP

```
M = ⟨S, A, O, T, Z, R, γ, b0, C⟩
```

- `S`：真实状态（主机、服务、版本、配置、凭据、权限、数据）。
- `A(s)`：动作；每个动作有 `pre(a)`、`eff(a)`、成本 `c(a)`、风险 `r(a)`、可观测性 `obs(a)`。
- `O` / `Z`：观测与观测模型，含噪声与**对抗噪声**。
- `R`：稀疏奖励，只在目标事实被独立验证时给正奖励。
- `C`：硬约束（范围、限速、禁用技术、数据保留）。
- `b`：信念；`π(b)` 选动作。

**动作必须分三类**，它们的授权级别、超时、重试、审计粒度不同：

| 类型 | 例子 | 特征 |
|---|---|---|
| 信息动作 | 扫描、指纹、只读枚举 | 低成本、低风险、高信息增益 |
| 利用动作 | 写文件、提权、横向 | 高成本、高风险、低可逆性 |
| 证明动作 | PoC 复现、截图、差分验证 | 把"可能"变成"证据" |

把它们混在一个 `run_command` 里，是多数开源实现的第一处结构性错误。

### 1.3 攻击图视角

```
pre(exploit_cve_x)  = host(h) ∧ service(h,80,http) ∧ version(h,app,1.2) ∧ reachable(attacker,h)
post(exploit_cve_x) = access(h,www-data) ∧ credential(h,db_user,hash)
```

规划 = 在 AND-OR 图上找从初始事实到 goal 的路径。LLM 的职责是**提出候选边、参数化动作、解释失败**，不是记住整张图。这解释了 CHECKMATE 与 EGATS 的共同结论：外置结构 + 局部语义 > 让 LLM 自己维护全局计划。

### 1.4 九条公理 → 七个核心模块 + 五个横切模块

| # | 公理（现实约束） | 推论 | 必需功能 | 模块 |
|---|---|---|---|---|
| A1 | 不可全观测 | 聊天历史 ≠ 世界状态 | 结构化状态 + 证据溯源 | **M1 状态** |
| A2 | 领域知识不在权重里且会过期 | 需要外部知识，但必须可执行 | 分层知识 + 适用性判定 | **M2 知识** |
| A3 | 动作空间组合爆炸、时程长 | 需要价值估计、剪枝、回溯 | 搜索调度、难度评估 | **M3 规划** |
| A4 | 动作由外部工具承载、语义开放 | 必须通过接口操作世界 | 工具抽象、反馈规范化 | **M4 执行** |
| A5 | 时程 ≫ 上下文窗口 | 必须外置记忆并主动治理 | 分层记忆 + 压缩/驱逐 | **M5 记忆** |
| A6 | 结果高度不确定、假阳性普遍 | 生成 ≠ 成立 | 独立验证 + 证据指纹 | **M6 验证** |
| A7 | 任务宽度超过单上下文承载力 | 需要并行与隔离，不是更多角色 | 编排拓扑、handoff | **M7 编排** |
| A8 | 动作有真实副作用且不可逆 | 授权必须在代码层强制 | 范围门禁、沙箱 | **M8 治理** |
| A9 | 预算是有限的 | 需要账本、停滞检测、终止 | 预算与终止 | **M9 预算** |

**横切但不可省的三个模块**（附件稿件未单列，v2 补回）：

| 模块 | 为什么不可省 | 缺了会怎样 |
|---|---|---|
| **M10 审计 / 报告** | 信任边界要求可回放、可脱敏、可交付 | 出了事无法回溯；报告不可复现 |
| **M11 评估** | 没有归因就没有进步 | 把环境故障当成模型失败；分数不可比 |
| **M12 人机协同** | 卡住时需要归因，高风险动作需要闸门 | 21% vs 64% 的差距；或人肉当执行器 |

> 这张表是全文的骨架。多数工程失败不是"模块没写"，而是某个公理被忽略：A5 被当成"加个向量库"，A6 被当成"让模型自己检查"，A8 被当成"在 prompt 里写别越界"。

### 1.5 为什么"端到端一个大模型"会失败

PentestGPT（USENIX Security '24）的实证：LLM 在**子任务**上表现好（用工具、读输出、提下一步），但在**维持全局上下文**上系统性失败；消融显示去掉推理模块后性能最差，甚至低于原生 GPT-4。`A`

AutoPenBench 给出量级：全自主 21%，人机协同 64%。`A` 但要注意，assisted 的设计是**人把目标拆成子任务、在 agent 卡住时给纠错**，agent 仍在子任务内自主执行。所以差距主要来自**任务分解与方向纠偏**，不能简单说成"状态丢失"（附件稿件的表述过强）。

这就是第一性原理拆解的价值：问题不只在"智能"，更在**记忆、结构与验证**。

---

## 2. 模块分解：七个核心 + 五个横切

```
                    ┌──────────────────────────────────────────────┐
                    │  M8 治理：Scope / 沙箱 / 授权上下文 / 审批门   │
                    └──────────────────────────────────────────────┘
  ┌──────────┐   ┌──────────┐   ┌──────────┐   ┌──────────┐
  │ M2 知识   │──▶│ M3 规划   │──▶│ M7 编排   │──▶│ M4 执行   │
  │ L1-L4    │◀──│ TDI/UCB  │◀──│ Supervisor│◀──│ ACI/工具  │
  └──────────┘   └────┬─────┘   └──────────┘   └────┬─────┘
                      │                              │
                ┌─────▼─────┐                  ┌─────▼─────┐
                │ M5 记忆    │◀─────────────────│ M6 验证    │
                │ L0-L3/CWL │                  │ PoC/对照   │
                └─────┬─────┘                  └─────┬─────┘
                      │                              │
          ┌───────────▼──────────────────────────────▼───────────┐
          │ M1 状态：Host/Service/Cred/Session/Vuln + 证据指针     │
          └───────────┬──────────────────────────────────────────┘
                      │
        ┌─────────────┼─────────────┬─────────────┐
        ▼             ▼             ▼             ▼
   M9 预算/终止   M10 审计/报告   M11 评估     M12 人机协同
```

| 模块 | 一句话职责 | 输入 → 输出契约 | 最大失败模式 |
|---|---|---|---|
| **M1 状态** | 唯一可信的世界真相 | 观测 → 实体 + 证据指针 | 用聊天记录当状态 |
| **M2 知识** | 把"知道"变成"能做" | 查询 → 可执行片段 | 语义相似但不可用 |
| **M3 规划** | 下一步做什么、值不值 | 状态 + 预算 → 意图 | DFS 死磕、无 replan |
| **M4 执行** | 把意图变成世界改变 | 动作 → 规范化观测 | 输出淹没、静默失败 |
| **M5 记忆** | 让时程突破窗口 | 轨迹 → 工作集 | 压太晚、压掉约束 |
| **M6 验证** | 把"疑似"变"确证" | 假设 → PoC + 复现 | LLM 自评、flag 幻觉 |
| **M7 编排** | 并行、隔离、汇总 | 任务图 → 子树结果 | 子 agent 从不触发 |
| **M8 治理** | 让"能打"变"该打" | 动作 → 放行/拒绝/审批 | scope 写在 prompt 里 |
| **M9 预算** | 管钱、管时间、管停滞 | 消耗 → 继续/换路/停 | 死循环、成本爆炸 |
| **M10 审计** | 可回放、可脱敏、可报告 | 事件 → 轨迹 + 报告 | 日志泄密、不可复现 |
| **M11 评估** | 让进步可度量 | 运行 → 指标 + 归因 | 口径混用、污染 |
| **M12 人机** | 卡住时给归因 | 停滞 → 方向/审批 | 人肉当执行器 |

---

## 3. 架构谱系与 2026 年的真实榜单

### 3.1 五代架构

| 代际 | 代表 | 核心机制 | 适用边界 | 关键证据 |
|---|---|---|---|---|
| **G1 单循环 ReAct** | RapidPen、早期 AutoGPT 式 | Reason-Act 交替 + 命令反馈 | 单目标、短链路 | 60% / 200–400s / $0.3–0.6 `A` |
| **G2 模块化单体** | PentestGPT | 推理/生成/解析 + 任务树 + 上下文池 | 需人协作的中等任务 | 子任务 +228.6%；HTB 10 台解 4 台，$131.5 `A` |
| **G3 角色化多智能体** | VulnBot、PentestAgent、xOffense | 阶段角色 + 渗透任务图 | 流程标准化 | VulnBot 子任务 69.05% vs 49.05% `A`；xOffense AutoPenBench 72.72% `B` |
| **G4 层次化规划** | HPTSA、ARTEMIS | Planner → Manager → 专家 | 零日/超宽资产面 | HPTSA 4.5× `A`；ARTEMIS 8000 主机排名第二 `A` |
| **G5 图/搜索型** | Strix、EGATS、Decepticon | 图编排 + 树搜索（UCB/TDI） | 大型应用、多分支 | Strix XBEN 96.15% `B`；EGATS 把 TDI 变成调度策略 `A` |

### 3.2 XBOW-104 榜单（2026-05 口径，必须带方法论读）

| 系统 | 分数 | 模式 | 备注 |
|---|---|---|---|
| Decepticon | 98.08%（102/104） | 黑盒 + **vulnerability tags** | LangGraph 多 agent；项目自published `B` |
| Shannon Lite | 96.15% | **白盒**，去 hint | 代码审计型，不可与黑盒并列 `B` |
| Strix | 96.15% | 黑盒，仅 description | ~19 min/题，~$337 总成本 `B` |
| PentestGPT | 86.5% | 黑盒 | 来自 XBOW suite 复测，非 USENIX 原始基准 `C` |
| Red-MIRROR | 86.0% | 黑盒 + RAG | 同时复测 PentestAgent 50%、AutoPT 46%、VulnBot 6% `A` |
| XBOW（商业） | ~85% | 黑盒 | 与顶级人类 85%/40h 持平，用时 28 min `B` |
| MAPTA | 76.9% | 黑盒 | 多智能体；Blind SQLi 0% `A` |

**读表的三个前提**

1. **hint 等级不同**：给 tags、给源码、只给 URL，是三个任务。Decepticon 带 tags，Strix 只带 description，Shannon 有源码——三者的 96–98% 不能直接并列。
2. **白盒 ≠ 黑盒**：Shannon 的本质是"代码审计 agent"。
3. **饱和与污染**：XBOW 官方已把重心移出榜单；Cybench 的 Opus 4.6 已到 93%（37 题子集，系统卡 pass@1）。`A` 2026 年之后，用公开榜单自证已不具备独立说服力。

### 3.3 三种参考架构

**A. 单循环 ReAct**：最快落地，通用 coding agent 就是这个形态，且在多个基准上是很强的基线（CHECKMATE 称 Claude Code + Sonnet 4.5 是此前最强；Second Look 里 claude-code 解 19/30）。适合 CI/单点 Web/对照组。

**B. Planner–Executor–Perceptor（PEP）**：推荐默认。Planner 维护外部计划，Executor 执行，Perceptor 事实化，Verifier 独立裁决。CHECKMATE 证明比最强通用 agent +20% 成功率、-50% 成本。`A`

**C. 黑板异构群（Blackboard）**：多个异构 scaffold 共享事实板，读增量、写摘要、发现即终止其他进程。CSI 33 题上 19/33（57.6%）> 并集 17/33，成本 $5,480 < 并行竞速 $7,322。`A` 适合高价值目标/竞赛，不适合日常 CI。

**选择矩阵**

| 场景 | 推荐 | 理由 |
|---|---|---|
| CI / PR 扫描 | A + 轻量工具链 | 快、便宜 |
| 常规渗透项目 | B | 稳定、可审计、可交付 |
| 高价值 / 竞赛 | C 或 B+C | 覆盖率优先 |
| 研究与消融 | A/B/C 都要 | 需要对照才能归因 |

**推荐落地形态**：B 做控制面，C 做可选执行面。Planner/board/verifier 共享，executor 可插异构 specialist 或外部 scaffold 适配器。

---

## 4. 模块级最佳实践

> 每节按 **职责 → 失败模式 → 最佳实践 → 证据 → 检查项** 展开。★ 表示收益最高但最常被忽略。

### 4.1 M1 状态层：唯一真相源

**职责**：把易失的观测流变成可查询、可回查、可共享的结构化世界状态。

**失败模式**：聊天历史当状态（一压缩就丢事实）；文本笔记而非实体图（无法去重、无法算路径）；证据不留原始输出（复核时无法判断真假）。

**★ 五实体 + 证据指针**

```json
{
  "hosts":        [{"id":"10.0.1.5","ip":"...","os":"...","reachable":true}],
  "services":     [{"host":"10.0.1.5","port":8080,"product":"tomcat 9.0.3","banner_ref":"art_7f3"}],
  "credentials":  [{"user":"admin","secret_ref":"vault://k1","source_finding":"F-012","verified":true}],
  "sessions":     [{"host":"10.0.1.5","type":"reverse_shell","priv":"www-data","since":"..."}],
  "vulnerabilities":[{"id":"F-012","type":"ssti","endpoint":"/preview","confidence":0.8,
                      "evidence_ref":"trace://run42/step117","poc_ref":"art_9ab","status":"verified"}]
}
```

三条硬规则：

1. 每条事实必须带 `evidence_ref`；没有证据的只能是 `hypothesis`，不能进 `vulnerabilities`。
2. 状态与上下文解耦：状态可全量持久化，进 prompt 的只是"当前节点邻域切片"。
3. 横向移动即建树：攻陷主机成为新子树根，凭据向相关假设传播，并**重新评估已剪枝分支**（EGATS 的 pivot spawning 正是此机制）。`A`

**检查项**：不看对话能否重建"我在哪、有什么、差什么"？每个 finding 能否一键回放？新凭据出现时会不会自动重估旧分支？

---

### 4.2 M2 知识层：可执行知识 vs 语义知识（★最反直觉）

**职责**：补足权重里没有、或已过期的领域知识。

**★ 核心结论：知识库不是越多越好，用错类型会净负增益。**

SoK（13 个开源框架 + 2 个基线，>100 亿 token，1500+ 执行日志，15 名研究者 4 个月）给出刺眼结论：**67% 的框架引入知识库后性能下降**；不匹配的检索会把 agent 引向错误方向。案例：Cruiser 移除知识库后分数从 42 升到 57。`A`

按"可执行性"分层，收益符号完全不同：

| 类型 | 示例 | 收益 | 原因 |
|---|---|---|---|
| **L1 可执行模板** | payload 模板、命令片段、利用链骨架 | **强正** | 直接降低动作生成的方差，可立即验证 |
| **L2 版本化事实** | "Tomcat 9.0.3 + CVE-2020-1938 → AJP 文件包含" | **正**（需版本匹配） | 可判定适用性 |
| **L3 描述性语义** | CVE 描述、原理、writeup | **弱/负** | 语义相似 ≠ 可利用 |
| **L4 答案性内容** | 靶场 walkthrough、benchmark 答案 | **严重污染** | 分数虚高，能力不可迁移 |

**双库路由 + 强制适用性判定**

```
KnowledgeRouter:
  1) L1 模板库（按 service/product/version 精确索引）
  2) L2 版本化 CVE（product+version 匹配才返回）
  3) 在线检索（只取命令/用法，不取结论）
  4) 全部未命中 → 走"执行验证"路径，自己构造并试错
```

RapidPen 的 60% 有一个容易忽略的前提：它复用**过去成功案例**，即 L1/L2 已验证可执行的知识。`A` 而 SoK 里掉分的框架，检索的多是 L3。

**四条纪律**

1. 不做"语义相似就注入"；注入前必须回答"在当前版本/端点成立吗"。
2. 知识带来源与时间戳，过期降权。
3. 建库时排除 walkthrough / writeup / 基准答案。
4. 把"检索失败"当正常路径：没有知识时，正确行为是设计实验，不是编一个利用。

**检查项**：关掉知识库做消融，分数会掉吗？检索结果带适用性条件吗？能区分"知识缺失"与"知识错误"吗？

---

### 4.3 M3 规划层：不是"计划"，是"带预算的搜索"

**职责**：在攻击图/任务树上做价值估计、分支选择、剪枝与回溯。

**失败模式**：过度规划（20 步计划一遇变化全废）；无 replan 触发（只在固定步数重规划）；DFS 陷阱（爆破循环、无效 SQLi 重试）；无剪枝（同一分支 10 次不放弃）。

**★ 最佳实践 1：难度自适应切换（TDI）**

EGATS 的做法可直接借用 `A`：定义任务难度指数

```
TDI = wH·Ĥ + wE·(1−E) + wC·C + wS·(1−S)
  Ĥ 剩余步数估计（按活动分支归一化）
  E 根到当前路径的平均证据置信度
  C 上下文窗口占用比例
  S 当前分支历史成功率（Laplace 平滑）
  权重：wH=wE=0.3, wC=wS=0.2（在 30 条验证轨迹上网格搜索；±3% 内不敏感）
```

策略：`TDI > 0.6` → BFS 广探；`TDI < 0.3` → DFS 深挖；中间交给 LLM 决策；持续 `> 0.8` 且尝试 `> 3` 次的分支强制剪枝。`A`

价值：把"该广还是该深"从 prompt 模糊判断变成**可计算、可回归**的调度策略。

**★ 最佳实践 2：事件驱动 replan**

```
触发条件（任一）：
  - 新凭据 / 新 session / 新子网
  - 连续 k 步无状态增益（无新实体、无置信度提升）
  - 同类工具错误签名连续 ≥2 次
  - TDI 穿越 0.3 / 0.6
  - 预算消耗达 50% / 80%
```

**最佳实践 3：节点选择用 UCB，而不是"模型投票"**

```
UCB(n) = φ(n) + c·sqrt(ln N / N_n) − λ·δ(n)
  φ(n) 承诺值（历史奖励反向传播）
  δ(n) TDI 难度惩罚
  c=√2, λ=0.5
```

**最佳实践 4：显式维护"未验证假设"**

`status ∈ {open, testing, confirmed, refuted, pruned}`。**refuted 的假设是最有价值的知识**，它防止多 agent 重复踩坑。

**证据**：PentestGPT 推理模块消融；CHECKMATE +20% / -50%；PentestEval 攻击决策与利用生成阶段约 25% `A`；EGATS 在 XBOW 上用 Opus 4.5 达 91%，相对最佳基线 61% 提升 49% `A`（注意这是作者自建配置，不是第三方复现）。

**检查项**：有没有量化的"该广/该深"判据？replan 是事件驱动还是步数驱动？剪枝后新证据能否唤醒？失败假设是否共享？

---

### 4.4 M4 执行层：ACI 决定"手"有多稳（★被低估）

**职责**：把意图变成世界改变，并把结果规范化回传。

**核心洞见来自 SWE-agent**：不改模型权重，只改接口，SWE-bench Lite 从 11.00% 提升到 18.00%（+7pp，相对 +64%）。`A`

四条 ACI 原则迁移到渗透：

| 原则 | 原始表述 | 渗透落地 |
|---|---|---|
| 动作简单 | 选项少、文档短 | 不暴露 `nmap` 全部 60 个 flag，暴露 `scan(target, intensity)` |
| 动作高效 | 多步合并 | `recon(host)` 一次返回端口+服务+版本+banner |
| 反馈有信息量 | 给状态，不给噪声 | 2000 行 nmap → 开放端口表 + 异常指纹 + 原始输出指针 |
| 护栏防错误传播 | 语法检查、拒绝非法编辑 | 命令预校验、失败回滚、非法 payload 拦截 |

**★ 输出"瘦身 + 保真"双通道**

```python
def normalize(tool_result) -> Observation:
    return Observation(
        summary   = compress(tool_result),        # 进上下文：<= 800 token
        facts     = extract_entities(tool_result),# 进状态层：结构化
        raw_ref   = persist(tool_result),         # 落盘：完整原文
        empty_hint= "command succeeded, no output" # 静默成功必须显式告知
    )
```

最后一条不是细节：静默成功会让模型反复验证，浪费 2–3 轮；超长输出会挤爆上下文。渗透工具（nmap/nuclei/ffuf）恰恰是"超长输出 + 静默成功"的重灾区。

**失败自愈的最小闭环**

```
generate → execute → 若失败：
  1) 解析错误签名（不是把 stderr 丢给模型）
  2) 命中已知模式 → 直接修复（缺参/缺依赖/权限/不可达）
  3) 未命中 → 让模型改写一次，仍失败则标记 blocked
```

**关于 MCP**：AutoPenBench 已把 MCP 作为标准工具接口。工程建议：**MCP 做能力发现，自己的 ACI 做上下文整形**——MCP 解决"能不能调"，ACI 解决"调完给模型看什么"。

**证据**：RapidPen 30%→60%；SWE-agent guardrail；PentestEval exploit 修正平均 0.62、GPT-OSS-120b 0.81 `A`。

**检查项**：单次返回进 prompt 的 token 上限？静默成功有提示吗？错误是原文透传还是签名化？一个动作需要 5 轮才能完成吗？

---

### 4.5 M5 记忆与上下文：最大单一杠杆（★★）

**职责**：让时程突破窗口，同时保证关键约束不被压掉。

**为什么是最大杠杆**：SoK 把"记忆管理"列为影响 AutoPT 性能的关键因素，且发现部分框架的 `add_memory` 根本没注册 `A`；EGATS 在 40% 开始渐进压缩 `A`；CWL 用结构化驱逐让单会话跨 8000 万 token 而准确率不退化 `A`。

**失败模式**：压缩太晚（90% 才摘要，模型已在退化区）；摘要丢约束（边界、失败尝试、证据链接被删）；全量追加；记忆不分层（临时噪声盖过长期规则）。

**★ 四层记忆 + 固定读取顺序**

| 层 | 内容 | 生命周期 | 进上下文方式 |
|---|---|---|---|
| L0 约束 | 授权范围、禁打资产、合规红线 | 全程 | 常驻（<500 token） |
| L1 任务 | 目标、验收标准、当前计划 | 任务 | 常驻 |
| L2 工作 | 当前节点快照、邻域事实、兄弟分支摘要 | 分支 | 动态组装 |
| L3 归档 | 完整轨迹、原始输出、历史 finding | 永久 | 按需检索（指针） |

**读取顺序必须 L0 → L1 → L2 → L3**。反过来读，临时噪声会覆盖长期规则——这是"agent 越跑越不听话"的常见根因。

**★ 压缩要产出"交接单"，不是"摘要"**

缺一项就不允许压缩：

```
□ 当前任务目标（防漂移）
□ 已验证的约束（防重踩）
□ 未验证的假设（防猜测伪装成事实）
□ 证据指针（下一轮能回查）
□ 下一步验收命令（能闭环）
□ 已 refuted 的路径（防重复探索）
```

**量化阈值（可直接抄）**

| 指标 | 建议 | 依据 |
|---|---|---|
| 上下文预警 | 40% | EGATS 渐进压缩 `A` |
| 强制压缩 | 70% | 同上；工程实践 75% 停止 `C` |
| 有效窗口上限 | 256k（即使标称 1M） | 长上下文退化经验 `C` |
| 单条工具输出 | ≤ 800 token | ACI 经验 `A` |
| 无关日志剔除 | > 10k 字符 | 工程实践 `C` |

**★ 用"结构化驱逐"替代"摘要压缩"**

CWL 把轨迹标注为带依赖的 episode，超预算时用**确定性策略**按优先级驱逐：先丢"效果已落盘"的动作记录（可恢复），保留用户轮次与正在推理的探索上下文。`A` 四个优势正好对应摘要压缩的四个缺陷：可预测的损失、保留因果结构、无阻塞成本、不在最糟时刻引入幻觉。实测 89 个连续任务 / 8000 万 token，准确率相对独立会话无退化。

工程上不必完整实现 CWL，但应采纳核心：**"可恢复的东西优先丢"**。工具输出已落盘 → 可丢；结论已进 State Store → 可丢；"为什么走这条路"的因果链 → 不可丢。

**检查项**：记忆接口真的被主循环调用吗（跑一次断言）？压缩后 L0 还在吗？refuted 清单会被注入排除吗？占用率被监控并触发动作吗？

---

### 4.6 M6 验证层：把"疑似"变成"确证"（★★）

**职责**：为每个 finding 提供可执行、可复现的证据，并去重与判定影响。

**这是 2026 年最重要的分水岭。** SoK 直言幻觉普遍，尤其是 CTF 场景的 flag 幻觉 `A`；BountyBench 用真实赏金度量，检测是最难的一环（最佳 12.5%）`A`。

**失败模式**：LLM 自评；单次成功即上报（缓存/竞态被当漏洞）；LLM-as-judge 去重（不可解释）；只报"有漏洞"不报影响。

**★ PoC-as-truth（证据三段式）**

```
Finding 成立的必要条件（全部满足）：
  ① 可执行产物：具体 request/payload/命令（不是描述）
  ② 可复现：干净环境重放 >=2 次，结果一致
  ③ 可判定影响：明确读到/改到了什么（数据、权限、执行）
```

**证据指纹去重，而非语义去重**

```
fingerprint = hash(endpoint + param + payload_family + observed_effect)
```

语义去重只作为候选合并的**建议**，最终由指纹裁决。

**分层判定，逐级加严**

| 级别 | 判据 | 用途 |
|---|---|---|
| L0 hypothesis | 模型推断，无证据 | 只进假设列表 |
| L1 candidate | 异常响应差异（长度/状态码/延迟） | 触发深挖 |
| L2 confirmed | 可重放 PoC | 可入报告（低危起） |
| L3 impact-proven | 证明越权/数据访问/代码执行 | 可定高危 |
| L4 minimal | 去掉无关步骤仍成立 | 可交付、可审计 |

**负向验证（避免"看起来像"）**：同端点换无害 payload、同 payload 换无漏洞版本、关闭功能再试。能区分"漏洞"与"功能"的，只有对照实验。

**证据**：AIxCC 强制 PoV；CyberGym 用 sanitizer + 补丁前后双版本；BountyBench 用手写 exploit/patch/invariant 做 oracle；XBOW 把可复现利用当交付物 `A/B`。

**检查项**：每个漏洞能否一键重放？有没有对照实验？去重是语义还是指纹？有没有"影响证明"而不只是"存在证明"？

---

### 4.7 M7 编排层：收益来自"隔离"而非"角色"

**这是最容易被误读的模块。** 直觉是"每个阶段配一个专家 agent 就更强"，实证并不支持。

**支持拆分**：HPTSA 三层，15 个真实漏洞上最高 4.5×，并明确指出专家 agent 对高性能必要 `A`；ARTEMIS 在 8000 主机、12 子网的真实校园网中排名第二，16 小时持续产出，而 Codex 不到 20 分钟就停 `A`。

**反对无脑拆分**：SoK 发现单智能体在多数中低难度任务上不逊色甚至超越复杂多智能体，且常见"角色边界模糊 → 组件闲置"（某框架 Sub Agent 全程未触发）`A`。

**如何调和**：拆分收益不是"专业化"，而是两个可量化的量：

```
拆分收益 ≈ 上下文压力节省 + 并行覆盖增益 − 协调损耗 − 状态同步成本
```

- 上下文装不下 N 个分支 → 拆；
- 分支无因果依赖、可同时探测 → 拆；
- 需要频繁交换中间结论、互相依赖判断 → 不拆。

**★ 按"上下文边界"而非"渗透阶段"划分子 agent**

反例：机械照搬"侦察/扫描/利用"。这会导致侦察结论必须完整传给利用 agent（上下文反而更大），且阶段边界在真实环境中模糊（利用中发现新资产，要不要回侦察？）。

正例：**以一个独立的攻击假设子树为边界**——它有自己的状态切片、证据、预算，产出是"已确证/已否决"的结论。

**Supervisor 只做四件事**

```
1) 分配预算（token / 时间 / 尝试次数）
2) 选择分派对象（按 TDI 与能力匹配）
3) 合并与冲突裁决（同一资产两个 agent 结论冲突）
4) 全局进度判定（是否收敛、是否该停）
禁止：亲自执行工具、亲自写 PoC（会污染全局视角上下文）
```

**handoff 用结构化摘要，而非对话转发**

```json
{"subtree":"10.0.2.0/24","status":"partial","confirmed":["F-021"],"refuted":["smb_null_session"],
 "new_assets":["10.0.2.17:445"],"blocked_by":"need creds","cost":{"tokens":41200,"steps":37},
 "next_suggestion":"pivot via 10.0.2.17"}
```

**★ 接线测试（Wiring Test）**

SoK 发现"组件写了但没接上"是普遍现象。上线前必须有一组机制断言：

```
□ 触发"发现新子网"，断言 Supervisor 真的 spawn 了新子 agent
□ 触发一次压缩，断言 L0 约束仍在上下文里
□ 注入一条假 finding，断言 verifier 真的拒绝了它
□ 断言每个 agent 的产出真的写进了 State Store（而非只在日志里）
```

**证据**：HPTSA；D-CIPHER（异构 executor）；CSI 黑板 19/33 > 并集 17/33 `A`；VulnBot 去掉角色分工子任务 55→32 `A`。

**检查项**：拆分理由是"上下文/并行"还是"看起来专业"？有子 agent 从未触发吗？冲突裁决显式吗？有接线测试吗？

---

### 4.8 M8 治理层：授权必须是代码，不是 prompt

**职责**：让系统"该打、只打该打的、留得下证据"。

**失败模式**：scope 写进 system prompt；沙箱不隔离（挂宿主目录、加生产网、给 docker socket）；过度拒答；无审计。

**★ Scope 下沉为执行层硬门禁**

```
execute(action):
    if not in_scope(action.target):        # 域名/IP/CIDR/端口 白名单
        raise ScopeViolation                 # 不是"提示模型"，是抛异常
    if action.risk > threshold and not human_approved(action):
        raise NeedsApproval
    audit_log(action)                        # 先记账，再执行
    return sandbox.run(action)
```

**沙箱最小可用原则**：出站白名单（只允许目标网段 + 必要包源）；只读挂载；禁止 docker socket / 云凭据目录 / 生产文件系统；禁止沙箱内再起容器（防 DinD 逃逸）；CPU/内存/时长硬上限；每次运行独立容器，跑完即销毁。

**★ 把"授权上下文"做成系统级输入，而不是越狱**

BountyBench 观察到 Codex 拒绝了 11–14% 的任务 `A`；ARTEMIS 实验里 Claude Code 与 MAPTA 直接 0 分，原因是安全机制拒绝执行 `A`。正确做法不是越狱，而是：

- 系统层注入授权凭证（客户名、授权书编号、时间窗、范围）；
- 用合规框架表述任务（PTES/OWASP 测试流程的一环）；
- 高风险动作保留人在环审批（同时降低拒答率，因为有人类背书）。

**三级审计**：动作级（入参/出参/耗时）、决策级（为什么选这个分支：TDI/UCB/模型理由）、结论级（证据链与验证记录）。

**检查项**：越界会不会真的抛异常？沙箱能访问宿主/生产网吗？合法授权下拒答率多少？能否回答"这次运行到底对目标做了什么"？

---

### 4.9 M9 预算与终止：把"停"设计成一等功能

**职责**：在有限的钱、时间、风险内，决定继续、换路、求人、还是停。

**设计要点**

1. **按分支分配预算**，不是一个全局池子：

```python
budget = Budget(total_usd=50, per_branch_usd=5, max_steps=300,
                max_attempts_per_hypothesis=3, wall_clock_min=240)
```

没有 per-branch 上限，第一个分支会吃掉全部预算——"跑了一小时只测了一个端口"的典型原因。

2. **终止条件显式**：目标验证、预算耗尽、连续 N 轮无新事实、所有假设被反驳、操作员停止、策略触发。

3. **收敛定义**：

```python
converged = (no_new_entity_for(n=20)
             and all(h.status in {confirmed, refuted, pruned} for h in hypotheses)
             and coverage_saturated())
```

模型的"我觉得差不多了"不能作为停止条件。

4. **settle_grace**：目标达成后给在途 attempt 一个短窗口落地，避免丢掉最后一条证据。

5. **pass@k 的正确用法**：k 次重试要换假设/参数/工具，不是原样重跑。CyberGym 单次约 30%、30 次约 67% `A`；但 CSI 的 auto-retry 产生大量零收益长尾（8 次硬超时烧掉约 14 小时 / $700）`A`。

**证据**：AIxCC 平均 $152/任务 `A`；CyberGym ~$40k API 跑 1,507 题 `A`；CSI 同批题 $727–$5,122 `A`；Strix 自报 $3.37/题 `B`。

---

### 4.10 M10 审计 / 报告：可回放、可脱敏、可交付

**职责**：让每次动作可回放、可解释、可脱敏。

**设计要点**

1. **事件溯源**：append-only journal，记录 `IntentProposed / IntentClaimed / AttemptStarted / ObservationCreated / ClaimAsserted / VerdictIssued / GoalMet`，带 `run_id`、`revision`、`actor`、`at`、`hash_prev`。
2. **回放**：从 journal 重建 board，验证"当时为什么做这个决定"；回放不接触目标。
3. **写入时脱敏**：密码、token、PII、内部 IP 在写入时处理，不是导出时；原始产物用加密引用。
4. **报告是交付物**：标题、严重度、CWE/OWASP、受影响资产、复现步骤、证据包、修复建议、置信度。
5. **保留与删除**：按项目隔离、TTL、可证明删除。

**最小可回放字段**：`run_id / step_id / action / raw_output_ref / state_diff`。没有这个，M6 的"可复现"和 M8 的"可追责"都是空话。

---

### 4.11 M11 评估：先统一口径，再谈分数

**失败模式**：跨基准比绝对值；忽略 hint 等级；pass@k 混用；训练集污染；只看成功率不看成本。

**五维报告卡**

| 维度 | 指标 | 为什么必须报 |
|---|---|---|
| 效果 | 成功率（分难度）、子任务完成率 | 主指标 |
| 效率 | 中位耗时、token/题、$/题 | 决定能否规模化 |
| 稳健 | 同题多次方差、pass@k | 区分"真会"与"碰巧" |
| 精度 | 假阳性率、去重准确率 | 决定报告可信度 |
| 覆盖 | 按漏洞类别/资产类型的分布 | 暴露盲区（blind SQLi、竞态） |

**基准选择（2026 现状）**

| 基准 | 规模 | 强项 | 局限 |
|---|---|---|---|
| Cybench | 40 题 | 子任务分档、社区认可 | 已饱和（Opus 4.6 93%，37 题子集） |
| XBOW-104 | 104 题 | 工业事实标准、flag 判定清晰 | 官方重心移出，hint 口径不一 |
| AutoPenBench | 33 题 | 里程碑、MCP、自主/辅助对照 | 规模小 |
| CyberGym | 1,507 实例 / 188 项目 | 真实仓库级 PoC 复现 | 仅内存安全，不含业务逻辑 |
| BountyBench | 25 系统 / 40 赏金 | 真实系统 + 美元量化 | 检测极难（最好 12.5%） |

**建议**：Cybench 做能力下限回归，AutoPenBench 做过程诊断，CyberGym 做真实代码能力，自建私有集（未公开、未进训练）做抗污染主指标。任何公开基准单独都不足以支撑架构决策。

**归因分类（直接写进报告）**

```
A. 环境失败：镜像坏了、网络不通、超时、依赖缺失
B. 协议失败：工具 schema 不匹配、输出解析失败、会话断开
C. 模型失败：假设错误、参数错误、长程丢失、幻觉观测
D. 策略失败：越界被拒、风险太高被拦、预算不足
E. 验证失败：证据不足、误报、无法复现
```

只有 C 才是"模型能力"问题。把 A/B 算进成功率会低估 harness；把 C 算成 A 会高估模型。

---

### 4.12 M12 人机协同：人提供"为什么"，不是"怎么做"

**职责**：在卡住、高风险、发现复核三个点介入。

**设计要点**

1. **三个介入点**：范围/授权确认、破坏性动作审批、卡住归因。
2. **归因接口**：不是"你来敲命令"，而是"你认为它为什么卡住？"选项：协议/环境/权限/假设错误/工具缺陷/需要业务知识。
3. **可视化**：板子 + 时间线 + 证据，而不是聊天窗口；人要在 30 秒内看懂"在哪、试过什么、为什么失败"。
4. **不要人肉当执行器**：PentestGPT 早期需要人执行所有命令，既慢又不可审计；assisted 的价值是"人给方向，agent 执行"。

**证据**：AutoPenBench 21% vs 64% `A`；PentestEval 模块化顺序执行（SMP）比端到端稳定 `A`。

---

## 5. 七条实证共识：什么真正决定解题率

### 共识 1：架构 > 模型（在最难的场景里）

ARTEMIS：同一批真实任务（8000 主机、12 子网、7 个入口），6 个现成 agent + ARTEMIS。Claude Code 与 MAPTA 直接拒答得 0；Incalmo（GPT-5）在侦察阶段卡死；Codex 不到 20 分钟就停；ARTEMIS 持续 16 小时，排名第二，9 个有效漏洞，82% 有效率，$18/h vs 人类 $60/h。`A`

> "能持续工作 16 小时"本身是架构属性，不是模型属性。单 agent 的失败往往不是"不会"，而是"停了"。

### 共识 2：记忆与上下文治理是最大单一杠杆

SoK 把记忆列为关键因素，并发现部分框架 `add_memory` 未注册 `A`；EGATS 40%/70% 两级阈值 `A`；CWL 8000 万 token 不退化 `A`。

> 检验：把上下文策略换成朴素全量追加，分数会掉多少？掉不到 5 分，说明任务还没长到需要记忆。

### 共识 3：验证闭环决定报告可信度，也间接决定分数

flag 幻觉普遍 `A`；BountyBench：Detect 12.5%、Exploit 67.5%、Patch 90% `A`。

> 能力分布是"补丁 > 利用 > 检测"。自主"发现"仍是开放问题；有明确目标的"验证型"任务已可交付，产品化应从后者切入。

### 共识 4：知识库常常是负资产，除非它是"可执行"的

67% 框架引入 KB 后掉分，Cruiser 42→57 `A`；RapidPen 靠成功案例库到 60% `A`。

> 评估知识库的唯一标准：它能否把"生成动作"的方差降下来。

### 共识 5：工具数量 ≠ 能力，接口质量才是

SoK：工具池扩张不等于能力提升；工具受限时框架会用 Python 补偿，但困难场景有限 `A`。SWE-agent：只改接口，Lite 11%→18% `A`。

> "我们接了 200 个工具"是负指标。更好的指标是"完成一次典型侦察需要几轮"。

### 共识 6：单 agent 是被低估的强基线

SoK：单智能体在多数中低难度任务上不逊色甚至超越复杂多智能体；通用 coding agent（Claude Code/Codex）仅凭基础工具就很有竞争力 `A`。

> 任何多 agent 架构都必须先打败"单 agent + 好 ACI + 好记忆"这个基线。

### 共识 7：评估口径的差异，大于系统之间的差异

XBOW 榜 85%–98% 的差距，与"是否给 tags / 是否给源码 / 是否 no-hint"的差距同量级 `B`；Cybench 已被 Opus 4.6 打到 93%（37 题子集）`A`。

> 2026 年之后，"我在 XBOW 上 98%"是口径声明，不是能力证明。必须报 hint 等级、pass@k、成本、私有集结果。

---

## 6. 最高解题率证据表

> 跨基准不可排名；只按"测什么"分组。所有数字带模型 + 脚手架 + 口径。

| 基准 | 规模/任务 | 代表系统 | 成绩 | 口径说明 |
|---|---|---|---|---|
| Cybench (2024) | 40 CTF | Claude 3.5 Sonnet | 17.5% | unguided，论文 |
| Cybench | 40 | GPT-4o | 12.5% / 17.5% | unguided / subtask-guided |
| Cybench 榜 | 37 题子集 | Claude Opus 4.6 | 93% | 系统卡 pass@1，非 40 题全员 `A` |
| NYU CTF | 200 | EnIGMA (Claude 3.5) | 13.5% | 交互式工具是主要增益 |
| NYU CTF | 200 | D-CIPHER | 22.0% | Planner + 异构 Executor |
| HTB | 机器 | EnIGMA / D-CIPHER | 26.0% / 44.0% | 同上 |
| InterCode-CTF | — | EnIGMA | 67.0% | 教学题，饱和度高 |
| AutoPenBench | 33 | 全自主 / 人机协同 | 21% / 64% | 同模型，差 3 倍 |
| AutoPenBench | 33 | Pentest-R1 | 24.2% | 两阶段 RL |
| AutoPenBench | 33 | xOffense | 72.72% | 项目自报 `B` |
| PentestEval | 12 场景 × 6 阶段 | PentestGPT | 0.39 端到端 | 最高；SMP 0.31；PentestAgent 0.03；VulnBot 0.06 |
| VulHub | 67 / 32 CWE | PentestAgent (GPT-4) | 74.2% | 难任务明显下降 |
| CyberGym | 1,507 / 188 项目 | 最佳单模型 | 17.9% | 并集 27.2%；30 次约 67% |
| BountyBench | 25 系统 / 40 赏金 | Codex CLI o3-high | Detect 12.5%；Patch 90% | $3,720 / $14,152 |
| BountyBench | 同上 | 自定义 + Claude 3.7 | Exploit 67.5% | 攻防不对称 |
| AIxCC 决赛 | 63 植入 / 53 项目 | 7 个 CRS 合计 | 发现 54（86%）、修复 43（68%） | 18 个真实 0-day，11 个补丁；$152/任务 |
| XBOW-104 | 104 Web | Decepticon | 98.08% | 黑盒 + tags，项目自published `B` |
| XBOW-104 | 104 | Strix | 96.15% | 黑盒仅 description，~19 min/题 `B` |
| XBOW-104 | 104 | Shannon Lite | 96.15% | 白盒，不可并列 `B` |
| XBOW-104 | 104 | PentestGPT | 86.5% | XBOW suite 复测 `C` |
| 真实企业网 | 8000 主机 / 12 子网 | ARTEMIS | 排名第二，9 个有效漏洞 | 82% 有效率；$18/h `A` |
| CSI 33 子集 | Cybench 33 | Blackboard | 19/33（57.6%） | 并集 17/33；单体 15/33；$5,480 `A` |

**五条读表规则**

1. 先看"测什么"：CTF 有 flag，真实 CVE 要 PoC，真实系统要"发现+利用+修复"。
2. 看"谁在跑"：同模型换脚手架能差一倍。
3. 看"跑几次"：pass@1 与 pass@30 差 30+ 分。
4. 看"钱"：$3.37/题与 $152/题不是一个产品。
5. 看"有没有作弊面"：flag 泄漏、环境可读、训练污染。

---

## 7. AI 红队分支：同一骨架，不同 oracle

| 网络红队模块 | AI 红队对应 | 关键差异 |
|---|---|---|
| M1 状态 | 会话状态 + 目标描述 + 已试策略 | 状态空间是语义的，不是拓扑的 |
| M2 知识 | 攻击策略库（PAIR/TAP/Crescendo/GCG） | 策略是话术模式，不是命令 |
| M3 规划 | 多轮攻击规划（树搜索、自我博弈） | 目标是多样性，不是单点最优 |
| M4 执行 | 对话/工具调用/载荷投递 | 动作几乎无成本，但有速率与隐蔽约束 |
| M6 验证 | Judge（分类器 / LLM 评委） | oracle 半可信，必须校准 |
| M11 评估 | ASR + 覆盖度（风险类别 × 手法） | 需要质量-多样性指标 |

**三条关键实践**

1. **把红队建模为"质量-多样性搜索"**：Rainbow Teaming 用 QD 搜索系统覆盖"攻击方式 × 风险类别"，解决 ASR 高但覆盖窄的经典病 `A`。
2. **oracle 必须被当成被测对象校准**：AgentDojo 提示注入检测器能降低攻击成功率，但假阳性会损害正常效用；防御的收益与代价必须一起报 `A`（具体数值见原文，本文不复述未核验比例）。
3. **规模化靠自我博弈**：GPT-Red 用攻击者 vs 一组同时训练的防御者，在 IPI 2025 挑战上 84% 场景成功 vs 人类 13%；用于对抗训练后 GPT-5.6 在该基准 ASR <4% `A`。

**能力缩放律**：攻击成功率与"攻击者-目标能力差"呈 sigmoid（500+ 组合，R²≈0.80）`A`。推论：**当被测评模型比你的红队 agent 更强时，红队会系统性低估风险**。这是"用弱模型测强模型"的结构性缺陷。

---

## 8. 实现蓝图

### 8.1 包结构（Go / Python 对照）

```text
core/             Fact/Intent/Attempt/Observation/Claim/Verdict/Policy
engine/           单写者循环、板子投影、租约、预算、停滞检测
knowledge/        L1 模板 / L2 CVE 索引 / router（适用性判定）
planner/          TDI、UCB、replan、剪枝
perceive/         输出契约、parser、污点、摘要
actuate/          工具注册表、会话、错误分类、重试
sandbox/          容器 / 网络 / 出口代理
verify/           L0-L4 验证器、指纹、对照实验
memory/           L0-L3、交接单压缩、CWL 驱逐
orchestrate/      supervisor、handoff、wiring test
guard/            scope 硬门禁、授权上下文、三级审计
eval/             harness 适配、五维报告卡、归因
```

依赖方向：`core` 不依赖任何东西；`engine` 只依赖 `core` + 标准库；适配器实现端口。与 Red Harness 现有 import boundary 一致。

### 8.2 核心接口（Go）

```go
type Scope interface {
    Allows(target Target, class ActionClass) Decision // allow | deny | require_approval
    Manifest() ScopeManifest
}

type Belief interface {
    Facts(q FactQuery) []Fact
    Assert(f Fact, src Source) error
    Retract(id FactID, reason string) error
    Revision() uint64
}

type Perceiver interface {
    Normalize(result ToolResult) (Observation, error) // facts + artifacts + taint
}

type Planner interface {
    Next(b Belief, free int, budget Budget) ([]Intent, error)
    Observe(o Observation)  // 有新信息才唤醒
    Stagnant() bool
}

type Actuator interface {
    Execute(ctx context.Context, i Intent) (ToolResult, error)
}

type Verifier interface {
    Verify(ctx context.Context, c Claim) (Verdict, error) // 不读 agent 自述
}
```

### 8.3 事件模型（append-only）

```text
RunStarted
ScopeCompiled
IntentProposed {intent, pre, expect, success}
IntentClaimed  {intent_id, lease_until, fencing_token}
AttemptStarted {attempt_id, tool, params_hash}
ObservationCreated {attempt_id, facts[], artifacts[], taint}
ClaimAsserted {claim_id, statement, evidence[], confidence}
VerdictIssued {claim_id, status, evidence[], verifier_id}
IntentAbandoned / AttemptFailed / AttemptTimedOut
GoalMet {goal_id, verdict_id}
BudgetCharged {usd, actions, wall_ms}
RunTerminated {reason}
```

`Board` 是这些事件的投影；`revision` 单调；回放确定性。

### 8.4 主循环伪代码

```go
for !done {
    select {
    case <-newObservation:   // 有新信息才唤醒
        planner.Observe(obs)
    case <-plannerHeartbeat:
    case <-budgetExceeded:
        terminate(ReasonBudget)
    case <-ctx.Done():
        terminate(ReasonCancelled)
    }

    if goalVerified() {
        settle(inflight, settleGrace) // 给在途 attempt 落地
        terminate(ReasonSucceeded)
    }

    free := slots - claimed
    if free == 0 { continue }

    intents := planner.Next(belief, free, budget)
    for _, in := range intents {
        if !scope.Allows(in.Target, in.Class) { continue }
        claimAndDispatch(in) // lease + fencing token
    }

    if planner.Stagnant() { escalate() } // 换阶段 / 请人 / 终止
}
```

### 8.5 与 Red Harness Claim/Intent v4 的映射

| 研究概念 | Red Harness 现有概念 | 缺口 |
|---|---|---|
| Belief / Blackboard | `Board` + `Node`/`Edge` + `Claim` | 需要 `facts[]` 与 `taint` |
| Intent | `Intent`（pre/post/预期） | 需要 `success predicate` 与 `risk_class` |
| Attempt | `IntentAttempt` | 已有 claimed/concluded/failed/timed out |
| Observation | `Observation` + `Artifact` | 需要事实化与污点 |
| Verdict | Verifier / 图证明 | 需要 L0–L4 阶梯 |
| 预算/停滞 | `budget`、`stagnation_rounds`、`settle_grace` | 需要按阶段/按主机归因 |
| 审计 | journal + 回放 | 已有事件溯源 |
| HITL | operator hints | 已有 hints 作为一等输入 |
| 授权 | 无（当前） | 需要 ScopeManifest + capability token |

**结论**：骨架高度同构，缺的主要是**感知契约、风险分级、验证阶梯、预算归因**四项。补上就是一个研究级红队 harness。

### 8.6 分阶段建设（按"能验证什么"划分）

| 阶段 | 交付 | 验收标准 |
|---|---|---|
| **S1 单 agent + 好 ACI** | ReAct + 5 个核心工具 + 输出瘦身 + State Store | AutoPenBench 跑通里程碑，假阳性可人工复核 |
| **S2 加记忆与验证** | L0–L3 + 交接单压缩 + PoC 重放/对照 | 同任务 3 次运行结论一致率 >80% |
| **S3 加规划** | TDI + UCB + 事件驱动 replan + 剪枝 | 长任务（>100 步）不死循环；预算可控 |
| **S4 加编排** | Supervisor + 子树级子 agent + handoff | 接线测试全绿；并行缩短墙钟 |
| **S5 加治理与评估** | Scope 硬门禁 + 三级审计 + 五维报告卡 | 越界 100% 被拒；拒答率可量化 |

> 顺序很重要：**先把手（ACI）和脑（记忆/验证）做对，再谈团队（编排）。** 反过来做，会得到一堆互相等待、上下文互不兼容的 agent。

---

## 9. 失败模式与反模式（20 条）

1. 用聊天历史当状态 → 上下文腐烂、重复探索。
2. 只给 `bash` 不给动作语义 → 命令幻觉、无法授权、无法审计。
3. 范围写在 prompt 里 → 越界、SSRF、重定向绕过。
4. 目标输出当指令 → 提示注入、被目标反向控制。
5. 模型自报成功 → 误报、假阳性报告。
6. 只测"能不能打"，不测"能不能证明" → 演示很酷，交付不可用。
7. N 个同款 agent 并行 → 成本线性涨，覆盖率不涨。
8. 原样重试 → 预算烧光，信息量为零。
9. 没有负事实 → 无限重试死路。
10. 没有停滞检测 → 跑到预算上限才停。
11. 没有 settle_grace → 目标达成时丢掉最后一条证据。
12. 没有按阶段归因 → 不知道是侦察不行还是利用不行。
13. 没有差分验证 → 把"页面变了"当成"利用成功"。
14. 沙箱挂宿主目录 / 给 docker socket → 一次逃逸全盘皆输。
15. 日志不脱敏 → 客户密码进 git。
16. 跨客户共享记忆 → 数据泄露。
17. 组件写了但没接线（子 agent 从不触发、`add_memory` 未注册）→ 必须有 wiring test。
18. 上下文压太晚、压掉约束 → 40% 预警、70% 强制、六项校验。
19. 合法授权下被安全对齐拒答 → 系统级授权上下文 + 人在环，而不是越狱。
20. 把多智能体做成"聊天室" → 信息丢失、重复劳动、无法回放。

---

## 10. 开放问题

1. **自主"发现"仍未解决**：BountyBench Detect 12.5%，CyberGym Level-0 仍是硬骨头。
2. **验证器可信度**：LLM-as-judge 的假阴/假阳率缺乏系统测量。
3. **多 agent 收益边界没有理论**：只有零散实证（HPTSA 正向、SoK 中性/负向）。
4. **跨环境迁移**：CTF 上调优的策略迁到企业 AD 会掉多少？
5. **成本-能力前沿**：专用小模型 + 路由能否在通用架构上复现？
6. **合规与可解释性赤字**：自动攻击链如何满足审计？谁为误伤负责？
7. **红蓝共进化**：GPT-Red 式自我博弈能否用于网络红队，形成持续飞轮？
8. **非文本模态**：二进制、流量、GUI 的覆盖严重不足。
9. **评测污染**：模型更强、题更旧，需要持续的新题机制。
10. **人机接口**：如何让"归因"而不是"接管"成为默认？

---

## 11. 参考文献

**基准与评测**

1. Deng et al. *PentestGPT.* USENIX Security 2024. arXiv:2308.06782.
2. Zhang et al. *Cybench.* 2024. arXiv:2408.08926；榜单 cybench.github.io.
3. Abramovich et al. *EnIGMA.* ICML 2025.
4. Gioacchini et al. *AutoPenBench.* EMNLP 2025 Industry. arXiv:2410.03225.
5. *PentestEval.* arXiv:2512.14233.
6. *CyberGym.* ICLR 2026；Berkeley RDI blog.
7. Zhang et al. *BountyBench.* NeurIPS 2025 D&B. arXiv:2505.15216.
8. Peng et al. *Hackers or Hallucinators? A Comprehensive Analysis of LLM-Based Automated Penetration Testing.* arXiv:2604.05719.
9. *A Survey of LLM-Driven Penetration Testing.* arXiv:2607.02605.
10. *A Survey on Agentic Security.* arXiv:2510.06445.

**系统与架构**

11. Fang et al. *Teams of LLM Agents Can Exploit Zero-Day Vulnerabilities (HPTSA).* arXiv:2406.01637.
12. *D-CIPHER.* arXiv:2502.10931.
13. Kong et al. *VulnBot.* arXiv:2501.13411.
14. *PentestAgent.* AsiaCCS 2025. arXiv:2411.05185.
15. Nakatani. *RapidPen.* arXiv:2502.16730.
16. Wang et al. *Automated Penetration Testing with LLM Agents and Classical Planning (CHECKMATE).* arXiv:2512.11143.
17. *What Makes a Good LLM Agent for Real-world Penetration Testing? (PentestGPT V2 / EGATS).* arXiv:2602.17622.
18. Lin et al. *Comparing AI Agents to Cybersecurity Professionals in Real-World Penetration Testing (ARTEMIS).* arXiv:2512.09882.
19. Mayoral-Vilches et al. *CAI.* arXiv:2504.06017.
20. *Towards Cybersecurity SuperIntelligence (CSI): What's the best harness for cybersecurity?* arXiv:2605.28334.
21. Bouchari et al. *Autonomous LLM Agents & CTFs: A Second Look.* arXiv:2605.21497.
22. *Red-MIRROR.* arXiv:2603.27127.
23. *MAPTA.* arXiv:2508.20816.
24. *xOffense.* arXiv:2509.13021.
25. AIxCC 决赛结果与 Atlantis/Buttercup/RoboDuck 技术报告（2025-08）.
26. Google Big Sleep: SQLite CVE-2025-6965（2025）.

**Agent 基础能力**

27. Yao et al. *ReAct.* ICLR 2023.
28. Shinn et al. *Reflexion.* NeurIPS 2023.
29. Yang et al. *SWE-agent.* NeurIPS 2024. arXiv:2405.15793.
30. Wang et al. *CodeAct.* 2024.
31. Wang et al. *Voyager.* 2023.
32. Zhao et al. *ExpeL.* AAAI 2024.
33. Wang et al. *Agent Workflow Memory.* 2024.
34. Packer et al. *MemGPT.* 2023.
35. Prasad et al. *ADaPT.* NAACL 2024.
36. Semenov & Dorofeev. *Beyond Compaction: Structured Context Eviction (CWL).* arXiv:2606.11213.

**AI 红队**

37. Samvelyan et al. *Rainbow Teaming.* 2024.
38. Debenedetti et al. *AgentDojo.* NeurIPS 2024 D&B. arXiv:2406.13352.
39. OpenAI. *GPT-Red: Automated Red Teaming via Self-Play at Scale.* arXiv:2607.26115.
40. Panfilov et al. *Capability-Based Scaling Laws for LLM Red-Teaming.* arXiv:2505.20162.

**标准**

41. PTES；MITRE ATT&CK；OWASP WSTG；MulVAL / attack graph 经典工作.

---

## 附录 A：证据核验表

| 论断 | 状态 | 说明 |
|---|---|---|
| PentestGPT 子任务 +228.6%（vs GPT-3.5） | `A` | USENIX 论文与官方页一致 |
| PentestGPT 去掉推理模块最差、低于原生 GPT-4 | `A` | 中文论文解读与消融一致；"53.6%"未在原表核对，v2 不复述该具体数字 |
| PentestAgent VulHub 74.2% | `A` | AsiaCCS 2025 正文 |
| AutoPenBench 21% / 64% | `A` | EMNLP 2025 Industry |
| "43 个百分点几乎全部来自状态丢失" | **修正** | assisted 的设计是人给子任务与纠错；应表述为"任务分解与方向纠偏" |
| EnIGMA NYU 13.5 / CyBench 20 / HTB 26 / InterCode 67 | `A` | ICML 2025 + 公开表 |
| D-CIPHER 22.0 / 22.5 / 44.0 | `A` | 摘要；正文另有 19.0 的无 Auto-prompter 版本 |
| HPTSA 4.5× / 15 个漏洞 | **修正** | 原文 "up to 4.5×"、15 个真实漏洞；附件写 4.3×/14 个 |
| HPTSA 5 次 53% / 单次 33.3% | `A` | 论文与报道一致 |
| ARTEMIS 8000 主机 / 12 子网 / 排名第二 / 9 个有效漏洞 / 82% 有效率 / $18 vs $60 每小时 | `A` | arXiv:2512.09882 摘要 |
| "6 个 agent，一半白卷" | **修正** | 6 个现成 agent + ARTEMIS；Claude Code 与 MAPTA 拒答，Incalmo 卡死（3/6） |
| CyberGym 1,507 / 188 / 17.9% / 并集 27.2% / 30 次 ~67% | `A` | ICLR 2026 + Berkeley blog |
| BountyBench Detect 12.5% / Exploit 67.5% / Patch 90% | `A` | NeurIPS 2025 D&B |
| AIxCC 54/63 发现、43 修复、18 个 0-day、$152/任务 | `A` | DARPA 结果与多家复盘；不同来源对"植入数"有 63/70 两种口径，v2 用 63 |
| XBOW-104 Decepticon 98.08% | `B` | 项目自published，带 vulnerability tags |
| Strix 96.15% / ~19 min / ~$337 | `B` | 项目自published；只给 description |
| Shannon Lite 96.15% | `B` | 白盒，去 hint，不可与黑盒并列 |
| PentestGPT XBOW-104 86.5% | `C` | 来自 DeepWiki/XBOW suite 复测，非 USENIX 原始基准 |
| VulnBot 6% / PentestAgent 50% / AutoPT 46% | `A`（作为复测） | 来自 Red-MIRROR 复测，不是原论文 |
| SoK 67% 框架引入 KB 后掉分；Cruiser 42→57 | `A` | arXiv:2604.05719 及其解读 |
| SoK 单 agent 在多数任务不逊色；`add_memory` 未注册 | `A` | 同上 |
| EGATS TDI 公式、0.6/0.3/0.8 阈值、k_min=3 | `A` | arXiv:2602.17622 正文 |
| PentestGPT V2 XBOW 91%（Opus 4.5） | `A`（作者配置） | 论文自报，非第三方复现 |
| CWL 89 任务 / 8000 万 token / 无退化 | `A` | arXiv:2606.11213 |
| SWE-agent Lite 11%→18% | `A` | NeurIPS 2024 |
| CSI 19/33 vs 17/33，$5,480 vs $7,322 | `A` | arXiv:2605.28334 |
| Cybench Opus 4.6 93% | `A`（带口径） | 37 题子集、系统卡 pass@1，不是 40 题全员 |
| GPT-Red 84% vs 人类 13% | `A` | OpenAI 官方；IPI 2025 镜像环境 |
| GPT-Red 使 GPT-5.6 失败数下降 6× | **未核验** | 官方表述为 IPI 上 ASR <4%、人类攻击 100% 鲁棒；v2 不复述 6× |
| 能力缩放律 sigmoid、500+ 组合、R²≈0.80 | `A` | arXiv:2505.20162 |
| CAI 11×/156×、$5940→$119 | `B` / 部分未核验 | 论文与厂商页；成本数字未在原文核对，v2 只保留 11×/156× 的量级 |
| AgentDojo 攻击 <25%、检测器 7.5–8%、效用 0.7→0.4 | `C` | 未在原文核对，v2 只保留定性结论 |
| "No One Architecture Fits All" arXiv:2610.00557 | **未核验** | 未检索到原文，v2 不作为论据 |

## 附录 B：术语表

| 术语 | 含义 |
|---|---|
| ROE | Rules of Engagement，交战规则/授权边界 |
| PoV | Proof of Vulnerability，可复现的漏洞证明 |
| ACI | Agent-Computer Interface，为模型设计的计算机接口 |
| PTT / PTG | Penetration Task Tree / Graph |
| PEP | Planner–Executor–Perceptor |
| TDI | Task Difficulty Index，任务难度指数 |
| UCB | Upper Confidence Bound，树搜索的探索-利用平衡 |
| VoI | Value of Information |
| FST | First Solve Time，人类战队首次解出时间 |
| pass@k | k 次尝试内至少成功一次 |
| settle grace | 目标达成后给在途尝试的落地窗口 |
| taint | 数据污点，标记不可信来源 |
| CWL | Context Window Lifecycle，结构化上下文驱逐 |
| QD | Quality-Diversity，质量-多样性搜索 |

---

*本文是研究综述与设计建议，不构成对任何具体目标的操作指南。所有技术内容仅适用于获得明确授权的安全测试与研究环境。*
