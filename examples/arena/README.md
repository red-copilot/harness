# Arena 配置

一个平台 = 一份 YAML。适配器只认下面五个动词，以及配置里声明的取值；代码里没有任何"如果平台是 X"。

```
tasks  →  start  →  submit  →  close        （+ 可选 hint：付费信息）
```

## 三步接一个新平台

```bash
# 1. 写配置（8 个维度，5 个端点）
cp examples/arena/tsecbench.yaml examples/arena/myarena.yaml

# 2. 探测：把声明和真实响应逐字段比对，失败即退出
harness arena probe --config examples/arena/myarena.yaml

# 3. 一致性：list → start → submit(故意错) → close 跑一遍
harness arena conformance --config examples/arena/myarena.yaml --tasks 2 --allow-submit
```

`probe` 只发一次只读请求，**不改任何状态**。`conformance` 会真的起靶场，默认**不提交**；加 `--allow-submit` 才会发一个必然错误的答案，用来验证"判错"这条路径（以及确认一个错答案没有被当成对的）。

## 输出示例

```
$ harness arena probe --config examples/arena/tsecbench.yaml
config: examples/arena/tsecbench.yaml (http)
tasks: 63 (done 0)
first task: c-01
ops: tasks start submit close
budget: run=21600s task=1800s concurrency=3 extend=1800s
```

## TSecBench 这份配置的实际状态

`tsecbench.yaml` 用真机跑过一次：请求到达平台、鉴权被接受、路径正确，但平台返回

```
409 conflict: task task_202612ak1afmm1sl already finished
```

这说明**协议对、凭证对、任务已结束**。换一张有效准考证即可直接使用；配置本身不需要改。

## 字段速查

| 块 | 作用 | 关键字段 |
|---|---|---|
| `base` | 平台地址与凭证 | `url`、`auth.header`/`auth.env`（凭证只从环境变量读，不进日志） |
| `tasks` | 题从哪来 | `items`（列表路径）、`fields`（逻辑名 → 文档路径） |
| `start` | 环境供给 | `params_in`、`id_param`、`addresses`、`runtime` |
| `submit` | 怎么交、怎么判 | `params_in`、`body`、`accepted`（`correct` 或 `code==accepted`）、`confirm` |
| `close` | 释放 | `id_param`、`confirm` |
| `hint` | 付费信息（可选） | `fields.text`、`fields.cost` |
| `budget` | 预算语义 | `run_seconds`、`task_seconds`、`concurrency`、`extend_on_accept_seconds` |
| `credit` | 排名口径 | `partial`、`tiebreak: elapsed` |

路径语言只有 `$`、`$.a.b`、`$[0]`、`$.a[0].b`。占位符只有 `{{id}}` 和 `{{submission}}`。**多一个都不支持**——需要逻辑时写 30 行 Go 适配器，而不是发明一门表达式语言。

## 失败关闭清单

以下情况 `probe` 直接失败，不会"跑起来再说"：

- `apiVersion` 不是 `arena/v1`
- 未知字段（拼写错误）
- `submit` 没写 `accepted`（不判分的提交不允许存在）
- `submit` 没有 `{{submission}}`（答案根本没发出去）
- `submit` 声明了 `confirm`，但平台返回里没有这些字段（**"平台说对了"必须有计数为证**）
- `close` 的 `confirm` 缺失或为 false（容器没释放就当成功）
- `auth.env` 指向的环境变量为空（不带凭证去跑，第一次提交才发现）

## 三种 kind

| kind | 用途 | 例子 |
|---|---|---|
| `http` | 有 HTTP 控制面的平台 | `tsecbench.yaml` |
| `static` | 单个已就绪目标（红队项目） | `static.yaml` |
| `file` | 离线投递：任务清单 + 结果文件 | `harness arena probe --config` 自带示例见测试 |

`static` 的 `Close` 是空操作（适配器什么都没提供），`Submit` 是 `ErrUnsupported`（报告由人评）。`file` 的 `Submit` 返回 `pending`，从不声称已接受——只有离线判题器有权给分。
