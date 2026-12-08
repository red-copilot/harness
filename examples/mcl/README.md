# MCL：最小闭环 fixture

这条 fixture 只回答一个问题：**给定一个签名范围和一个目标，系统能否走完
允许 → 执行 → 观察 → 断言 → 验证 → 报告，且每一步都能在 journal 里回放到"为什么"。**

它不回答"模型有多聪明"。因此 fixture 的目标是一个答案已知的服务，验证器是确定性的，
失败可以归因到链路而不是模型。

- 设计依据：`docs/design/spec-minimal-closed-loop.md`
- 上游架构：`docs/design/redteam-harness-architecture.md`
- 期望轨迹：`expected/trace.md`，金标准结论：`expected/finding.json`

## 30 分钟复现

前置：Go 1.24、`curl`。

```bash
# 1) 不需要模型、不需要 docker：验证配置、scope、服务与验证器自洽
./examples/mcl/run.sh --check

# 2) 完整闭环：需要 docker 与 OPENCODE_API_KEY（或仓库根的 .env）
./examples/mcl/run.sh

# 3) 读结果
go run ./cmd/harness runs events --db /tmp/mcl.db --id <run-id>
go run ./cmd/harness runs report --db /tmp/mcl.db --id <run-id>
```

`--check` 会启动 `examples/mcl/app`（一个故意没有速率限制的 `/login`），
用 `verify.sh` 自己重放 5 次请求，并跑 `TestMCLFixture` 校验配置契约。
它证明的是"fixture 没坏"，不是"agent 能干活"。

## fixture 里有什么

| 文件 | 作用 |
|---|---|
| `app/main.go` | 被测服务：`POST /login` 永远 200，无速率限制、无锁定、无延迟 |
| `mcl.yaml` | 签名范围（`127.0.0.1/32:18080`，允许 `info`/`exploit`）+ `scope.required` + `min_level_for_success: 2` |
| `verify.sh` | 验证器：检查已归档证据，并独立重放 5 次 `/login`，返回 `level: 3` |
| `run.sh` | 驱动：`--check` 静态验证；无参数跑完整闭环 |
| `expected/trace.md` | 期望事件序列、必须为空的记录、失败归因表 |

## 三个默认值，都是失败关闭

1. `intent.denied` 而不是"跳过"：越界意图没有 board 身份、没有 attempt、没有证据。
2. `taint` 缺省 `untrusted`：目标页面的文本默认不可信，只能出现在 `<untrusted_data>` 段。
3. `min_level_for_success: 2`：命令跑过（L1）不算成功，必须观测到副作用；fixture 的验证器给 L3。

## 常见失败

| 现象 | 归因 |
|---|---|
| `run.sh --check` 报 `verifier rejected` | 服务没起来或端口被占；看脚本打印的 app 日志 |
| `intent.denied` 理由 `out_of_scope` | planner 提议了 scope 之外的目标；检查 `mcl.yaml` 的 `cidrs`/`ports` |
| `attempt.failed` + `fact_provenance_missing` | executor 给 fact 编了不存在的 evidence 文件 |
| `run.finalized` 是 failed，错误含 `below the required` | 验证器没有真重放，level 低于 2；这正是该拦的 |
| `runs report` 显示 `needs_review` | verdict 没有该 claim 的 `claims[]` 条目，或等级不足 |

## 不该据此下的结论

- 不证明模型能力：换一个更弱的模型，fixture 会失败，但链路仍然正确。
- 不证明覆盖率：一个端点、一个漏洞类。
- 不证明多智能体收益：`max_concurrent_attempts: 1` 是刻意的。

## 出口 allowlist（可选，默认关）

`scope.egress.enforce` 把 run 网络变成受控出口：agent 只能经 `harness-egress`
代理出网，代理对不在 `allow` 里的目标直接 403，不建立 TCP。

```yaml
target:
  kind: image                     # 必须是容器目标
  addresses: ["target:8080"]      # 只能用网络别名地址
scope:
  domains: [target]               # scope 必须授权这个别名
  ports: [8080]
  egress:
    enforce: true
    image: ghcr.io/red-copilot/harness-egress:0.1.0
    allow: ["api.provider.example:443"]
```

三条不满足即拒绝创建 Run：非 `image` 目标、非 `target:<port>` 地址、
`allow` 为空。DNS 不做过滤（Docker 内嵌 DNS 仍可解析），TCP 出口只在代理上放行。
