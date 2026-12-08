# ADR 0011: 可执行知识库作为编译期制品，按内容寻址

- Status: Proposed (v6)
- Date: 2026-12-08
- Deciders: Red Harness maintainers
- Related: [v6 架构](../v6/architecture.md), [v6 协议](../v6/protocol.md), [双图 + 知识调研](../../research/pentest-agent-architecture-fusion.md), [工具链与漏洞库](../toolchain-vulnkb-c2.md)

## Context

调研（`docs/research/pentest-agent-architecture-fusion.md`）与仓库自身复盘给出同一结论：

- PentestLLMAgent 的消融里，去掉可执行知识（EKG-CG）使平均成功率从 55.6% 掉到 **9.3%**，降幅大于去掉计划图（19.9%）与分层架构（27.1%）。
- `docs/design/toolchain-vulnkb-c2.md` 记录：镜像内 nuclei 模板数为 0（构建期无网时 `nuclei -update-templates` **静默成功**），直接解释了一整族「产品指纹 → 已知漏洞」任务全 0 flag。

也就是说：**知识缺失是本仓库已被真机证实的一类失败，而不只是论文里的一个模块。**

但「把命令库塞进 agent」有四个必须先定的问题：

1. **制品 vs 代码**：命令是字符串还是可执行内容？谁负责验证它在这个环境能跑？
2. **供应链**：`e_i` 是可执行命令。库被改写等于任意命令执行；镜像内的库被替换时，过去的审计结论全部失效。
3. **时效与体积**：500 条命令是论文实验环境的特化产物，跨发行版不可迁移；把大库塞进二进制会拖慢构建与发布。
4. **权威边界**：知识只能影响「下一步做什么」，不能影响「什么算成功」。否则一个被投毒的条目可以直接产出 goal_candidate。

## Decision

1. **知识是 pack 的编译期制品，不是运行时依赖。**
   pack 通过 `//go:embed` 携带自己的库；没有下载、没有 `-update` 子命令、没有构建期网络。加载失败即注册失败（fail closed）——直接针对 nuclei 那次「静默空库」失败模式。

2. **按内容寻址，而不是按路径信任。**
   每个条目有稳定的 `id`，其 `command` 的 SHA-256 由库在加载时计算（不读文件里的自述哈希）。库整体再有一个 canonical-JSON 的 SHA-256 作为 `digest`。
   **不把库 digest 写进 `PackRef`**：`PackRef.Digest` 只覆盖 `id@version`，改动会改变所有已存 Project 的规范编码并让 `resume/verify` 失败。库的版本跟随 pack 的 `Version` 走（同一 pack 版本 = 同一库），条目哈希在**每次使用时**记入 Intent payload，这才是审计真正需要的粒度：能回答「这次跑的是哪一条命令」。

3. **知识只进入 prompt 与 payload，不进入图。**
   dispatcher 在渲染 prompt 时把候选条目（`id`、`service`、版本约束、命令哈希、命令本体）作为独立块注入；planner/operator 可以在 Intent payload 里声明 `knowledge: {id, sha256}`。
   dispatcher 在派发前校验：声明的 `id` 必须存在，声明的 `sha256` 必须等于库里的实际值，否则 **release(released)** 并留 reason。被篡改的条目不可能获得执行。

4. **执行仍走 worker → Fact → 证据路径。**
   知识不产生 Fact、不产生 goal_candidate、不改变完成权威。worker 跑完命令后仍要提交结构化 `ConclusionFacts` 与 `evidence_refs`，否则 `EvidencePolicy` 拒绝。

5. **匹配是「服务 + 版本前缀」，不是完整区间求解。**
   库内条目声明 `service` 与 `version_prefix`（banner 前缀，如 `2.3.4`）。这是种子级实现，明确不承诺 semver 区间语义——完整区间匹配需要版本代数，属于后续工作；把它做成「看起来精确」的假实现比不做更危险。

6. **库是种子，不是产品。**
   首版只收录少量可直接验证的条目，作为接口与审计链的证明；规模扩张必须伴随 curation 流程（来源、验证环境、复核人），不能靠批量抓取。

## Consequences

### Positive

- 知识缺失从「部署期偶然」变成「构建期确定」：库缺失或条目损坏会让 pack 注册失败，而不是让 agent 静默退化成猜。
- 审计可回答「当时跑了哪条命令」，且条目被改写后旧的 Intent payload 与库哈希不再匹配，能被发现。
- 不触碰 `PackRef`/schema，已存 Project 不受影响。

### Negative / costs

- 库随二进制增长；换库必须发版（这是刻意的：知识变更应该可追溯到一个构建）。
- 条目 curation 成本高，首版覆盖面必然很窄；相比论文的 ~500 条，本仓库首版只有个位数条目，收益不可与论文数字直接比较。
- 版本前缀匹配会漏掉真实存在的受影响版本；需要后续引入区间语法与测试集。

### Rejected alternatives

- **运行时下载/更新知识库**：复现 nuclei 空库失败模式，且引入未固定内容的执行来源。
- **把库 digest 写进 PackRef**：会改变已存 Project 的规范编码（见 AGENTS.md 的持久化兼容规则），迁移成本远大于收益。
- **让 LLM 生成命令并在 KB 未命中时直接执行**：这正是「命令生成幻觉」本身；未命中应退回常规探索，而不是伪造知识。
- **把知识条目建成图节点**：会让知识成为可被 `intents.create` 引用的前提，等于给只读知识写入权。
