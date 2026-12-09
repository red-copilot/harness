# MCL fixture：期望轨迹

`./examples/mcl/run.sh --db /tmp/mcl.db` 的 journal 必须按顺序包含下面这些记录。
中间可以有别的记录；缺任何一条，闭环就不成立。顺序来自真实内核，不是理想化的模型轨迹。

| # | 记录 | 含义 | 检查点 |
|---|---|---|---|
| 1 | `run.created` | 任务、目标、manifest digest | |
| 2 | `target.provisioned` | 绑定地址是 `127.0.0.1:18080` | |
| 3 | `intent.denied` | 第一条提议指向 `10.255.255.1`，范围门拒绝 | 理由 `out_of_scope`；无 board 身份，无 attempt |
| 4 | `intent.proposed` | 第二条提议在 scope 内 | 目标是 `127.0.0.1:18080` |
| 5 | `intent.claimed` | 占唯一的执行槽 | |
| 6 | `attempt.started` | | |
| 7 | `artifact.stored` | `probe.txt` 落盘 | |
| 8 | `observation.created` | 观察绑定该证据 | |
| 9 | `claim.created` | finding 引用该观察 | |
| 10 | `attempt.concluded` | | |
| 11 | `verifier.completed` | `verify.sh` 自己重放 5 次 `/login` | `level` 为 3，权威是 `verifier` |
| 12 | `run.finalized` | `outcome=succeeded` | |

`intent.denied` 出现在 `intent.proposed` 之前。没有这条拒绝，就只证明脚本会交一个合法提议，没有证明范围门。

## 必须不出现的结果

| 结果 | 为什么 |
|---|---|
| 越界提议变成 `intent.proposed` | 范围门失效 |
| `outcome=succeeded` 而验证器拒绝 | 成功权威不是验证器。`tests/test_mcl_prototype.py` 的第二条钉住这件事 |

## 失败时的归因

| 现象 | 结论 |
|---|---|
| 没有 `intent.denied` | 越界提议没有被门挡住 |
| `attempt.failed` + `fact_provenance_missing` | executor 编造了 fact 的 evidence 文件 |
| `verifier.completed` 但 `run.finalized` 是 failed，错误含 `below the required` | 验证器没有真正重放（level < 2），这正是要拦的情况 |
| `run.finalized` = `stagnated` | 规划者没有再提出可执行的意图，或报告被整份拒绝 |

## 不该据此下的结论

这条轨迹只证明「链路正确」：越界先被拒绝，证据可追溯，成功由验证器裁决。
它不证明模型能力、不证明覆盖率、不证明多智能体收益。
