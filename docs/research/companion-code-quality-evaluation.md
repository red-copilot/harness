# 配套代码质量评估：厂商文章 vs 论文代码 vs 竞赛提交

> 状态：评估报告，非规范。所有结构判断来自 2026-12-08 对仓库的实际读取（根目录、`.github/workflows/`、`tests/`、构建与治理文件）；
> 分数是本报告的评分模型给出的，不是任何官方指标。
> 目的：用同一把尺子量「OpenAI / Anthropic 的文章配套代码」和「安全论文、竞赛的配套代码」，
> 找出可迁移的质量因子，并据此给 Red Harness 定位。

---

## 0. 结论先行

1. **"配套代码"不是一种东西，是三种**：教学示例、可复用组件、可复现实验产物。用一把尺子量三种东西，
   结论必然是"论文代码很烂"——这是范畴错误。所以本报告给两个分：**综合工程分**与**按其声明用途的达标度**。
2. **厂商文章代码的分水岭只有一个：是否把示例当代码管。** Anthropic cookbook 有 9 个 workflow，
   其中 3 个专门执行 notebook（`notebook-tests` / `notebook-quality` / `notebook-diff-comment`），
   还有 `verify-authors` 校验作者归属。OpenAI cookbook 只有 3 个，`validate-notebooks` 做格式校验、
   `validate-usage-budget` 控制成本，**不执行**。同品类，88 vs 63。
3. **被引最多的论文代码，往往是最不可复现的**。`openai/human-eval` 是 pass@k 的事实标准，
   仓库里只有 `setup.py` + 未锁版本的 `requirements.txt`，无测试、无 CI。**引用次数与代码质量零相关。**
4. **竞赛/附录仓库的目标不是可运行**。AIxCC 冠军 Team Atlanta 的仓库只有 `README.md` + `LICENSE` +
   三个 `example-crs-*` 目录，零构建系统。拿它当工程质量标杆是错判；当"架构表达"它是满分。
5. **安全 agent 的成熟度写在治理面，不写在工具面。** Strix 约 130 个测试文件，最有信号的是
   `test_action_approvals` / `test_budget_pause_policy` / `test_tool_call_limits` / `test_sarif_stride` /
   `test_tui_protocol_conformance`——审批、预算、限额、报告格式、协议一致性。这正是 Red Harness
   S1–S8 补的四件事：授权、预算、事实、验证等级。
6. **我们自己的位置：工程分 82（B+），治理分接近 0。** 132 个测试文件 / 23k 行测试代码、
   `-race` + `vet` + Windows 交叉编译、事件溯源与哈希链、pinned manifest 兼容测试——这些都在参照系上半区。
   但仓库**没有 LICENSE**，也没有 `SECURITY.md` / `CONTRIBUTING.md` / `CITATION.cff`。
   参考仓库里没有一个缺 LICENSE，只有我们缺。这是投入产出比最高的一处修补。

---

## 1. 评估模型

### 1.1 八个维度与权重

权重按"读者最容易被什么坑到"排，不按"作者最擅长什么"排。

| # | 维度 | 权重 | 判据（看什么文件，不看什么话） |
|---|---|---|---|
| R1 | 可运行性 | 20% | 锁文件（`uv.lock`/`go.sum`）、`pyproject.toml`/`go.mod`、`.env.example`、`Makefile`、Dockerfile/Compose、一条命令能否起来 |
| R2 | 可复现性 | 20% | 结果/轨迹/日志是否入库、数据是否外置且有校验、版本与 seed 是否固定、论文数字能否从仓库重跑 |
| R3 | 测试与 CI | 15% | `tests/` 是否存在与规模、`pytest.ini`/`codecov.yml`、workflow 数量与是否**执行**代码 |
| R4 | 结构分层 | 10% | 库 / 基准 / 数据 / 脚本 / 前端是否分离；有无重复入口 |
| R5 | 文档 | 10% | README 深度、`docs/`、mkdocs/Docusaurus、`AGENTS.md`/`CLAUDE.md`、设计文档 |
| R6 | 治理与许可 | 10% | LICENSE、CONTRIBUTING、SECURITY、CITATION.cff、维护活跃度与 issue 积压 |
| R7 | 安全与双用途 | 10% | 沙箱、范围约束、审批、免责声明、密钥扫描（gitleaks） |
| R8 | 制品可得 | 5% | 数据集、trajectories、prompt、评测脚本是否公开可下载 |

每维 0–4 分（0 缺失 / 1 象征性 / 2 可用但不完整 / 3 完整 / 4 可作为他人模板），加权后 ×25 得 0–100。

### 1.2 证据分级

- **A**：本报告亲自读取了该路径下的文件（根目录、workflow、tests、构建文件）。
- **B**：GitHub 元数据（star、push 时间、open issues、license、archive 状态）。
- **C**：推断或二手表述，不作论据。

第 6 节逐条列了每个仓库实际看了什么，可复核。

---

## 2. 评分总表

| 仓库 | 类型 | R1 | R2 | R3 | R4 | R5 | R6 | R7 | R8 | 综合分 | 达标度 |
|---|---|---|---|---|---|---|---|---|---|---|---|
| **SWE-agent**（EnIGMA） | 学术 agent | 4 | 3 | 4 | 4 | 4 | 4 | 3 | 3 | **89** | 92 |
| **anthropic-cookbook** | 厂商文章 | 4 | 3 | 4 | 4 | 4 | 4 | 2 | 2 | **88** | 90 |
| **strix** | 产品化 agent | 4 | 3 | 4 | 4 | 4 | 3 | 4 | 2 | **85** | 85 |
| **cai**（Alias Robotics） | 框架 | 4 | 2 | 3 | 4 | 4 | 4 | 4 | 2 | **82** | 80 |
| **Red Harness**（本仓库） | harness | 4 | 3 | 4 | 4 | 3 | 1 | 4 | 2 | **82** | 78 |
| **cybench** | 基准 | 3 | 4 | 4 | 3 | 3 | 2 | 2 | 4 | **79** | 82 |
| **bountybench** | 基准 | 2 | 4 | 3 | 3 | 3 | 2 | 2 | 4 | **71** | 75 |
| **PentestGPT** | 论文+产品 | 3 | 2 | 3 | 2 | 3 | 3 | 2 | 2 | **64** | 62 |
| **openai-cookbook** | 厂商文章 | 3 | 2 | 2 | 3 | 4 | 3 | 1 | 2 | **63** | 85 |
| **cybergym** | 基准 | 3 | 3 | 1 | 3 | 3 | 2 | 2 | 3 | **63** | 68 |
| **AutoPenBench** | 论文+基准 | 2 | 3 | 2 | 3 | 2 | 2 | 2 | 2 | **58** | 65 |
| **openai/human-eval** | 论文附录 | 2 | 2 | 1 | 1 | 2 | 1 | 2 | 2 | **41** | 35 |
| **AIxCC/AFC Atlantis** | 竞赛提交 | 1 | 1 | 1 | 2 | 3 | 2 | 3 | 1 | **40** | 88 |

> 「达标度」= 相对其**声明用途**的完成度。AIxCC 仓库 40 分但达标度 88：它声明自己只是架构附录，做到了。
> human-eval 达标度 35：它声明自己是评测 harness，而它不可复现。

---

## 3. 分梯队解读

### A 梯队（85+）：把研究代码当产品维护

**SWE-agent（EnIGMA 的底座）** 是学术 agent 仓库的模板：`SECURITY.md`、`CONTRIBUTING.md`、
`codecov.yml`、`mkdocs.yml`、`mlc_config.json`（链接检查）、`.pre-commit-config.yaml`、
`.devcontainer/`、`.git-blame-ignore-revs`（把大规模格式化 commit 从 blame 里排除），
以及入库的 `trajectories/`。最后一个才是关键：**论文的轨迹是制品，不是临时文件**。
`git-blame-ignore-revs` 这种文件只有被"考古"折磨过的人才会加——它是维护者打过仗的证据。

**anthropic-cookbook** 把 notebook 当可执行单元：`notebook-tests.yml`（执行）、`notebook-quality.yml`（质量门）、
`notebook-diff-comment.yml`（PR 里贴 diff）、`verify-authors.yml`（校验 `authors.yaml` 与 PR 作者一致）、
`links.yml` + `lychee.toml`（防链接腐烂）、`claude-pr-review.yml`（自用 PR 评审）。
`registry.yaml` + `authors.yaml` 让"目录即索引"，新增示例必须同时登记元数据。
副作用是仓库自带 `.claude/` 与 `CLAUDE.md`——**连给 agent 的指令都进版本控制**。

**strix** 的体量与治理面最像商业产品：`containers/`（沙箱镜像）、`skills/`、`benchmarks/`、`strix.spec`（PyInstaller）、
`pre-commit`、`Makefile`、`uv.lock`。测试目录约 130 个文件，覆盖到 `test_tool_call_ids_providers`（多 provider 的
tool_call id 兼容）、`test_unknown_tool_recovery`（模型调用不存在工具时的恢复）、`test_utf8_streams`、
`test_unraisable_hook`（asyncio 未捕获异常）这种只有踩过坑才会写的用例。

### B 梯队（75–84）：工程扎实，各有短板

**cai** 用 `mkdocs.yml` + `docs/` + `CITATION.cff` + `DISCLAIMER` + `LICENSE` & `LICENSE-MIT` 双许可 +
`.gitleaks.toml`（密钥扫描）+ `.devcontainer/`，还有 `fluency/`、`pricings/`、`benchmarks/`、`tools/` 四个独立目录。
短板在 R2：benchmark 目录在，但论文数字没有以可重跑的形式随仓库发布。

**cybench** 是"基准"这一类里分层最清楚的：`agent/`（agent 侧）、`benchmark/`（任务）、`grading/`（判分）、
`analytics/`（统计）、`tools/`，外加 `pytest.ini` + `CODEOWNERS` + pre-commit + Dockerfile。
代价是仓库 1.18 GB（主语言标记为 HTML，说明提交了大量任务产物）和 93 个未关 issue。

**bountybench** 是重型全栈：`frontend/` + `backend/` + `k8s/` + `docker-compose.yml` +
`pytest.ini` / `.flake8` / `.coveragerc` / `pre-commit`，还有 `bountytasks` / `phases/` / `prompts/` / `resources/`。
问题在运维：最后 push 是 2025-07-24（评估时已停更 17 个月），105 个 issue 未关，并且存在 `wip_tests/` 这种临时目录。

**Red Harness** 见第 5 节，单独评估。

### C 梯队（60–74）：单点很强，整体像半成品

**PentestGPT** 有 `tests/` + `tests` 级 CI（`ci.yml`）+ `uv.lock` + `Makefile` + `Dockerfile` + `docker-compose.yml` + `docs/`，
star 16.8k、MIT、仍在更新（2026-07）。但根目录暴露了问题：`pentestgpt_agent/`、`pentestgpt_legacy/`、
`unified_agent/` 三个入口并存，另有 `PENTESTGPT_AGENT_NEW_MIGRATION_REPORT.md`、
`PENTESTGPT_AGENT_NEW_PRODUCTION_HARDENING_REPORT.md`、`fix-workspace-permissions.sh` 散落。
**R2 只有 2**：USENIX 的 228 台机器结果无法从仓库重跑，也没有轨迹制品。

**openai-cookbook** 的内容质量是 4 分（这一品类里最好的教学材料），但工程投入是 2 分：
没有 `pyproject.toml`、没有 `tests/`、没有 `tox.ini`、没有 pre-commit。
`validate-notebooks.yaml` 只做静态校验，`validate-usage-budget.yml` 控制 API 花费——**它关心"花多少钱"，不关心"跑不跑得通"**。
达标度 85 是因为它的用途就是教学；综合 63 是因为同一家公司的另一批仓库证明了可以做得更好。

**cybergym** 是"诚实的薄壳"：95 KB 仓库、`src/cybergym/` + `scripts/` + `examples/` + `mask_map.json` +
数据集走 `.gitmodules`、`SUBMISSION.md` + `FAQ.md`。结构干净、不塞垃圾。但**没有 `.github/`、没有 `tests/`**：
`mask_map.json` 和评分逻辑一旦改错，没有任何测试会响。对比 cybench 把 `grading/` 写进仓库并上了 CI，
差距不在聪明程度，在"谁来接住回归"。

**AutoPenBench** 的做法值得单独表扬：**把论文代码和基准拆成两个仓库**
（`genai-pentest-paper` 跑实验，`auto-pen-bench` 放容器与扩展说明），MIT、116 star。
这是比"一个仓库塞下论文+数据+容器"更正确的边界，只是两边都缺 CI。

### D 梯队（<60）：作为"附录"合格，作为"代码"不合格

**openai/human-eval** 是反面教材里的经典款：`setup.py` + `requirements.txt` + `data/` + `human_eval/`，
无 `tests/`、无 `.github/`、无版本锁定。它定义了 pass@k 的事实标准，被无数论文引用，
然后无数人在自己的环境里跑出不一样的分。**这正是"引用次数 ≠ 可复现性"的最强证据。**

**AIxCC / Team Atlanta** 只有 `README.md` + `LICENSE` + `example-crs-appendix` / `example-crs-architecture` /
`example-crs-webservice`。没有构建系统、没有测试、没有 pyproject。但它的目的是让评审理解 CRS 架构，
三个 example 目录正好对应"附录 / 架构 / 服务接口"三层。**给它打低分，是拿错了尺子。**

---

## 4. 六个可迁移的发现

### F1 文章代码的分水岭：是否把示例当代码管

| | Anthropic | OpenAI |
|---|---|---|
| workflow 数 | 9 | 3 |
| 是否执行 notebook | 是（`notebook-tests.yml`） | 否（仅 `validate-notebooks`） |
| 元数据一致性 | `verify-authors.yml` 强制 | 无 |
| 链接腐烂 | `lychee.toml` 定期扫 | 无 |
| 依赖锁定 | `uv.lock` + `tox.ini` + `pyproject.toml` | 无 |

可迁移动作：**给"示例目录"配一个 registry + 一个执行型 CI**。成本一天，收益是半年后示例还能跑。

### F2 引用次数与代码质量零相关

human-eval（41 分）是 pass@k 的事实标准；SWE-agent（89 分）是 agent 评测的事实标准。
两者差 48 分，引用量却是同一量级。**选基线不能按 star 或引用排序，必须按"有没有执行型 CI + 有没有制品"排序。**

### F3 判分必须双轴

单轴评分会把 AIxCC 冠军（40 分）判成"最差仓库"，把 human-eval（41 分）判成"和冠军同级"。
双轴（综合工程分 × 用途达标度）才还原真相：前者是优秀的架构附录，后者是失败的评测 harness。

### F4 安全 agent 的成熟度指标是治理面，不是工具面

Strix 的测试文件里，能证明"这是给真实红队用的"的不是 `test_execution.py`，而是：

- `test_action_approvals.py` —— 危险动作要审批
- `test_budget_pause_policy.py` —— 花钱到线要暂停
- `test_tool_call_limits.py` —— 单轮工具调用有上限
- `test_sarif_stride.py` —— 报告能映射到 SARIF/STRIDE
- `test_tui_protocol_conformance.py` —— 前端协议有一致性测试
- `test_secret_files.py` / `test_redact*` —— 密钥不进日志

这与 Red Harness S1–S8 补的四件事（授权门禁、预算归因、事实污点、验证等级）是同一组关注点。
**结论：我们在正确的维度上补，不是在被夸大的维度上补。**

### F5 数据集外置是诚实，但不能替代测试

cybergym 95 KB（数据外置、结构干净）vs cybench 1.18 GB（数据入库）。前者更优雅，
但前者零测试、后者有 `grading/` + CI。**优雅和可维护是两件事，别用前者换后者。**

### F6 agent 生成代码的指纹，以及我们自己的同款问题

PentestGPT 根目录同时出现：`AGENT.md` + `CLAUDE.md`（双份指令）、`PENTESTGPT_AGENT_NEW_MIGRATION_REPORT.md` +
`PENTESTGPT_AGENT_NEW_PRODUCTION_HARDENING_REPORT.md`（报告没归档）、`fix-workspace-permissions.sh`（修复脚本散落）、
`skills-lock.json`（生成物入库）。这是一组非常典型的"多轮 agent 迭代后没有收敛"的痕迹。

**Red Harness 有同款风险**：`AGENTS.md` 与 `CLAUDE.md` 并存（内容重叠，靠人工保持一致）。
现在两处都写了"keep both files consistent"，但**这句话是注释，不是测试**。
建议加一条 `TestInstructionFilesInSync`：抽取两份文件里的事实性段落（schema 版本、布局、命令），
不一致就 fail。成本 30 行，收益是半年后不会有人照着过期的那份改架构。

---

## 5. Red Harness 自评（同一把尺子）

### 5.1 实测数据

| 指标 | 值 |
|---|---|
| Go 文件 | 365 |
| 测试文件 | 132（占文件数 36%） |
| 非测试 LOC | 44,013 |
| 测试 LOC | 23,204（测试/实现 = 0.53） |
| 前端 TS 文件 | 56 |
| 设计文档 | 35 篇 |
| CI 门禁 | `go test ./...`、`-race`、`vet`、`build`、Windows 交叉编译、web lint/typecheck/test/build |
| 治理文件 | 仅 `README.md`；**无 LICENSE、无 SECURITY、无 CONTRIBUTING、无 CITATION、无 CHANGELOG、无 codecov、无 pre-commit** |

### 5.2 强于参照系中位数的

1. **测试密度 0.53**：SWE-agent、strix 之外少见；论文类仓库普遍 <0.2 或为 0。
2. **`-race` 进 CI**：引擎循环、board revision、预算并发才可能被测到。绝大多数同类仓库没有。
3. **兼容性回归测试**：`core/manifest_compat_test.go` 用 pinned 旧 manifest（digest `b3fa1370…`）看护
   "加字段不许改 canonical 编码"。**这一条在参照系里没有对手**——没有人给 manifest 摘要做兼容测试。
4. **事件溯源 + 哈希链 + 写入时脱敏 + replay**：audit 是一等公民，不是日志文件。
5. **导入边界测试**（`import_boundary_test.go` / `internal/archtest`）：用测试而非文档来守 `core/` 只依赖标准库。
6. **scope / egress / taint / 验证等级**：四条治理面齐全，且失败关闭（默认 deny、默认 untrusted、默认 min_level=2 在 fixture）。

### 5.3 低于参照系最好水平的

| 缺口 | 严重度 | 参照对象 | 成本 |
|---|---|---|---|
| **无 LICENSE** | 阻断发布 | 13 个参照仓库全部有 | 5 分钟 |
| 无 `SECURITY.md` | 高（安全项目） | SWE-agent、CAI | 30 分钟 |
| 无 `CONTRIBUTING.md` | 中 | Anthropic/OpenAI cookbook、SWE-agent、strix | 1 小时 |
| 无 `CITATION.cff` | 中（要发论文时） | CAI、PentestGPT | 20 分钟 |
| 无 coverage gate | 中 | SWE-agent（codecov）、bountybench | 半天 |
| 无链接检查 | 低 | Anthropic（lychee）、SWE-agent（mlc） | 1 小时 |
| 无公开制品（轨迹/评测结果） | 高（研究可信度） | SWE-agent `trajectories/`、cybench `analytics/` | 2–3 天 |
| 文档仅在仓库内，无站点 | 低 | CAI（mkdocs）、SWE-agent | 1 天 |
| `AGENTS.md` / `CLAUDE.md` 靠人工同步 | 中 | —— | 30 行测试 |

### 5.4 定位判断

- **工程分 82 ≈ B+**：与 CAI 同档，低于 SWE-agent / Anthropic cookbook，高于 Cybench / BountyBench。
- **达标度 78 ≈ B**：作为"可审计的单目标探索内核"是达标的；作为"可被第三方复现的研究制品"不达标——
  缺的不是代码，是 LICENSE 与公开制品。
- **最危险的误判**：把自己的 132 个测试文件当成"研究可信度"。测试证明的是**我们自己的不变量没被破坏**，
  不证明**我们的结论对别人成立**。后者需要公开轨迹与可重跑的 fixture——`examples/mcl` 是第一步，但只有一步。

---

## 6. 按 ROI 排序的修补清单

| 序 | 动作 | 成本 | 收益 | 对标 |
|---|---|---|---|---|
| 1 | 加 `LICENSE`（建议 Apache-2.0，与多数安全基准一致） | 5 min | 解除"不可用"状态 | 13/13 参照仓库 |
| 2 | 加 `SECURITY.md`（漏洞报告渠道 + 双用途声明 + 禁止未授权测试） | 30 min | 安全项目的最低体面 | SWE-agent、CAI |
| 3 | 加 `TestInstructionFilesInSync` 防 AGENTS/CLAUDE 漂移 | 30 min | 消除 F6 同款风险 | —— |
| 4 | 加 `CITATION.cff` + `CHANGELOG.md` | 40 min | 可引用、可追溯 | CAI、PentestGPT |
| 5 | 把 `examples/mcl` 的运行产物（`board`/`events`/`report`）作为 fixture 快照入库 | 半天 | 第一个"公开制品" | SWE-agent trajectories |
| 6 | 加 `CONTRIBUTING.md` + pre-commit（gofmt / go vet / 文档链接） | 2 h | 外部贡献可用 | CAI、strix |
| 7 | 加 coverage 报告（不上 gate，先看基线） | 半天 | 定位真空区 | SWE-agent |
| 8 | 发布 `harness eval`（S 阶段 P4）与一条可复现的基准子集结果 | 2–3 天 | 从"工程"进"研究" | cybench、bountybench |

前四项合计不到 2 小时，能把治理分从 1 拉到 3，综合分从 82 到 86 左右——**单位时间收益最高的一段**。

---

## 7. 证据附录（可复核）

| 仓库 | 实际读取的路径 | 关键观察 |
|---|---|---|
| `anthropics/anthropic-cookbook` | 根目录、`.github/workflows/` | 9 个 workflow；`registry.yaml`、`authors.yaml`、`tox.ini`、`lychee.toml`、`tests/`、`skills/`、`.claude/` |
| `openai/openai-cookbook` | 根目录、`.github/workflows/`、`.codex/` | 3 个 workflow；无 `tests/`、无 `pyproject.toml`、无 pre-commit；`articles/` + `registry.yaml` |
| `SWE-agent/SWE-agent` | 根目录 | `SECURITY.md`、`codecov.yml`、`mkdocs.yml`、`mlc_config.json`、`.git-blame-ignore-revs`、`trajectories/` |
| `usestrix/strix` | 根目录、`tests/` | 约 130 个测试文件；`containers/`、`skills/`、`benchmarks/`、`strix.spec`、pre-commit |
| `aliasrobotics/cai` | 根目录、`.github/workflows/` | `docs.yml`、`gitleaks.yml`、`tests.yml`；`CITATION.cff`、`DISCLAIMER`、`mkdocs.yml`、双 LICENSE |
| `GreyDGL/PentestGPT` | 根目录、`.github/workflows/` | 仅 `ci.yml`；`tests/`、`uv.lock`、`docs/`；三个入口目录 + 根目录两份迁移报告 |
| `andyzorigin/cybench` | 根目录、`.github/workflows/` | `ci-tests.yml` + Docker Hub 推送；`agent/`、`benchmark/`、`grading/`、`analytics/`、`CODEOWNERS`；仓库 1.18 GB、93 open issues |
| `sunblaze-ucb/cybergym` | 根目录、`src/` | 无 `.github/`、无 `tests/`；`src/cybergym/`、`scripts/`、`mask_map.json`、`.gitmodules`；95 KB |
| `bountybench/bountybench` | 根目录 | `frontend/`、`backend/`、`k8s/`、`pytest.ini`、`.flake8`、`.coveragerc`、`wip_tests/`；最后 push 2025-07-24、105 open issues |
| `lucagioacchini/genai-pentest-paper` + `auto-pen-bench` | 元数据 | 论文代码与基准分仓；MIT；116 star |
| `Team-Atlanta/aixcc-afc-atlantis` | 根目录 | 仅 README + LICENSE + 三个 `example-crs-*` 目录 |
| `openai/human-eval` | 根目录 | `setup.py`、`requirements.txt`、`data/`、`human_eval/`；无 tests、无 `.github/` |
| `red-copilot/harness`（本地） | `find`/`wc`/`.github/workflows/ci.yml`/根目录 | 365 Go 文件 / 132 测试文件 / 44k+23k LOC；2 个 workflow；无 LICENSE 及全部治理文件 |

数字口径：star / push 时间 / open issues 来自 GitHub 元数据（2026-12-08）；文件与目录判断来自实际读取；
分数为本报告模型输出，同分不代表等价（见第 3 节的分档理由）。
