# 工作台控制面 API

> **状态：核心切片已实现。** 默认 `serve` 只暴露只读端点；写端点仅在显式 `--control`、认证和数据库租约下存在。所有响应类型以 Go JSON 标签为准。

## 1. 通用约定

- 基础路径 `/api`。
- 请求/响应 `application/json; charset=utf-8`；写请求必须 `application/json`，解码使用 `DisallowUnknownFields`，请求体上限 64 KiB。
- 时间使用 RFC 3339 UTC；ID 与哈希使用字符串。
- 分页：列表端点保持 JSON 数组响应（兼容既有客户端），通过 `X-Next-Cursor`、`X-Has-More` 头暴露分页；下一请求把游标放回 `cursor`（runs）或 `after`（events/logs）。未来的控制面端点若需要，可使用 `Paged<T>` 信封。
- 错误信封（Phase 1 兼容形态）：

```json
{"error":"human readable message","code":"capacity_exhausted"}
```

  控制面（Phase 3）可扩展 `request_id`/`retry_after`，但不改变 `error` 字符串字段。

错误码：`unauthorized`、`forbidden`、`csrf_failed`、`invalid_request`、`not_found`、`conflict`、`capacity_exhausted`、`rate_limited`、`lease_held`、`run_not_live`、`artifact_corrupt`、`chain_invalid`、`internal`。限流响应同时带 `Retry-After`。

- 认证：cookie 会话或 `Authorization: Bearer <token>`。SSE 使用 cookie（EventSource）或 fetch streaming；**不接受查询串 token**。

## 2. 只读端点

| Method | Path | 说明 |
|---|---|---|
| GET | `/api/health` | `{status,version,mode,schema,db,lease:{held,pid,host,started},time}` |
| GET | `/api/runs?limit&cursor&phase&outcome&target_id&q` | `Paged<RunSummary>` |
| GET | `/api/runs/{id}` | `RunSummary` |
| GET | `/api/runs/{id}/state` | `core.State`，不重建 board |
| GET | `/api/runs/{id}/graph?max_nodes=500` | `{run_id,revision,nodes,edges,goals_met,goals_total,truncated}` |
| GET | `/api/runs/{id}/board` | `core.Board` |
| GET | `/api/runs/{id}/events?after&limit` | `Paged<RecordView>` |
| GET | `/api/runs/{id}/logs?after&limit&stream` | `Paged<LogRecord>` |
| GET | `/api/runs/{id}/verdict` | `Verdict` 或 `null` |
| GET | `/api/runs/{id}/provenance` | `{authority,verdict,proofs:[{goal_id,evidence_id,claim_id,artifact_sha}],chain}` |
| GET | `/api/runs/{id}/artifacts` | artifact 元数据列表 |
| GET | `/api/runs/{id}/artifacts/{artifact_id}` | 单个 artifact 元数据 |
| GET | `/api/runs/{id}/artifacts/{artifact_id}/content?inline=0` | 原始字节 |
| GET | `/api/runs/{id}/chain` | `ChainStatus` |
| GET | `/api/runs/{id}/report?format=md\|json` | 报告（`download=1` 附件） |
| GET | `/api/targets` | 服务端 + 外部目标 |
| GET | `/api/presets` | 预设（secret 仅名称） |
| GET | `/api/audit?after&limit&actor&action` | 全局操作员审计 |
| GET | `/api/runs/{id}/audit?after&limit` | 该 Run 的操作员动作 |

`RunSummary` 在现有字段上扩展：`revision`、`head_seq`、`artifacts`、`findings`、`duration_ms`、`live`。

### 2.1 分页

- `/api/runs`：keyset，基于 `(created_at DESC, id)`；cursor 是 base64url JSON `{created_at,id}`；malformed cursor → `400 invalid_request`。支持 `phase`、`outcome`、`target_id`、`q` 过滤。
- events/logs：沿用 `after` 序号；新增 `limit`（默认 500，最大 2000）；`X-Has-More` 与 `X-Next-Cursor` 标识下一页。
- graph：`max_nodes` 默认 500，服务端上限 2000，超出置 `truncated=true` 并裁掉端点缺失的边；响应含 `goals_total`。

### 2.2 Artifact 下载安全

- 以 `artifact_id` 定位（来自 `ListArtifacts(runID)`），**从不**用 `name` 或调用方提供的 SHA 拼接路径。
- 校验 artifact 属于该 Run；artifact ID 必须是 64 位 hex。
- 写出响应前重算 SHA-256；不匹配 → `409 artifact_corrupt` 并审计。
- 响应头：`Content-Type`（白名单）、`Content-Disposition`（默认 attachment，`inline=1` 且媒体类型安全时 inline）、`X-Content-SHA256`、`ETag: "sha256-..."`、`X-Content-Type-Options: nosniff`、`Content-Security-Policy: sandbox`、`Cache-Control: private, no-store`。
- 强制 `EvidencePolicy.MaxArtifactBytes`。

### 2.3 链校验

```json
{"run_id":"...","ok":true,"head_seq":42,"head_hash":"...","manifest_digest":"...",
 "records":42,"verified_at":"...","error":""}
```

校验失败返回 200 + `ok:false` + `error`，便于 UI 渲染；只有内部错误才 5xx。校验有超时与记录数上限，不修改状态。

## 3. SSE `/api/runs/{id}/stream?after=`

- `Content-Type: text/event-stream; charset=utf-8`；`Cache-Control: no-cache, no-transform`；`X-Accel-Buffering: no`；每事件后 flush。
- 连接建立先发 `state` 快照，再回放 `after`/`Last-Event-ID` 之后的 journal 记录与日志。
- 实时阶段：store 轮询为真相（500ms 兜底），进程内活跃 Run 的事件只作为唤醒信号——`Run.Events()` 是有损缓冲，不能作为唯一来源。
- 事件类型：`record`、`state`、`log`、`audit`、`reset`、`done`。
- `id:` 为 journal 序号；落后时发 `reset {after:N}` 并让客户端重新拉取。
- 每连接有界写队列（256）；溢出 → `reset` 后断开；每会话并发流上限 8。
- 15 秒 `: keepalive`。
- **必须**在 handler 内用 `http.NewResponseController(w).SetWriteDeadline(time.Time{})` 清除写 deadline，否则 `http.Server.WriteTimeout=60s` 会杀死长连接。
- 非成功终态也要发 `done`，客户端据此停止重连。

## 4. 写端点（仅 `--control`）

| Method | Path | Body | 语义 |
|---|---|---|---|
| POST | `/api/session` | `{token}` | 设置 HttpOnly 会话 cookie + 可读 CSRF cookie；返回 `{actor,role,scopes,csrf_token,expires_at}` |
| DELETE | `/api/session` | — | 清除 cookie |
| GET | `/api/session` | — | 当前主体 |
| POST | `/api/runs` | `{preset_id,target_id,task:{id?,objective},policy?:{...},idempotency_key?}` | 201 `{run_id,phase,stream_url}`；队列满 503 |
| POST | `/api/runs/{id}/cancel` | `{reason?}` | 202；非本进程所有 → 409 `run_not_live` |
| POST | `/api/runs/{id}/resume` | `{preset_id?}` | 202；绑定不匹配 → 409 |
| POST | `/api/runs/{id}/hint` | `{text}` | 202；只写预设声明的 workspace 相对 hint 文件 |
| POST | `/api/runs/{id}/interrupt` | `{reason}` | admin；仅在无活跃 runner 时 |
| POST | `/api/targets` | `{id,name,addresses,notes}` | 201；仅 external |
| PATCH | `/api/targets/{id}` | 子集 + `If-Match` | 乐观并发 |
| DELETE | `/api/targets/{id}` | — | 被 Run 引用 → 409 |

写端点规则：

- `POST /api/runs` 的策略覆盖只接受安全子集：`max_total_intents`、`max_attempts_per_intent`、`max_concurrent_attempts`、`max_wall_time_per_attempt`、`budget.wall_time`。合并预设后必须通过 `core.NormalizeRunPolicy` + `core.ValidateRunPolicy`。
- 绝不接受 image/command/mount/cap/network/env 值/verifier 路径。
- 幂等键保存在 sidecar run-index；重复返回既有 Run。
- 所有写操作记录 actor、request_id、remote_addr、结果。

## 5. CORS 与安全头

- 显式 origin 白名单，支持 credentials，绝不 `*`。
- 允许方法：`GET, POST, PATCH, DELETE, OPTIONS`。
- 允许头：`Content-Type, Authorization, X-CSRF-Token, Last-Event-ID, Idempotency-Key, If-Match`。
- 暴露头：`X-Next-Cursor, X-Content-SHA256, ETag, Retry-After`。
- TLS 启用时附加 `Strict-Transport-Security`。

## 6. 兼容性

Phase 1–2 只新增只读端点与可选字段，不改变既有响应语义；只读服务器对非 GET 仍返回 405 `read-only API`。Phase 3 起，写端点只在 `--control` 下注册；只读模式的行为保持不变。
