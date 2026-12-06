# Red Harness · First-Principles Offensive Agent SDK

Red Harness v4 是面向安全 Agent 开发者的纯 Go SDK。它固定一条可审计的探索控制路径：一个 Run、一个逻辑 Target、一个 planner 加 N 个 Executor 槽位、代码强制的预算与证据边界，以及只能由**探索图内自证**（每个 goal 节点被 `proves` 边证明为 `met`）或 `Verifier` 产生的权威成功结论。

> **Caller-managed isolation:** v4 只支持 `caller_managed`。SDK 校验 agent 声明的 Target 引用并记录信任假设，但不实施网络 ACL。调用方必须保证容器只能访问授权 Target 与必要控制端。

## Architecture

```text
core    Pure domain contracts · validators · policy · typed events · exploration graph
engine  Single-writer Run lifecycle · planner + N workers · authority arbitration
root    Thin harness façade over core/engine
api     Default read-only HTTP; authenticated control routes only with --control
workbench  Lease-protected supervisor, queue, sidecar, auth and recovery
web     React operator UI over that API
adapters Pi · Docker · Verifier · SQLite
```

- `github.com/red-copilot/harness/core` 只依赖 Go 标准库。
- `github.com/red-copilot/harness/engine` 不依赖任何适配器或 CLI。
- 根 `harness` 包只重导出常用入口，不承载状态机或 I/O。
- `internal/api` 默认只读；`--control` 下的认证写路由只经 `internal/workbench` 调用 `kernel.Runner`，不直接写 journal。
- 成功的权威有两个：探索图证明全部 goal（`VerdictAuthorityGraph`），或 `Verifier.Verify` 通过。`Verifier` 是可选的；配置后作为佐证，其否决会与图结论冲突并使 Run 失败。
- Agent 文本、Shell 退出码、Observation、Claim、`goal_candidate` 和 Reason completion 都不能建立成功 verdict。
- 没有第二条可写 Branch/Knowledge 控制路径，没有 checkpoint/resume。

### 自主性边界

代码只固定两类东西，其余交给模型：**不变量**（单写者、原子提交、边端点存在、`proves` 指向真实 evidence、证据链绑定、预算）与**协调信封**（claim/心跳、超时、增容准入、脱敏、容器加固）。模型的表达带宽和判断不设形状约束。

### Claim / Intent Engine

- 一个 Run 有一个 planner 和 `MaxConcurrentAttempts` 个 Executor 槽位（默认 1）；planner 每轮最多提议「空闲槽位数」个 Intent。
- 每轮 Reasoner 读取有界 Claim/Intent 图、goal 节点与**完整探索图**，按实际空闲槽位提议独立方向。
- stale board revision 或超出空闲槽位的提议整体拒绝。
- 每个槽位一次推进一个 Intent/Attempt，并产出 evidence-backed Finding Claim 或 Negative Claim。
- Execute 超时或输出不可解析时，在同一存活 session 上进入 Conclude 收尾。
- Finding 和 Negative Claim 都必须引用当前 Attempt 的 Observation/Artifact。
- Reasoner 由**新信息**唤醒，而不是"有空槽位"：情境签名统计 finding / negative claim / hint / goal 状态 / 已结束 attempt。旧的"有空槽才唤醒"会造成死锁——attempt 在自己整轮结束前一直占着槽，于是槽满时到达的证据永远无法被证明。`planner_heartbeat` 作为兜底，签名长时间不变也会唤醒一次。
- 上下文超限不再静默丢弃：每次截断写入 `context.truncated`（`context`/`candidates`/`kept`/`dropped`），审计可见。

### 探索图

- 节点：`goal | intent | fact | finding | hint`；边：`spawns | derived_from | yields | proves`。
- 图为 journal 投影，唯一写者仍是 kernel；节点状态机按 kind 校验，终态不可回退，重复边幂等。
- 图**回传给模型**：`ReasonRequest`/`ExploreRequest` 携带 `Nodes`/`Edges`，`engine/graph_render.go` 渲染成可读的 trail（goal/hint 优先），模型读到的是自己的推理链而不是固定投影。
- `hint` 有真实写入路径：重写 `<run>/<policy.hint_file>` 即产生一个 hint 节点，下一轮进入模型上下文。
- `proofs`（`prove_goal`）为 goal 连一条 `proves` 边并置为 `met`；全部 goal 证明后 Run 收尾。证明成立即刻停止派发，在飞 attempt 有 `settle_grace` 宽限期自己交付结果，超时才取消——既保住迟到证据，也不让不结束的 turn 拖住判定。
- `max_total_intents` 用尽属于资源上限而非控制失败：Run 交由图权威判定，不再直接判 failed。
- `stagnation_rounds` 现在真正生效：连续 N 轮"有空槽但 planner 不产出"才判停滞。被明确告知"无空槽"时的安静回复既不算进展也不算停滞；单次 attempt 失败也不计入（那由 `max_attempts_per_intent` 单独约束），避免同一信号被双重计时。
- `goal_candidate` 只触发 Verifier，不是成功结论。
- Reasoner 连续失败达到 `max_reasoner_failures` 后停止新增工作并进入权威终态流程。
- Executor 的 agent/tool 事件通过 canonical `agent.event` 进入审计链。

## 运维 UI

```bash
go run ./cmd/harness serve --db .harness/harness.db --addr 127.0.0.1:8080
go run ./cmd/harness serve --control --db .harness/harness.db --auth-token-file tokens.yaml
# 单独开发前端
npm --prefix web run dev        # http://localhost:5173，/api 代理到 8080
```

默认 `serve` 是严格只读工作台：非 GET 返回 405。显式 `--control` 才开放认证会话、Run 创建/取消/恢复、hint、外部目标、审计与报告导出；控制进程持有 `<db>.lock`，使用 `kernel.Runner` 作为唯一 Run 写入口，并用独立只读连接服务 GET。Control 模式必须认证，非 loopback 默认要求 TLS。`--static web/dist` 由同一个二进制托管构建产物。

控制凭据使用 0600 的严格 YAML；服务端只保存 token 的 SHA-256，不记录明文或哈希。预设位于 `<db-dir>/workbench/presets.yaml`，请求体永远不能携带镜像、命令、挂载、网络或环境变量值。示例见 `examples/workbench/`：

```bash
cp examples/workbench/tokens.yaml.example /tmp/harness-tokens.yaml
chmod 0600 /tmp/harness-tokens.yaml
HARNESS_API_TOKEN=local-admin-token   go run ./cmd/harness serve --control --db .harness/harness.db   --auth-token-file /tmp/harness-tokens.yaml --static web/dist
```

## Library

```go
store, err := sqlite.Open(".harness/harness.db")
if err != nil { log.Fatal(err) }
defer store.Close()

runtime := pi.NewFactory(pi.Config{Provider: "openai", Model: "gpt-5", Thinking: "high"})
runner, err := harness.NewRunner(harness.Config{
    Store: store, Starter: docker.New(), WorkspaceRoot: ".harness/workspaces",
})
if err != nil { log.Fatal(err) }
defer runner.Close(context.Background())

spec := harness.RunSpec{
    Task: harness.Task{ID: "demo", Objective: "Find and submit the flag."},
    Target: harness.TargetSpec{
        ID: "local", Addresses: []string{"10.0.0.5:8080"},
        Isolation: harness.IsolationCallerManaged,
    },
    Reasoner: harness.AgentSpec{ID: "reasoner", Runtime: runtime},
    Executor: harness.AgentSpec{ID: "executor", Runtime: runtime},
    Policy: harness.DefaultRunPolicy(),
    Artifacts: store,
    Verifier: verify.Command{Path: "./verify.sh"},
}
result, err := runner.Run(context.Background(), spec)
```

`RunDescriptor` schema version 为 4，CLI 配置使用 `apiVersion: harness/v4`。`RunSpec` 在可序列化 descriptor 之上绑定 runtime、backend、verifier 和 artifact store。

## Default limits

| Policy | Default |
|---|---:|
| Executor slots | 1 |
| Total Intents | 20 |
| Attempts per Intent | 3 |
| Tool calls per Attempt | 20 |
| Attempt wall time | 10 minutes |
| Conclude timeout | 90 seconds |
| Stagnation rounds | 3 |
| Reasoner tool calls | 4 |
| Reasoner wall time | 2 minutes |
| Reasoner failures | 3 |
| Authority observe failures | 3 |
| Model board context | 64 items / 64 KiB |
| Evidence | 16 files / 10 MiB each / 50 MiB total |

执行严格串行，不等待 round barrier。Reasoner 每轮最多创建一个 Intent。

## Evidence and audit

- Attempt 报告中的证据路径必须是 workspace 内的普通文件。
- SDK 拒绝绝对路径、`..`、symlink escape、目录、数量/大小超限和哈希/身份不一致。
- 文本 Artifact 在哈希前脱敏；二进制 Artifact 命中已知 secret 时拒绝归档。
- Observation 只能引用已归档 Artifact；Finding/Negative Claim 只能引用当前 Attempt 的 Observation。
- SQLite 是 canonical audit store。board revision、规范化记录和对应事件通过 `Commit` 原子提交。
- Intent/Attempt 历史版本只追加；当前行只是可查询投影。
- 生产切换使用备份后重建：验证 SHA-256 与行数清单后创建全新 schema v8 数据库；旧历史不进入新可写库。

## CLI

```bash
harness doctor
harness run --config examples/run.yaml
harness runs show --id <run-id>
harness runs events --id <run-id> --after 0
```

旧 `workflow`、`agents`、`targets`、`planner`、核心 `pi` 和 `exploration.configure` 键会 fail closed；请改用 `apiVersion: harness/v4`，参考 `examples/run.yaml`。

## Security boundary

默认 Pi + Docker 容器保留：

- 只读根文件系统
- 无 Docker socket
- `no-new-privileges`
- capability drop，按角色显式添加
- CPU、内存与 PID 限制
- 仅显式 Task/Skills/Workspace 挂载

所有 canonical 写入统一经过 Redactor，SQLite、Artifact、Result、Verdict 与错误中不得出现已知明文。

## Verification

```bash
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/harness
npm --prefix web run lint
npm --prefix web run typecheck
npm --prefix web run test
npm --prefix web run build
```

Docker integration 检查依赖运行环境，未实际运行时不得声称通过。
