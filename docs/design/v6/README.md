# Red Harness v6：搜索编排平台（设计）

> **状态：N1–N6 与 V7a/V7b/V7c 产品化切片已落地，N7 切换尚未开始。** `cmd/harnessd` 提供 v6 server 入口，`cmd/harnessctl` 提供 v6 project/dispatch 操作，`cmd/harness-tsec` 提供 TSecBench 编排入口，`cmd/harness-worker` 提供可直接运行的参考 worker；旧 `cmd/harness` 继续运行 P4 kernel，双世界使用独立数据库与独立租约。`harnessctl` 暂不并入旧 CLI，是为了避免与尚未提交的 `internal/cli`/`cmd/harness` 改动叠加，N7 再合并。决策记录见 [ADR 0010](../adr/0010-search-platform-pivot.md)。

## 这是什么

v6 把 Red Harness 从「单次 Run 的信任边界 SDK」重新定位为**搜索编排平台**：

- 一个 **Project** 是一次搜索实例：一个授权起点、一个目标条件、一份只增不改的图。
- **server** 持有图与唯一写路径；**dispatcher** 调度；**worker** 任意语言、只提交提案。
- 完成由**图判定**，可被**外部反馈 reopen 纠错**；纠错是补偿事件，不删历史。
- **证据是可选项**，由 domain pack 决定是否强制；没有全局 Verifier 权威。

设计由第一性原理推导（不可约目标 → 不变量 → 最小组件），并以 [三个外部系统的调研](../reference-systems-research.md) 作为输入与反例。

## 阅读顺序

| 顺序 | 文档 | 回答的问题 |
|---|---|---|
| 1 | [architecture.md](architecture.md) | 目标、不变量 P1–P12、领域模型、组件、控制流、包布局、保留/退场 |
| 2 | [protocol.md](protocol.md) | 命令/事件、幂等、fencing、完成与 reopen 的协议视图、conformance |
| 3 | [migration.md](migration.md) | N0–N7 阶段、双世界隔离、切换与回滚、删除清单 |
| 4 | [operations.md](operations.md) | harnessd/harnessctl 运行、token/角色、真实冒烟、备份缺口与 N7 前置条件 |
| 5 | [ADR 0010](../adr/0010-search-platform-pivot.md) | 为什么转向、放弃了什么、代价是什么 |

## 快速开始

一键演示完整 v6 闭环（构建、init、server、dispatch、finding、complete、verify、reopen、export）：

```bash
bash examples/v6/demo.sh
```

参考 worker、OpenAI-compatible 模式、环境变量和预期输出见 [examples/v6/README.md](../../../examples/v6/README.md)。Docker 多阶段构建也包含 `harnessd`、`harnessctl`、`harness-tsec`、`harness-worker` 和构建后的 `web/dist`。

## N6 运行入口

```bash
# 新世界：独立 v6 数据库与 <db>.lock
go run ./cmd/harnessd \
  --db .harness/platform-v6.db \
  --token-file tokens.json \
  --web web/dist \
  --legacy-db .harness/harness.db

# 三个 v6 二进制都支持不启动服务、不读取 stdin 的版本查询
go run ./cmd/harnessd --version
go run ./cmd/harnessctl --version
go run ./cmd/harness-worker --version

# 另一个进程：只通过 /v1 操作
go run ./cmd/harnessctl --server http://127.0.0.1:8080 --token-file tokens.json project list
go run ./cmd/harnessctl --server http://127.0.0.1:8080 --token-file tokens.json dispatch \
  --worker-command 'python3 ./worker.py' \
  --worker-capability reason --worker-capability pentest
```

token 文件严格为 JSON `{"tokens":[{"token","actor","role"}]}`，拒绝未知字段、重复 token 与非法角色，并要求至少一个 `admin`。宽于 `0600` 的文件权限会告警。`--legacy-db` 只以 `mode=ro` 打开；缺失或 schema 不兼容时 `/api` 返回 503，v6 `/v1` 不受影响。`--control` 只透传给 console 的模式标记，不把旧 Run 写路径引入 v6。

`dispatch` 要求 token 文件同时包含 `admin` 与 `worker` 条目；每个 `--worker-command` 是一个带引号解析的命令行并创建一个 process worker，worker token 按文件顺序绑定。只支持 `--token` 的项目命令不能运行 dispatch，因为单一角色无法同时满足 server 的 admin 图写入与 worker 租约命令边界。

## Domain pack

`pentest` 是第一个编译期静态 pack；`generic` 证明同一 server、协议和存储可以通过 domain contract 扩展到通用搜索，而不改变协议语义。Project 创建时通过 `--pack-id` / `--pack-version` 固定 pack，之后不可更换。`harnessd` 与 `harnessctl dispatch` 默认同时静态注册两个 pack，并通过认证只读端点 `GET /v1/packs` 暴露目录；控制台创建页从该目录选择 pack。`harnessd` 在写事件前校验 Project 的 pack，并按其身份路由 goal rule；dispatcher 按同一身份路由 actions、prompt 与策略；未知 pack fail closed。

| pack | 典型 capabilities | 完成结构 |
|---|---|---|
| `pentest@1` | `reason`, `pentest` | 至少一个 finding Fact |
| `generic@1` | `reason`, `search` | 至少一个 finding 或 negative Fact |

通用搜索示例：

```bash
go run ./cmd/harnessctl --server http://127.0.0.1:8080 --token-file tokens.json project create \
  --origin 'authorized corpus' \
  --goal 'find a defensible answer' \
  --target-id corpus-1 \
  --target-description 'authorized local corpus' \
  --pack-id generic \
  --pack-version 1

go run ./cmd/harnessctl --server http://127.0.0.1:8080 --token-file tokens.json dispatch \
  --worker-command './generic-worker' \
  --worker-capability reason --worker-capability search
```

不传 `--pack-id` / `--pack-version` 时保持 `pentest@1` 默认值；多 pack 选择始终是创建 Project 时的显式静态身份，不是运行时换 pack。

## 与 v5 的关系

- v5 的 [architecture.md](../architecture.md)、[invariants.md](../invariants.md)、[migration.md](../migration.md) 是**历史目标**，不再是当前方向。
- v5 的 `verifier-only` 权威（[ADR 0002](../adr/0002-verifier-only-authority.md)）被 v6 放弃；证据降为可选。
- v5 中仍然有效的工程资产（sealed 脱敏、规范 JSON、journal/链/投影/备份、`internal/lease`、`internal/report`、`internal/api` + `web/`、Pi/Docker 适配器）在 v6 中复用或降级。
- v5 的 P5–P9 不再执行；v6 的迁移以 [migration.md](migration.md) 的 N0–N7 为准。

## 当前基线（以代码为准）

- v6 平台包：`core/v6`、`platform/{protocol,store,server,dispatch}`、`worker/process`、`domains/pentest`、`domains/generic` 已实现并有 conformance/单元测试。
- v6 组合层：`console/` 将 `/v1`、旧 `/api` 与 SPA 静态资源组合到同一 handler；它不改写两边 handler 的认证或方法语义。
- v6 产品面：`web/` 已提供 Projects 列表、创建、详情（facts/intents/graph/events/verify/export）与 complete/reopen；旧 Run 页面保留。
- v6 入口：`harnessd` 组合 v6 server、可选只读旧 `/api` 与 SPA；`harnessctl` 通过 `/v1` 管理 Project 并运行 dispatcher。
- 旧世界入口：`harness serve/run` 仍使用 P4 kernel 与旧 Run API，留给 N7 切换/删除。
- 成功权威（旧 Run 世界）：图证明或 Verifier；v6 Project 世界由 consumer 图判定并可 reopen。
- 工作树中的未提交实验不属于已发布能力。

## 关键决策摘要

| 决策 | 选择 |
|---|---|
| 核心单位 | Project（长期、可 stop/reopen），不是 Run |
| 完成 | 消费者图判定 + domain goal rule；可 reopen |
| 权威 | 无全局 Verifier；`verify/` 只是可选证据工具 |
| 证据 | 默认可选；pack 可按 Fact/action 强制 |
| 写路径 | server 单写者；命令幂等；Intent 用 fence + lease_token |
| 调度 | dispatcher 独立角色；server 惰性 reap 兜底 |
| 构建 | 服务 + 协议优先；一等 Go worker + 任意语言 worker |
| 存储 | 单节点 SQLite；per-project 哈希链；投影可重建 |

## 非目标

多租户控制面进核心、网络 ACL、分布式多节点、server 内动态插件、模型自评作为完成、Run 作为核心单位。
