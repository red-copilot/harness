# Red Harness v6 运行手册

> **状态：N6.1 wrap-up。** 本文记录 v6 在 N6 双世界阶段的运行、角色、真实冒烟结果、备份缺口与 N7 切换前置条件。迁移阶段和回滚框架以 [migration.md](migration.md) 的 N7 runbook 为准；本文不改变 [protocol.md](protocol.md) 的任何语义。

## 1. 进程与数据边界

v6 使用两个独立入口：

- `harnessd` 持有 v6 SQLite 写者租约（`<db>.lock`），并提供 `/v1` HTTP/JSON API。
- `harnessctl` 只通过 `/v1` 操作 Project，不直接打开 v6 数据库。
- 旧 `harness run/serve` 仍属于 P4/v4 Run 世界；两套数据库、租约和写者不得混用。

默认配置：

```text
database: .harness/platform-v6.db
listen:   127.0.0.1:8080
```

本地启动示例：

```bash
go run ./cmd/harnessd \
  --db .harness/platform-v6.db \
  --addr 127.0.0.1:8080 \
  --token-file tokens.json \
  --web ""

go run ./cmd/harnessctl \
  --server http://127.0.0.1:8080 \
  --token-file tokens.json \
  project list
```

`--web ""` 禁用静态资源，便于后端和 CLI 冒烟。需要控制台时改为 `--web web/dist`。`harnessd` 当前的监听参数没有 TLS；不要把明文 HTTP 直接暴露到非可信网络，生产部署应在可信反向代理后终止 TLS。

## 2. Token 文件与角色

token 文件是严格 JSON，未知字段、重复 token、空白 token/actor 和非法角色都会被拒绝。文件权限应为 `0600`；更宽权限会产生警告。

```json
{
  "tokens": [
    {
      "token": "consumer-token",
      "actor": "consumer-1",
      "role": "consumer"
    },
    {
      "token": "admin-token",
      "actor": "admin-1",
      "role": "admin"
    }
  ]
}
```

`harnessctl --token-file` 要求文件中至少有一个 `admin` token。命令会选择第一个满足所需角色的凭据；如果希望 `facts.create`、`hints.create`、`complete`、`reopen` 记录到 consumer actor，应把 consumer 条目放在 admin 前面，或为不同操作使用独立 token 文件。

| 角色 | 能力 |
|---|---|
| `read` | 读取 Project、图、Facts、Intents、Hints、事件、导出和校验结果 |
| `worker` | `intents.claim/heartbeat/release/conclude`、`workers.register` 和读取；不能 complete、reopen、写 Fact/Hint |
| `consumer` | `facts.create`、`hints.create`、`projects.complete/reopen` 和读取 |
| `admin` | Project stop/resume/stagnate、Fact/Hint、complete/reopen、verify/export/snapshot 等；不能 claim/heartbeat/release/conclude/register worker |

**admin 不是隐式 worker。** 租约写入只能由 `worker` 角色执行。完成判断应由 consumer 基于图作出；admin 的 complete/reopen 是运维权限，不应把执行者或运维者当作成功证据。

## 3. 常用操作

创建 Project：

```bash
harnessctl \
  --server http://127.0.0.1:8080 \
  --token-file tokens.json \
  project create \
  --origin "authorized origin" \
  --goal "find evidence" \
  --target-id target-1 \
  --target-description "authorized lab"
```

写入带证据和 payload 的 Fact：

```bash
harnessctl \
  --server http://127.0.0.1:8080 \
  --token-file tokens.json \
  project fact create \
  --project PROJECT_ID \
  --kind finding \
  --description "consumer-authored finding" \
  --evidence-ref artifact://evidence/1 \
  --payload-json '{"confidence":"high"}' \
  --command-id fact-1 \
  --expected-revision REVISION
```

写入 Hint：

```bash
harnessctl \
  --server http://127.0.0.1:8080 \
  --token-file tokens.json \
  project hint create \
  --project PROJECT_ID \
  --body "try the alternate endpoint" \
  --command-id hint-1 \
  --expected-revision REVISION
```

列表命令：

```bash
harnessctl --server URL --token-file tokens.json project facts --project PROJECT_ID
harnessctl --server URL --token-file tokens.json project intents --project PROJECT_ID
harnessctl --server URL --token-file tokens.json project hints --project PROJECT_ID
```

`project fact list` 和 `project hint list` 是同一读取接口的别名。

`complete` 和 `reopen` 都要求 `--command-id` 与 `--expected-revision`：

```bash
harnessctl --server URL --token-file tokens.json \
  project complete --project PROJECT_ID \
  --cited-fact FINDING_ID --reason "consumer accepted the evidence" \
  --command-id complete-1 --expected-revision REVISION

harnessctl --server URL --token-file tokens.json \
  project reopen --project PROJECT_ID \
  --feedback "external correction" --reason "consumer reopened the search" \
  --evidence-ref artifact://feedback/1 \
  --command-id reopen-1 --expected-revision REVISION
```

Fact/Hint 输入的本地校验覆盖：非空 Project、kind、description/body；payload 必须是合法 JSON；evidence ref 必须非空且不可重复；`expected_revision` 必须为正整数。server 仍是最终校验和幂等判定权威，协议失败继续以 `invalid_argument`、`forbidden`、`stale_revision`、`conflict` 等协议错误码返回。

## 4. N6.1 真实冒烟结果

N6.1 收尾已在受控环境用真实 `harnessd` + `harnessctl` 进程完成以下序列（token 文件含 consumer/admin/worker 三种角色）：

```text
create -> fact -> complete -> reopen -> verify -> export
```

结果：

- `project create` 成功，server 返回 server-authored Project ID。
- consumer 使用 `project fact create` 写入带 evidence ref 的 finding Fact；`--payload-json` 的解析与校验由 httptest E2E 覆盖。
- `project facts` 返回该 finding；consumer 以它作为 `--cited-fact` 完成 Project。
- consumer 以 `project reopen` 追加外部反馈 Fact 和 correction Intent；Project 回到 `active`，`reopen_count` 增至 `1`。
- `project verify` 报告链与投影有效。
- `project export --format json` 成功导出同一 Project。

该结果证明 N6 双世界入口和 consumer 图判定闭环可用；不表示 worker 租约、N7 切换或生产备份自动化已经验收。

## 5. 备份与恢复

v6 目前**没有专用 backup CLI**。旧 `harness backup` 面向旧 Run/schema，不能作为 v6 Platform 数据库的备份工具。

离线备份步骤：

1. 停止 `harnessd`，确认 `<db>.lock` 已释放、没有进程持有数据库。
2. 复制 SQLite 主文件和仍存在的 `-wal`/`-shm` sidecar 到离线目录；不要在有活跃写者时做裸文件复制。
3. 对副本生成 SHA-256 和文件大小清单，并保存原始 DB 的 schema/版本信息。
4. 在恢复副本上启动 `harnessd`，对每个 Project 执行 `project verify`，再抽样 `project events` 与 `project export`。

恢复步骤：

1. 停止目标 `harnessd` 并确认写者租约不存在。
2. 将当前数据库和 sidecar 归档保留，不覆盖删除。
3. 把已验证的离线副本恢复到目标路径，保持文件权限与所有者正确。
4. 启动 `harnessd`，对 Project 逐项执行链校验；校验失败必须 fail closed，不得修复历史后继续写。

状态：**backup/restore automation is pending**。在 N7 前仍需补专用 v6 备份命令、manifest 生成/校验、恢复演练和回滚 gate。

## 6. N7 切换前置条件与阻塞项

N7 不在 N6.1 范围内；不得在本切片执行旧 kernel 删除或默认入口切换。切换必须获得显式批准，并按 [migration.md](migration.md) 的 N7 runbook 演练备份、切换与回滚。

已知前置条件与阻塞项：

- 未提交的旧世界改动仍存在，包括 `internal/cli/`、`cmd/harness/`、`engine/kernel/` 和 `internal/drill/`；必须先由对应改动所有者完成或明确丢弃，不能由 N7 删除流程顺带覆盖。
- 删除旧 kernel/v4 bridge/旧 CLI 是破坏性、一次性边界；必须保留已验证备份、旧二进制和回滚窗口。
- 旧 Run 到 Project 的只读导入尚未实现。N7 前必须明确该能力是延期、取消还是作为切换前置；不能把旧 Run 自动解释为 v6 历史。
- 双世界期间迁移、token 文件、角色分离、TLS 部署和操作文档必须先稳定；worker 租约与 dispatcher 仍需独立验收。
- 任何切换前 gate 失败都必须停止；不得通过改 CI、跳过 `-race`、关闭校验或原地升级旧数据库完成切换。

## 7. 相关文档

- 目标架构与不变量：[architecture.md](architecture.md)
- 协议命令、角色和错误模型：[protocol.md](protocol.md)
- N0–N7 阶段、切换与回滚 runbook：[migration.md](migration.md)
