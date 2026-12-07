# Red Harness v6 运行手册

> **状态：V7b 产品化闭环。** 本文记录 v6 在 N6 双世界阶段的运行、角色、真实冒烟结果、初始化、TLS、备份/恢复、健康检查、指标与 N7 切换前置条件。迁移阶段和回滚框架以 [migration.md](migration.md) 的 N7 runbook 为准；本文不改变 [protocol.md](protocol.md) 的任何语义。

## 1. 进程与数据边界

v6 使用两个独立入口：

- `harnessd` 持有 v6 SQLite 写者租约（`<db>.lock`），并提供 `/v1` HTTP/JSON API。
- `harnessctl project`/`dispatch` 只通过 `/v1` 操作 Project；`harnessctl init` 只生成 token 文件，`backup`/`restore` 是持 `<db>.lock` 的本地离线运维命令，不经过 HTTP。
- 旧 `harness run/serve` 仍属于 P4/v4 Run 世界；两套数据库、租约和写者不得混用。

默认配置：

```text
database: .harness/platform-v6.db
listen:   127.0.0.1:8080
```

三个 v6 二进制都支持直接查询构建版本，该路径不读取 token、不打开数据库、不启动服务，也不读取 worker stdin：

```bash
harnessd --version
harnessctl --version
harness-worker --version
```

`harnessd` 默认静态注册 `pentest@1` 与 `generic@1`，并通过认证只读端点 `GET /v1/packs` 暴露 pack id/version 及其 actions/capabilities。`harnessctl project create --pack-id generic --pack-version 1` 选择通用搜索 pack；控制台创建页从该端点加载下拉选项，默认 `pentest@1`，目录不可用时回退到显式手填并提示。pack 在 Project 创建时固定；server 在写事件前校验它已注册，并按该身份路由 goal rule，dispatcher 按同一身份路由 actions、prompt 与策略，未知 pack fail closed。

本地启动示例：

```bash
go run ./cmd/harnessd \
  --db .harness/platform-v6.db \
  --addr 127.0.0.1:8080 \
  --token-file tokens.json \
  --web ""

go run ./cmd/harnessctl \
  --server http://127.0.0.1:8080 \
  --token-file tokens.json \
  project list
```

`--web ""` 禁用静态资源，便于后端和 CLI 冒烟。需要控制台时改为 `--web web/dist`。`harnessd` 支持直接启用 TLS：

```bash
harnessd \
  --db .harness/platform-v6.db \
  --addr 0.0.0.0:8443 \
  --token-file tokens.json \
  --tls-cert server.crt \
  --tls-key server.key
```

`--tls-cert` 与 `--tls-key` 必须同时提供；只提供其中一个会在启动前报错。启用 TLS 时最低协议版本为 TLS 1.2，启动日志的 `scheme` 字段为 `https`，否则为 `http`。不要把明文 HTTP 直接暴露到非可信网络；若由反向代理终止 TLS，则 `harnessd` 仍可只监听回环地址的 HTTP。

## 2. Token 文件与角色

token 文件是严格 JSON，未知字段、重复 token、空白 token/actor 和非法角色都会被拒绝。文件权限应为 `0600`；更宽权限会产生警告。

首次部署使用 `harnessctl init` 生成 admin、consumer、worker 三个高熵 token。命令只打印 token 文件路径、角色摘要和下一步命令，不打印 token 值；已有文件默认拒绝覆盖。`--db` 与 `--addr` 只用于生成下一步提示，不会打开数据库或启动服务。

```bash
harnessctl init \
  --token-file tokens.json \
  --db .harness/platform-v6.db \
  --addr 127.0.0.1:8080

# 显式轮换全部 token；必须同时更新 harnessd 与所有 worker/dispatcher 配置
harnessctl init --token-file tokens.json --force
```

```json
{
  "tokens": [
    {
      "token": "consumer-token",
      "actor": "consumer-1",
      "role": "consumer"
    },
    {
      "token": "admin-token",
      "actor": "admin-1",
      "role": "admin"
    }
  ]
}
```

`harnessctl --token-file` 要求文件中至少有一个 `admin` token。命令会选择第一个满足所需角色的凭据；如果希望 `facts.create`、`hints.create`、`complete`、`reopen` 记录到 consumer actor，应把 consumer 条目放在 admin 前面，或为不同操作使用独立 token 文件。

| 角色 | 能力 |
|---|---|
| `read` | 读取 Project、图、Facts、Intents、Hints、事件、导出和校验结果 |
| `worker` | `intents.claim/heartbeat/release/conclude`、`workers.register` 和读取；不能 complete、reopen、写 Fact/Hint |
| `consumer` | `facts.create`、`hints.create`、`projects.complete/reopen` 和读取 |
| `admin` | Project stop/resume/stagnate、Fact/Hint、complete/reopen、verify/export/snapshot 等；不能 claim/heartbeat/release/conclude/register worker |

**admin 不是隐式 worker。** 租约写入只能由 `worker` 角色执行。完成判断应由 consumer 基于图作出；admin 的 complete/reopen 是运维权限，不应把执行者或运维者当作成功证据。

## 3. 常用操作

创建 Project：

```bash
harnessctl \
  --server http://127.0.0.1:8080 \
  --token-file tokens.json \
  project create \
  --origin "authorized origin" \
  --goal "find evidence" \
  --target-id target-1 \
  --target-description "authorized lab"
```

写入带证据和 payload 的 Fact：

```bash
harnessctl \
  --server http://127.0.0.1:8080 \
  --token-file tokens.json \
  project fact create \
  --project PROJECT_ID \
  --kind finding \
  --description "consumer-authored finding" \
  --evidence-ref artifact://evidence/1 \
  --payload-json '{"confidence":"high"}' \
  --command-id fact-1 \
  --expected-revision REVISION
```

写入 Hint：

```bash
harnessctl \
  --server http://127.0.0.1:8080 \
  --token-file tokens.json \
  project hint create \
  --project PROJECT_ID \
  --body "try the alternate endpoint" \
  --command-id hint-1 \
  --expected-revision REVISION
```

列表命令：

```bash
harnessctl --server URL --token-file tokens.json project facts --project PROJECT_ID
harnessctl --server URL --token-file tokens.json project intents --project PROJECT_ID
harnessctl --server URL --token-file tokens.json project hints --project PROJECT_ID
```

`project fact list` 和 `project hint list` 是同一读取接口的别名。

`complete` 和 `reopen` 都要求 `--command-id` 与 `--expected-revision`：

```bash
harnessctl --server URL --token-file tokens.json \
  project complete --project PROJECT_ID \
  --cited-fact FINDING_ID --reason "consumer accepted the evidence" \
  --command-id complete-1 --expected-revision REVISION

harnessctl --server URL --token-file tokens.json \
  project reopen --project PROJECT_ID \
  --feedback "external correction" --reason "consumer reopened the search" \
  --evidence-ref artifact://feedback/1 \
  --command-id reopen-1 --expected-revision REVISION
```

Fact/Hint 输入的本地校验覆盖：非空 Project、kind、description/body；payload 必须是合法 JSON；evidence ref 必须非空且不可重复；`expected_revision` 必须为正整数。server 仍是最终校验和幂等判定权威，协议失败继续以 `invalid_argument`、`forbidden`、`stale_revision`、`conflict` 等协议错误码返回。

## 4. N6.1 真实冒烟结果

N6.1 收尾已在受控环境用真实 `harnessd` + `harnessctl` 进程完成以下序列（token 文件含 consumer/admin/worker 三种角色）：

```text
create -> fact -> complete -> reopen -> verify -> export
```

结果：

- `project create` 成功，server 返回 server-authored Project ID。
- consumer 使用 `project fact create` 写入带 evidence ref 的 finding Fact；`--payload-json` 的解析与校验由 httptest E2E 覆盖。
- `project facts` 返回该 finding；consumer 以它作为 `--cited-fact` 完成 Project。
- consumer 以 `project reopen` 追加外部反馈 Fact 和 correction Intent；Project 回到 `active`，`reopen_count` 增至 `1`。
- `project verify` 报告链与投影有效。
- `project export --format json` 成功导出同一 Project。

该结果证明 N6 双世界入口和 consumer 图判定闭环可用；不表示 worker 租约或 N7 切换已经验收。

## 5. 备份与恢复

旧 `harness backup` 面向旧 Run/schema，不能作为 v6 Platform 数据库的备份工具。v6 使用 `harnessctl backup/restore`，它们是本地离线运维命令，不经过 HTTP，也不改变协议语义。

创建备份：

```bash
harnessctl backup \
  --db .harness/platform-v6.db \
  --out backups/platform-v6-20261207.db \
  --manifest backups/platform-v6-20261207.manifest.json
```

`--manifest` 可省略，默认写入 `<out>.manifest.json`。备份命令会先获取 `<db>.lock` 排他租约；`harnessd` 或其他写者持锁时拒绝执行。复制使用 SQLite `VACUUM INTO` 生成一致副本，而不是裸拷主文件。manifest 记录 SHA-256、大小、schema version、application id 和 Project 数；目标备份或 manifest 已存在时拒绝覆盖。

校验与恢复：

```bash
harnessctl restore \
  --db .harness/platform-v6.db.restored \
  --manifest backups/platform-v6-20261207.manifest.json

# 仅当明确要替换现有目标数据库时
harnessctl restore \
  --db .harness/platform-v6.db \
  --manifest backups/platform-v6-20261207.manifest.json \
  --force
```

恢复会重新校验源文件 digest/大小及数据库元数据，拒绝覆盖现有目标，除非提供 `--force`。副本先写入目标同目录临时文件并 `fsync`，打开后逐 Project 执行链/投影校验，再用 `rename` 发布；目标 `-wal`/`-shm` 在租约保护下清理，发布后再次逐 Project 验链。manifest、digest、schema 或任一 Project 链校验失败都必须 fail closed，不得修复历史后继续写。

状态：**v6 backup/restore automation 已实现**。N7 前仍必须完成实际备份、恢复和回滚演练，并把演练结果作为切换 gate；自动化实现本身不替代切换批准。

## 6. 健康检查与指标

console 提供两个不需要认证的运维端点，但它们不会被转发到 `/v1` 或 `/api`：

- `GET /healthz` 返回 `200 application/json` 和 `{"status":"ok"}`，只表示进程存活，不检查数据库、租约或 worker 状态。
- `GET /metrics` 返回 Prometheus 文本，包含按 surface/status class 的请求计数、进程 uptime 和 build info。

```bash
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/metrics
```

指标标签只包含固定的 surface 名（`v6`、`legacy`、`static`、`health`、`metrics`）和状态类（`1xx` 到 `5xx`），不记录 URL path、query、Authorization header 或 token。指标采集不改变 `/v1`、`/api` 的认证、状态码和错误体语义。

## 7. Reference worker、一键 Demo 与 Docker

### 7.1 Reference worker

`cmd/harness-worker` 是一次调用式外部 worker。stdin 必须是一行 `worker/contract.Task` JSON；stdout 只输出一行 `worker/contract.Result` JSON；解析、`ValidateFor`、payload/响应大小或超时失败都会写 stderr 并非零退出。

```bash
# 确定性演示 worker；输出 finding proposal，不声明 Project 完成
go run ./cmd/harness-worker --mode demo < task.json

# OpenAI-compatible chat completions
export HARNESS_WORKER_API_KEY="..."
go run ./cmd/harness-worker \
  --mode openai \
  --base-url https://api.openai.com \
  --model MODEL \
  < task.json
```

OpenAI 模式使用标准库 HTTP POST `/v1/chat/completions`，限制超时和响应体大小。模型 `content` 先按 `workercontract.Result` 严格解析并校验；失败时包装为 finding Fact proposal。`HARNESS_WORKER_API_KEY` 优先于 `--api-key`，API key 不进入日志或错误信息。完整 flag 表见 [examples/v6/README.md](../../../examples/v6/README.md)。

### 7.2 一键 Demo

```bash
bash examples/v6/demo.sh
HARNESS_DEMO_PORT=18080 bash examples/v6/demo.sh
```

脚本在临时目录构建三个二进制，`harnessctl init` 后启动 `harnessd --web ""`，等待 `/healthz`，创建 synthetic Project，执行若干 `dispatch --once` pass 直到产生 finding，再以 consumer 身份执行 `complete -> verify -> reopen -> export`。端口冲突会明确报错；`trap` 负责停止 server、清理数据库、token 和临时文件。脚本只依赖 Go 与 Python 3，不依赖 `jq`，也不发起真实目标网络访问。

### 7.3 Docker 打包

根目录 `Dockerfile` 是多阶段构建：Node 构建 `web/dist`，Go 以 `CGO_ENABLED=0` 构建 `harnessd`、`harnessctl`、`harness-tsec`、`harness-worker`，运行阶段包含 CA 证书并以 UID/GID `10001` 非 root 运行。

```bash
docker build -t red-harness-v6:local .

# 初始化持久 volume 中的 token；只打印角色摘要和下一步命令
docker volume create red-harness-v6-data
docker run --rm \
  -v red-harness-v6-data:/data \
  --entrypoint harnessctl \
  red-harness-v6:local \
  init --token-file /data/tokens.json --db /data/platform-v6.db --addr 0.0.0.0:8080

# 默认 CMD 使用 volume 中的数据库/token 与镜像内 web/dist
docker run --rm -p 8080:8080 \
  -v red-harness-v6-data:/data \
  red-harness-v6:local
```

使用 bind mount 时，宿主目录必须允许容器 UID `10001` 写入数据库与 lock 文件。`harnessctl`/`harness-worker` 可通过 `--entrypoint harnessctl` / `--entrypoint harness-worker` 从同一镜像运行。Docker 集成不是本仓库默认 CI 的一部分；未实际执行时不能声称镜像运行通过。

### 7.4 TSecBench 评测编排

`harness-tsec` 是独立的 TSecBench 编排入口。它只从环境变量读取
`BENCHMARK_BASE_URL` 与 `BENCHMARK_TOKEN`；token 只用于调用 TSec API，不会进入
命令输出、结果文件或 worker 环境。启动 worker 前会显式移除
`BENCHMARK_TOKEN`/`BENCHMARK_BASE_URL`，worker 仅通过 Red Harness v6 的 Fact/Intent
图接收挑战上下文。

前置条件：

- 已连接 TSecBench 授权的靶场 VPN；`--noproxy` 只影响目标 TCP/HTTP(S) 可达性探测。
- 已启动 `harnessd`，token 文件包含 `admin` 和 `worker` 两个角色。
- 只对当前 TSec 任务授权范围内的 `container_addr` 操作；target 授权不是网络 ACL。

先筛选并检查计划，不调用 `start`、不创建 Project：

```bash
export BENCHMARK_BASE_URL="https://benchmark.example.com"
export BENCHMARK_TOKEN="redacted"

harness-tsec --dry-run \
  --codes WEB-001,WEB-002 \
  --difficulty easy \
  --min-score 100 \
  --max-score 300 \
  --limit 10
```

执行一题或一批题（示例中的 `--once` 表示每个 Project 轮次只跑一个 dispatcher
pass；多 flag 题仍会按轮次创建新 Project，直到完成或预算耗尽）：

```bash
harness-tsec \
  --server http://127.0.0.1:8080 \
  --token-file tokens.json \
  --worker-command 'go run ./cmd/harness-worker --mode openai' \
  --worker-capability reason \
  --worker-capability pentest \
  --codes WEB-001 \
  --once \
  --worker-timeout 30m \
  --max-attempts 6 \
  --attempt-budget 30m \
  --concurrency 1 \
  --result-file tsec-results.json
```

`--concurrency` 上限为 3，并与 TSec 的实例上限同时校验。目标是先通过
`start` 获取地址，检查 TCP 或 HTTP(S) 可达性，再通过 v6 HTTP API 创建 Project，
运行 dispatcher/worker，读取 Facts，提取并提交 flag。TSec 的 `flag_count` 与 submit
响应中的 `correct_flag_count`/`total_flag_count` 决定题目是否完成：每个 challenge
保持同一个容器，逐轮创建新的 Project，并在每轮 goal/origin 中列出已接受的 flag，
要求 worker 寻找不同 flag、不要重复。候选 flag 在 challenge 内去重，已提交过的值不会
再次提交。`no_flag`、worker timeout 或候选被拒绝时只结束当前轮并按同一容器继续；
创建 Project、读取 Facts、提交 API、证据绑定等不可恢复错误或 close 失败才进入错误终态。

`--max-attempts` 是每 challenge 的最大 Project 轮数（默认 6），`--attempt-budget`
是每 challenge 从 start 开始计算的总时长（默认 30m）；`--worker-timeout` 仍是单轮
dispatcher/worker 等待上限，`--target-wait` 仍是启动后的可达性等待上限。达到全部 flag、
最大轮数、总预算或错误终态后，challenge 只 close 一次；达到轮数/预算但仍有部分 flag
时保留已得 flag 并记录相应错误分类。

失败结果只记录以下分类之一：`target_unreachable`、`no_flag`、`submit_rejected`、
`timeout`、`api_error`。`duplicate` 视为已接受的幂等结果；目标不可达、`invalid_state`
和 `task_not_found` 不会被误判为可继续轮次。结果文件包含 challenge code、已得 flag
列表（兼容字段 `flag`）、score、attempts、correct/total flag 计数、耗时、PID 和错误
分类；使用 `--redact-flags` 可脱敏 flag 字段。结果文件不包含 benchmark token。

`--hint` 默认关闭。启用后才会调用 TSec hint API，并把 hint 作为 v6 Hint 注入；
这会按题目配置扣减分数，必须由操作者显式承担。不要提交真实 token；示例中的
值只是占位符。

## 8. N7 切换前置条件与阻塞项

N7 不在 N6.1 范围内；不得在本切片执行旧 kernel 删除或默认入口切换。切换必须获得显式批准，并按 [migration.md](migration.md) 的 N7 runbook 演练备份、切换与回滚。

已知前置条件与阻塞项：

- 未提交的旧世界改动仍存在，包括 `internal/cli/`、`cmd/harness/`、`engine/kernel/` 和 `internal/drill/`；必须先由对应改动所有者完成或明确丢弃，不能由 N7 删除流程顺带覆盖。
- 删除旧 kernel/v4 bridge/旧 CLI 是破坏性、一次性边界；必须保留已验证备份、旧二进制和回滚窗口。
- 旧 Run 到 Project 的只读导入尚未实现。N7 前必须明确该能力是延期、取消还是作为切换前置；不能把旧 Run 自动解释为 v6 历史。
- 双世界期间迁移、token 文件、角色分离、TLS 部署和操作文档必须先稳定；worker 租约与 dispatcher 仍需独立验收。
- 任何切换前 gate 失败都必须停止；不得通过改 CI、跳过 `-race`、关闭校验或原地升级旧数据库完成切换。

## 9. 相关文档

- 目标架构与不变量：[architecture.md](architecture.md)
- 协议命令、角色和错误模型：[protocol.md](protocol.md)
- N0–N7 阶段、切换与回滚 runbook：[migration.md](migration.md)
