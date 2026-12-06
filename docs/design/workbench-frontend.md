# 工作台前端设计

> **状态：核心实现已落地。** Phase 2 重写 `web/`，Phase 4–5 增加控制与证据深度。技术栈保持 React + TypeScript + Vite，最小依赖。

## 1. 技术栈与依赖

- React 18、TypeScript、Vite（沿用）。
- 新增运行时依赖：`@tanstack/react-query`（缓存、去重、轮询、失效、mutation 状态）。
- 新增开发依赖：`@testing-library/react`、`@testing-library/jest-dom`、`jsdom`。
- 不引入路由库：hash 路由足够小且与静态 SPA fallback 兼容。
- 不引入 D3/图库/Tailwind/组件库：布局与 SVG 手写，保持可控。

## 2. 目录结构

```text
web/src/
  app/
    App.tsx              # shell：命令栏、导航、路由出口
    router.ts            # 类型化 hash 路由解析与 navigate()
    providers.tsx        # QueryClient、session、toast、error boundary
    ErrorBoundary.tsx
  api/
    client.ts            # fetch 封装、CSRF、ApiError
    types.ts             # 与 Go 响应类型对齐
    sse.ts               # SSE 客户端：Last-Event-ID、退避、reset
    queries.ts           # query keys 与 hooks
    mutations.ts         # start/cancel/resume/target mutations
  design/
    tokens.css           # 颜色、字号、间距、圆角、层级
    base.css             # reset、focus、滚动条、motion
  components/ui/
    Button Panel Badge Table Tabs Modal Toast Skeleton EmptyState StatTile PhaseRail
  features/
    dashboard/           # 控制台
    runs/                # 列表、详情、头部、tabs
    graph/               # GraphView、layout、GraphSvg、NodeInspector、Legend
    board/               # BoardTables
    evidence/            # ArtifactList、ArtifactPreview、ChainVerifyPanel
    timeline/            # EventTimeline、LogViewer
    targets/             # TargetsPage、TargetForm
    wizard/              # NewRunPage、PresetSelect、PolicyFields、ReviewStep
    reports/             # ReportsPage、ReportView
    settings/            # SettingsPage、AuditLogView、SessionPanel
  test/setup.ts
  i18n.ts                # 扁平中文文案字典
```

旧文件 `components/*`、`graph.ts`、`api.ts`、`types.ts`、`styles.css` 在 Phase 2 删除。

## 3. 路由

hash 路由是唯一状态源；过滤条件、图选中节点进入查询串：

```text
#/                            #/runs?phase=running
#/runs/:id/overview           #/runs/:id/graph?node=node-3
#/runs/:id/board              #/runs/:id/evidence?artifact=<id>
#/runs/:id/timeline           #/runs/:id/report
#/targets                     #/new?target=<id>&preset=<id>
#/reports                     #/settings
```

`router.ts` 提供纯函数 `parseHash()`/`buildHash()`，单测覆盖。

## 4. 数据层

Query keys：

```text
["runs", filters]  ["run", id]      ["graph", id]     ["board", id]
["events", id]     ["logs", id]     ["artifacts", id] ["chain", id]
["provenance", id] ["presets"]      ["targets"]       ["audit", filters]
["session"]
```

- SSE：`useRunStream(id)`。收到 `record`/`state` 时，仅当 `board_revision` 变化才失效 `["graph"]`；事件追加到本地环形缓冲；`reset` 失效该 Run 全部查询；断线指数退避并在横幅显示最后序号。
- 列表在存在 live Run 时每 5 秒轮询；否则手动刷新。
- mutation：启动带幂等键；取消乐观显示「取消中…」；恢复要求确认预设绑定；错误按 code 呈现。
- 绝不从 artifact name 构造 URL；一律使用 `artifact_id`。

## 5. 探索图

### 5.1 布局（`features/graph/layout.ts`，纯函数、单测）

- 从 goal 出发做最长路径分层：goal 为第 0 层，`spawns`/`derived_from` 子节点层 +1，`yields` 的 fact/finding 挂到其 intent 的下一层。
- cycle-safe：忽略回边。
- 层内按重心排序，确定性 tie-break（`created_at`，再 `id`）。
- 输出 `PositionedNode{id,x,y,kind,state}`、`RoutedEdge{from,to,rel,path}`、包围盒。

### 5.2 渲染

- SVG `<g transform>`，memo 化节点与边。
- 形状编码 kind：goal 六边形、intent 圆角矩形、finding 圆、fact 方、hint 菱形。
- state 用描边/填充 + 图标 + 文本，**不只靠颜色**。
- 边关系（`spawns`/`derived_from`/`yields`/`proves`）在悬停或选中时显示标签。
- 节点 > 500 时截断并提示；> 2000 再评估 canvas。

### 5.3 交互

- 平移/缩放（pointer + wheel）；fit-to-view；minimap。
- 点击/悬停高亮关联边；选中节点打开检查器并写 URL `?node=`。
- 过滤：kind、state、自由文本搜索；聚焦 goal。
- 键盘：Tab 进入图，方向键移动，Enter 选中，Esc 清除。
- `prefers-reduced-motion` 下关闭动画。

## 6. 设计系统「Signal Room」

- 深石墨底 `#0b0f12`，面板 `#12181d`，发丝线 `#243039`，文本 `#e7edf2`，弱化 `#8a9aa6`。
- 强调色：电青 `#5eead4`（机器/探索）、琥珀 `#f5b544`（人/证据）、绯红 `#ff5c57`（破坏/终态失败）。
- 不用大圆角卡片：2px 状态轨、规整面板、细分隔线。
- 正文 13px 高密度；表格行 32px；粘性 Run 头部；常驻命令栏。
- 等宽字体承载 ID、哈希、时间戳、日志。
- 字号：11/12/13/15/20/28；系统 UI + 系统等宽，无 webfont。
- 动效 120–160ms；`prefers-reduced-motion` 尊重。

## 7. 状态与可达性

- 面板级 skeleton；场景化空状态 + 主行动。
- 面板级错误 + 重试；路由级错误边界。
- SSE 断开横幅：「重连中…」+ 最后收到序号；提供手动重连。
- landmark、skip link、可见 `:focus-visible`、弹窗焦点陷阱、`aria-live="polite"` 节流播报。
- AA 对比；状态同时用图标/文字表达。
- 响应式：≥1440 三栏；1024–1440 图 + 可折叠检查器；<1024 抽屉、表格转卡片、图全屏。

## 8. 测试

- `layout.test.ts`：分层、重心、cycle、确定性。
- `router.test.ts`：解析/构建、非法 hash。
- `sse.test.ts`：Last-Event-ID、reset、退避（用 fake timers）。
- 组件冒烟：列表、详情、空/错误/加载态。
- Phase 6 可选 Playwright E2E。

## 9. 类型一致性

手写 `types.ts` 与 Go JSON 对齐；为关键响应建立 fixture 契约测试。Phase 6 再评估从 OpenAPI 生成类型。
