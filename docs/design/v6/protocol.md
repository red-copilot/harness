# Red Harness v6 协议契约

> **状态：v6 协议契约。** 本文是 [architecture.md](architecture.md) 的协议层展开；N1–N4 的 server/store/dispatcher/worker 已按本文实现，N5 console 仅转发 `/v1`。协议是第一性产物：server、dispatcher、worker 与 console 都以它为准，而不是以某个 Go 结构体为准。

## 1. 约定

- 传输：HTTP/JSON，前缀 `/v1`；事件流用 SSE。
- 所有写命令都是幂等命令：请求体必须带 `command_id`（调用方生成，建议 UUID）。
- 可选 `expected_revision`：携带时做乐观并发控制，不匹配返回 `409 stale_revision`。
- 执行顺序：**先去重、再校验、再写事务**。重复 `command_id` 直接返回首次结果，不重新校验。
- 时间：server 时间为准；客户端时间只作展示。
- 大小：description、payload、证据引用都有上限，由 pack 与 server 配置声明；超限 fail-closed。
- 版本：`/v1` 内只做向后兼容的增量；破坏性变更升 `/v2`。事件带 `schema_version`。

## 2. 认证与角色

部署层 bearer token；server 不建模租户。

| 角色 | 权限 |
|---|---|
| `read` | 读取 project、graph、facts、intents、hints、events、export |
| `worker` | `intents.claim/heartbeat/release/conclude`、`workers.register`、读 |
| `consumer` | `projects.complete/reopen`、`facts.create`、`hints.create`、读 |
| `admin` | 除 worker 租约外的全部命令：`projects.complete/reopen/stop/resume/stagnate`、`facts/hints`、`intents.reap`、`verify/export/snapshot`；不能 claim/heartbeat/release/conclude/register worker |

约束：worker 不能 `complete/reopen`；consumer 不能 claim；admin 不是“隐式 worker”，租约命令（claim/heartbeat/release/conclude/register）只能由 worker 角色执行。角色分离是 P4/P8 的执行点。

## 3. 错误模型

```json
{ "error": { "code": "stale_fence", "message": "...", "retryable": false, "current_revision": 42 } }
```

| code | 含义 |
|---|---|
| `invalid_argument` | 形状、大小、schema 校验失败 |
| `forbidden` | 角色不足或 project 作用域不符 |
| `not_found` | project/fact/intent/worker 不存在 |
| `conflict` | 状态不允许该操作（如对 concluded Intent 再 claim） |
| `stale_fence` | `(worker, lease_token, fence)` 不匹配或已过期 |
| `stale_revision` | `expected_revision` 不匹配 |
| `idempotent_replay` | 重复 `command_id`；响应带 `replayed: true` |
| `chain_invalid` | 链校验失败，project 进入只读 |
| `internal` | 未分类失败；不暴露内部细节 |

所有失败都不得产生 `completed` 状态或成功投影。

## 4. 读接口

| 方法 | 路径 | 返回 |
|---|---|---|
| GET | `/v1/packs` | 已注册 domain pack 目录（按 `id`/`version` 排序） |
| GET | `/v1/projects` | Project 列表（分页） |
| GET | `/v1/projects/{id}` | Project 投影 + revision |
| GET | `/v1/projects/{id}/graph` | 图投影（yaml/json） |
| GET | `/v1/projects/{id}/facts` | 事实列表 |
| GET | `/v1/projects/{id}/intents` | Intent 列表（含状态、fence、claim 摘要） |
| GET | `/v1/projects/{id}/hints` | Hint 列表 |
| GET | `/v1/projects/{id}/events?after=seq` | 事件页（游标） |
| GET | `/v1/projects/{id}/events/stream` | SSE 事件流 |
| GET | `/v1/projects/{id}/export?format=yaml\|json\|timeline` | 导出 |
| GET | `/v1/projects/{id}/snapshot` | 可离线回放的快照（manifest + 事件区间 + digest） |
| GET | `/v1/projects/{id}/verify` | 链与投影校验结果 |

读接口不需要写租约；可以在只读连接上服务。图与导出必须从投影/事件计算，不能返回未提交的中间态。

`GET /v1/packs` 返回本轮进程静态注册的 pack 本体，供创建 Project 的客户端选择：

```json
{
  "packs": [
    {
      "id": "pentest",
      "version": "1",
      "actions": [
        { "name": "explore", "required_capabilities": ["pentest"] }
      ]
    }
  ]
}
```

- `packs[]` 按 `id`、`version` 字典序稳定排序；`actions` 保持 pack 声明顺序。
- `required_capabilities` 始终是数组，没有能力要求时返回 `[]`。
- 所有已认证角色都可读取；未注入 pack lister 的嵌入式 server 返回 `{"packs":[]}`，不虚构 pack。
- 该端点只暴露编译期注册的静态目录，不提供安装、切换或运行时替换 pack 的写路径。

## 5. 写命令

所有写命令返回：

```json
{ "project_id": "...", "event_seq": 17, "revision": 9, "replayed": false }
```

### 5.1 Project

| 命令 | 请求要点 | 说明 |
|---|---|---|
| `projects.create` | `origin{description}`、`goal{description}`、`target{...}`、`pack{id,version}` | 创建 Project 与 genesis 事件；pack 版本固定 |
| `projects.stop` | `reason` | 追加 `project.stopped`，递增所有未结论 claim 的 fence |
| `projects.resume` | `reason` | 仅 `stopped → active`；再次递增未结论 claim 的 fence |
| `projects.complete` | `cited_facts[]`、`reason` | 仅 `consumer`；goal rule 校验；创建 complete Intent |
| `projects.reopen` | `feedback{description,evidence_refs?}`、`reason` | 仅 `consumer`/`admin`；追加 feedback Fact 与 correction Intent |
| `projects.stagnate` | `reason` | 仅 `admin`；记录 `project.stagnated` 与 reason Intent，不改变状态、不转成成功 |

### 5.2 Fact 与 Hint

| 命令 | 请求要点 | 说明 |
|---|---|---|
| `facts.create` | `kind`、`description`、`payload?`、`evidence_refs[]?` | Fact 不可变；`kind` 由 pack Ontology 校验 |
| `hints.create` | `body` | 图外输入；所有 Project 状态都可追加，永不改变状态 |

### 5.3 Intent 与租约

| 命令 | 请求要点 | 说明 |
|---|---|---|
| `intents.create` | `from[]`、`kind`、`action`、`payload`、`priority?` | `from` 必须是同 Project 已存在 Fact |
| `intents.claim` | `intent_id`、`worker_id`、`ttl_seconds` | 原子占用；返回 `fence`、`lease_token`、`expires_at` |
| `intents.heartbeat` | `intent_id`、`worker_id`、`lease_token`、`fence`、`ttl_seconds` | 续约；fence 不符返回 `stale_fence` |
| `intents.release` | `intent_id`、`target=open\|released`、`reason`；`target=open` 时还需 `worker_id`、`lease_token`、`fence` | `open` 表示 requeue（可再次认领）；`released` 表示 abandon（终止，需 reason） |
| `intents.conclude` | `intent_id`、`worker_id`、`lease_token`、`fence`、`facts[]`、`reason` | 追加结论 Fact 并置 `concluded`；fence 不符拒绝 |
| `intents.reap` | `project_id`、`reason` | 回收所有过期 claim；server 也会惰性回收 |

`intents.create` 的 `from[]` 只接受 Fact ID。只有 `projects.reopen` 内部创建的 `kind=correction` Intent 可以在 `from` 中引用 completion Intent；该 typed reference 不通过公开的 `intents.create` 暴露。

租约细节：

- `fence` 每个 Intent 单调递增；claim、stop、resume、reap 都可能递增。
- `lease_token` 是一次 claim 的随机凭证，不能跨 claim 复用。
- server 以自身时钟判断过期；客户端时钟不参与正确性。
- heartbeat/conclude 的 fence 校验与写事件在同一个事务里完成，避免 TOCTOU。

### 5.4 Worker

| 命令 | 请求要点 | 说明 |
|---|---|---|
| `workers.register` | `worker_id?`、`kind`、`capabilities[]`、`project_id?` | 全局注册；带 `project_id` 时额外追加 per-project `worker.registered` 事件 |

### 5.5 校验与导出

| 命令 | 请求要点 | 说明 |
|---|---|---|
| `verify` | `project_id` | 走 per-project 链并比对投影；失败返回 `chain_invalid` |
| `export` | `format` | 只读导出 |
| `snapshot` | — | manifest + 事件区间 + digest，供离线回放 |

## 6. 事件

事件是审计真相；投影可重建。事件类型至少包括：

```text
project.created
project.completed
project.reopened
project.stopped
project.resumed
project.stagnated
fact.created
intent.created
intent.claimed
intent.released
intent.concluded
intent.superseded
hint.created
worker.registered
```

事件信封：

```json
{
  "project_id": "p-...",
  "seq": 17,
  "type": "intent.concluded",
  "schema_version": 1,
  "at": "2026-12-06T12:00:00Z",
  "command_id": "c-...",
  "actor": "worker-3",
  "payload": { "...": "..." },
  "prev_hash": "sha256:...",
  "hash": "sha256:..."
}
```

- `seq` 在每个 Project 内连续；`prev_hash` 指向前一事件；genesis 的 `prev_hash` 为 pack digest 或固定零值。
- `project.completed` 必须携带 `completion_intent` 与 `cited_facts`。
- `project.reopened` 必须携带 `feedback_fact`、`superseded_completion_intent` 与 `correction_intent`。
- 事件 payload 只做向后兼容的增量；新增字段必须有默认语义。

## 7. 幂等与并发

- `command_id` 在 Project 内唯一；`projects.create` 在 server 内唯一。重复命令返回首次结果并带 `replayed: true`。
- 去重发生在校验之前；因此重放不会因为状态变化而失败。
- 写事务串行化到单个 Project 命令执行器；跨 Project 可并行，但共用同一 SQLite 写者租约。
- `expected_revision` 用于调用方需要“基于某版本决策”的场景；普通追加可以不携带。
- 冲突响应必须包含当前 `revision`，便于调用方重读后重试。

## 8. 完成与纠错的协议视图

```text
consumer -> projects.complete { cited_facts: [f1, f2] }
server   -> validate role, facts exist, goal rule accepts
         -> append complete Intent (from=[f1,f2] -> goal)
         -> append project.completed { completion_intent, cited_facts }
         -> status = completed
```

```text
consumer -> projects.reopen { feedback: {description} }
server   -> append external_feedback Fact
         -> append correction Intent (kind=correction; typed from may include
            feedback_fact and completion_intent; never exposed via intents.create)
         -> append project.reopened { feedback_fact, superseded_completion_intent, correction_intent }
         -> completion_intent.state = superseded; status = active; reopen_count += 1
```

旧 completion 事件与 Intent payload 不改；`superseded` 是投影关系，由 `project.reopened` 驱动。

## 9. 一致性要求

任何 server/store 实现必须通过同一套 conformance：

1. 幂等重放：同一 `command_id` 只产生一个事件。
2. fence：旧 fence 的 heartbeat/conclude 返回 `stale_fence`，不写事件。
3. stop：在飞 claim 全部失效；旧 worker 不能提交。
4. complete：非 consumer 被拒；引用不存在被拒；goal rule 拒绝则不写。
5. reopen：旧 completion 变 `superseded`；历史事件字节不变；状态回 `active`。
6. 链：篡改/缺失任一事件都能被 `verify` 发现；重放投影 digest 一致。
7. 重建：从空投影 replay 与在线投影一致。
8. 崩溃：进程在任意事务边界被杀死后，重启不产生半事件或丢失已提交事件。

## 10. 待定

- worker 与 dispatcher 之间的传输：首版 JSONL stdin/stdout；HTTP 作为可选扩展。
- SSE 断线重连的游标语义：建议复用 `after=seq`。
- 多 dispatcher 的协调：协议租约已足够安全，但调度公平性需要单独设计。
- 证据 blob 的上传接口：首版可由 dispatcher 在本地归档并把引用写入 Fact；跨主机需要单独的对象存储契约。
