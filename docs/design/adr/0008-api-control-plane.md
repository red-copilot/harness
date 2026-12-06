# ADR 0008: 通过 `--control` 增加受租约保护的控制面

- Status: Proposed (workbench)
- Date: 2026-12-06
- Deciders: Red Harness maintainers
- Related: [workbench-architecture.md](../workbench-architecture.md), [workbench-api.md](../workbench-api.md), [workbench-security.md](../workbench-security.md), [ADR 0004](0004-lease-and-ownership.md)

## Context

`internal/api` 目前严格只读：所有非 GET 请求在中间件层返回 405。这是有意的安全性质——kernel 是唯一 board/journal 写者，HTTP 面不能成为第二条写路径。

但产品需要完整攻防工作台：创建、取消、恢复 Run，管理目标，实时流与证据下载。仅靠 CLI 无法支持远程操作与团队协作。

核心矛盾：**需要写能力，但不能放弃 kernel 唯一写者与单写者租约。**

## Decision

1. `harness serve` 默认保持只读；新增 `--control` 显式开启控制面。
2. 控制模式下：
   - 进程持有 `<db>.lock` 直到关闭；
   - 构建一个 `kernel.Runner`，所有 Run 写操作只经 `Start/Resume/Cancel/Close`；
   - API 永不直接调用 `V5Journal.Create/Append/Finalize`；
   - 唯一例外：管理员 `/interrupt` 在无活跃 runner 时复用既有 sealed `bridge.Interrupt`。
3. 写端点只在控制模式注册；只读模式对非 GET 仍返回 405。
4. 控制模式使用独立只读连接服务所有 GET，写连接只由 Supervisor 持有。
5. 请求体不接受执行配置（镜像/命令/挂载/网络/env 值/verifier 路径）；只接受 `preset_id` 与 `target_id`，预设由服务端作者化。
6. 非 loopback 绑定要求认证；控制模式默认要求 TLS，除非显式 `--insecure-non-loopback`。
7. 架构测试禁止 `internal/api` 与 `internal/workbench` 引用 journal 写接口。

## Consequences

### Positive

- 工作台获得完整操作能力，同时保持单一写边界。
- 只读部署与既有行为完全兼容；405 契约在默认模式下不变。
- 写路径仍受租约、隔离与单写者约束，可继续用 `-race` 与现有 kernel 测试证明。
- 请求不含执行配置，显著缩小远程执行面。

### Negative / costs

- `serve` 进程变得有状态：持有租约时，`harness run` 与 `harness runs cancel` 无法从其他进程操作该库。
- 需要维护只读/控制两种模式的路由、测试与文档。
- 优雅关闭、崩溃恢复、队列与容量调度增加实现复杂度。
- 认证、TLS、CSRF、审计进入核心范围。

### Neutral

- 控制面是运维入口，不是新的领域契约；`core`/`engine` 端口不变。
- 本地 SQLite 仍不是对抗性边界；控制面安全依赖认证与部署边界。
- 多实例控制面仍不支持；需要时另立 ADR。

## Alternatives considered

1. **保持只读，全部操作走 CLI**：无法满足远程/团队工作台需求。拒绝。
2. **为 API 直接开放 journal 写接口**：会产生第二条写路径，破坏 kernel 单写者不变量。拒绝。
3. **独立 worker 进程消费请求队列**：多进程租约与状态同步复杂，首版收益不足。推迟。
4. **默认开启控制面**：扩大默认攻击面。拒绝；默认只读，显式开启。

## References

- 只读契约：`internal/api/server.go`、`internal/api/server_test.go`。
- 组合方式：`internal/cli/cli.go` 的 `run` 命令、`engine/kernel/runner.go`。
- 租约：[ADR 0004](0004-lease-and-ownership.md)、`internal/cli/recovery_guard.go`。
