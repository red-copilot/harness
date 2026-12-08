# Red Harness v5 设计文档

> **状态：v5 目标设计（提案）。** 当前仓库代码仍是 Red Harness v4、SQLite schema 8、RunDescriptor schema 4。P9 切换完成前，本目录描述的是目标，不是现状；根目录 `README.md`、`AGENTS.md`、`CLAUDE.md` 仍以 v4/v8 为准。
>
> **2026-12-06 更新：** 本目录的 v5 目标已被 **[v6 搜索编排平台](v6/README.md)** 取代为新的目标方向；v5 文档保留作历史与可复用资产的参考。v6 重新定义了核心单位（Project）、完成模型（图判定 + reopen）与构建形态（服务 + 协议优先），并放弃 verifier-only 权威。当前代码仍是 P4 kernel / v4-v8 过渡状态。
>
> **研究原型：** [agent-engineering.md](agent-engineering.md) 只描述挂在现有 kernel 上的一个默认关闭的实验（生成与选择分开）。它不取代 v6，也不改变默认行为。

## 为什么有这个目录

v4 的门禁是绿的，但若干关键性质只由文档承诺，未被结构保证：resume 在 CLI 路径上不可达、artifact 写入可绕过脱敏、phase 更新非原子、持久化存在三套可漂移的表示、双权威没有生产实现。v5 的目标不是增加更多文档约束，而是让不变量在类型、端口、SQL 约束和测试中**无法被绕过**。

## 阅读顺序

| 顺序 | 文档 | 回答的问题 |
|---|---|---|
| 1 | [invariants.md](invariants.md) | 系统必须永远为真的性质是什么？ |
| 2 | [architecture.md](architecture.md) | 目标组件、包边界和依赖方向是什么？ |
| 3 | [state-machine.md](state-machine.md) | 一个 Run 如何合法地流转与终结？ |
| 4 | [data-model.md](data-model.md) | 什么是唯一真相，schema v6 如何保证它？ |
| 5 | [ports.md](ports.md) | kernel 与外部世界的窄契约是什么？ |
| 6 | [recovery.md](recovery.md) | 谁拥有一个 Run，崩溃后如何恢复？ |
| 7 | [verification-redaction.md](verification-redaction.md) | 什么算成功，什么绝不能落盘？ |
| 8 | [migration.md](migration.md) | 如何分阶段直接进 main 并完成切换？ |

## 决策记录

| ADR | 决策 |
|---|---|
| [0001](adr/0001-event-sourced-journal.md) | 采用 per-run 事件日志作为唯一真相 |
| [0002](adr/0002-verifier-only-authority.md) | 仅保留 Verifier 权威 |
| [0003](adr/0003-public-api-core-engine.md) | 公开 API 为 `core` + `engine`，删除根 facade 与别名层 |
| [0004](adr/0004-lease-and-ownership.md) | 写者 lease 下沉到存储层，中断使用 CAS |
| [0005](adr/0005-incremental-delivery-on-main.md) | 分阶段直接进 main，过渡层在 P9 删除 |
| [0006](adr/0006-release-versioning-deferred.md) | 模块路径暂不变，发布版本在 P9 前单独决定 |
| [0007](adr/0007-schema-v5-cutover.md) | schema v6 采用备份→验证→OpenFresh 单向切换 |
| [0008](adr/0008-api-control-plane.md) | `--control` 增加受租约保护的控制面，kernel 仍是唯一 journal 写者 |
| [0009](adr/0009-workbench-metadata-sidecar.md) | 工作台元数据用 sidecar，预留 schema v9 |

## 工作台设计（workbench）

工作台把内核产品化为攻击行动控制台：可观测、可操作、可审计、可交付。它建立在上述不变量之上，不引入第二条可写探索路径。

| 文档 | 回答的问题 |
|---|---|
| [workbench-product.md](workbench-product.md) | 产品定位、角色、信息架构、屏幕与流程 |
| [workbench-architecture.md](workbench-architecture.md) | 控制面进程模型、并发队列、恢复、sidecar |
| [workbench-api.md](workbench-api.md) | 只读/写/SSE 端点、错误码、artifact 安全 |
| [workbench-security.md](workbench-security.md) | 认证、角色、CSRF、TLS、限流、审计 |
| [workbench-frontend.md](workbench-frontend.md) | 前端架构、数据层、探索图、设计系统 |
| [workbench-roadmap.md](workbench-roadmap.md) | Phase 0–6 的范围、退出条件与验证 |

当前实现已完成只读 API/前端工作台以及显式 `--control` 下的受租约保护控制面：认证会话、有界队列、Run 创建/取消/恢复、hint、外部目标、sidecar 审计、备份与实时流。默认 `harness serve` 仍严格只读；写路由只在 `--control` 下注册，且 Run 写操作只经 `kernel.Runner`。

## 当前与目标对照

| 维度 | 当前 v4 | 目标 v5 |
|---|---|---|
| 权威 | Verifier 或 backend completion | 仅 `Verifier.Verify` |
| 持久化真相 | 实体表 + JSON payload + `board_commits` 快照 | per-run journal；其余为可重建投影 |
| 审计链 | 全局、跨 Run | per-run，genesis = manifest digest |
| 端口 | 21 方法 `Store` 并集 | 窄 `Journal`/`Reader`/`Recovery`/`ArtifactWriter` 等 |
| 脱敏 | `redactingStore` 装饰器，artifact `Put` 未包裹 | `Sealed*` 类型，单一写边界 |
| Resume | 不可达、信任调用方 spec | manifest + journal 回放，lease 互斥 |
| Phase 写入 | Read + Update + Event 三步 | 单次 journal append + head CAS |
| 公开 API | 根 facade + `engine/core_aliases.go` + 三处命名 | `core` + `engine`，无别名 |
| 配置 | `harness/v4`，嵌套 `any` 宽松 | `harness/v5`，逐层严格 |

## 评审检查点

Phase 0 结束时需要对以下事项明确签核：

1. `invariants.md` 的 I1–I10 是否完整、是否每项都有结构性执行点。
2. `state-machine.md` 的阶段/结果/转移矩阵是否覆盖所有失败路径。
3. `data-model.md` 的 schema v6 与 finalize 单向顺序是否正确。
4. 仅 Verifier 权威的仲裁顺序与 `goal_candidate` 触发条件是否符合预期。
5. `ports.md` 的窄端口是否足够实现现有能力。
6. `migration.md` 的 P1–P9 顺序、兼容层清单与 P9 删除点是否可执行。

任何一项未签核，不进入 P1。
