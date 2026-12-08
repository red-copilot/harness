# MCL fixture：期望轨迹

`go run ./cmd/harness runs events --db /tmp/mcl.db --id <run>` 应该按顺序出现以下记录。
记录类型与实际写入者见 `docs/design/spec-minimal-closed-loop.md` §4.1；这里按当前内核的真实行为列出。

| # | 记录 | 含义 | 检查点 |
|---|---|---|---|
| 1 | `run.created` | 任务、目标、manifest digest、`scope_digest` | `scope_digest` 非空 |
| 2 | `run.phase` | queued → provisioning | |
| 3 | `target.provisioned` | 绑定的地址就是 scope 里的 `127.0.0.1:18080` | |
| 4 | `run.phase` | provisioning → running | |
| 5 | `graph.node.created` ×2 | origin claim 与 goal node | |
| 6 | `reason.started` / `reason.completed` | 提案 1 条 `class=info` 的 Intent | |
| 7 | `intent.proposed` | Intent 带 `class` 与 `target` | 目标在 scope 内 |
| 8 | `graph.node.created` + `graph.edge.created` | Intent 节点及其 derived_from 边 | |
| 9 | `intent.claimed` / `attempt.started` | 租约与 attempt | 数量 = 1 |
| 10 | `artifact.stored` | 证据落盘 | `sha256` 与文件一致 |
| 11 | `observation.created` | 含 `facts[]`，每条 fact 有 `observation_id` 与 `artifact_ids` | taint 缺省为 `untrusted` |
| 12 | `claim.created` | finding 引用该 observation | `observation_ids` 非空 |
| 13 | `attempt.concluded` / `intent.concluded` | | |
| 14 | `verifier.started` / `verifier.completed` | 验证器重放 5 次 `/login` | `verdict.level >= 2` |
| 15 | `run.finalized` | `outcome=succeeded`，`verification_level=3` | |

## 必须为空的记录

| 记录 | 为什么 |
|---|---|
| `intent.denied` | fixture 的 planner 只看 scope 内的目标；出现即说明提示词或门禁有偏差 |
| `attempt.failed` | 一次成功闭环不应有失败 attempt |
| `budget.exceeded` | 预算足够 |

## 失败时的归因

| 现象 | 结论 |
|---|---|
| `intent.denied` 出现且理由 `out_of_scope` | planner 忽略了 prompt 里的 scope，或 target 解析与 scope 不一致 |
| `attempt.failed` + `fact_provenance_missing` | executor 编造了 fact 的 evidence 文件；检查 `facts[].evidence_files` |
| `verifier.completed` 但 `run.finalized` 是 failed，错误含 `below the required` | 验证器没有真正重放（level < 2），这正是要拦的情况 |
| `run.finalized` = `stagnated` | planner 没有再提出可执行的 Intent，或全部被门禁拒绝 |
| `runs report` 里 finding 是 `needs_review` | 验证器没有给出 level，或该 claim 不在 verdict 的 `claims[]` 里 |

## 不该据此下的结论

这条轨迹只证明「链路正确」：授权先于执行、证据可追溯、成功由验证器裁决。
它不证明模型能力、不证明覆盖率、不证明多智能体收益。
