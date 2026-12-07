# Red Harness v6 迁移与阶段交付

> **状态：N1–N6 已落地，N7 切换尚未开始。** 本文是 [architecture.md](architecture.md) 的落地轨道。`harnessd` 与 `harnessctl` 已提供独立 v6 入口，旧 `cmd/harness` 仍运行 P4 kernel；两套世界保持独立数据库、独立租约、无共享写者。v5 的 P5–P9 不再作为路线：`verifier-only` 权威被放弃，sealed 脱敏、journal/链、workbench 等可复用部分在 N 阶段重估。

## 1. 原则

- **并行，不双写**：旧 Run 世界与新平台各自持有独立数据库与写者租约；任何时刻不共享写连接。
- **新世界无桥**：v6 不实现 v4 schema 桥；旧数据只做一次性只读导入，不写回。
- **每阶段可独立验证、可合并**：`main` 在每个合并点必须可构建、`go test ./...` 与 `-race` 通过。
- **先协议后实现**：N0 的协议契约是后续阶段的验收基准；实现不得反过来改语义。
- **删除点前置**：每个阶段在 PR 描述里写明“新增了什么、删除了什么、留下了什么过渡层”。

## 2. 阶段表

| 阶段 | 目标 | 主要交付 | 门禁 / 退出 |
|---|---|---|---|
| **N0** | 设计定稿 | `docs/design/v6/*`、ADR 0010、设计索引 | `git diff --check`；链接可解析；一致性自检；无代码 |
| **N1** | 领域模型与协议 | `core/` 新实体、状态机、链、sealed；`platform/protocol` DTO；新 schema；conformance 骨架 | Go 矩阵；状态机/链/幂等属性测试；独立库 |
| **N2** | server 与存储 | `platform/store/sqlite`、`platform/server`；创建/事实/Intent/Hint/claim/complete/reopen/verify/export；SSE | 协议 conformance；崩溃/重启；fencing；链篡改 |
| **N3** | 调度与外部 worker | `platform/dispatch`；reaper；mock 外部 worker；停滞 | 调度/回收/停滞测试；双 worker 并发 |
| **N4** | 一等 Go worker 与 pentest pack | `worker/pi`、`worker/docker` 迁移；`domains/pentest` 最小闭环 | 合成域 E2E；target 授权；证据策略 |
| **N5** | 控制台 | `console/` 改造 `internal/api` + `web/` 到 Project；报告 | web 门禁；E2E；旧 `/api/runs` 保留 |
| **N6** | 双世界同部署 | `cmd/harnessd`：`--legacy-db` 只读旧 `/api` 与 `--db` v6 `/v1`；`cmd/harnessctl`：Project 与 dispatch；独立 `<db>.lock` | token/console/client/dispatch 测试；旧 `/api` 503/透传；v6 E2E |
| **N7** | 切换与删除 | 默认新服务；删除旧 kernel/v4 桥/旧 CLI；文档更新 | 全量矩阵 + 迁移演练；回滚演练 |

N5 的 `console/` 是组合层，不是新的 API 实现：`/v1` 原样交给 `platform/server`，`/api` 原样交给现有 `internal/api`，静态资源仅由 console 提供 SPA fallback。因此它不会改变旧 Run API 的只读/405 契约，也不替代 N6 的生产 CLI 接线。Web 的 v6 token 只用于 `/v1`，旧 Run 会话逻辑保持独立。

## 3. 双世界模型

双世界模型由两个独立进程/数据库组成：

```text
legacy:  harness run --db .harness/harness.db             (P4 kernel, schema 8)
new:     harnessd --db .harness/platform-v6.db             (/v1, v6 schema 1)
         harnessctl project ... / dispatch
```

- 两个数据库各有自己的 `<db>.lock`；两个进程不能同时写同一个库。
- 新协议不读取旧库；旧 kernel 不读取新库。
- 同名命令不得同时注册到两个世界；`harness run` 与 `harness project` 明确分开。

**旧 Run 的只读导入（可选，N6 之后）**：

- 一个 Run 导入为一个 Project：origin = target 声明，goal = Run 的目标，facts 来自已完成的 Observation/Claim，completion 记为导入时的外部反馈或结论（需人工确认）。
- 导入只写新库；旧库只读；导入后不承诺旧 kernel 能继续该 Project。
- 导入必须保留来源标识与原始 Run id，便于审计。

### 3.1 N6 入口与过渡边界

- `harnessd` 默认使用 `.harness/platform-v6.db` 与 `127.0.0.1:8080`，启动时持有 `<db>.lock`，先读写者租约再打开 SQLite；首次不存在时创建 v6 schema，已存在时严格打开。
- `/v1` 由 `platform/server` 注入 token 文件中的 principal；`/api` 仅在 `--legacy-db` 可只读打开时透传旧 `internal/api`，否则返回 503。旧库不取得写租约，也不进入 v6 写连接。
- `harnessctl project`/`dispatch` 通过 HTTP `/v1` 工作，不直接打开任一数据库；`init` 只写 token 文件，`backup`/`restore` 是持目标 `<db>.lock` 的本地离线运维命令。`complete`/`reopen` 强制要求 `--command-id` 与 `--expected-revision`。
- `harnessctl dispatch` 注册编译期 pentest pack，并把 token 文件中的 admin/worker principal 分别绑定到 dispatcher 与 process workers；每个 worker 的 `worker_id` 来自其 token actor，fencing 仍由 server 原子校验。
- `cmd/harnessctl` 是 N6 的隔离入口，不是第二套协议实现。N7 将它并入 `cmd/harness` 时，旧的未提交 CLI 改动应先完成或明确丢弃；不得同时保留两套同名 project 命令。

## 4. 切换 Runbook（N7）

### 4.1 前置

- 旧写者停止；确认两个 `<db>.lock` 无持有者。
- 备份旧库与 sidecar；校验 manifest 与 digest。
- 保留旧二进制与已验证备份，用于回滚窗口。

### 4.2 步骤

1. **冻结**：停止旧调度与所有旧写命令。
2. **备份**：对旧库执行 `harness backup`，独立验证。
3. **建新库**：`harnessd` 在新路径创建 schema；`verify` 为空链通过。
4. **导入（可选）**：按第 3 节只读导入；逐条核对来源与事实。
5. **切换默认**：CLI 默认指向新库/新命令；旧命令保留只读或显式 `--legacy`。
6. **冒烟**：创建一个合成 Project，两个 worker 并行，complete → reopen → 再 complete；`verify` 通过。
7. **观察窗口**：保留旧二进制与备份；监控链校验与错误。

### 4.3 回滚

1. 停止新写者，确认租约释放。
2. 把新库与 sidecar 移到 `archive/v6-<timestamp>/`（保留，不删除）。
3. 恢复旧库与二进制；`doctor`/链校验通过后启动旧路径。
4. **数据边界**：切换后产生的 v6 Project 不能导入旧 Run 模型；它们保留在新库归档中，需单独审计。

## 5. 删除清单（N7 完成条件）

生产代码中不再出现：

- `engine/kernel/{controller,runner,writer}.go` 作为平台内核。
- `engine/ports.go` 的 `Backend`/`CompletionSource`/`Verifier` 权威。
- `core/state.go` 的 `Phase`/`Outcome`/`ValidateSuccessVerdict`。
- `core/graph.go` Node/Edge 模型、`core/types_blackboard.go` Claim/Intent/Attempt 模型。
- `store/sqlite/v4_bridge.go`、`harness/v4` 配置映射。
- 根 `harness.go` facade、`engine/core_aliases.go`。
- Run 中心的 CLI 帮助与文档表述。

保留：`pi/` 与 `sandbox/docker/` 的适配器能力（迁入 `worker/`）、`internal/lease`、`internal/report`、`core` 的 sealed 脱敏与规范 JSON 模式、`web/` 控制台。

## 6. 风险

| 风险 | 影响 | 缓解 |
|---|---|---|
| 双世界并存期语义漂移 | 两套模型互相污染 | 独立库/租约；同名命令不共存；每阶段列删除点 |
| reopen 与“终态不可回退”旧心智冲突 | 用户误判状态机 | 文档与 UI 明确 `superseded`；投影可查 |
| 租约 fence 实现错误 | 陈旧 worker 写入 | fence+token 原子校验；并发/故障注入测试 |
| dispatcher 单点 | 调度停滞 | server 惰性 reap；SSE 重连；停滞记录 |
| 证据可选削弱信任 | 产品叙事受损 | pack 显式声明证据策略；控制台显示证据状态 |
| worker 契约漂移 | 外部 worker 不兼容 | `schema_version` + 版本化信封 + conformance |
| 旧数据导入不完整 | 审计缺口 | 只读导入、保留来源、人工确认；不承诺双向 |
| 许可证 | Cairn 为 AGPL-3.0 | 只做设计级借鉴，不复制代码；对外发布前单独决策 |

## 7. 验证总纲

- 后端：`go test ./...`、`go test -race ./...`、`go vet ./...`、`go build ./...`、`go build ./cmd/harnessd ./cmd/harnessctl`、`gofmt -l`、`git diff --check`。
- 协议：conformance 套件对 store/server 各实现跑同一组用例。
- 属性：幂等、fence、链、replay 一致性。
- 故障：任意事务边界杀进程；重启后无半事件。
- 产品：web 门禁；E2E 的 complete → reopen → 再 complete。
- Docker 集成未实际运行时不得声称通过。

## 8. 与 v5 迁移文档的关系

v5 的 [migration.md](../migration.md) 描述的是 P1–P9 与 v4→v5 schema 切换。v6 不再执行该路线；其中仍然有效的工程约束（短分支、每 PR 标注过渡层、main 始终可构建、cutover 前备份并验证）继续沿用，但阶段、schema 与删除对象以本文为准。
