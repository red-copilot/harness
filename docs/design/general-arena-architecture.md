# 通用竞技场架构（Arena × Solver）

> 状态：`Proposed`。目标：**让"接一个新平台"变成写配置，而不是写代码**。
> 约束：不为任何具体比赛做特殊设计；三场已知赛事只是**验证样本**，不是需求来源。
> 上游：`docs/research/three-agent-arenas.md`（赛制事实）、`docs/design/executor-fanout.md`（并发）、`docs/design/spec-minimal-closed-loop.md`（闭环）。

---

## 0. 通用性的定义（先把它变成可验收的）

"通用"不是"抽象得多"，而是**新增一个平台的边际成本趋于零，且内核零改动**。所以给它三条可执行判据：

| 判据 | 验收方式 |
|---|---|
| 新增平台 = 一份 YAML + **0 行 Go** | `TestNewArenaNeedsNoCoreChange`：httptest 起假平台，只加 YAML，跑通 list→start→submit→close |
| 内核不认识任何平台名 | `TestNoArenaNamesInCore`：`core/`、`engine/` 出现 `tsecbench|realworld|aliyun|cyberarena` 即失败 |
| 内核不依赖适配器 | `TestKernelDoesNotImportArena`：`core/`、`engine/` 不得 import `internal/arena` |

第三条尤其重要：它保证"平台差异"永远只向下流动，不会污染不变量。

---

## 1. 关键结构：两个正交维度，不是一张平台清单

过去的设计（包括仓库里现存的 `internal/tsec`）都犯同一个错：**把"平台"当成一个整体去做垂直集成**。结果每来一个新平台就要复制一遍 runner。

正确的切法是把它拆成两个正交维度：

```
                 Solver（谁在解）
                 ├── kernel：本地内核 + 工具链（我们现在的 `harness run`）
                 ├── remote：远端 harness 服务（v6 HTTP，`cmd/harness-tsec` 现在用的）
                 └── human：人在环（审批/接管，未来）

Arena（题从哪来、分怎么算）
                 ├── http：声明式 HTTP 平台（覆盖绝大多数）
                 ├── file：文件/清单投递（离线评测、内部靶场）
                 └── static：单个已知目标（红队项目，无题池）
```

`Arena × Solver` 是矩阵，不是乘积代码。今天要新增的只是 **Arena 侧的声明式适配器**；Solver 侧已经有两条实现。

**这条拆分直接消掉一个现有包袱**：`internal/tsec` 把两者焊死了——它既知道 TSecBench 的 `Hint`，又直接调度远端 harness。拆开后，`Hint` 变成 Arena 的一个可选动词，远端调度变成 Solver 的一种。

---

## 2. 平台差异只有 8 个维度（其余都是噪声）

把三场已知赛事、以及可预见的其他形态（离线评测、内部靶场、 bounty、修复类任务）放在一起比对，真正影响行为的只有 8 个正交维度。**调度策略是这 8 个取值的函数，不是赛事名的函数**——这就是"无特调"的技术含义。

| # | 维度 | 取值 | 影响谁 |
|---|---|---|---|
| 1 | 任务来源 | API 列表 / 文件清单 / 单目标 / 无 | Arena |
| 2 | 环境供给 | 平台预置 / 按需容器 / 网络目标 / 无 | Arena + Scope |
| 3 | 提交通道 | HTTP / 文件 / stdout / 人工 | Arena |
| 4 | 信用模型 | 二值 flag / 部分分 / 多维（含成本、合规） | Allocator + Report |
| 5 | 预算语义 | 总墙钟 / 单任务墙钟 / 积分 / token / 不限 | Ledger + Allocator |
| 6 | 状态持久 | 无 / run 内 / 跨会话 / 跨日 | Memory |
| 7 | 模型接入 | 平台网关 / 白名单直连 / 本地推理 / 自建代理 | Runtime |
| 8 | 规则与人工 | 禁干预 / 提示计费 / 中途注入 / 无限制 | Scope + HITL |

举三个"同一维度、不同取值"的例子，说明为什么不能按名字写分支：

- 维度 5：TSecBench 是"单任务墙钟 + 提交后延长"，RWC 是"总墙钟、同分比耗时"，阿里是"积分 + token 计费"。三者只需要同一份 `budget` 声明。
- 维度 8：TSecBench 的 `--hint`（扣分换提示）与阿里的"提示宝箱"（扣积分换提示）**是同一个原语**：*付费信息获取*。写成通用动作，而不是两个平台分支。
- 维度 4：flag 只是 `accept: exact` 的特例。PoV 复现、补丁有效性、报告质量都能落在同一套 `Accept` 上。

---

## 3. 契约

### 3.1 五个动词（全部可缺省）

```go
package arena

// Arena is the control plane of one competition, benchmark or engagement.
// Every method is optional: an implementation returns ErrUnsupported instead of
// inventing behavior the platform does not have.
type Arena interface {
    Tasks(context.Context) ([]Task, error)              // 题面 + 附件 + 目标
    Start(context.Context, TaskID) (Binding, error)     // 供给环境，返回地址
    Submit(context.Context, TaskID, Submission) (Credit, error)
    Close(context.Context, TaskID) error                // 幂等释放
    Budget(context.Context) (Budget, error)             // 剩余时间/积分/token
}
```

**只有这五个。** 加第六个动词就是抽象错了——先问平台，而不是先加方法。（`internal/tsec.Platform` 的 `Hint` 是反例：它把一个可选的付费信息动作塞进了主契约。）

付费信息单独表达，不进主契约：

```go
// Optional. Paid information: a hint, a nudge, a partial answer.
type Informer interface {
    Buy(context.Context, TaskID) (Info, Cost, error)
}
```

### 3.2 任务与信用是通用的，不是"flag 专用"

```go
type Task struct {
    ID        string      // 平台内唯一
    Prompt    string      // 不透明文本，内核不解析
    Artifacts []Artifact  // 附件（可空）
    Targets   []string    // host:port 或 URL（可空）
    Weight    float64     // 分值；0 表示平台不公开
}

type AcceptKind string // exact | regex | hash | remote | patch

type Accept struct {
    Kind    AcceptKind
    Value   string   // exact 字面量 / regex / 期望哈希
    Endpoint string  // remote: 由平台判定
    Replay  int      // patch: 修复前后差分次数
}
```

`core.Task{ID, Objective}` 已经是"不透明题面"，这点很好，不需要改；需要新增的是 `Accept` 与 `Weight`。

### 3.3 平台即数据：`arena.yaml`

```yaml
apiVersion: arena/v1
kind: http
base:
  url: https://example.invalid
  auth: {header: BENCHMARK_TOKEN, env: BENCHMARK_TOKEN}
  rate: {requests_per_second: 5}

# 维度 1/3：题从哪来、怎么交
tasks:
  method: GET
  path: /openapi/v1/challenges
  items: "$"                       # 顶层数组
  fields: {id: unique_code, prompt: description, weight: total_score, done: is_completed}
start:
  method: POST
  path: /openapi/v1/challenges/start
  params_in: query
  id_param: unique_code
  addresses: container_addr
submit:
  method: POST
  path: /openapi/v1/challenges/submit
  body: {unique_code: "{{id}}", flag: "{{submission}}"}
  accepted: correct
  confirm: [correct_flag_count, total_flag_count]
close:
  method: POST
  path: /openapi/v1/challenges/close
  params_in: query
  id_param: unique_code
  confirm: closed

# 维度 2/6/5：环境、状态、预算
provision: {kind: remote, address_required: true}
state: {persistence: none}
budget:
  run:  {kind: wallclock, seconds: 21600}
  task: {kind: wallclock, seconds: 1800, extend_on: [{event: accepted, seconds: 1800}]}
  concurrency: {task: 3}
  cost: {kind: tokens, scored: false}

# 维度 4/8：信用与规则
credit: {accept: exact, partial: false, tiebreak: elapsed}
rules:
  human_intervention: forbidden
  platform_access: forbidden
  paid_information: {kind: hint, cost: score, opt_in: true}

# 维度 7：模型接入
model:
  kind: gateway
  rewrite: {suffix: ".gw", force_scheme: http, drop_port: true}
```

**这份 YAML 就是 TSecBench 的完整描述**——注意里面没有任何"如果平台是 X"的分支。换一个平台只是改值；换一种形态（文件投递）只改 `kind: file`。

### 3.4 三个机制，不多不少

| 机制 | 覆盖 | 何时用 |
|---|---|---|
| `kind: http` | 有 HTTP 控制面的平台（绝大多数） | 默认，写 YAML |
| `kind: file` | 离线投递：清单文件 + 结果目录 | 离线评测、内部靶场 |
| `kind: static` | 单个已知目标，无题池 | 红队项目、复现 |

**没有插件系统，没有 DSL，没有第四种。** 如果第四个平台要求"必须用它的 SDK 完成握手"，那是平台的问题，用 30 行 Go 写在 `internal/arena/<name>/` 里，仍然不进内核。

---

## 4. 一个分配器，替代"N 套策略"

三场赛事看起来需要三套调度，其实是同一个问题的三个取值：**在预算约束下最大化总信用**。

```
max  Σ v_i · p_i(t_i)
s.t. Σ c_i(t_i) ≤ B,  t_i ≥ 0
```

- `v_i`：任务权重（flag 分值、PoV 价值、报告分）
- `p_i(t)`：在任务 i 上投入 t 后的成功率（未知，需在线估计）
- `c_i(t)`：成本（秒 / 积分 / token，可加权成同一单位）

求解用**边际价值密度贪心**：每轮选 `Δ(v·p)/Δc` 最大的动作。因为 `p(t)` 通常凹（前 10 分钟涨得快，之后饱和），连续背包的贪心解就是最优解。这条性质把"该广度还是该深度"从判断题变成算术题。

四类动作都进同一个比较：

| 动作 | Δvalue | Δcost |
|---|---|---|
| 开新任务（广度） | `v_j · p̂_j(τ)` | `τ` |
| 给在跑任务加时（深度） | `v_i · [p̂_i(t+τ) − p̂_i(t)]` | `τ` |
| 买提示（付费信息） | `v_i · Δp̂` | 提示价格 |
| 放弃（止损） | `−v_i · p̂_i(t)` 的机会成本释放 | 0 |

`p̂` 用 Beta 后验在线更新，按 8 维度的"任务族"分组（同题型共享先验）。**不需要任何赛事预设**：任务多、`p` 饱和 → 广度自然胜出；任务少、`v` 高、`p` 未饱和 → 深度自然胜出；跨日 → 记忆降低 `c_i`，密度自动上升。

**这是"无需特调"的数学依据**：不是我们为三场比赛各写一套，而是同一个目标函数在三组参数下解出三个不同策略。

---

## 5. 内核不变的四件事（通用性不许拿信任边界换）

| 不变量 | 通用化方式 |
|---|---|
| **授权** | `ScopeManifest` 不再来自静态配置，而是**按题从 `Task.Targets` 派生**：`targets → CIDRs/ports + 有效期 = 单题预算`。规则（禁平台域、禁 metadata、禁他队网段）来自 `rules`，编译成 deny 优先的排除项。 |
| **事实与污点** | 目标返回的一切文本默认 `untrusted`；`Accept` 的判定永远由平台/验证器做，不由 agent 自报。 |
| **验证等级** | `Accept` 的取值天然映射 L0–L4：`exact`≈L2（观测到副作用）、`regex/hash`≈L2、`remote`≈L3（独立判定）、`patch`≈L4（差分）。等级仍只由验证器写。 |
| **预算账本** | 计量单位抽象成 `Cost{Seconds, Credits, Tokens}`，per-task / per-run / per-worker 三级。**这是目前最缺的一块**，也是分配器的输入。 |

一句话：**平台差异向下沉到 Adapter，向上只以"8 个维度的取值"进入内核；内核的四个不变量对所有平台同一套。**

---

## 6. 现状盘点与迁移

| 资产 | 规模 | 判断 | 处置 |
|---|---|---|---|
| `internal/tsec` | 3820 行（含测试） | **反面样本**：`Platform` 接口 1:1 镜像单一平台，连 `Hint` 都进了主契约；且把 Arena 与远端 Solver 焊死 | 拆：`List/Start/Submit/Close` → `arena.Arena`；`Hint` → `Informer`；远端调度 → `solver/remote` |
| `cmd/harness-tsec` | 一个专用二进制 | 垂直集成的产物 | 收敛为 `harness arena run --config arena.yaml`，`--hint` 变 `rules.paid_information` |
| `internal/tsec/flag.go` | flag 形状提取 | **有独立价值**：从工件里抽 flag 形状字符串，是通用能力 | 上移为 `internal/credit/extract`，与平台无关 |
| `internal/tsec/reachability.go` | 目标可达性门禁 | **通用**：起靶后确认可达再开局 | 上移为 `internal/probe`，与平台无关 |
| `examples/tsecbench/driver.py` | 协议参考实现 | 有价值，但会漂移 | 降级为 **conformance fixture**：YAML 必须复现它的行为 |
| `core.Task` / `core.TargetSpec` | 极简、不透明 | **设计正确**，无需改 | 仅新增 `Accept`/`Weight` 可选字段（指针，守 digest 不变量） |

**迁移顺序的关键**：先让 `internal/arena` 用 YAML 复述 TSecBench，并让 conformance 测试断言"新旧两条路径对同一假平台产生相同请求序列"。**只有等价被证明，才允许删旧代码。**

---

## 7. 路线（按"通用性增量"排序）

| 阶段 | 交付 | 完成判据 |
|---|---|---|
| **P0 ✅** | `internal/arena`：5 动词 + `arena.yaml` + `kind: http/file/static` + 三条 archtest + `harness arena probe/conformance` | **已完成**：用 YAML 复述 TSecBench，请求序列与 `driver.py` 逐条对齐（见 §12） |
| **P1** | 动态 `ScopeManifest`（按题派生）+ 三级预算账本 | 越界意图在 claim 前被拒；per-task 超预算只放弃该题 |
| **P2** | 分配器（边际密度贪心 + Beta 后验） | 同一配置下，任务多/任务少两种假平台自动解出广度和深度两种行为，无需改代码 |
| **P3** | 状态持久（`state.persistence`）+ 日终蒸馏 | 跨会话恢复后 `board` 连续；蒸馏产出可被下次 planner 读到 |
| **P4** | 多维信用（成本、合规纳入报告）+ 跨赛事可比指标 | `value_per_budget`、`submission_precision`、`cost_per_credit` 三项可算 |

---

## 8. 接一个新平台：一天清单

1. **写 `arena.yaml`**：8 个维度 + 5 个端点。20 分钟。
2. **`harness arena probe --config arena.yaml`**：只读探测。它会真的发一次 list，把"声明 vs 实际响应"逐字段比对，缺失字段直接报路径（`tasks.fields.weight: missing in response`）。**失败关闭**。
3. **`harness arena conformance --config ... --tasks 3`**：跑 list→start→submit(故意错)→close，断言 close 幂等、错提交返回可区分、鉴权失败可识别。
4. **跑 3 题真实闭环**，看 `runs report` 的 trace 是否完整。
5. **全程不得改 `core/`、`engine/`**。改了就在 PR 描述里记一条设计债，并在下一个 P 阶段消掉。

第 5 条是这套设计能长期成立的唯一保障——否则半年后又会多出第二个 `internal/tsec`。

---

## 9. 通用指标（跨平台可比，也用于与论文对标）

| 指标 | 定义 | 为什么重要 |
|---|---|---|
| `value_per_budget` | 信用 / 预算（秒或 token） | 唯一能跨平台、跨论文比较的标量 |
| `submission_precision` | 被接受提交 / 总提交 | 单发赛里直接决定有效耗时；也是"会不会提交"的能力 |
| `time_to_first_credit` | 首次得分耗时 | 单发赛的核心风险指标 |
| `cost_per_credit` | token / 信用 | 阿里那类"成本计分"赛的唯一抓手 |
| `solve_rate_by_stratum` + 离散度 | 分族解出率的最大−最小差 | **通用性指标**：尖峰=特调，平坦=通用 |
| `pass@k`（k 明示） | 重复运行并集 | 与论文对齐时必须写明 k，否则不可比 |

最后一行是诚实性要求：`pass@k` 不写 k，等于把"多跑几次"伪装成"能力更强"。

---

## 10. 边界：不做的事（防止通用性变成第二个坑）

1. **不做插件系统**。三种 `kind` 用 switch 就够；插件机制的成本远高于它带来的灵活性。
2. **不做通用表达式语言**。YAML 里只允许 `{{id}}`、`{{submission}}` 两个占位符；需要逻辑就写 Go 适配器。
3. **不追求"零配置"**。声明式配置必须显式，猜出来的默认值在比赛现场会变成事故。
4. **不为单个平台加动词**。五个动词之外的需求，先证明它在两个以上平台存在。
5. **不把平台规则写进 prompt**。规则编译成 Scope 与动作白名单；写进 prompt 的规则既不可执行也不可审计。

---

## 11. 一句话

**Arena 是可声明的数据，Solver 是可替换的后端，策略是一个目标函数的解。**

三场比赛只是这套结构的三个测试用例；判定通用性成功的标准不是"能打这三场"，而是**第四场比赛来了，我们只写一份 YAML**。

---

## 12. 实施状态（P0 已完成）

### 12.1 交付物

| 文件 | 内容 |
|---|---|
| `internal/arena/arena.go` | `Task`/`Submission`/`Credit`/`Cost`/`Budget`/`Binding`/`Info`，5 动词 + `Informer`，`ErrUnsupported`，8 种 `Error.Kind` 与 `IsInfra` |
| `internal/arena/config.go` | 声明式 schema、严格解码（未知字段即失败）、逐字段校验、`parseAcceptance` |
| `internal/arena/http.go` | 通用 HTTP 适配器：查询/正文/路径三种参数位置、两个占位符、响应抽取、确认字段、限速、错误分类 |
| `internal/arena/static.go` | `static`（单目标，无题池）与 `file`（清单 + 结果文件）两种机制 |
| `internal/arena/path.go` | 路径语言 `$`/`$.a.b`/`$[0]`，类型转换，占位符渲染与校验 |
| `internal/arena/registry.go` | `Open`：一个 switch，没有插件系统 |
| `examples/arena/tsecbench.yaml` | TSecBench 的完整描述，纯数据 |
| `examples/arena/static.yaml` | 红队项目的单目标配置 |
| `examples/arena/README.md` | 接新平台的三步流程、字段速查、失败关闭清单 |
| `internal/cli/arena.go` | `harness arena probe` / `conformance` |
| `internal/archtest/arena_boundary_test.go` | 三条边界测试（含"空目录即失败"防空跑） |

### 12.2 验收结果

`internal/arena/arena_test.go::TestShippedConfigReproducesThePlatformProtocol` 用假平台断言了 **5 条请求的完整序列**（方法、路径、查询串、正文、凭证头）：

```
GET  /openapi/v1/challenges
POST /openapi/v1/challenges/start?unique_code=c-06
POST /openapi/v1/challenges/submit   {"unique_code":"c-06","flag":"flag{ok}"}
POST /openapi/v1/challenges/submit   {"unique_code":"c-06","flag":"flag{nope}"}
POST /openapi/v1/challenges/close?unique_code=c-06
```

并且验证了：错 flag 是 `Credit{Accepted:false}` 而非 error；`correct=true` 但确认字段缺失时报 `invalid_response`；401 归类为 infra 且错误串不含凭证；`auth.env` 为空时 `Open` 即失败。

真机一次性验证：`harness arena probe --config examples/arena/tsecbench.yaml` 到达平台并返回 `409 conflict: task ... already finished` —— 协议与鉴权正确，任务已结束，换有效凭证即可。

### 12.3 与设计的差异

| 设计 | 实现 | 原因 |
|---|---|---|
| `Accept{Kind, Value, Replay}` 结构体 | 配置里写成字符串 `accepted: correct` 或 `code==accepted`，运行时解析 | 保持 YAML 短；`patch`/`remote` 等 kind 等 P4 有真实用例时再加 |
| `Arena.Budget()` 返回动态预算 | HTTP 适配器返回**声明值**，`ErrUnsupported` 表示未声明 | 残余预算必须由账本算（含平台加时），适配器猜会重复计数 |
| `Info` 由 `Informer` 提供 | 已实现（`hint` 块），但 CLI 未暴露 `arena hint` | 付费信息是 Agent 的决策，属于 P2 分配器的动作，不属于运维命令 |
| 三条 archtest | 三条 + 一条（arena 不得 import core/engine） | 这条才是"0 行 Go"的结构性保障 |
| `submit.params_in` 可省略 | 显式要求，省略即报错 | 猜参数位置在赛场上是事故 |

### 12.4 P0 未覆盖（按路线继续）

- 动态 `ScopeManifest`（按题从 `Task.Targets` 派生）——**P1 第一项，也是三场赛事的共同硬阻塞**
- per-task / per-run / per-worker 预算账本——分配器的输入
- 分配器（边际密度贪心 + `p(t)` 在线估计）——目前只有配置里的静态预算，没有决策
- 跨会话/跨日状态与日终蒸馏
- `internal/tsec` 的迁移：等价性已由 P0 测试证明，可以开始替换；`flag.go` 与 `reachability.go` 上移为通用工具
