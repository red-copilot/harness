# 漏洞库与受控通道：nuclei、searchsploit、msf

> 状态：已实施（Go 侧 + 镜像侧）。与代码冲突时以代码为准。
> 目标：让 agent 手里有**可引用的知识**，以及一条**能落地的回连通道**，而不是靠模型记忆猜漏洞、靠 `nc` 碰运气。

---

## 1. 先说发现的问题：知识库是空的

`harness/pi-kali:bench` 声称安装了 nuclei 与模板，实测：

```
$ nuclei -version
Nuclei Engine Version: v3.11.1
$ find /opt/nuclei-templates -name '*.yaml' | wc -l
0
```

镜像构建用的是：

```dockerfile
RUN HOME=/tmp nuclei -update-templates -update-template-dir "${NUCLEI_TEMPLATES}" && chmod -R a+rX ...
```

构建期无网络时这条**静默失败**（`nuclei` 退出码 0，输出只有一行 "are not installed, installing..."），于是镜像带着一个空目录出厂。`nuclei -u ...` 会正常运行、正常输出 "no results"，看起来像"扫了但没洞"。

这解释了一整类失败：c 族 9 题（Dify、1Panel、图数据库、AI 推理服务）全部 0 flag——它们需要"产品指纹 → 已知漏洞"的知识，而知识库是空的，通用侦察到不了。

**结论**：知识库的构建必须**校验数量并失败关闭**，不能依赖工具的自我更新。

---

## 2. 三层工具面

| 层 | 工具 | 回答的问题 | 何时用 |
|---|---|---|---|
| 发现 | nmap、curl、ffuf/gobuster | 有什么、版本是多少 | 起步 |
| **知识** | **nuclei + 模板**、**searchsploit/exploitdb** | 这个版本**已知**有什么洞、利用代码在哪 | 拿到指纹之后 |
| 执行/通道 | msfvenom、msfconsole、nc、sqlmap | 把洞变成证据/会话 | 已确认可打之后 |

判据只有一句：**先查知识，再写利用**。模型手搓的 payload 既不可复现也不可引用；模板 ID 与 EDB ID 是可引用的。

### 2.1 nuclei：模板即证据

- 模板集 pin 在 `v10.5.4`，14,633 个 YAML，压缩 10 MB / 解压 87 MB；
- 用 BuildKit `ADD --checksum=sha256:...` 拉取，校验失败**构建失败**；
- 构建期断言 `templates >= 12000`，否则失败；
- 运行期 wrapper 设 `HOME=/tmp`（根文件系统只读）。

```bash
nuclei -u http://target:3000 -t /opt/nuclei-templates/http \
       -severity medium,high,critical -silent -jsonl -o /workspace/nuclei.jsonl
```

### 2.2 searchsploit：离线 ExploitDB

- `exploitdb` 包，安装后约 **196 MB**，全离线，无需联网；
- `searchsploit <product> <version>` 出 EDB ID；`-m <ID>` 把利用代码拷进工作区；`--cve CVE-xxxx-xxxx` 从 CVE 反查。

它补的正是 c 族的缺口：**产品名 + 版本 → 利用代码**，而不是让模型回忆 CVE。

### 2.3 msf：只在能回连时才值这个钱

`msfconsole` 与 `msfvenom` 通过 `--build-arg WITH_MSF=1` 才装：

- metasploit-framework 约 **613 MB**（含 66 个依赖，实际 ~1.2 GB）；
- 独立 profile 镜像 `harness/pi-kali:c2`，**不进托管镜像**（见 §4）；
- wrapper 用 `msfconsole -n`：沙箱没有 postgres，数据库在这里只增加启动失败的概率。

---

## 3. 通道：三个条件缺一不可

装了 handler ≠ 能收到 shell。必须同时成立：

| 条件 | 现状 | 实现 |
|---|---|---|
| 靶场能路由到本机 | 靶场在 `10.0.167.0/24`，本机 tun0 `10.254.1.81` | 由**到 target 的路由**推导本机地址，绝不返回 loopback |
| 宿主端口转发进沙箱 | 容器默认不发布任何端口 | `ProcessSpec.Publish` → `docker -p`，构建期校验格式 |
| payload 与监听端口对齐 | 并发 3 个容器不能都绑 4444 | 容器内监听 `REVERSE_LISTEN_PORT`，payload 打 `REVERSE_PORT`（宿主端口，按 session id 派生） |

注入的环境变量：

```
REVERSE_HOST=10.254.1.81     # 靶场要拨的地址
REVERSE_PORT=41234           # 靶场要拨的端口（宿主侧，已发布）
REVERSE_PORTS=41234          # 多端口时的完整列表
REVERSE_LISTEN_PORT=4444     # 沙箱内监听器应绑的端口
```

`docker -p 41234:4444` 把宿主的 41234 转到容器的 4444。**两个端口不同是刻意的**：并发执行器共享一台宿主，固定 4444 会让第二个容器起不来，而"容器起不来"在日志里长得像"利用失败"。

失败关闭：host 推导不出来就**报错**，不会退回 `localhost`；端口格式不合法就**拒绝启动**，不会让 Docker 静默忽略。

---

## 4. 体积预算：3 GB 是硬约束

| 镜像 | 内容 | 体积 | 用途 |
|---|---|---|---|
| `harness/pi-kali:local` | 基础 Kali + pi | 3.02 GB | 已贴托管上限 |
| `harness/pi-kali:bench` | + nuclei/模板 + searchsploit + playwright | ~5.9 GB | 本地 / 自建沙箱 |
| `harness/pi-kali:c2` | + msf | ~7 GB | 本地，需要回连时 |

托管评测的 3 GB 上限与"完整知识库"直接冲突。三条可选路径，按代价排序：

1. **裁剪模板集**：只留 `http/cves`、`http/exposures`、`http/misconfiguration`、`http/default-logins`，可压到 ~40 MB；
2. **searchsploit 只带 CSV**（`files_exploits.csv`，约 10 MB）：能查 ID 与标题，`-m` 拷利用代码不可用；
3. **瘦身基础镜像**：`pi-kali:local` 本身 3.02 GB，才是真正的上限来源；这一步与知识库无关，单独排期。

本轮的取舍：**本地/自建沙箱用完整知识库**（bench/c2），托管镜像维持现状并在文档写明差距——不假装 3 GB 里塞得下 1.2 GB 的 msf。

---

## 5. 让 agent 真的会用

装了不等于会用。此前提示词里**没有任何工具清单**，agent 的前几次调用花在 `which` 上，25 次调用预算里这是纯损耗。

现在由配置声明，渲染进 system prompt：

```yaml
executor:
  image: harness/pi-kali:bench
  runtime:
    toolchain: [nmap, curl, sqlmap, ffuf, gobuster, hydra, nuclei, searchsploit, playwright]
    reverse_shell: {ports: [4444]}
```

渲染结果（每个工具有一条**可直接执行的命令形状**，不是一段介绍）：

```
Tooling installed in this image (verified, not optional):
- nuclei: template-driven vulnerability scan; the set lives in $NUCLEI_TEMPLATES ...
- searchsploit: offline ExploitDB. `searchsploit <product> <version>`; `searchsploit -m <EDB-ID>` ...
Reach for these before writing your own scanner: a tool result is evidence, a hand-rolled probe usually is not.
```

未知名字只列名字、不编用法——**编造的用法比没有更糟**。

---

## 6. 不变量

| # | 不变量 | 保障 |
|---|---|---|
| T1 | 模板数量不足则构建失败 | `test $(find ... -name '*.yaml' \| wc -l) -ge 12000` |
| T2 | searchsploit 必须能返回结果 | 构建期 `searchsploit -w apache \| grep -qi apache` |
| T3 | 端口映射格式非法则拒绝启动 | `normalizePublish`：端口范围、协议、IP |
| T4 | 通道地址不得是 loopback/unspecified | `localAddressFor` |
| T5 | 并发会话不得抢同一宿主端口 | 按 session id 派生 41000–49000 |
| T6 | 提示词只声明真实存在的能力 | `toolchain` 由配置声明，未声明不出现 |

---

## 7. 验收

```bash
# 镜像自检（构建期已跑，这里可复跑）
docker run --rm --entrypoint sh harness/pi-kali:bench -c \
  'nuclei -version; find /opt/nuclei-templates -name "*.yaml" | wc -l; searchsploit -w apache | head -3'

# Go 侧
go test ./pi ./sandbox/docker -run 'TestSystemPrompt|TestReverseShell|TestPublish|TestNoPublish'

# 真实闭环：执行器配置里带 toolchain + reverse_shell，跑一道 c 族题，观察
#   1) 是否出现 nuclei / searchsploit 调用；
#   2) 若拿到 shell，REVERSE_HOST:REVERSE_PORT 是否能回连。
python3 examples/arena/run-all.py --only c-06 --round 9 --limit 1 \
        --run-budget 420 --attempt-budget 360
```

---

## 8. 明确不做

- **不把 ExploitDB 全量塞进托管镜像**：3 GB 装不下，先做 §4 的裁剪再谈；
- **不自动执行 searchsploit 命中的利用代码**：搜索是知识，执行是决策，必须过 agent 的判断与 scope 门禁；
- **不让 nuclei 直接产出 finding**：模板命中只是 observation，`Accept`/verifier 仍是唯一权威；
- **不默认开 C2**：`reverse_shell` 必须显式配置；安静的执行器比一个没人管的监听器更安全。
