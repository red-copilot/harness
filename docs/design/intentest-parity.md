# 当前架构与 Intentest 目标架构的对照

> **状态：实现对照，非规范。** 日期：2026-12-12。权威是代码与 `AGENTS.md`。
> 目标论文：Wang et al., *Staying on the Attack Path: Structured State for
> Long-Horizon Automated Penetration Testing*, arXiv:2609.07344。
>
> 本文回答三件事：论文三层分别落在哪段代码、哪些地方是**环境适配**、哪些是**真实缺口**。
> 与 `docs/design/intentest-core.md` 的分工：那份讲"怎么映射"，这份讲"映射到什么程度、还差什么"。
> 保真度沿用仓库口径：**F1** 直接对应、**F2** 环境适配、**F3** 部分、**无** 不适用。

---

## 0. 结论

| 层 | 判定 | 一句话 |
|---|---|---|
| 事实–意图映射 | **F1** | 图的节点、边方向、不可变性与触发门都在代码里，且由唯一写者强制 |
| 调度与分配 | **F2** | 三任务的结构等价物存在（前沿 / Reason 门 / 首轮 Bootstrap），但没有独立任务队列；六维负载均衡不适用 |
| 检索与预测 | **F3** | 阶段 1–4 是确定性的；阶段 5 由正常 Reason 回合承担，不在检索内部再调一次模型 |

**真实缺口只有四个**：分布式节点池与负载均衡（不迁移）、Bootstrap 的独立调度语义、
阶段 5 内嵌 LLM、论文规模的评测。前三个都不影响控制流正确性，第四个是 P0 证据缺口。

---

## 1. 逐机制对照

### 1.1 事实–意图映射层（F1）

| 论文机制 | 代码 | 判定 | 差异实质 |
|---|---|---|---|
| 已验证事实是节点，确认后不可变 | `NodeKind.FACT` / `FINDING`，`confirmed` 为终态（`core.validate_node_transition`） | F1 | 无 |
| 意图只能由已确认事实触发 | `FactIntentDAG.trigger_error`（`intentest/dag.py:79`） | F1 | 多一个 `abandoned` 终态，供审计 |
| 前边 `fact→intent`、后边 `intent→fact` | `EdgeRel.DERIVED_FROM` / `YIELDS`，`Board._add_edge` 拒绝方向错误 | F1 | 无 |
| 图无环 | `Board._cycle_with` 在写入时拒绝成环 | F1 | 无环检查在写者，不在模型 |
| 六张持久表（project/fact/intent/intent-source/prompt/scope） | journal 记录 + 板投影 | F2 | 表被换成事件日志；`prompt` 表变成 hint 节点，`scope` 表变成 manifest + 范围门 |
| 一个意图可由多个前驱事实联合触发 | `Intent.from_claim_ids` 是列表 | F1 | 无 |
| 负发现可作触发、不可作证明 | 负 claim 写成 confirmed fact，`proves` 边拒绝负 claim（`Board._validate_evidence_node`） | F1 | 节点载荷保留 `polarity`，回放不丢 |
| 意图状态机 `CREATED→CLAIMED→CONCLUDED→COMPLETED`，超时回 `CREATED` | `open→claimed→concluded→completed`；超时/恢复走 `intent.reopened` | F2 | 多 `abandoned`；目标证明时只把 open 意图置 completed，claimed 留给自己结算 |

### 1.2 调度与分配层（F2）

| 论文机制 | 代码 | 判定 | 差异实质 |
|---|---|---|---|
| 三种任务：Bootstrap / Explore / Reason | 结构等价：前沿里的 open Intent = Explore；Reason 门 = Reason；首轮只有 origin = Bootstrap | F3 | 没有独立任务队列；`reason.started.task_kind` 与 `intent.claimed.task_kind` 让三种类型在日志里可见（`controller_reason.py::_reason_task_kind`） |
| Explore 是常规优先级 | `pick_open_intent`：最老 open 优先，`id` 破平（`scheduler.py:107`） | F2 | 无失败惩罚排序；论文也没发布这个权重 |
| Reason 只在没有未领取 Explore 且有新信息时醒 | `reason_allowed(frontier_open, in_flight, new_input)`（`scheduler.py:69`）；`new_input` 由情境签名 + `planner_heartbeat` 给出 | F1 | 门是同一段代码，循环直接调用（`controller_loop.py:10`） |
| 单项目 Reason 互斥 | `reason_in_flight` | F1 | 无 |
| 心跳租约，过期回收 | `scheduler.Lease` 是值类型并被单测；内核用尝试超时与 `run.resumed` 归一化回收 | F3 | 没有常驻的续租线程；回收由两条既有路径完成 |
| 两段降级（论文 180 s + 90 s） | `max_wall_time_per_attempt`（默认 600 s）+ `conclude_timeout`（90 s），Explore 回落到 Conclude | F2 | 第一段参数不同；第二段 90 s 与论文一致 |
| 多维自适应负载均衡（六维） | 无 | 无 | 没有节点池：固定本地会话、容量 1，没有可打分的对象 |

**关于 `choose_task`**：它把论文的三任务排序写成参考模型，并被单测覆盖，但**不在**
循环的可执行路径上；循环的等价物是 `pick_open_intent` + `reason_allowed`。
读代码时不要把它当成调度器。

### 1.3 检索与预测层（F3）

| 论文机制 | 代码 | 判定 | 差异实质 |
|---|---|---|---|
| 阶段 1：嵌入余弦排序 | `LexicalEmbedder` 词频余弦；`Embedder` 是协议，可换模型（`retrieval.py:301`） | F2 | 默认不是论文的 Qwen3-Embedding-4B |
| 阶段 2：子图同构（前驱产出必须已存在） | `_subgraph_ok` 检查 `requires` 与前驱 `produces`（`retrieval.py:382`） | F1 | 无 |
| 阶段 3：Jaccard 模糊匹配 | 同构为空**且**调用方给了 floor 时启用（`retrieval.py:341`） | F2 | 论文未发布 floor，默认 `None`，该阶段关闭 |
| 阶段 4：目标对齐 | `_aligned` 要求链的 `goal_tags` 与目标 token 有交集（`retrieval.py:396`） | F1 | 无 |
| 阶段 5：LLM 启发式推理 | 不复制：确定性结果为空就是"没有先验"，开放式判断交给正常 Reason 回合 | F3 | 少一次模型调用，但先验不参与打分 |
| 异步意图桥，阈值 0.3 | `_emit_intent_bridge`（`controller_attempts.py:495`），`BRIDGE_THRESHOLD = 0.3` | F2 | 桥在尝试结算后触发，写 hint 节点 |
| 三块注入：建议动作 / 支撑证据 / 项目上下文 | `IntentBridge.render()`，整体包在 `<untrusted_data>` 内并逐字段消毒 | F1 | 无 |
| 分数、链 id、阶段名不进提示 | `ReasonRequest.to_dict` 丢弃预测列表 | F1 | 无 |
| 预测只是建议，不能授权 | 预测不写 Intent；DAG 门在发身份前照常运行 | F1 | 无 |

---

## 2. 本仓库比论文多出的执行点

这些不是"偏离"，是论文没有描述、但本仓库必须有的信任边界：

| 执行点 | 论文 | 本仓库 |
|---|---|---|
| 单写者 + 哈希链 + head CAS | 未描述存储写入模型 | `kernel/writer.py`、`store.py` |
| 范围门在发身份之前 | 有 `scope` 表，未写判定时机 | `_admit_intent` → `ScopeManifest.check`（I1） |
| 终态权威只有图或外部验证器 | 以 flag 为准 | `controller_finish._verify`（I3） |
| Artifact → Observation → Claim | 未描述证据链 | `archive_evidence`（I2） |
| 预算机械执行、派发前预检 | 未描述 | I7 / I11 |
| 域名地址钉住、约束分类 | 未描述 | I9 / I10 |

代价要写清楚：**论文的 88.2% 不能当成这套实现的指标**。它测的是论文自己的系统、靶场与预算；
本仓库只有单夹具，能证明链路可回放，不能证明解题率（`research/核心架构.md` §9 P0）。

---

## 3. 论文有、本仓库没有

| 缺口 | 影响 | 现状 | 处理 |
|---|---|---|---|
| 分布式 worker 池 + 六维负载均衡 | 多机吞吐 | 无节点池，容量 1 | **不迁移**：单机单 Run，打分对象不存在 |
| Bootstrap 的独立调度语义 | 首轮的提示、预算、降级策略与常规 Reason 相同 | 首轮 Reason 等价 + 日志标注 | 记为 F3；若要独立，需要单独的提示模板与预算，属新机制，暂不做 |
| 阶段 5 内嵌 LLM | 先验不参与检索打分 | 由正常 Reason 承担 | 记为 F3；复制会多一次模型调用，且把"建议"变成"第二个规划者" |
| 论文规模评测（CTF 基准、消融） | 无法归因增益 | 单夹具、无基线 | P0，见 `research/前沿证据与架构增量-2026Q4.md` §8.1 |

---

## 4. 实现索引

| 机制 | 位置 |
|---|---|
| 触发门 | `red_harness/intentest/dag.py:79` |
| Reason 门 | `red_harness/intentest/scheduler.py:69` |
| Explore 排序 | `red_harness/intentest/scheduler.py:107` |
| 五阶段检索 | `red_harness/intentest/retrieval.py:301` |
| 桥阈值 | `red_harness/intentest/retrieval.py:44` |
| 桥注入 | `red_harness/kernel/controller_attempts.py:495` |
| 目标证明后收敛 open 意图 | `red_harness/kernel/controller_reason.py:405` |
| 任务类型判定 | `red_harness/kernel/controller_reason.py:540` |
| 前沿领取 | `red_harness/kernel/controller_loop.py:143` |

---

## 5. 验证

```bash
PYTHONPATH=. pytest tests/test_intentest.py -q
PYTHONPATH=. pytest tests/test_kernel_controller.py -q -k "SchedulingParity or ScopeGate or EnforcementPoint"
```

第一条覆盖 DAG 门、不可变性、成环拒绝、三任务排序、Reason 门、五阶段与桥剥离；
第二条用真实控制器验证任务类型可见、范围门与三条执行点。

---

## 6. 与映射文档的差异（勘误）

`docs/design/intentest-core.md` 原先写"Jaccard 默认阈值 0.15"。代码与 `AGENTS.md` 的口径是
**论文未发布 floor，默认 `None`，该阶段关闭**。已按代码更正。这类漂移正是"文档写了、代码没接"
的镜像：这次是代码对、文档错。
