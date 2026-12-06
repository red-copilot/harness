# ADR 0009: 工作台元数据使用 sidecar，预留 schema v9

- Status: Proposed (workbench)
- Date: 2026-12-06
- Deciders: Red Harness maintainers
- Related: [workbench-architecture.md](../workbench-architecture.md), [ADR 0007](0007-schema-v5-cutover.md)

## Context

工作台需要持久化三类元数据：

1. 外部目标（ID、地址、备注）。
2. 服务端作者化预设（执行配置）。
3. 操作员审计与 run → preset/target 索引。

canonical SQLite 是 Run 审计之记录，schema 版本为 8（v5 目标为 6/新 journal），升级必须走备份→验证→`OpenFresh` 的单向切换（[ADR 0007](0007-schema-v5-cutover.md)）。工作台的元数据与 Run journal 无关，且控制面形态仍在演进。

## Decision

Phase 1–5 不升级 canonical schema，工作台元数据放 sidecar：

```text
.harness/workbench/
  targets.yaml
  presets.yaml
  run-index.jsonl
  audit.jsonl        # 独立 SHA-256 链
```

并通过 `internal/workbench/store` 的接口（`TargetStore`、`PresetStore`、`RunIndex`、`AuditStore`）隔离实现。未来可替换为 SQLite v9 实现而不改 handler。

单写者由同一 `<db>.lock` 加进程内 mutex 保证；YAML 写入 temp + fsync + rename；PATCH 使用内容哈希 `If-Match`。

## Consequences

### Positive

- 不触碰 canonical schema，避免昂贵的单向切换与停机窗口。
- 工作台元数据与 Run 审计分离，职责清晰。
- sidecar 审计有独立哈希链，可独立校验与备份。
- 存储接口保留 v9 迁移路径。

### Negative / costs

- 不支持多实例并发写；单进程租约是硬约束。
- JSONL 全量扫描在审计量极大时性能下降。
- 需要额外维护 sidecar 的原子写、备份与恢复。

### Neutral

- sidecar 不是 Run 证据链的一部分，报告必须分别标注两类链。
- `harness backup` 需同时归档 sidecar 并在 manifest 增加 workbench 段。

## 触发 v9 的条件

满足任一条件时另立 ADR 评估 schema v9：

1. 需要多个控制面实例并发写同一库。
2. 目标/审计需要关系型查询与分页，sidecar 扫描不可接受。
3. 会话/角色需要跨实例持久化。
4. 合规要求把操作员审计纳入 canonical 数据库。

届时仍走备份→验证→`OpenFresh` 的单向切换，不原地迁移。

## Alternatives considered

1. **直接升 schema v9**：当前收益不足，且切换成本高。拒绝（暂缓）。
2. **把目标写进 Run spec**：目标生命周期长于 Run，且会污染 canonical Run 记录。拒绝。
3. **操作员审计写进 journal**：journal 是 Run 的证据链，操作员动作不属于 Run 内部事实；会混淆两类信任边界。拒绝。
4. **仅内存存储**：重启丢失目标与审计。拒绝。

## References

- 切换规则：[ADR 0007](0007-schema-v5-cutover.md)、`store/sqlite/store.go`、`store/sqlite/backup.go`。
- 架构：[workbench-architecture.md](../workbench-architecture.md) 第 5 节。
