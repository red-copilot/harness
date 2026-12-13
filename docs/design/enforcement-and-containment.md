# 执行点：I9 检查即使用、I10 声明即执行、I11 预扣预算

> **状态：当前实现（v4 descriptor schema 4 / journal schema v6）。** 日期：2026-12-12。
> 本文描述**已经落地的代码**，不是目标设计；与代码冲突时以代码为准。
> 推导与证据见 `research/前沿证据与架构增量-2026Q4.md` §4。厂商对照见
> `research/OpenAI与Anthropic实践对照.md` §7。

---

## 0. 这次改了什么，没改什么

| 项 | 变化 | 落点 |
|---|---|---|
| I10 | 约束分类（enforced/advisory）+ `max_rate_per_minute` 执行点 | `core/scope.py`、`kernel/rate_limit.py`、`kernel/controller_attempts.py` |
| I9 | 域名目标在准入时钉住地址，派发前重解析比对 | `core/scope.py`、`kernel/controller_attempts.py`、`adapters/net.py` |
| I11 | 单次调用上界 + 派发前预检拒绝 | `core/policy.py`、`kernel/controller_support.py`、`kernel/controller_setup.py` |
| 审计 | 三个新记录：`intent.pinned`、`scope.rate_limited`、`budget.refused` | `journal/records.py`、`records.py` |
| 未改 | 八层、三条唯一（一个写者/一条真相/一个权威）、依赖方向、并发语义 | — |
| 未做 | 执行器按钉住地址连接、模型网关凭据移出沙箱、出站默认 deny | 见 §5，仍是缺口 |

**为什么不是新层**：三条都是既有执行点的补强。I9 加在 `_admit_intent` 与 `_start_attempt`；
I10 的限流加在 `_start_attempt` 领取槽之前；I11 加在 `_start_attempt` 与 `_start_reason` 的派发之前。
没有任何一条新增写者、投影或第二真相。

---

## 1. I10：声明即执行

### 1.1 约束分类

`core/scope.py` 的 `CONSTRAINT_ENFORCEMENT` 把 manifest 的每个约束映射到两种状态之一：

| 约束 | 状态 | 执行点 |
|---|---|---|
| `cidrs` / `domains` | enforced | `ScopeManifest.check` / `check_resolved` |
| `ports` | enforced | `check_target` |
| `exclusions` | enforced | `check_target` 与 `check_resolved`（地址级） |
| `not_before` / `not_after`（window） | enforced | `check_window`（创建时 + 每次准入） |
| `allowed_classes` | enforced | `check` |
| `max_rate_per_minute` | enforced | `DispatchRateLimiter`，在领取槽之前 |
| `denied_techniques` | **advisory** | 无执行点：意图是自由文本，无法从参数判定"用了哪种技术" |
| `data_handling` | **advisory** | 无执行点：它是对外承诺，不是内核可观测的动作 |

`ScopeManifest.enforcement()` 只返回**已声明**的约束及其状态。`run.created` 的 payload 增加
`scope_enforcement`，所以一次 Run 的日志能直接回答"它声称强制了什么，什么只是记录"。

**为什么需要 advisory 这个出口**：把 `denied_techniques` 硬做成"匹配描述文本"会得到一个
可以绕过的假执行点，比诚实标注更危险。advisory 的含义是"这条约束不参与准入判定"，
不是"我们尽力而为"。

**新增字段的失败方式**：`tests/test_scope_enforcement.py::test_every_constraint_field_is_classified`
枚举 `ScopeManifest` 的字段并要求它们都在 `CONSTRAINT_ENFORCEMENT` 里。给 manifest 加一个
约束字段而不分类，测试会失败。

### 1.2 速率执行点

`kernel/rate_limit.py` 是一个滑动窗口（60 秒，`RATE_WINDOW`），控制器在每次调用时传入
自己的 `now`：

- `allow(now)` 仅在返回 `True` 时记录一次派发；拒绝不消耗窗口。
- `would_allow(now)` 是不消耗的预检，放在最前：没有空闲执行器或窗口已满时直接返回，
  避免控制器每个 tick 为同一个无法派发的意图重复解析域名。
- 消耗点仍在领取之前：范围门 → 重绑检查 → 预算预检 → `allow()` → 领取。
- 拒绝时写 `scope.rate_limited`（含 `limit` 与 `retry_after`），**不**放弃意图：
  它是容量问题，不是授权问题。意图留在 open 前沿，后续 tick 重试。
- 同一意图同一窗口只记一条，避免每 20ms 一条的日志洪水（`_rate_refusals` 按窗口清理）。

**窗口大小没有配置项**：字段名就是 per minute，再引入一个 tick 或窗口参数会让操作者
看不见实际生效的值。这符合"未声明的参数不发明"的纪律。

---

## 2. I9：检查即使用

### 2.1 值类型

`core/scope.py::ResolvedTarget`：`host`、`port`、`addresses`（IP 字面量元组）、`resolved_at`。
`changed(other)` 只比较地址集合。

`ScopeManifest.check_resolved(target, class_, now, resolved)` 的顺序：

1. 先跑词法门 `check()`（窗口、类别、排除、cidr/domain 匹配、端口）；
2. 地址集合为空或含非 IP → `unresolved_target`；
3. 任一地址命中排除 → `excluded`；
4. manifest 声明了 cidrs 且任一地址不在其中 → `resolved_out_of_scope`。

"任一地址不合格就拒绝"是刻意的：轮询 DNS 返回的集合里只要有一个地址越界，派发就可能
落到它上面。

### 2.2 解析器是 L6 的端口

- 内核只接受一个可调用对象：`resolver(host, port) -> Sequence[str]`，通过
  `Config.resolver` → `RunContext.resolver` → `Controller.resolver` 注入。
- `adapters/net.py::SystemResolver` 是唯一做 DNS 的实现（`getaddrinfo`，去重排序）。
- CLI 在组合根注入 `SystemResolver()`。嵌入式调用方不传，则任何"只授权了域名"的 scope
  都会在准入时以 `unresolved_target` 失败闭合。

**为什么不在 core 里解析**：core 必须保持标准库、无 I/O；解析是网络边缘（L6）。
**为什么不给默认值**：一个隐式的系统解析器会让离线测试与生产行为分叉；显式注入才可测。

### 2.3 钉住与重绑

| 时机 | 动作 | 记录 |
|---|---|---|
| 提议准入（`_handle_reason`） | `check` 通过后解析每个名字，再用 `check_addresses` 复核，把 pin 存进 `_pins[intent_id]` | `intent.pinned` |
| 派发（`_start_attempt`） | 再解析一次，与存储的 pin 比较；变了 → `target_rebound` | `intent.denied` + `intent.abandoned` |
| resume | `_pins` 为空，派发时重新解析并作为新 pin | `intent.pinned` 不会重复写（resume 不重放提议） |

IP 字面量不钉：它不会指向别处，词法门已经把它限制在范围内。这样 IP-only 的配置
（MCL 夹具、多数比赛配置）完全不产生新记录，行为不变。

**仍未闭合的一半**：执行器拿到的仍是 `host:port`，容器内会自己再解析一次。所以
"判定与派发用了同一组地址"目前是**记录级**保证，不是**连接级**保证。真正的闭合需要把
pin 传给执行器（`--add-host` 或连接前置钩子），列在 §5。

---

## 3. I11：预扣预算

### 3.1 参数

`core.Budget.max_tokens_per_call`（默认 0 = 未声明）。含义是"一次模型调用最多消耗多少
token"，用于在派发前判断剩余额度是否够一次调用。

**来源**：没有两篇论文给出这个参数（`2609.28585` 与 `2611.30383` 给的是"再摄入前约束"
与"一次性节点预算"的结构，不是这个字段）。因此它是**工程选择（C4）**，默认关闭，
不写进不变量，只写在本文与配置文档里。

### 3.2 预检

`kernel/controller_support.py::budget_preflight(budget, used)`：

- `max_tokens > 0` 时：`remaining <= 0` → 拒绝；声明了 `max_tokens_per_call` 且
  `remaining < per_call` → 拒绝；
- `max_model_calls` / `max_tool_calls` / `max_cost_usd` 已用尽 → 拒绝；
- 否则放行。

调用点是 `_start_attempt`（领取槽之前）与 `_start_reason`（启动规划者之前）。
拒绝时写 `budget.refused`，设置 budget error 并 cancel，终态是 `failed`。
`budget_breach`（事后结算）保留为硬停：它管的是"这一次调用实际超了"。

**为什么不是完整的预扣账本**：真正的预扣要在派发前 `reserved += bound`、结算时
`reserved -= bound`，并在 resume 时保留。当前实现没有账本，只有"剩余额度是否够一次上界"
的检查。差别是：并发调用（当前默认 1 槽）下可能同时通过预检。等 `max_concurrent_attempts > 1`
成为默认时再补账本，写在这里是为了不让"预扣"这个词超出实现。

---

## 4. 记录与回放

| 记录 | 何时 | payload |
|---|---|---|
| `intent.pinned` | 提议准入时解析了名字 | `intent_id`、`targets[]`（host/port/addresses/resolved_at） |
| `scope.rate_limited` | 派发被限流 | `intent_id`、`limit`、`retry_after`、`at` |
| `budget.refused` | 派发前额度不足 | `error`、`at` |

三者都在 `journal/records.py` 与 `records.py` 的词表里注册（`RECORD_CONTRACTS`，版本 1）。
投影忽略它们：它们不是板上的节点，不改变状态机。回放时它们是普通记录，参与哈希链。

`intent.pinned` 出现在 `intent.proposed` 与 `graph.*` 之后、`attempt.started` 之前。
MCL 夹具（IP 目标）不产生它，所以既有的期望子序列不变。

---

## 5. 仍未做的三件事（诚实清单）

| 缺口 | 现状 | 闭合需要 |
|---|---|---|
| 执行器按钉住地址连接 | 执行器按名字连接，容器内再解析一次 | 把 pin 写进执行请求（`--add-host` 或连接前置守卫），禁止容器内解析 |
| 模型网关凭据移出沙箱 | `models.json` 在 `/workspace/.pi`，0600 与 agent 同 uid 无效 | 模型调用走沙箱外代理，容器只拿短时效 session token |
| 出站默认 deny | `network="bridge"`，`egress_proxy` 可选 | 外环配置 `network=none` + 目标 allowlist，或代理强制 |

这三条都不改变控制流，但改变"隔离"这个词能不能说。在补齐之前，文档只能说
"控制面在容器外、范围门在准入点闭合"，不能说"沙箱内的凭据不可达"。

---

## 6. 迁移

1. **scope 带域名但没有 resolver**：Run 会在第一个提议上以 `unresolved_target` 拒绝，
   最终 stagnated。嵌入式调用方要么传 `resolver=SystemResolver()`，要么把 scope 改成
   IP/CIDR。CLI 已经默认注入。
2. **`max_tokens_per_call` 未设**：行为完全不变（只保留事后 breach）。
   设了以后，剩余额度不足一次上界的 Run 会提前 `failed`，而不是先花掉再失败。
3. **`max_rate_per_minute` 之前是装饰**：设了它的比赛配置现在会真的限流。若某场配置
   依赖"写了但不生效"，需要把该字段删掉或调大——这是有意的行为变化。
4. **旧 journal 回放**：三个新记录类型是新增词表，旧记录不受影响；`RECORD_CONTRACTS`
   是并集，回放按记录自身的 type 解码。

---

## 7. 测试对照

| 不变量 | 测试 | 失败条件 |
|---|---|---|
| I10 分类完整 | `test_scope_enforcement.py::test_every_constraint_field_is_classified` | 新增约束字段未分类 |
| I10 advisory 最小 | `test_advisory_is_explicit_and_small` | 把 enforced 的字段降级为 advisory |
| I10 只报已声明 | `test_enforcement_lists_only_declared_constraints` | 默认值被当成承诺 |
| I10 限流 | `test_kernel_controller.py::test_rate_limit_refuses_a_second_dispatch` | 第二个意图被派发 |
| I9 越界解析 | `test_resolved_name_outside_the_envelope_is_denied` | 名字解析到 cidr 外仍被放行 |
| I9 钉住记录 | `test_pinned_name_is_recorded_before_dispatch` | 派发前没有 `intent.pinned` |
| I9 重绑 | `test_rebound_name_is_refused_at_dispatch` | 地址变了仍派发 |
| I9 地址级排除 | `test_excluded_address_is_denied_even_when_the_name_is_allowed` | 排除地址被放行 |
| I9 空解析 | `test_empty_resolution_fails_closed` | 空集合被当成允许 |
| I11 预检 | `test_budget_preflight_refuses_before_any_call` | 规划者被调用、或发生派发 |
| I11 纯函数 | `budget_preflight` 的单元断言（`test_budget_preflight_refuses_before_any_call` 内含） | 剩余额度不足仍放行 |

这些测试的共同点：**把对应的执行点删掉，测试必须变红**。改文档不会让它们变绿。
