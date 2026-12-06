# 工作台实施路线图

> **状态：Phase 0–4 与 Phase 5 的审计/备份/证据核心已实现；HTML 报告、压测与 Phase 6 加固项保留为后续工作。** 每个阶段独立可验证、可合并。Phase 3 起首次打破「API 只读」不变量，且仅限 `--control`。

## Phase 0 — 设计文档

- 产出：本目录 `workbench-*.md` 与 ADR 0008/0009。
- 退出：文档评审通过；遗留问题闭环；无代码变更。
- 验证：`git diff --check`。

## Phase 1 — 只读 API 加固

不改变只读契约。

- `store/sqlite/read_only.go`：`OpenReadOnly`（`mode=ro` + `query_only=ON`）。
- `store/sqlite/run_stats.go`：SQL 聚合计数，替代列表逐 Run 重建 board。
- `store/sqlite/read_page.go`：keyset 分页。
- `internal/api/`：拆分 `server.go`，修复 `bridge` 懒初始化竞态；新增 `pagination.go`、`artifacts.go`、`chain.go`、`report.go`、`errors.go`、`stream.go`。
- `internal/report/`：Markdown 与 JSON 报告生成。
- 测试：`artifacts_test.go`、`stream_test.go`、`pagination_test.go`；`TestWriteMethodsAreRejected` 保持通过。

退出：artifact 列表/下载（完整性 + 路径安全）、链校验、MD/JSON 报告、cursor 分页、只读 SSE、列表 stats 化。

验证：`go test ./...`、`go test -race ./...`、`go vet ./...`、`go build ./cmd/harness`。

## Phase 2 — 前端只读重写

- 新增 `web/src/{app,api,design,components/ui,features/*}`；删除旧 UI 文件。
- 依赖：`@tanstack/react-query`；测试：RTL + jsdom。
- 实现新 shell、控制台、列表、详情六 tab、SVG 探索图、SSE、响应式、可达性、中文文案。

退出：旧 UI 完全替换，无写界面。

验证：`npm --prefix web run lint|typecheck|test|build`。

## Phase 3 — 控制面后端（`--control`）

首次打破「API 只读」，但仅限显式控制模式；kernel 仍是唯一 journal 写者。

- 抽出 `internal/config/{config,target,runtime}.go`，CLI 保留薄包装。
- 新增 `internal/workbench/{supervisor,queue,compose,presets,targets,index,audit,auth,session,recover,store}`。
- 新增 `internal/api/{control,write,auth_middleware}.go`。
- `internal/cli/serve.go`：`--control`、`--auth-token-file`、`--tls-cert/--tls-key`、`--recover`、`--max-runs`、`--max-queued`、`--insecure-non-loopback`。
- `internal/lease`：只读诊断接口。
- `internal/archtest/control_boundary_test.go`：禁止 API/workbench 直接引用 journal 写接口。
- 拆分 `internal/api/server_test.go`：只读模式仍 405；控制模式认证写通过。
- 同步更新 `CLAUDE.md`、`AGENTS.md`、`README.md`、本目录。

退出：多 Run 并发 + 有界队列、创建/取消/恢复/目标、token 认证/角色/CSRF/审计链、租约拒绝并发 `harness run`、崩溃恢复、实时 SSE。

验证：完整 Go 矩阵 + `go test -race ./internal/workbench ./internal/api ./engine/kernel`。

## Phase 4 — 控制 UI 与协作基础

- `web/src/features/{wizard,targets,settings}`、mutation hooks、session provider。
- `internal/workbench`：队列、幂等、角色打磨。
- `internal/api`：全局 `/api/stream`。

退出：UI 内创建/取消/恢复、外部目标管理、预设选择、实时更新、角色化 UI、幂等启动、容量/租约错误清晰。

验证：web 门禁 + Go 矩阵。

## Phase 5 — 证据/审计深度与运维

- `web/src/features/evidence/*`（完整性徽标、内联预览、链面板）、`reports/*`（HTML）、`settings/AuditLogView.tsx`。
- `internal/report/html.go`；审计过滤端点。
- `internal/cli/backup.go` 归档 sidecar + 测试。
- hint 端点与 UI；限流与认证锁定。

退出：证据损坏可见且被审计；链校验与 verdict 溯源成为一等公民；报告含溯源/审计；备份覆盖 sidecar。

验证：Go 矩阵 + web 门禁。

## Phase 6 — 加固与发布

- TLS/反向代理文档与 `--tls-*` 测试；>2k 节点图与 SSE 扇出压测；可达性审计；可选 Playwright E2E。
- schema v9 与多实例的 go/no-go 决策文档。

验证：完整矩阵 + web 门禁 + 手工 TLS/代理冒烟。

## 不变量与测试变更

| Phase | 破坏「API 只读」 | 必须变更 |
|---|---|---|
| 0–2 | 否 | 保持 CLAUDE/AGENTS 措辞；新增只读端点；405 测试保持 |
| 3 | 仅 `--control` | 文档改为「默认只读；`--control` 增加受租约保护的控制面，但仍不直接写 journal」；405 测试限定只读服务器 + 新增控制模式测试 |
| 4–6 | 同 Phase 3 | 记录 scopes/审计；不新增 board 写例外 |

## 验证总纲

- 后端：`go test ./...`、`go test -race ./...`、`go vet ./...`、`go build ./cmd/harness`。
- 前端：`npm --prefix web ci`、`lint`、`typecheck`、`test`、`build`。
- 端到端（Phase 3+）：`--control` 下创建 → 实时流 → 取消/恢复 → 证据下载 → 链校验 → 报告导出 → 备份含 sidecar。
- Docker 集成测试未实际运行时不得声称通过。
