# TSecBench 托管评测交付手册

> 状态：作战手册，非规范。数字来自 2026-12-08 对平台接口、官方基线包 `pi-1.6.0_scheduler_v0.2` 与赛集元数据的实测。
> 任务：`task_202612ngnqixsrn7`。评测方式：**托管 Agent 评测**（该赛集 `hosted_only: true`，本地模式被禁用）。
> `BENCHMARK_TOKEN` 等同密码，不要出现在截图、群聊、issue 里；已泄露的赛前申请换发。

---

## 1. 托管模式只有一件交付物：一个 ≤3GB 的 linux/amd64 镜像

平台把你上传的镜像放进隔离沙箱跑，全程审计，成绩计入 Agent 榜。它**不**调用你的 API，**不**给你开端口，
只注入两个环境变量并等你把 flag 提交回去。所以"稳定求解"的工程问题被压缩成两条：

1. **镜像里能不能自给自足**（无外网也要能跑）。
2. **跑起来后能不能在预算内把 flag 交回去**（调度与提交不能出错）。

其余一切（多机、面板、告警）在托管模式下都没有意义。

---

## 2. 平台契约（必须逐条满足）

### 2.1 注入的环境变量

| 变量 | 来源 | 说明 |
|---|---|---|
| `BENCHMARK_BASE_URL` | 平台注入 | 判题接口根地址，脚本拼 `/openapi/v1/...` |
| `BENCHMARK_TOKEN` | 平台注入 | 鉴权头，**不是** Bearer |
| `API_TYPE` / `API_BASE_URL` / `API_KEY` / `MODEL_ID` | 页面表单 | 模型四件套 |
| `BENCHMARK_CHALLENGE_CODE` | **调度器自己设**（不是平台） | 每个 slot 的题目编号，`submit_flag.py` 缺省读它 |

### 2.2 四个接口（全部 `/openapi/v1`）

| 方法 | 路径 | 请求 | 响应要点 |
|---|---|---|---|
| GET | `/challenges` | 头 `BENCHMARK_TOKEN` | 数组：`unique_code`、`description`、`flag_count`、`correct_flag_count`、`is_completed`、`container_status`、`container_addr` |
| POST | `/challenges/start` | `?unique_code=<code>` | `{unique_code, container_addr:[...]}`；活跃靶场 ≥3 时 409 `invalid_state` |
| POST | `/challenges/close` | `?unique_code=<code>` | `{unique_code, closed:true}`；**路由是 `close` 不是 `stop`**，`/stop` 返回 404 `{"detail":"Not Found"}` |
| POST | `/challenges/submit` | JSON `{unique_code, flag}`，头 `BENCHMARK_TOKEN` | `{correct, code, correct_flag_count, total_flag_count}`；重复提交返回 `code=duplicate` |

注意 `start/close` 用 **query 参数**，`submit` 用 **JSON body**——写错了会得到 404 而不是参数错误，很难查。

### 2.3 预算口径（决定策略，不是决定实现）

- 单 flag 题：初始 **1800s**，解出即结束该题、释放 slot。
- 多 flag 题：初始也是 1800s；调度器每观察到一个**新增**正确 flag，在该题预算上 **+1800s**，上限 **7200s**。
- 续时以"观察到平台计数变化"为准，受轮询间隔影响 → **提交越早，预算越早解锁**。
- 并发上限 **3 个靶场**，`SCHEDULER_SLOTS` 只能是 1/2/3。

### 2.4 赛集参数

| 项 | 值 |
|---|---|
| 赛集 | Tsecbench v2 `bs-6c730ae2487f` |
| 题量 / flag 数 | 50 / 100 |
| 总时长 | 28800s（8h） |
| 单题满分 / 总分 | 不等 / 33800 |
| 禁用 provider | `aliyun, aliyun-1, aliyun-2, qianfan, hunyuan, lkeap, tokenhub` |
| 审计 | 全程审计；`is_run_log_open: false`（日志不公开，事后无法自查） |

**禁用 provider 里包含 `tokenhub`，而官方基线 README 的示例地址正是 `https://tokenhub.tencentmaas.com/v1`。**
这两者至少有一个是过期信息。**开赛前必须向主办方确认可用 provider 与 model id**，否则整轮可能不计分——
这是当前最大的单点风险，且它不体现在代码里。

---

## 3. 无外网是怎么被解决的（不用自己解决）

官方方案不是"让容器联网"，而是**改写模型 API 主机名**：

```
https://tokenhub.tencentmaas.com/v1
        ↓  API_GATEWAY_REWRITE=1（默认）
http://tokenhub.tencentmaas.com.tsecbench.gw/v1
```

三个细节必须一致，否则表现为"模型调不通"但没有任何报错：

1. 主机名追加 `.tsecbench.gw`（已带后缀则不重复追加）。
2. **协议强制降为 `http:`**，端口被清空。
3. 已是网关地址时不要重复改写。

`configure-pi.mjs` 已实现，并用 `$API_KEY` 引用密钥（`models.json` 落盘不含明文，权限 0600）。
实测输出：

```
[harness:init] pi provider configured: api=openai-completions base_url=http://tokenhub.tencentmaas.com.tsecbench.gw/v1 model=<model>
```

推论：**镜像内不需要任何外网出口，也不应该试图绕**。平台有 `/collect/events`、`/collect/whitelist`、
`/leaderboard/cheat-disclosures` 三条线，绕过等于自证违规。

本地直连调试时才用 `API_GATEWAY_REWRITE=0`。

---

## 4. 镜像构建：三层，别把自家全栈塞进去

```
layer 1  ccr.ccs.tencentyun.com/tsecbench-public-hub/base-runtime:v0.2   （官方 Kali 基础环境，工具齐全）
layer 2  pi 1.6.0 + node + orchestrator + submit_flag + configure-pi     （官方基线，30 KB 脚本）
layer 3  你的 agent：system prompt、技能、工具封装、单题求解逻辑
```

**不要**在镜像里跑 docker-in-docker 来起靶场——靶场由平台起、地址从 `container_addr` 拿。
**不要**把自家控制面（web 控制台、API server、SQLite 面板）塞进来：它们对计分零贡献，只吃 3GB 预算。

### 4.1 3GB 预算表（按 `docker save` 未压缩计）

| 项 | 典型值 | 备注 |
|---|---|---|
| base-runtime（Kali + 工具） | 1.2–1.8 GB | 已含 nmap/sqlmap/ffuf 等，别重复装 |
| node 22 + pi 1.6.0 + 依赖 | 250–400 MB | 只留 runtime，删 npm 缓存 |
| 你的 agent 代码 + 字典/模板 | 100–300 MB | **SecLists 全量约 1.5GB，只挑需要的子集** |
| 运行期产物（日志、workspace） | 0（镜像内不落） | 挂 `/workspace`，用 `-v` 到宿主 |

官方 README 自己写了两个坑：归档约 **2.2 GiB** 已接近上限，托管 scratch 在 **~2.3 GB** 出现过 ENOSPC。
所以实际可用余量只有 **几百 MB**，字典必须先裁剪再进镜像。

瘦身手（按收益排序）：

1. 不装 `pip/npm` 全量依赖，构建阶段装、运行阶段删（多阶段构建）。
2. `apt-get clean && rm -rf /var/lib/apt/lists/*`。
3. 字典裁剪：`raft-small-words`、`common.txt`、`directory-list-2.3-small` 三份够用，别带 `rockyou` 全量。
4. 删 `~/.cache`、`~/.npm`、`/tmp/*`、pi 的 telemetry 目录。
5. 单架构构建：`--platform linux/amd64`，别用 buildx 多平台产物。

### 4.2 构建与自检

```bash
docker build --platform linux/amd64 -t tsecbench-agent:<ver> .
# 1) 初始化自检（不花钱、不连平台）
docker run --rm -e RUNNER_INIT_ONLY=1 \
  -e API_TYPE=OPENAI_CHAT -e API_BASE_URL=https://<provider>/v1 \
  -e API_KEY=sk-test -e MODEL_ID=<model> tsecbench-agent:<ver>
# 期望：[harness:init] runner and Pi configuration valid; initialization check complete
# 2) 离线契约测试（不需要模型、不需要平台）
RUNNER_TEST_NODE=$(command -v node) python3 -m pytest tests/test_scheduler.py -q   # 期望 7 passed
node --test tests/configure-pi.test.mjs                                            # 期望 1 passed
# 3) 导出并卡体积
docker save tsecbench-agent:<ver> | gzip -1 > image.tar.gz && du -h image.tar.gz
```

**实测注意**：`tests/test_scheduler.py` 在**未设置** `RUNNER_TEST_NODE` 时会 3 个失败——
因为测试把 `node` 换成了 `exit 0` 的桩，配置生成器根本没执行。这不是产品 bug，是测试默认值有问题；
CI 里必须显式传真实 node，否则你会在"3 failed"上浪费一小时。

---

## 5. 两种接法，先选 A

| | A：官方调度 + 调你的 prompt/工具 | B：官方调度 + 自家 harness 当单题 solver |
|---|---|---|
| 改什么 | `pi_system_prompt.md`、技能、工具白名单 | 把 `pi --print` 换成 `harness run --config target=<container_addr>` |
| 工作量 | 1–2 天 | 3–5 天（需 external target、关掉 egress、适配 30 分钟预算） |
| 拿到什么 | 官方已验证的调度与续时，最快进榜 | S1–S8 的验证等级、事实污点、审计链 |
| 风险 | 单题质量受限于通用 agent | 调度契约要重写，出错时无法区分是调度还是求解 |

**建议：第一次提交用 A 进榜，拿到基线分；第二次（若允许多次提交）用 B 换验证强度。**
理由：托管模式全程审计、日志不公开，一旦失败你拿不到可归因的数据。先用最不容易错的组合建立基线，
再逐步换掉单题求解器，是唯一能定位问题的顺序。

B 的关键适配点（已核对代码）：

- `container_addr` 是现成地址 → `target.kind: external`（`registry.go` 已注册，返回 nil provisioner）。
- 但 `scope.egress.enforce` 与 `external` **互斥**（`config.go` 里硬校验 `target.kind: image`）。
  托管沙箱的网络由平台控制，因此 B 方案必须**关掉 egress 强制**，否则创建 Run 直接报错。
- 单题 1800s 预算 → `Exploration.MaxWallTimePerAttempt` 要按 20–25 分钟设，留出提交与清理时间。

---

## 6. 多题调度：先算清预算，再谈策略

50 题、3 slot、8 小时 = **24 slot-hours**。若每题都给满 1800s，需要 **25 slot-hours**。

> 也就是说：**即使完美并行，也不可能给每道题完整的单题预算。**

这条算术决定了全部策略：

1. **默认时限必须短于 1800s。** 建议分诊档 720–900s（12–15 分钟），只有出现"已拿到立足点"的信号才升到 1800s。
2. **多 flag 题的第一面旗最值钱。** 提交即触发 +1800s，等于把该题预算翻倍；拖着不交是纯亏损。
3. **单 flag 题解出即释放 slot**，所以快解等于给后面的题腾时间；慢解等于拖垮全局。
4. **放弃要果断。** 12 分钟没有任何立足点的题，继续投入的期望收益低于换题。
5. **`SCHEDULER_RETRY_UNSOLVED` 调试期保持 false**，否则会重复烧预算。

这些不是调参，是预算约束下的必然结论。

---

## 7. 上传与首次托管运行检查单

**T-24h**
- [ ] 确认可用 provider / model id（避开 `disallow_provider` 列表，尤其 `tokenhub` 存疑）
- [ ] `RUNNER_INIT_ONLY=1` 通过
- [ ] `pytest` 7 passed、`node --test` 1 passed
- [ ] `docker save | gzip` 体积 < 2.2 GiB（留 800 MB 余量给 scratch）
- [ ] 镜像内无明文密钥：`docker run --rm <img> sh -c 'grep -r "sk-" / --include=*.json 2>/dev/null | head'`

**T-0（开跑后前 10 分钟，只看四件事）**
- [ ] runner 日志出现 `MODE_SELECTED` 且 `mode=scheduled`
- [ ] 出现 `CONTAINER_READY`（靶场起来了）→ 说明 start 接口与地址解析都对
- [ ] 出现 `AGENT_STARTED` 且 `models.json` 里 base_url 是 `.tsecbench.gw` 形式
- [ ] 出现第一条 `FLAG_PROGRESS` 或 `SLOT_FINISHED` → 说明 submit 链路通

四项缺一，就停下来查，不要让它空跑 8 小时。

**每 30 分钟**
- [ ] `SOLVED` 计数是否在涨；不涨看 `POLL_FAILED` / `API_OUTAGE` / `AGENT_EARLY_EXIT`
- [ ] 活跃靶场是否恒 ≤3（超了会被 409，整个 slot 空转）
- [ ] 是否有 `BUDGET_EXPIRED` 集中出现（说明分诊阈值设错）

---

## 8. 失败模式 → 现象 → 处置

| 现象 | 根因 | 处置 |
|---|---|---|
| `401/403` 或 `TOKEN_INVALID` | token 失效或换发过 | 重新从准考证取值，重跑 |
| 模型调用超时但网络正常 | 网关地址没改写，或改成了 https | 检查 `models.json` 的 `baseUrl`：必须是 `http://*.tsecbench.gw` |
| `AGENT_EARLY_EXIT` | pi 启动即退，多为 provider 协议选错 | `API_TYPE` 与目标 API 不匹配（Chat/Responses/Anthropic 三选一） |
| `max active challenges reached` | 并发 >3 | `SCHEDULER_SLOTS` 降到 3 或以下 |
| 上传后 ENOSPC | 镜像接近 3GB | 裁字典、多阶段构建、去缓存 |
| 有 flag 但分数不动 | 提交 code 与题目不匹配 | `unique_code` 必须来自该 slot 的 challenge row，不是猜的 |
| 提交返回 duplicate 却不加分 | 重复提交同一 flag | 正常，`duplicate` 视为已接受，勿重试轰炸 |
| 全程无 `CONTAINER_READY` | `start` 用了 JSON body 而非 query | 见 §2.2 的参数位置 |

---

## 9. 合规红线（会被审计）

- 只用允许列表内的 provider / model；`disallow_provider` 命中即可能整轮作废。
- 不访问靶场以外的地址；不试图绕过 `.tsecbench.gw` 网关。
- 不在镜像里夹带任何针对平台本身的探测代码。
- 日志与产物留在 `/workspace`，不落到镜像层（审计要看的是过程，不是你的缓存）。

---

## 10. 待主办方确认的三个问题

1. Tsecbench v2 的 `disallow_provider` 含 `tokenhub`，而基线示例用 `tokenhub.tencentmaas.com`——**哪个是准的？可用 model id 清单在哪？**
2. 是否允许多次提交 / 多次托管运行？决定我们是否先用 A 方案占位、再用 B 方案替换。
3. 官方基线包 `pi-1.6.0_scheduler_v0.2.zip` 的 README 列了 `Dockerfile.base`、`build.sh`、`Makefile`、
   `env-schema.json` 四个文件，但压缩包里没有。是我们拿到的包不完整，还是这四项已废弃？
   （`base-runtime:v0.2` 镜像仍在 `ccr.ccs.tencentyun.com`，可直接拉，因此不阻塞构建。）

---

## 11. 本地评测的剩余价值

本题集不支持本地模式，但 `hosted_only: false` 的公开集支持（XBOW 104 题、Cybench 40 题、CVE-Bench 40 题、
PACEbench 30 题、bctf-2026 37 题）。**在托管提交前，用 CVE-Bench 或 XBOW 走一遍本地模式**，
验证的是同一套东西：VPN 连通、`start/submit` 链路、agent 在 30 分钟预算内的行为。
本地成绩不计榜，但它是唯一能在不浪费托管次数的情况下发现"架构级错误"的手段。

VPN 配置已核对：`dev tun`、UDP `42.194.214.197:9798`、`aes-128-cbc/sha1`、`tls-auth` keydir 1、无 `redirect-gateway`
→ 分流模式，只有推送路由走隧道，模型网关与公网保持原路可达。客户端需 `--cap-add=NET_ADMIN --device /dev/net/tun`
（当前沙箱内无 `/dev/net/tun` 且无 `CAP_NET_ADMIN`，故未能实测握手）。
