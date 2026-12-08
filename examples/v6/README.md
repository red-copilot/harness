# Red Harness v6 一键演示

`examples/v6/demo.sh` 演示当前 v6 产品闭环：

```text
build -> init -> harnessd -> project create -> dispatch
      -> finding fact -> consumer complete -> verify -> consumer reopen -> export
```

脚本在临时目录中构建并运行全部二进制，使用随机回环端口；退出时停止 `harnessd` 并删除临时 token、数据库、日志与导出文件。重复运行不会复用旧状态。

## 快速开始

依赖：

- Go 1.24+
- Python 3（脚本用它分配端口、等待 `/healthz` 并解析 JSON，不依赖 `jq`）

`make build`/Docker 镜像构建另需 Node.js 20+ 与 npm。

```bash
make demo
# 等价于：
bash examples/v6/demo.sh
```

根目录 `make build` 会构建 `web/dist` 和 `dist/bin/{harnessd,harnessctl,harness-tsec,harness-worker}`；`make docker` 构建包含四个二进制和 `web/dist` 的 run image。它们不会覆盖根目录已有的未提交 `harness` 二进制。

指定端口：

```bash
HARNESS_DEMO_PORT=18080 bash examples/v6/demo.sh
```

如果端口已被占用，脚本会打印明确的启动失败信息以及受限长度的 `harnessd` 日志，并以非零状态退出。

## Generic pack 示例

`pentest@1` 仍是 `project create` 的默认 pack。控制台创建页会从认证只读端点 `GET /v1/packs` 加载已注册 pack，以下拉框显示 `id@version` 与 actions；目录不可用时回退为显式手填并提示。CLI 创建通用搜索 Project 时显式选择 `generic@1`，并在 dispatch 时给 worker 绑定 `reason` 与 `search` capability：

```bash
harnessctl --server http://127.0.0.1:8080 --token-file tokens.json project create \
  --origin "authorized local corpus" \
  --goal "find a citable answer" \
  --target-id corpus-1 \
  --target-description "authorized generic search target" \
  --pack-id generic \
  --pack-version 1

harnessctl --server http://127.0.0.1:8080 --token-file tokens.json dispatch \
  --worker-command 'go run ./cmd/harness-worker' \
  --worker-capability reason \
  --worker-capability search \
  --once
```

用 `project facts --project PROJECT_ID` 取得 worker 产生的 finding，再以 consumer 身份执行 `project complete --cited-fact FINDING_ID ...`。generic goal rule 只要求至少引用一个本 Project 的 finding 或 negative Fact，不强制证据引用；若 evidence refs 非空，则只检查非空和去重。也可以直接复用 `examples/v6/demo.sh` 的流程，只把创建参数替换为 `--pack-id generic --pack-version 1`。

预期输出类似：

```text
==> Building harnessd, harnessctl, and harness-worker
==> Initializing tokens and starting harnessd on 127.0.0.1:43127
    healthz: http://127.0.0.1:43127/healthz
==> Creating pentest project
    project: p-...
==> Dispatch pass 1
    finding: f-...
==> Completing project as consumer
==> Verifying immutable event chain
    verified revision ... at sha256:...
==> Reopening project as consumer
==> Exporting project
    status=active reopen_count=1 facts=... events_head=...
==> Demo complete: finding persisted, completion verified, reopen preserved history, export succeeded
```

## Demo 做了什么

1. 从 init 生成的 token 文件中拆分出 admin、consumer 与 admin+planner+worker 权限文件，确保 `complete`/`reopen` 以 consumer 身份执行，`intents.propose` 以 planner 身份执行，dispatch 仍由 admin 写图和 worker 租约组成。
2. 启动禁用静态资源的 `harnessd --web ""`，等待 `/healthz`。
3. 创建 synthetic pentest Project。目标只是声明，脚本不会发起真实网络访问。
4. 反复执行 `harnessctl dispatch --once`：bootstrap 轮返回 `plan` Fact 与一条 `explore` 提案，dispatcher 以 planner 身份提交 `intents.propose`，下一轮 claim 该 explore 并产出 `finding`。脚本直到 `project facts` 中出现 `finding` 才继续，最多 12 轮。
5. 将 finding 作为 cited Fact 执行 consumer `complete`，随后 `verify` 链与投影。
6. 执行 consumer `reopen`，保留旧 completion 并追加 correction Intent。
7. 以 JSON 导出最终 Project，并打印状态、reopen 次数、Fact 数量与事件链头。

失败时脚本会立即退出；`trap` 保证进程与临时目录被清理。

## TSecBench 评测 runner

`cmd/harness-tsec` 把 TSec challenge 生命周期接入 v6 Project、dispatcher 和 worker，
不依赖 `/tmp` 脚本。先做无写入筛选：

```bash
export BENCHMARK_BASE_URL="https://benchmark.example.com"
export BENCHMARK_TOKEN="replace-with-task-token"

harness-tsec --dry-run --difficulty easy --min-score 100 --limit 5
```

确认授权范围后运行：

```bash
harness-tsec \
  --server http://127.0.0.1:8080 \
  --token-file tokens.json \
  --worker-command 'go run ./cmd/harness-worker --mode openai' \
  --codes WEB-001 \
  --once \
  --concurrency 1 \
  --worker-timeout 30m \
  --max-attempts 6 \
  --attempt-budget 30m \
  --result-file tsec-results.json
```

`--worker-command` 是可执行的 quoted argv，不经过 shell 展开。默认把 worker 能力绑定为
`reason,pentest`；generic pack 使用 `reason,search`。`--concurrency` 最多为 3，且与
TSec 同时最多 3 个实例的限制一致。目标地址会先做 TCP/HTTP(S) 可达性检查；
`--noproxy` 让 HTTP 探测绕过 `HTTP_PROXY`/`HTTPS_PROXY`。

多 flag 题会保持同一 challenge 容器打开，每个 Project 轮次重新创建 goal/origin，
其中列出已经接受的 flag 并要求寻找不同 flag。`--max-attempts` 控制每 challenge
最大轮数（默认 6），`--attempt-budget` 控制每 challenge 总时长（默认 30m）；
`--worker-timeout` 是单轮 worker/dispatch 上限。每轮候选会去重，`no_flag`、timeout
或拒绝的候选不会关闭并重开容器；全部 flag、最大轮数、预算或错误终态后只 close 一次。
`--once` 表示每个 Project 轮次只跑一个 dispatcher pass，不会把多 flag 题限制为一轮。

安全边界：`BENCHMARK_TOKEN` 只由 `harness-tsec` 用于 TSec API；worker 环境会移除
`BENCHMARK_TOKEN` 和 `BENCHMARK_BASE_URL`，结果文件不包含 token。`--hint` 默认关闭，
打开会调用会扣分的 hint API。runner 的失败分类为 `target_unreachable`、`no_flag`、
`submit_rejected`、`timeout`、`api_error`。结果文件保存 challenge code、已得 flag
列表（可用 `--redact-flags` 脱敏）、score、attempts、correct/total flag 计数、耗时、
PID 和错误分类；达到轮数或预算时也保留部分 flag。不要把真实 token 写入配置、脚本、
提交或文档。

## 参考 worker

`cmd/harness-worker` 是一个一次调用、一次 JSONL 响应的外部 worker：

```bash
go run ./cmd/harness-worker --mode demo < task.json
```

输入是严格的一行 `worker/contract.Task` JSON，输出是严格的一行 `worker/contract.Result` JSON。未知字段、多行/多 JSON、字段校验失败、payload 超限、响应超限都会写 stderr 并非零退出；stdout 不会混入日志。

### `--mode demo`

确定性模式。对任意合法任务返回至少一个 `finding` Fact proposal：

- `description` 包含 `task_id`、`action` 和 `prompt`
- `evidence_refs` 为 `artifact:sha256:<prompt SHA-256>`
- `payload` 在任务限制允许时包含 `mode`、`action`、`task_id`
- 不发送 `goal_candidate`；是否完成仍由 consumer 判断

### `--mode openai`

通过标准库 HTTP 调用 OpenAI-compatible `POST /v1/chat/completions`：

```bash
export HARNESS_WORKER_API_KEY="..."
export HARNESS_WORKER_BASE_URL="https://api.openai.com"
export HARNESS_WORKER_MODEL="your-model"

go run ./cmd/harness-worker --mode openai < task.json
```

参数与环境变量：

| flag | 环境变量 | 说明 |
|---|---|---|
| `--mode` | - | `demo`（默认）或 `openai` |
| `--base-url` | `HARNESS_WORKER_BASE_URL` | OpenAI-compatible base URL，默认 `https://api.openai.com` |
| `--model` | `HARNESS_WORKER_MODEL` | chat completions model；openai 模式必填 |
| `--api-key` | `HARNESS_WORKER_API_KEY` | bearer token；环境变量优先于 flag |
| `--timeout` | `HARNESS_WORKER_TIMEOUT` | HTTP 超时，Go duration，默认 `60s`；同时受任务 `limits.timeout_seconds` 上限约束 |
| `--system` | `HARNESS_WORKER_SYSTEM` | 覆盖 system message |

API key 不会写入 stdout、stderr、日志或错误信息。HTTP 响应体有大小上限；provider 错误只报告状态码，不转发可能包含敏感内容的响应体。

模型 `content` 首先按 `workercontract.Result` 严格解析并执行 `ValidateFor`。解析或校验失败时，worker 将文本包装成一个 `finding` Fact proposal，使用内容 SHA-256 作为 evidence reference；它不会把模型文本解释为完成权威。
