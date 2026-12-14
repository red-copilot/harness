# Lint 与工程检查

在仓库根目录使用 Python 3.11+ 和 GNU Make。开发工具版本固定在 `requirements-dev.txt`，运行时依赖由 `pyproject.toml` 声明。

```bash
python3 -m venv .venv
.venv/bin/python -m pip install -r requirements-dev.txt -e .
.venv/bin/pre-commit install
make lint-fast
make check
```

Make 优先使用 `.venv/bin/python`，没有该文件时使用 `python3`。已有环境可以用 `make PY=/path/to/python lint` 指定。遇到 `No module named ...` 时，检查同一个解释器的 `-m pip show ruff mypy pytest bandit`。

## 提交前

| 命令 | 行为 |
| --- | --- |
| `make lint-fast` | 运行 `lint-ruff` 和 `lint-types`。Ruff 检查包和测试，mypy 严格检查 `core/` 和 `env.py`。 |
| `make lint` | 增加 `lint-security` 的 Bandit Medium+ 检查和 `lint-arch` 的项目约束测试。 |
| `make check` | 运行 `lint`、`compile` 和全量 `test`。 |
| `make fmt FILES="tests/test_lint_config.py"` | 原地格式化显式传入的路径。仅传入本次需要格式化的 Python 文件。 |
| `make fmt-check` | 只读检查全量格式。有待格式化的文件时返回失败。 |
| `make lint-advisory` | 显示全量 mypy、候选 Ruff 规则 `UP,SIM,RUF` 和格式诊断。有诊断时命令失败。 |
| `make lint-report` | CI 使用同一组建议检查。工具返回 1 的诊断仅报告，工具缺失、配置错误等执行失败仍阻断。 |

提交钩子使用独立环境。Ruff 对变更文件应用安全修复，Bandit 检查变更的包文件，包内 Python 变更触发严格类型检查。审阅自动修复后重新暂存。格式化钩子保持手动。运行 `.venv/bin/pre-commit run --all-files` 可复现全量钩子。

## 维护检查范围

- CI 保留 `lint` 和 `test` 两个任务。`lint` 运行必过检查及建议报告，`test` 编译并运行带覆盖率的全量测试。两个任务都使用与本地相同的 Make 入口。
- 在 `pyproject.toml` 的 `tool.ruff.lint.select` 增加一组规则前，先对整个包和测试试跑 `ruff check --extend-select <规则组> red_harness tests`。按组提交，避免批量改写旧文件。
- 扩大严格类型范围时，同步更新 `tool.mypy.files` 和严格模块的 `overrides`。钩子和 Make 都从配置读取检查路径。全量 mypy 显式指定包目录，因此仍会显示未纳入严格范围的存量问题。
- 更新开发工具时同步更新 `.pre-commit-config.yaml` 的 `rev`。`tests/test_lint_config.py` 检查版本、严格模块与 CI 入口。
- `tests/test_import_boundary.py` 检查分层和循环依赖，`v6` 仅共享 `core`。`tests/test_domain_purity.py` 检查纯领域中直接访问时钟、随机源、环境和文件的常见调用，覆盖局部导入与别名。`tests/test_repo_layout.py` 检查包与测试模块文件名保持 snake_case。动态调用与任意对象的运行时类型仍需人工审阅。
- `tests/test_persisted_compat.py` 使用固定样本核对历史编码和摘要。兼容性检查失败时先查明编码变化，保留旧样本。事务回滚与重试由 `tests/test_store_atomicity.py` 在 `make test` 中验证。
