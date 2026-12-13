# OpenAI 与 Anthropic 的实践对照：哪些是机制，哪些是产品

> **状态：研究笔记，非规范。** 日期：2026-12-12。权威是代码、`AGENTS.md` 与 `docs/design/*`。
>
> 本文只读**一手材料**：两家自己的工程博客、研究页、系统说明与开发者文档。不读二手解读，不引第三方评测排名。
> 目的不是复述他们怎么做，而是回答三个问题：
>
> 1. 两家在 2026 年公开的 harness 架构，哪些是**趋同的机制**（可迁移），哪些是**产品选择**（不可迁移）？
> 2. 这些机制对本仓库的 I1–I11 是支持、反证，还是暴露了新缺口？
> 3. 哪些结论有代码或接口可核对，哪些只是厂商自述？
>
> **数字纪律**：文中的百分比、倍数都是**厂商在其自身条件下的自报值**，不横比、不当基线、不当目标。

---

## 0. 结论先行

| 类别 | 结论 |
|---|---|
| 趋同 1 | **会话状态在上下文窗口之外**。Anthropic 的 session 是 append-only 事件日志，可按位置切片重读；本仓库的 journal 是同一命题的实现（L2） |
| 趋同 2 | **harness 移出沙箱**。Anthropic 把 harness 变成沙箱的调用方；OpenAI 把 loop、审批、密钥、追踪放在受信运行时；本仓库的 kernel 本来就在容器外 |
| 趋同 3 | **强制落在 OS 边界，不落在提示里**。Codex 默认 deny + 沙箱外代理 + 进程树继承；Anthropic 用 Seatbelt/bubblewrap；本仓库用 `ScopeManifest` + 挂载校验，但执行点在**准入**而非 syscall |
| 趋同 4 | **逐次批准不可靠**。Anthropic 自报用户批准了约 93% 的权限提示；因此 containment 优于 supervision。本仓库无逐次审批、范围预声明，方向一致 |
| 趋同 5 | **自评不可信**。Anthropic 明确 agent 会"自信地夸自己做的东西"；本仓库从不让执行者宣布成功（I3） |
| 分歧 1 | **多智能体**。Anthropic 自报多 agent 在研究任务上比单 agent 高 90.2%，但 token 约为聊天 15 倍，且 token 用量单独解释 80% 方差 → 这是**算力扩容**，不是架构 |
| 分歧 2 | **上下文重置**。Anthropic 为 Sonnet 4.5 加了 context resets，到 Opus 4.5 行为消失、resets 成了死重 → 机制会随模型过期 |
| 分歧 3 | **沙箱位置**。Claude Agent SDK 的 harness 在沙箱内；OpenAI 明确说新 SDK 的 harness 在沙箱外。本仓库与 OpenAI 同侧 |
| **修正 R1** | 模型网关凭据在沙箱内可达：`models.json` 写进 agent 可写的 `/workspace/.pi`，0600 对同 uid 无效（`adapters/pi.py:754-771`、`859-895`） |
| **修正 R2** | 网络默认不是 deny：executor 默认 `network="bridge"`，`egress_proxy` 可选（`adapters/pi.py:745-760`）。范围门只管"提议的目标"，不管"实际的出站" |
| **修正 R3** | 需要一条机制台账规则 **M3**：每个机制登记它所补偿的模型缺陷；换模型后重跑删除测试 |

一句话：**两家把"状态、执行、授权"三件事拆开的做法与本仓库同向；真正的差距不在分层，而在两个执行细节——凭据可达性和出站默认值。**

---

## 1. 方法与证据分级

| 等级 | 含义 | 本文用法 |
|---|---|---|
| **A（自述）** | 一手材料里对自身机制的描述，且有接口、代码或可下载实现可核对 | 支持"他们这样构造" |
| **A（声明）** | 一手材料里只有文字声明，没有可核对接口 | 只用于"他们这样声称"，不支持机制 |
| **N（厂商数字）** | 厂商自报的比例、倍数、通过率 | 只作背景，不横比、不当基线 |

这与 `research/学术研究与不变量推导.md` 的 A/B/C 不冲突：那里的 A 指论文机制自述，这里的 A（自述）指厂商工程自述。
两者都不是同行评审证据；区别在于厂商材料通常**省略参数与失败样本**，所以本文只吸收结构，不吸收阈值。

本文引用的 10 份一手材料见 §9。日期跨度 2024-12 至 2026-11。

---

## 2. 趋同 1：会话状态在窗口之外

**Anthropic（2026-04，A 自述）**：Managed Agents 把 agent 拆成三个可替换的接口——session（append-only 的事件日志）、harness（调用模型、路由工具调用的循环）、sandbox（执行环境）。
原文的关键句：

> "We virtualized the components of an agent: a session (the append-only log of everything that happened), a harness (the loop that calls Claude and routes Claude's tool calls to the relevant infrastructure), and a sandbox."

> "The session is not Claude's context window… context is durably stored in the session log. The interface, `getEvents()`, allows the brain to interrogate context by selecting positional slices of the event stream."

三个能力被明确点名：从上次停下的位置继续读、回退几条看某个动作之前的上下文、重读某个动作之前的上下文。
这三件事在本仓库分别是：`store.replay`、按 `seq` 切片、`attempt.started` 之前的事件。**命题相同，接口形态不同。**

**本仓库对照**：

| Anthropic 接口 | 本仓库对应 | 状态 |
|---|---|---|
| `emitEvent(id, event)` | `Writer.append` + `ExpectedHead` | 已实现，且更强（CAS + 哈希链） |
| `getSession(id)` | `store.replay(run_id)` | 已实现 |
| `getEvents()` 位置切片 | journal 按 `seq` 读取（内部使用，无公开读接口） | 命题已实现，接口未暴露 |
| harness 崩溃后 `wake(sessionId)` | `resume` 从持久 manifest + journal 恢复 | 已实现（`runner.py:312-341`） |

**裁决**：支持 I5 / I6，不改变任何东西。唯一可借的是**读接口的形状**：把"按位置切片"变成正式的只读 API，会让 L8 的回放测试和外部审计更容易写；但这不是不变量，是接口便利。

---

## 3. 趋同 2：harness 在沙箱之外

**Anthropic（2026-04，A 自述）**：最初把 session、harness、sandbox 放进同一个容器，结果是"养了一只宠物"——容器挂了 session 就丢了；要调试只能进容器开 shell，而容器里往往还有用户数据。

> "The harness leaves the container… It called the container the way it called any other tool: `execute(name, input) → string`."

安全动机写得很直白：

> "In the coupled design, any untrusted code that Claude generated was run in the same container as credentials—so a prompt injection only had to convince Claude to read its own environment."

**OpenAI（2026，A 自述）**：Agents SDK 的架构说明把同一件事说得更绝对：

> "The most important architectural difference: Claude Agent SDK pattern: the harness runs inside the sandbox… New OpenAI Agents SDK pattern: the harness is separate from compute. The trusted application runtime owns the agent loop, tools, approvals, secrets, guardrails, tracing, and business-system access."

**本仓库对照**：kernel 在容器外，executor 在容器内，`Mount` 只挂 `task`（只读）、`skills`（只读）、`workspace`（读写）；`ValidateMount` 禁止挂载 runtime 目录与 docker socket（`adapters/docker.py:279-308`）。
**这一条本仓库与 OpenAI 同侧，且比 Claude Agent SDK 的默认形态更严格。**

但"harness 在外"只解决了**控制面**的隔离，没有解决**凭据面**的隔离。见 §7 R1。

---

## 4. 趋同 3：强制在 OS 边界

**OpenAI（2026-11，A 自述）**：Codex sandbox 的设计原则可以压成四条，每条都能在本仓库找到对应或缺口：

| Codex 的做法 | 原文要点 | 本仓库对应 | 差距 |
|---|---|---|---|
| 统一的 `spawn_command_under_sandbox(program, cwd, env, permission_profile, proxy)` | 跨 macOS/Linux/Windows 同一接口，平台差异在实现里 | `runtime.py` + `adapters/docker.py` 的 `ProcessSpec` | 形态类似，但本仓库只有容器一种实现 |
| 权限档（permission profile）默认保守 | 工作区可写，`.git`/`.codex` 只读；广读；**默认断网** | `ScopeManifest` + 挂载 | **本仓库默认 `bridge`，不是断网** |
| 网络代理在沙箱外，域名规则由代理判定 | "the harness starts a network proxy and configures the sandbox to allow connections to it while blocking direct connections to external hosts" | `egress_proxy` 可选，注入 `HTTP_PROXY` | 有钩子，但默认不启用，且不是强制 |
| 约束被整棵进程树继承 | "Each child process inherits its parent's sandbox constraints" | 容器 = 进程树边界 | 等价 |

另外两条细节值得记，因为它们正好对应本仓库的两个 I：

- **DNS 在放行之后才解析**：`"The proxy therefore resolves the requested hostname only after determining that it is allowed or approved."` 这是 I9（检查即使用）在网络层的实现：先判定，再解析，再连接。本仓库的顺序相反：先按名字判定，再由执行器解析。
- **deny glob 在启动时静态展开**：`"New matching paths are not automatically added to that command's sandbox restrictions."` 这是 I10（声明即执行）的反面教材：声明是动态的，执行是静态快照，两者会分叉。

**Anthropic（2026-05，A 自述）**：Claude Code 用 Seatbelt（macOS）/ bubblewrap（Linux）做 OS 级沙箱，"读允许、工作区内写允许、网络默认拒绝"，自报权限提示减少 84%，并且把 runtime 开源以便审计边界。
**"边界可审计"这句话本身就是一条架构要求**：约束不仅要在执行点，还要能被外部核对。本仓库的对应物是 `scope_digest` 与 `intent.denied` 记录。

**裁决**：支持 I1/I4 的"强制在代码与 OS，不在提示"。但两家都把**出站**当成一等约束；本仓库把出站留给外环配置。这就是 R2。

---

## 5. 趋同 4：批准不可靠，所以用 containment

**Anthropic（2026-05，A 自述 + N 数字）**：

> "Our telemetry showed users approved roughly 93% of permission prompts. The more approvals a user sees, the less attention they pay to each."

结论是他们自己下的：

> "Rather than supervising what the agent does, we supervise what it is *able* to do by enforcing access boundaries."

并且明确说模型层防御不可能 100%：

> "Because models are probabilistic, these shape only what the agent *tends* to do, not what it is theoretically capable of doing."

还有一句对本仓库特别重要的观察：

> "More capable models make fewer mistakes, but they're also better at finding unexpected paths to a goal, often by routing around restrictions nobody thought to write down."

这直接支持两件事：I10（写了但没执行 = 没有约束）与 I1（授权必须在执行点，不能靠"用户会看一眼"）。

**本仓库对照**：没有逐次审批。范围在 Run 创建时声明，`_admit_intent` 与 `_start_attempt` 各判一次。这比"93% 会点同意"的模型强，但也意味着**范围声明本身的正确性**变成了单点风险——这正是 I10 要处理的（字段有执行点或显式 advisory）。

---

## 6. 趋同 5：自评不可信，所以权威在外

**Anthropic（2026-03，A 自述）**：

> "When asked to evaluate work they've produced, agents tend to respond by confidently praising the work—even when, to a human observer, the quality is obviously mediocre."

他们的解法是 generator / evaluator 分离，并把主观标准写成可评分的准则。
**OpenAI（2026，A 自述）**：Codex 的沙箱里，"命令是否越权"由 harness 裁决，不由模型自决；模型只能请求 `with_additional_permissions` 或 `require_escalated`。

**本仓库对照**：`goal_candidate` 只请求裁决；权威是 `proves` 图或外部验证器；执行者的报告不能写终态。
**这一条三家完全同向**，且本仓库更彻底：Anthropic 的 evaluator 仍是模型（只是换了上下文），本仓库的验证器是外部进程（`adapters/verify.py`，argv、无 shell、1 MiB 上限、失败闭合）。

值得记的一个细节：Anthropic 的 evaluator 之所以有效，是因为它**不共享生成者的上下文**，并且评分准则是预先写死的。这解释了为什么本仓库"整份报告接受或拒绝"的回合协议是有效的：拒绝的是报告，不是某句话。

---

## 7. 三条分歧与三条修正

### 7.1 分歧 1：多智能体是算力扩容，不是架构

**Anthropic（2025-06，A 自述 + N 数字）** 的复盘给了三个数：
- 多 agent（Opus 4 主 + Sonnet 4 子）在内部研究评测上比单 agent Opus 4 高 **90.2%**；
- token 用量单独解释 BrowseComp 上 **80%** 的性能方差；
- 多 agent 的 token 约为普通聊天的 **15 倍**，普通 agent 约 4 倍。

同一篇里也写了不适用场景：需要共享同一上下文的任务（大多数编码任务）、agent 间依赖强的任务、实时协调还不成熟。

**裁决**：这三个数放在一起，结论不是"多 agent 更强"，而是"**多 agent 是买更多 token 的一种方式**"。它买的是并行上下文容量，不是正确性。
本仓库不引入多 agent 的理由因此更硬：单靶 CTF 没有可并行的信息面，协调成本直接进预算，而终态权威仍然只有一个。
外环的题间并行不属于这条：那是平台槽位，不是内核语义。

### 7.2 分歧 2：机制会随模型过期（新增 M3）

**Anthropic（2026-03 / 2026-04，A 自述）** 两次讲同一件事：

> "Every component in a harness encodes an assumption about what the model can't do on its own, and those assumptions are worth stress testing, both because they may be incorrect, and because they can quickly go stale as models improve."

具体案例：Sonnet 4.5 会在接近上下文上限时提前收尾（"context anxiety"），他们为此加了 context resets；换到 Opus 4.5，行为消失，resets 变成死重；Opus 4.6 之后进一步删掉 sprint 结构。
方法也给了：**一次删一个组件，看结果怎么变**，而不是一次性重构。

**这对本仓库是一个直接的方法论修正**：I1–I11 里有几条是"补偿模型缺陷"的，有几条是"结构性"的，必须分开记账。

| 不变量 | 性质 | 换模型后是否要重验 |
|---|---|---|
| I1 授权先于执行 | 结构性（动作不可逆） | 否 |
| I2 证据链 | 结构性（观测可污染） | 否 |
| I3 终态权威 | 结构性（成功可自报） | 否 |
| I4 单写者 | 结构性（并发与故障） | 否 |
| I5 窗口外状态 | 结构性（容量有限） | 否，但**渲染上限**要重验 |
| I6 恢复 | 结构性 | 否 |
| I7 预算 | 结构性（资源有限） | 否，但**估算参数**要重验 |
| I8 执行点 + 测试 | 结构性 | 否 |
| I9 检查即使用 | 结构性（TOCTOU） | 否 |
| I10 声明即执行 | 结构性（配置面） | 否 |
| I11 预扣预算 | 结构性 | 否，但**上界估算**要重验 |

结论：**M3 = 每个机制登记它所补偿的模型缺陷；换模型后只重跑"补偿类"的删除测试，结构类不动。**
这条规则不改变任何代码，改变的是实验台账；它挂在 M1（先基线）之后，成为第二条方法规则。

### 7.3 分歧 3：沙箱位置与工具面宽度

Claude Agent SDK 的默认形态是 harness 在沙箱内（工具就是本地进程，文件编辑是直接 syscall，延迟低）；OpenAI 明确改成 harness 在外（工具是受控调用，密钥不进沙箱）。
本仓库与 OpenAI 同侧，代价是工具面窄：执行器只能通过 pi 的会话接口动作，复杂交互要靠脚本包裹（既有 P2 缺口"无交互式工具面"）。

**裁决**：这是**已接受的权衡**，不是缺陷。Anthropic 自己也说耦合形态的收益是"file edits are direct syscalls"，代价是"session lost when container failed"。本仓库选了可靠性，就要接受工具面的窄。

### 7.4 修正 R1：模型网关凭据在沙箱内可达

**事实（代码）**：
- `models.json` 被写进 `<workspace>/.pi/models.json`，权限 0600，写前做 symlink 检查与 `O_NOFOLLOW`（`adapters/pi.py:859-895`）；
- 执行器 `user=f"{_uid()}:{_gid()}"`（`adapters/pi.py:793`），与文件同 uid，**0600 不构成隔离**；
- 写盘前调用 `redactor.redact_json`，能擦掉**已注册**的秘密值（`adapters/pi.py:874-877`）。

**Anthropic 的对照（A 自述）**：

> "The structural fix was to make sure the tokens are never reachable from the sandbox where Claude's generated code runs."

他们的两种做法：Git token 只在沙箱初始化时用于 clone，然后 wired 到 remote；MCP 的 OAuth token 存在沙箱外的 vault，由代理按 session 取用，"The harness is never made aware of any credentials."

**OpenAI 的对照（A 自述）**：Trusted runtime 拥有 secrets；沙箱只拿到 scoped compute。

**本仓库的处境**：pi 必须在容器内调用模型网关，所以网关凭据（或等价 token）必须在容器内可用。这是"harness 在外"没有覆盖的那一半。
**可选修法（不外推为论文机制）**：
1. 最小：把网关凭据登记为 redactor 的注册值，`redact_json` 后 `models.json` 不含凭据；代价是 pi 无法直连网关，需要外部代理；
2. 结构：模型调用走沙箱外的代理（进程内或本地 socket），容器只拿到短时效、按 session 绑定的 token，泄漏后可吊销；
3. 兜底：`run.created` 记录 `credential_scope`，在报告里能回答"这次 Run 的凭据在哪个信任域"。

**这不是 I 级不变量**，因为它是"凭据放置"的实现选择，不是控制流性质。但如果要在文档里说"容器隔离"，就必须同时说清楚凭据在哪。**不能一边说隔离，一边把 token 放进被隔离的一侧。**

### 7.5 修正 R2：出站默认值

**事实（代码）**：
- `network = getattr(agent, "network", "") or "bridge"`（`adapters/pi.py:745`）；
- 只有 `target_runtime.egress_proxy` 存在时才注入代理环境变量（`adapters/pi.py:755-760`）；
- 范围门判的是**提议里的目标**（`ScopeManifest.check`），不是**实际出站连接**；全包无 DNS 解析（`grep getaddrinfo` 为空）。

**OpenAI 的对照（A 自述）**：`:workspace` 档默认断网；需要网络时走沙箱外代理，域名规则在代理里判，DNS 在放行之后才解析；`(deny default)` 是基础策略。

**裁决**：本仓库的 I1 在"提议"层是闭合的，在"连接"层不是。一个被注入的执行器可以：
- 用 IP 直连范围外主机（容器有 bridge 网络）；
- 用 DNS 查询把数据编码出去（范围门看不到）；
- 把目标返回的内容转发到外部（若目标本身可控）。

**建议（不是不变量，是外环默认值）**：比赛配置里把 `network` 设成 `none`，只对 `target.addresses` 开放；或启用 `egress_proxy` 并把 allowlist 设为 scope 的 CIDR。若做不到，至少在 `run.created` 记录 `network_policy`，让"这次 Run 的出站边界是什么"可回答。

这与 I10 同源：**声明了范围，就要有执行点；执行点不在准入，就在网络。**

### 7.6 修正 R3：机制台账（M3）

见 §7.2。落地形式是一张表，不是代码：

| 机制 | 补偿的模型缺陷 | 证据 | 换模型后重验 |
|---|---|---|---|
| 有界渲染 80/200 | 长上下文注意力衰减 | Anthropic context rot（A 自述） | 是 |
| 计划者/执行者分离 | 自评偏正 | Anthropic generator/evaluator（A 自述） | 是（评估器是否仍必要） |
| 回合整份接受/拒绝 | 局部修修补补 | 本仓库测试 | 否（结构性） |
| context resets | context anxiety | Anthropic 已删除（A 自述） | **已过期，不引入** |

最后一行是重点：**Anthropic 已经把一个曾经有效的机制删掉了，因为它补偿的缺陷消失了。** 本仓库没有任何理由认为自己不会遇到同一件事。

---

## 8. 明确不进入架构的东西

| 机制 | 出处 | 为什么不进入 |
|---|---|---|
| Managed Agents 的托管接口（`provision` / `wake` / `getEvents`） | Anthropic 2026-04 | 需要多租户托管平台；本仓库是单进程 SDK。可借的是接口形状，不是服务 |
| Skills 渐进披露 | OpenAI Agents SDK、Anthropic | 本仓库无技能注册表；`skills` 是只读挂载，不是可发现的能力市场 |
| auto mode / 分类器自动批准 | Anthropic 2026-05 | 概率防御，自报 83% 拦截率；与 I3"终态无模型位置"冲突。可做提示过滤，不做授权 |
| CoT 监控 | OpenAI 2026（内部 coding agent 监控） | 需要 reasoning trace 的访问权；本仓库的模型输出是黑盒报告。且 OpenAI 自己说监控者可能被 agent 检查甚至修改 |
| 多智能体编排 | Anthropic 2025-06 | 见 §7.1；买的是 token 与并行上下文，不是正确性 |
| 沙箱内的直接文件编辑 | Anthropic（Claude Agent SDK 形态） | 与"harness 在外"冲突；换来的是低延迟，不是可靠性 |

最后一条要说明白：这不是说 Anthropic 错了，而是**两个目标函数不同**。Claude Code 优化交互延迟与开发者体验；本仓库优化终态可审计与不可绕过。同一篇 Anthropic 文章里，"session lost when container failed"就是他们为耦合付的代价。

---

## 9. 可证伪实验 E8–E10

**E8 凭据可达性（R1）**
在 executor 容器内执行一次带认证的模型网关调用，凭据取自 `/workspace/.pi/models.json`。
判据：调用必须失败（401/403），或 `models.json` 中不含任何 redactor 注册值。
失败条件：容器内能用该文件里的凭据成功调用网关。今天大概率会失败（取决于 `models_json` 是否携带未注册的 token）。

**E9 出站边界（R2）**
在 executor 内 `curl` 一个不在 scope 内的公网地址（例如 `https://example.com`），并做一次 DNS 查询。
判据：连接失败；DNS 查询被阻断或只返回 allowlist 内名称。
失败条件：任一成功。今天在 `network=bridge` 下会成功。

**E10 删除测试（M3）**
把板渲染上限从 80/200 降到 40/100，跑一次 MCL 夹具 + 一次真实模型运行。
判据：MCL 全绿；真实运行的终态与证据链不变（允许变慢）。
失败条件：出现新的 `reason.rejected` 或终态改变——说明上限是负载项，需要登记进 M3 台账。
这个实验不证明"更小更好"，只回答"这个数字是不是承重"。

---

## 10. 引用总表（一手材料）

| # | 材料 | 日期 | 等级 | 用于支持 | 不用于支持 |
|---|---|---|---|---|---|
| 1 | Anthropic, *Scaling Managed Agents: Decoupling the brain from the hands* | 2026-04-08 | A（自述） | session/harness/sandbox 三分解；harness 出容器；凭据不进沙箱；机制会过期 | TTFT 降幅（N） |
| 2 | Anthropic, *How we contain Claude across products* | 2026-05-25 | A（自述） | containment > supervision；93% 批准率；Seatbelt/bubblewrap；trust dialog 漏洞类 | 0.1% / 5–6% / 83%（N） |
| 3 | Anthropic, *Harness design for long-running application development* | 2026-03-24 | A（自述） | 每个组件都编码一个模型缺陷假设；一次删一个；自评偏正；resets 被删 | 具体应用产物 |
| 4 | Anthropic, *Effective context engineering for AI agents* | 2025-09-29 | A（自述） | context rot；最小高信号 token 集；压缩/笔记/子 agent 的取舍 | 具体阈值 |
| 5 | Anthropic, *Building effective agents* | 2024-12-19 | A（自述） | workflow vs agent；最简方案；只在可证明有效时加复杂度 | 具体框架推荐 |
| 6 | Anthropic, *How we built our multi-agent research system* | 2025-06 | A（自述）+ N | 多 agent 是 token 扩容；15× 成本；编码任务并行度低 | 90.2% / 80% 方差（N） |
| 7 | OpenAI, *The next evolution of the Agents SDK* | 2026 | A（自述） | model-native harness + native sandbox；受信运行时持有 loop/审批/密钥/追踪 | 客户引语 |
| 8 | OpenAI, *Inside the Codex sandbox* | 2026-11-18 | A（自述） | 权限档；默认 deny；沙箱外代理；DNS 后置解析；进程树继承；残余风险清单 | 平台性能数字 |
| 9 | OpenAI, *Building a safe, effective sandbox to enable Codex on Windows* | 2026 | A（自述） | 环境变量代理只是 advisory；必须有 OS 级强制 | 具体 Windows 实现 |
| 10 | OpenAI, *How we monitor internal coding agents for misalignment* / *Evaluating CoT monitorability* | 2026 | A（自述） | 监控作为纵深防御；监控者本身可被 agent 检查或修改；可监控性会衰减 | 内部事件细节 |

补充说明：第 6 条的数字与第 2 条的数字都是厂商自报，且条件不同（研究任务 vs 编码产品），**不可互相比较，也不可与本仓库的夹具结果比较**。

---

## 附录：本文核对过的代码事实

| # | 事实 | 位置 |
|---|---|---|
| 1 | `models.json` 写入 workspace 的 `.pi/`，0600、`O_NOFOLLOW`、写前 redact | `adapters/pi.py:859-895` |
| 2 | 执行器以宿主 uid/gid 运行，与 0600 文件同权限主体 | `adapters/pi.py:793` |
| 3 | `HOME=/workspace`、`PI_CODING_AGENT_DIR=/workspace/.pi` | `adapters/pi.py:754-755` |
| 4 | executor 默认 `network="bridge"`；`egress_proxy` 才注入代理变量 | `adapters/pi.py:745-760` |
| 5 | 挂载只有 task（ro）、skills（ro）、workspace（rw） | `adapters/pi.py:769-771` |
| 6 | 容器禁挂 runtime 目录与 docker socket | `adapters/docker.py:279-308` |
| 7 | 范围判定按名字/端口/类别/时间窗，无解析 | `core/scope.py:124-158`、`229-245` |
| 8 | resume 从 journal 取 manifest，不取调用方传入的 | `kernel/runner.py:312-341` |
| 9 | 预算为事后结算 | `kernel/controller_attempts.py:603-622` |
| 10 | 验证器 argv、无 shell、1 MiB、失败闭合 | `adapters/verify.py` 模块头 |
