# Cyber Arena 本地 Agent 接入（attempt 级 solver API）

一次挑战 = 一个 attempt。平台提供两类凭据，作用域完全不同：

| 凭据 | 作用 | 用在哪 |
|---|---|---|
| PAT（`arena_pat_…`） | 管理面：列比赛、报名、开 attempt、拿隧道配置 | `https://cyber-arena.chaitin.cn/v1/...` |
| solver token（`st_…`） | attempt 内解题：题单、起环境、交 flag | 隧道内 `http://<attempt-addr>:8090/openapi/v1/...` |

管理面是公网可达的；solver API **只在隧道内**。这一条决定了下面所有配置的形状。

## 1. 取隧道路由

```bash
PAT=... AT=01a2564a-...   # attempt id
curl -s -H "Authorization: Bearer $PAT" \
  "https://cyber-arena.chaitin.cn/v1/attempts/$AT/access"
```

返回 `wireGuardConf`、`socks5Endpoint` + 用户名/密码、`environmentUrl`（即 solver API 的 base）。
`409 access_not_provisioned` 表示 attempt 级环境还没起：先
`POST /v1/attempts/$AT/environment/start`，再等状态从 `provisioning` 变 `running`。

## 2. 选接入方式

- **有 root / 能装 WireGuard**：导入 `wireGuardConf`，`AllowedIPs` 已限定 `10.201.0.0/16`，靶标直接可达。
- **没有 root（本机情形）**：用 SOCKS5。宿主机 curl 加 `--proxy socks5h://user:pass@81.69.167.54:51824` 即可。

但 harness 的 executor 跑在容器里，容器不会用 SOCKS5。需要一个 **HTTP→SOCKS5 桥**：

```yaml
# ~/.workbuddy/arena/mihomo.yaml
mixed-port: 7890
allow-lan: true
mode: rule
proxies:
  - {name: arena, type: socks5, server: 81.69.167.54, port: 51824, username: <attempt-id>, password: <pass>}
proxy-groups:
  - {name: PROXY, type: select, proxies: [arena]}
rules:
  - IP-CIDR,10.201.0.0/16,PROXY,no-resolve
  - MATCH,DIRECT
```

```bash
docker run -d --name arena-egress -p 7890:7890 \
  -v ~/.workbuddy/arena/mihomo.yaml:/root/.config/mihomo/config.yaml:ro \
  metacubex/mihomo:latest
```

**必须分流，不能全局。** 第一版用了 `mode: global`，容器的模型 API 调用也被塞进只通靶场的隧道，
reasoner 直接 `Connection error.`，Run 12 秒内 stagnation。`MATCH,DIRECT` 是这一节的重点。

验证两条路径都要通：

```bash
curl -s -o /dev/null -w '%{http_code}\n' -x http://127.0.0.1:7890 http://<target>/   # 隧道，期望非 000
curl -s -o /dev/null -w '%{http_code}\n' -x http://127.0.0.1:7890 https://api.github.com/  # 直连，期望 200
```

## 3. 用项目的 arena 适配器接入

solver API 的形状和 `examples/arena/tsecbench.yaml` 同构，所以接一个新平台只是写 YAML：

```yaml
apiVersion: arena/v1
kind: http
base:
  url: http://10.201.0.145:8090          # 每次 attempt 不同
  auth: {header: BENCHMARK_TOKEN, env: ARENA_SOLVER_TOKEN}   # 平台接受该头，省掉 Bearer 前缀
tasks:  {method: GET,  path: /openapi/v1/challenges, items: "$",
         fields: {id: unique_code, prompt: description, weight: points, done: is_completed, targets: container_addr}}
start:  {method: POST, path: /openapi/v1/challenges/start, params_in: query, id_param: unique_code, addresses: container_addr}
submit: {method: POST, path: /openapi/v1/challenges/submit, params_in: body,
         body: {unique_code: "{{id}}", flag: "{{submission}}"}, accepted: correct, value: awarded,
         confirm: [correct_flag_count, total_flag_count], progress: [correct_flag_count, total_flag_count]}
close:  {method: POST, path: /openapi/v1/challenges/close, params_in: query, id_param: unique_code}
budget: {run_seconds: 18000, task_seconds: 1800, concurrency: 3, extend_on_accept_seconds: 1800}
```

```bash
export ARENA_SOLVER_TOKEN=st_...
export HTTP_PROXY=http://127.0.0.1:7890 HTTPS_PROXY=$HTTP_PROXY
harness arena probe --config cyberarena.yaml            # 只读：10 tasks, ops=4, budget
harness arena conformance --config cyberarena.yaml --tasks 1 --allow-submit
```

`probe` 输出 `tasks: 10 (done 0)` 即声明与真实响应逐字段一致；`conformance` 会真的起靶场、
发一个必然错的 flag、再释放，用来证明 `start/submit/close` 三条路径都通。
`accepted=false code=` 就是正确结果——判错被正确解析成"未接受"，而不是当成错误。

## 4. 跑一道题

`run.yaml` 用 `examples/arena/run-all.py` 的模板改：`target.addresses` 填 `start` 返回的
`container_addr`，`env_from` 加 `HTTP_PROXY/HTTPS_PROXY/NO_PROXY`，verifier 指向
`examples/arena/submit-verifier.py`（读 `BENCHMARK_BASE_URL`/`BENCHMARK_TOKEN`/`ARENA_TASK_CODE`）。

```bash
export BENCHMARK_TOKEN="$ARENA_SOLVER_TOKEN"   # .env 里的旧值不会覆盖已导出的变量
harness run --config run-gomail.yaml --db ~/.workbuddy/arena/arena.db
```

## 5. 两个已经踩到的坑

1. **`workspace_root` 不是直接挂载**。实际挂载是
   `<workspace_root>/<run-id>/<session 名>` → `/workspace`，且 `run-id` 开跑才知道。
   预置附件要么等 Run 起来后再 `cp` 进 `<run-id>/planner` 与 `<run-id>/executor-1`，
   要么走题面附件 API 让 agent 自己取。
2. **reasoner 报告必须是严格 JSON**。`engine/report.go` 要求把**一个** JSON 对象写进
   `/workspace/report.json`；模型写散文或带前后缀时，内核报
   `parse reason report: invalid character '.' looking for beginning of object key string`，
   连续 3 次后 Run 直接 `stagnated`（`score=0`）。这是模型侧的格式遵从问题，不是平台或隧道问题——
   证据是同一 Run 里 `agent.event` 正常、token 消耗正常、唯独 `reason.rejected` 三次。
   换指令遵从更好的模型，或在 objective 里显式重复 report 协议。

## 6. 清理

```bash
curl -s -X POST -H "Authorization: Bearer $PAT" .../v1/attempts/$AT/environment/stop   # 释放环境槽（上限 3）
docker rm -f arena-egress                                                              # 桥不再需要时
```

`closeAttempt` 结束整个 attempt 且不可恢复；只释放某题环境用 `controlAttemptEnvironment`
（`action: close` + `challengeId`）。
