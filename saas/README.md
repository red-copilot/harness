# Red Harness 轻量 SaaS 控制台

这是 Red Harness 的可本地运行的轻量 SaaS 形态：FastAPI 控制面 + React/TypeScript 前端，把可审计的探索内核产品化为一个可观测、可操作、可审计的控制台。

仓库原有的 `red_harness/` 内核不被修改；`saas/` 是独立的组合根（composition root）。

## 架构

```text
saas/
  saas_api/                  FastAPI 控制面（独立进程）
    app.py                   路由、认证、SSE、静态 SPA、错误映射
    manager.py               单写者编排：唯一 Runner + V5Store 写租约 + 有界队列
    projections.py           只读投影：run/graph/board/events/logs/chain/report/path/review
    compose.py               preset + target + 安全 policy 覆盖 -> kernel Spec
    presets.py               服务端预设加载（执行配置只在这里）
    scripted.py              模型无关的脚本 planner/executor 运行时（本地 MVP）
    state.py                 sidecar：外部目标、run 索引、幂等、操作员审计
    seed.py                  首次启动的本地默认目标
    settings.py / errors.py / models.py
  presets/                   服务端作者化预设（YAML）
    scripted-smoke.yaml      本地闭环验证：无需 Docker、无需模型密钥
    pi-local.yaml            完整 Pi + Docker 运行时
    verify_scripted.py       scripted 预设的外部重放 verifier
  web/                       React 18 + TypeScript + Vite + TanStack Query
    src/app/                 壳层、hash 路由
    src/api/                 fetch 客户端、查询 hooks、SSE 客户端、类型
    src/features/            dashboard / runs / graph / board / evidence / timeline / report / wizard / targets / settings
    src/components/          通用 UI 与格式化
    src/design/              设计 tokens 与样式
  tests/                     FastAPI TestClient 行为测试（真实内核 + 真实 SQLite）
  requirements.txt           后端 API 运行时依赖
  run.sh                     一键构建前端并启动（API + SPA，默认 :8000）
```

### 信任边界与不变量

- **内核唯一写者**：所有 Run 创建、取消、恢复、hint 写入、队列调度都只经过 `kernel.Runner` / `Run`；API 从不直接调用 `V5Store.create/append/finalize`。
- **单写者租约**：FastAPI 进程启动时 `V5Store.open_writer` 持有 `<db>.lock`，同一数据库的第二个写者会被拒绝（`409 lease_held`）。
- **只读投影**：所有 GET 查询使用独立 `V5Store.open_reader` 快照事务；写连接只归 `RunManager` 所有。
- **请求不携带执行配置**：`StartRunRequest` 只包含 `preset_id`、`target_id`、任务描述与安全策略子集；Pydantic 模型 `extra="forbid"`，传入 image/command/mounts/network/env 等字段直接 `400 invalid_request`。
- **成功权威不变**：成功只来自探索图证明或外部 `Verifier`；UI 与 API 不把模型文本当作成功。
- **脱敏与证据**：文本证据先脱敏再哈希；二进制命中已知 secret 被拒绝；secret 只以名称出现在预设投影里。
- **写认证**：设置 `HARNESS_SAAS_TOKEN` 后所有写路由需要 `Authorization: Bearer <token>`；未设置时为本地模式（仅绑定 loopback 使用）。

### 运行模式

| 模式 | 预设 | 依赖 | 说明 |
|---|---|---|---|
| 本地闭环验证 | `scripted-smoke` | 无 Docker、无模型密钥 | 真实内核、scope 门禁、SQLite journal、外部重放 verifier；仅 planner/executor 会话为脚本，目标必须是 loopback 地址 |
| 真实探索 | `pi-local` | Docker + `OPENCODE_API_KEY` | 完整 Pi RPC + Docker 沙箱；成功来自探索图 `proves` 或配置的 verifier |

## 本地运行

要求：Python 3.11+、Node 18+（仅前端构建需要）。

```bash
# 1) 后端依赖（在仓库根目录）
python3 -m pip install -e .
python3 -m pip install -r saas/requirements.txt

# 2) 启动（如前端未构建，run.sh 会先 npm install && npm run build）
./saas/run.sh
# 打开 http://127.0.0.1:8000
```

也可以分开启动：

```bash
# 终端 A：API（:8000）
PYTHONPATH=saas:. python3 -m saas_api

# 终端 B：前端开发服务器（:5173，/api 代理到 :8000）
cd saas/web && npm install && npm run dev
```

启动后在控制台点击「新建行动」，选择目标 `scripted-local` 与预设 `scripted-smoke` 即可完成一次无需模型和 Docker 的闭环验证；运行结束后可查看图谱、板面、证据、时间线、链校验与 Markdown/JSON 报告。

### 环境变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `HARNESS_SAAS_HOST` | `127.0.0.1` | 绑定地址；本地模式不要暴露到非 loopback |
| `HARNESS_SAAS_PORT` | `8000` | 监听端口 |
| `HARNESS_SAAS_DB` | `.harness/saas/saas.db` | 规范 journal SQLite |
| `HARNESS_SAAS_STATE` | `.harness/saas/state.json` | sidecar 元数据（目标、run 索引、审计） |
| `HARNESS_SAAS_PRESETS` | `saas/presets` | 服务端预设目录 |
| `HARNESS_SAAS_WORKSPACES` | `.harness/saas/workspaces` | Run 工作区根目录 |
| `HARNESS_SAAS_WEB_DIST` | `saas/web/dist` | 前端构建产物 |
| `HARNESS_SAAS_MAX_SESSIONS` | `4` | Runner 会话上限（并发 Run 上限为 `//2`） |
| `HARNESS_SAAS_MAX_QUEUED` | `8` | 有界队列上限 |
| `HARNESS_SAAS_TOKEN` | 空 | 设置后写路由要求 Bearer token |
| `HARNESS_SAAS_CORS_ORIGINS` | 本地 5173/4173 | CORS 白名单（逗号分隔） |

## API 概览

所有响应 JSON（接口文档：`/api/docs`）。读取不需要认证，写入在配置 token 后需要 Bearer。

| Method | Path | 说明 |
|---|---|---|
| GET | `/api/health` | 状态、schema、库路径、租约、版本 |
| GET | `/api/session` | 主体、scopes、是否启用写认证 |
| GET | `/api/summary` | 仪表盘聚合统计 |
| GET | `/api/capacity` | 并发与队列容量 |
| GET | `/api/audit` | 操作员审计哈希链 |
| GET | `/api/presets` | 预设（只返回策略与 secret 名称） |
| GET/POST | `/api/targets` | 外部目标列表/新增 |
| PATCH/DELETE | `/api/targets/{id}` | 乐观并发（`If-Match: etag`）/ 引用保护 |
| GET/POST | `/api/runs` | 列表（过滤）/ 创建（幂等键，201） |
| GET | `/api/runs/{id}` | 详情 + verdict + 链状态 + manifest 摘要 |
| GET | `/api/runs/{id}/state\|graph\|board\|verdict\|provenance` | 运行投影 |
| GET | `/api/runs/{id}/events\|logs` | journal 记录 / session 日志（`after`/`limit`） |
| GET | `/api/runs/{id}/artifacts` | 证据元数据 |
| GET | `/api/runs/{id}/artifacts/{artifact_id}/content` | 证据字节，SHA-256 校验，安全响应头 |
| GET | `/api/runs/{id}/chain\|review\|explain\|path` | 链校验、审计、失败分类、证明路径 |
| GET | `/api/runs/{id}/report?format=md\|json` | 导出报告 |
| GET | `/api/runs/{id}/stream` | SSE：`state`/`record`/`done`/`error`，支持 `Last-Event-ID` |
| POST | `/api/runs/{id}/cancel` | 取消活跃或排队 Run |
| POST | `/api/runs/{id}/resume` | 按持久化 manifest 恢复非终态 Run |
| POST | `/api/runs/{id}/hint` | 写 preset 声明的 `hint_file`（下一次 planner 轮次进入上下文） |

错误信封统一为 `{"error": "...", "code": "..."}`，常见 code：`invalid_request`、`unauthorized`、`forbidden`、`not_found`、`conflict` 系列（`idempotency_conflict`、`etag_mismatch`、`target_referenced`、`run_not_live`、`resume_refused`）、`capacity_exhausted`（503 + `Retry-After`）、`store_unavailable`、`chain_invalid`。

### 幂等与队列

- `idempotency_key` 持久化在 sidecar；重复请求返回同一 `run_id`，body 不同返回 `409 idempotency_conflict`。
- 并发 Run 上限为 `max_sessions // 2`；超出后进入有界队列（`phase: "queued"`），队列满返回 `503 capacity_exhausted`。
- 排队 Run 在 journal 创建前没有 SQLite 行，UI 会明确区分「排队中」与「已创建」。
- 进程重启时恢复未完成的队列；对数据库中遗留的非终态 Run 以 `interrupted` 收尾（`recovery_guard=lambda _: True`）。

## 测试与检查

```bash
# 后端测试（真实 FastAPI + 真实内核 + 真实 SQLite）
cd saas && PYTHONPATH=.:.. python3 -m pytest tests -q

# 前端类型检查、单测、生产构建
cd saas/web
npm run typecheck
npm run test
npm run build

# 既有核心测试保持不变
cd /root/harness && PYTHONPATH=. python3 -m pytest tests -q
```

## 当前边界（MVP）

- 单进程控制面；不支持多实例或独立 worker 进程。
- 写认证为单一共享 Bearer token，不含用户体系、角色或 CSRF cookie 会话；需要时再演进。
- 预设由服务端文件作者化，不提供 Web 执行配置编辑器；请求永远不能携带镜像、命令、挂载、网络或 env 值。
- `scripted-smoke` 仅用于本地验证控制面与内核闭环，不代表任何解题能力；`pi-local` 需要真实的 Docker daemon 与模型凭据，未在无这些依赖的环境中声称端到端通过。
- 新 Run 的 `idempotency_key` 仅在 Run 创建/入队成功后持久化；若进程在创建过程中崩溃，需要重新提交。
- 不对目标网络做 ACL；目标地址是操作员授权声明，调用方负责 egress 隔离。

## 已知边界补充

- 当前写路径的 `idempotency_key` 在 launch 成功后持久化；并发重复请求通过进程内 reservation 合并，但极短的失败窗口仍需业务侧重试。
- `scripted-smoke` 需要目标地址为 loopback（`127.0.0.1` / `::1`）且带端口；非 loopback 目标会在创建 Run 前被 `400 invalid_request` 拒绝。
- 浏览器端写令牌保存在 `localStorage`，仅适用于本地可信浏览器；生产部署应改用短时会话与 HTTPS 反代。
- 前端未引入组件库/图库，图形交互为确定性 SVG；>1000 节点会由后端截断并标注。
