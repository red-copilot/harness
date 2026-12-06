# Red Harness v6：搜索编排平台（设计）

> **状态：v6 目标设计（提案）。** 当前仓库代码仍是 P4 kernel（单 Run）与 v4/v5 过渡存储。本目录描述目标，不是现状；未实现的承诺不得当作已发布能力。决策记录见 [ADR 0010](../adr/0010-search-platform-pivot.md)。

## 这是什么

v6 把 Red Harness 从「单次 Run 的信任边界 SDK」重新定位为**搜索编排平台**：

- 一个 **Project** 是一次搜索实例：一个授权起点、一个目标条件、一份只增不改的图。
- **server** 持有图与唯一写路径；**dispatcher** 调度；**worker** 任意语言、只提交提案。
- 完成由**图判定**，可被**外部反馈 reopen 纠错**；纠错是补偿事件，不删历史。
- **证据是可选项**，由 domain pack 决定是否强制；没有全局 Verifier 权威。

设计由第一性原理推导（不可约目标 → 不变量 → 最小组件），并以 [三个外部系统的调研](../reference-systems-research.md) 作为输入与反例。

## 阅读顺序

| 顺序 | 文档 | 回答的问题 |
|---|---|---|
| 1 | [architecture.md](architecture.md) | 目标、不变量 P1–P12、领域模型、组件、控制流、包布局、保留/退场 |
| 2 | [protocol.md](protocol.md) | 命令/事件、幂等、fencing、完成与 reopen 的协议视图、conformance |
| 3 | [migration.md](migration.md) | N0–N7 阶段、双世界隔离、切换与回滚、删除清单 |
| 4 | [ADR 0010](../adr/0010-search-platform-pivot.md) | 为什么转向、放弃了什么、代价是什么 |

## 与 v5 的关系

- v5 的 [architecture.md](../architecture.md)、[invariants.md](../invariants.md)、[migration.md](../migration.md) 是**历史目标**，不再是当前方向。
- v5 的 `verifier-only` 权威（[ADR 0002](../adr/0002-verifier-only-authority.md)）被 v6 放弃；证据降为可选。
- v5 中仍然有效的工程资产（sealed 脱敏、规范 JSON、journal/链/投影/备份、`internal/lease`、`internal/report`、`internal/api` + `web/`、Pi/Docker 适配器）在 v6 中复用或降级。
- v5 的 P5–P9 不再执行；v6 的迁移以 [migration.md](migration.md) 的 N0–N7 为准。

## 当前基线（以代码为准）

- 控制循环：`engine/kernel/controller.go`，单串行 Reasoner + `MaxConcurrentAttempts` 槽。
- 存储：生产经 `store/sqlite/v4_bridge.go` 写 schema 8；原生 v5 schema 6 已存在但未接线。
- 成功权威（当前代码）：图证明或 Verifier；v5 目标「仅 Verifier」未落地。
- 产品面：CLI、只读/`--control` API、workbench、React 控制台。
- 工作树有未提交的 `internal/drill/` 与 kernel finalize 守卫；本设计不把它们当作已发布能力。

## 关键决策摘要

| 决策 | 选择 |
|---|---|
| 核心单位 | Project（长期、可 stop/reopen），不是 Run |
| 完成 | 消费者图判定 + domain goal rule；可 reopen |
| 权威 | 无全局 Verifier；`verify/` 只是可选证据工具 |
| 证据 | 默认可选；pack 可按 Fact/action 强制 |
| 写路径 | server 单写者；命令幂等；Intent 用 fence + lease_token |
| 调度 | dispatcher 独立角色；server 惰性 reap 兜底 |
| 构建 | 服务 + 协议优先；一等 Go worker + 任意语言 worker |
| 存储 | 单节点 SQLite；per-project 哈希链；投影可重建 |

## 非目标

多租户控制面进核心、网络 ACL、分布式多节点、server 内动态插件、模型自评作为完成、Run 作为核心单位。
