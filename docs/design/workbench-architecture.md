# 工作台控制面架构

> **状态：核心实现已落地。** 本文档定义 `harness serve` 如何在不破坏 kernel 唯一写者前提下增加控制面。实现见 [workbench-roadmap.md](workbench-roadmap.md)。

## 1. 边界

`harness serve` 有两种模式：

| 模式 | 开关 | 写路由 | 租约 | kernel.Runner | 默认 |
|---|---|---|---|---|---|
| 只读 | 默认 | 无 | 不取 | 不构建 | 是 |
| 控制 | `--control` | 有 | 全进程持有 `<db>.lock` | 构建 | 否 |

只读模式保持现有契约：非 GET 一律 405，`harness run` 可与服务并发运行。

控制模式是一个**受租约保护的控制面**，但仍遵守核心不变量：

- API 永不直接调用 `V5Journal.Create/Append/Finalize`。
- 所有 Run 写操作只经 `kernel.Runner.Start/Resume/Cancel/Close`。
- 唯一例外是管理员 `/api/runs/{id}/interrupt`：仅在进程内没有该 Run 的活跃 runner 时，沿用现有 sealed `bridge.Interrupt` 路径（与 `harness runs cancel` 相同）。

## 2. 进程模型

```text
harness serve --control --db .harness/harness.db --addr ...
  ├─ recoveryGuard(dbPath)            持有 <db>.lock 到进程结束
  ├─ sqlite.Open(dbPath)              写连接，MaxOpenConns=1，负责 schema
  ├─ sqlite.OpenReadOnly(dbPath)      读连接，mode=ro + query_only=ON
  ├─ workbench.Supervisor
  │    ├─ kernel.Runner（bridge over writer）
  │    ├─ 队列与容量调度
  │    ├─ 目标/预设/run-index/审计（sidecar）
  │    └─ 恢复策略
  ├─ api.Server                        GET 用读连接，写路由挂同一 mux
  └─ SIGINT/SIGTERM → Shutdown → Supervisor.Close → Runner.Close → 释放租约
```

关键点：

- **读路径永远使用只读连接**，因此 `Runner.Close` 关闭写连接不会影响 API。
- **请求 context 绝不能传给 `Runner.Start`**：kernel 从该 context 派生 Run 生命周期，HTTP 响应结束会取消 Run。调度器使用进程级 context，仅用请求 context 做入队等待。
- 写连接由 Supervisor 独占；SQLite WAL 允许多个读快照并发。

## 3. 并发与队列

内核的 session 信号量是全局资源：一个 Run 需要 `kernel.RunSessionCount(policy)` 个 session（默认 Reasoner + 1 Executor = 2）。默认 `MaxSessions=4`，因此默认最多两个 Run 同时运行。

Supervisor 负责：

1. **有界队列**（`--max-queued`，默认 8）：容量不足时入队，UI 展示 `queued`。
2. **并发上限**（`--max-runs`，默认由 session 预算推导）：同时在跑的 Run 数上限。
3. **容量错误**：队列也满时返回 `503 capacity_exhausted`，带 `Retry-After`。
4. **调度**：每次有 Run 结束或启动失败时唤醒队列头部，尝试 `runner.Start`；`Start` 因 session 不足失败则留在队列。
5. **幂等**：`idempotency_key` 存在 sidecar run-index；重复请求返回既有 Run。

队列项在 sidecar 索引中状态为 `queued`；真正 `Start` 成功后才产生 journal 与 DB 行。UI 必须区分「排队中」与「已创建」。

## 4. 恢复策略

启动时 `--recover interrupt|resume|none`：

| 策略 | 行为 |
|---|---|
| `interrupt`（默认） | 对每个非终态 Run 走 sealed finalization，标记 `interrupted`；board 不动 |
| `resume` | 查 sidecar run-index 的 preset/target，调用 `runner.Resume`；绑定不匹配则失败 |
| `none` | 保持非终态，在 UI 中提供手动「中断/恢复」 |

每次恢复动作写入操作员审计。Docker 孤儿清理按 `docker.OwnerForDatabase(dbPath)` 范围执行（与 `harness run` 一致）。

## 5. 存储抽象与 sidecar

定义在 `internal/workbench/store` 的接口：

- `TargetStore`：列出/读取/写入外部目标。
- `PresetStore`：读取服务端预设（只读）。
- `RunIndex`：run → preset/target/actor/idempotency/queue 状态。
- `AuditStore`：追加与查询操作员审计，独立 SHA-256 链。

Phase 3 的实现是 sidecar 文件：

```text
.harness/workbench/
  targets.yaml       # 原子 temp+fsync+rename，0600，严格 YAML
  presets.yaml       # 服务端作者化，只读
  run-index.jsonl    # 追加写
  audit.jsonl        # 独立哈希链，seq + prev_hash + hash
```

规则：

- 单写者由同一 `<db>.lock` 加进程内 mutex 保证。
- YAML 写入必须 temp + fsync + rename；读取用 `KnownFields(true)`。
- PATCH 使用内容哈希 `If-Match` 做乐观并发。
- sidecar 是控制面元数据，**不是** Run 审计之记录；canonical SQLite 仍是 Run 的唯一真相。
- 不升级 SQLite schema v8。升级 v9 的触发条件见 [ADR 0009](adr/0009-workbench-metadata-sidecar.md)。

`harness backup` 扩展为同时归档 `.harness/workbench/`，并在 manifest 增加 workbench 段（文件名 + SHA-256），不改变既有 DB manifest 语义。

## 6. 服务端预设

请求只携带 `preset_id`。预设是服务端作者化的 YAML，包含：

- Executor/Reasoner 的镜像、命令、挂载、网络、capability、资源限制。
- Verifier 路径。
- 默认策略与允许覆盖的安全子集。
- 可选 hint 文件相对路径。

加载复用 `internal/cli/config.go` 的严格解码与 `sandbox/docker` 的挂载校验（含 docker.sock 拒绝）。预设 API 只返回 secret 的**名称**，绝不返回值。

## 7. 不变量与执行点

| 不变量 | 执行点 |
|---|---|
| kernel 是唯一 journal 写者 | 架构测试禁止 `internal/api`/`internal/workbench` 引用 journal 写接口；写操作只经 `kernel.Runner` |
| API 请求不携带执行配置 | 请求类型无 image/command/mount/env 字段；`DisallowUnknownFields` |
| 单写者 | `<db>.lock` 全进程持有；sidecar 进程内 mutex |
| 失败显式 | 错误码集合固定；容量/租约/链失败各有独立状态 |
| 读路径不受写连接生命周期影响 | 独立只读连接 |
| Run 生命周期不绑定请求 | 调度器使用进程 context |

## 8. 关闭顺序

1. 停止接受新请求（`http.Server.Shutdown`）。
2. `Supervisor.Close`：清空队列并拒绝新任务。
3. `Runner.Close`：取消活跃 Run，等待 finalize，关闭写连接。
4. 关闭只读连接。
5. 释放 `<db>.lock`。

优雅关闭时活跃 Run 落为 `cancelled`；崩溃后由下次启动的恢复策略处理为 `interrupted` 或 `resume`。
