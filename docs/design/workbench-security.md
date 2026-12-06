# 工作台安全模型

> **状态：核心实现已落地。** 首版即按公网/远程部署设计。本文档定义认证、授权、传输、输入约束与审计；不改变内核的 `caller_managed` 隔离语义。

## 1. 威胁模型

工作台把 Run 数据与执行控制暴露到网络，新增的攻击面：

| 资产 | 威胁 | 缓解 |
|---|---|---|
| Run 证据（可能含 recovered flag） | 未授权读取 | 认证 + 角色 scope；下载审计 |
| 执行控制 | 未授权启动/取消 Run | 认证 + operator scope + CSRF |
| 宿主机 | 通过任意镜像/挂载执行代码 | 请求不含执行配置；预设由服务端作者化 |
| 审计完整性 | 操作员否认/篡改 | 独立哈希链审计 + canonical journal 链 |
| 凭证 | token 泄露到日志/URL | 不记录 token；不接受查询串凭证 |

明确不在范围：拥有数据库文件读写权限的恶意管理员（本地 SQLite 不是对抗性边界）；网络 ACL（`caller_managed`）。

## 2. 身份与角色

- 默认绑定 `127.0.0.1`。
- 非 loopback 绑定在**任何模式**下都要求认证；控制模式必须配置 token。
- 可选：启动时生成一次性临时 admin token 打印到 stdout，不持久化。
- `--auth-token-file`（权限 0600）：

```yaml
operators:
  - name: alice
    role: admin
    token_sha256: "<hex>"
  - name: bob
    role: operator
    token_sha256: "<hex>"
```

- 也支持 `HARNESS_API_TOKEN`（本地开发）与 `HARNESS_VIEWER_TOKEN`。
- token 比较使用常量时间；绝不记录明文或哈希。

角色到 scope：

| 角色 | scopes |
|---|---|
| viewer | `runs:read`, `targets:read`, `reports:read` |
| operator | viewer + `runs:write`, `targets:write`, `hints:write` |
| admin | operator + `audit:read`, `settings:write`, `recovery:write` |

scope 在服务端强制；UI 的角色化只是体验优化，不是安全边界。

## 3. 会话与 CSRF

- `POST /api/session` 用 token 换取 HMAC 签名的会话 cookie：`HttpOnly`、`SameSite=Strict`、TLS 时 `Secure`、`Path=/`。
- 服务端签名密钥仅存内存；重启使会话失效（可接受，重新交换 token）。
- 同时下发可读的 `harness_csrf` cookie（随机值）。
- cookie 鉴权的写请求必须带 `X-CSRF-Token` 且与 `harness_csrf` 双提交一致，并校验 `Origin` 为同源或白名单。
- bearer 鉴权的写请求跳过 CSRF，但仍校验 `Origin`（若存在）。
- 会话有绝对过期时间与空闲过期时间。

## 4. 传输与部署

- `--tls-cert` / `--tls-key` 启用 TLS。
- 非 loopback + `--control` 默认要求 TLS；仅显式 `--insecure-non-loopback` 可关闭（打印显著警告）。
- TLS 启用时发送 `Strict-Transport-Security`，cookie 置 `Secure`。
- 文档提供反向代理模式（nginx/Caddy 终止 TLS，代理到 loopback 明文）。
- `remote_addr` 默认取直连 peer；**不信任** `X-Forwarded-For`，除非未来增加显式可信代理配置。审计中注明这一点。

## 5. 输入约束

这是控制面最重要的安全规则：**API 请求永远不携带执行配置。**

- `POST /api/runs` 只接受：`preset_id`、`target_id`、`task.objective`、有限策略覆盖、幂等键。
- 预设文件（服务端作者化）才包含镜像、命令、挂载、网络、capability、资源限制、verifier 路径与 secret 引用。
- 预设加载复用严格解码（`KnownFields(true)`）与 `sandbox/docker` 挂载校验，包括拒绝 Docker socket。
- API 声明的目标只能是 `external`：ID、地址、备注。不得声明 `image`/`compose` 供应器。
- secret 值由服务端 `SecretSource` 解析；`/api/presets` 只返回名称。
- 请求体上限 64 KiB；拒绝未知字段；写请求必须 JSON。

## 6. 速率限制与防滥用

- 认证尝试按 peer IP 令牌桶 + 连续失败锁定。
- 写端点按 peer IP 限流；返回 `429` 与 `Retry-After`。
- SSE 连接数按会话限制（默认 8），避免扇出放大。
- 下载端点限流并审计。
- 不在首版实现跨实例分布式限流。

## 7. 审计

- 操作员审计写入独立哈希链 `audit.jsonl`：`seq`、`prev_hash`、`hash`、`actor`、`role`、`action`、`target`、`request_id`、`remote_addr`、`at`、`outcome`、`detail`。
- 覆盖：登录成功/失败、创建/取消/恢复/中断 Run、目标增删改、hint 注入、报告导出、证据下载、链校验、恢复动作、备份。
- 审计写入失败：**前置**的权限判断类动作拒绝执行；已开始的 Run 不因审计落盘失败而被取消，但错误必须在 health 与日志中可见。
- canonical journal 链（`VerifyRecordChain`）与操作员审计链相互独立，报告中分别标注。

## 8. 证据与脱敏

- 现有脱敏规则不变：只针对已注册 secret 值，不按形状清洗；recovered flag 是交付物，原样保留。
- 证据下载仅对具备 `runs:read` 的认证主体开放，并记录审计。
- 二进制 artifact 命中已知 secret 时仍拒绝归档（内核规则）。
- artifact 下载前重算 SHA-256；不匹配拒绝并审计。

## 9. 与 `caller_managed` 的关系

- 工作台不实施网络 ACL。
- 目标地址是操作员的授权声明；UI 与报告必须明确写出这一点。
- 容器加固边界不变：无 Docker socket、只读根文件系统、`no-new-privileges`、capability drop、资源限制。

## 10. 备份与恢复

- `harness backup` 归档数据库与 `.harness/workbench/`，manifest 包含两侧 SHA-256 与行数/文件数。
- 备份文件权限 0600；恢复流程要求离线并校验 manifest。
- 会话密钥与临时 token 不进入备份。
