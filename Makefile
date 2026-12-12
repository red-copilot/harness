SHELL := /bin/bash

PY ?= $(if $(wildcard .venv/bin/python),.venv/bin/python,python3)
PIP ?= $(PY) -m pip
DOCKER ?= docker
IMAGE ?= red-harness:local
SOURCES := red_harness tests

.PHONY: install test docker demo compile check fmt fmt-check lint lint-fast \
        lint-ruff lint-types lint-security lint-arch lint-advisory lint-report

install:
	$(PIP) install -e .

test:
	PYTHONPATH=. $(PY) -m pytest tests -q $(PYTEST_ARGS)

docker:
	$(DOCKER) build -t $(IMAGE) .

demo:
	PYTHONPATH=. $(PY) -m red_harness run --config examples/run.yaml

compile:
	$(PY) -m compileall -q red_harness

check: lint compile test

lint: lint-fast lint-security lint-arch

lint-fast: lint-ruff lint-types

lint-ruff:
	$(PY) -m ruff check $(SOURCES)

lint-types:
	$(PY) -m mypy --strict --config-file=pyproject.toml

lint-security:
	$(PY) -m bandit -c pyproject.toml -r red_harness -q -ll

lint-arch:
	PYTHONPATH=. $(PY) -m pytest -q tests/test_import_boundary.py tests/test_domain_purity.py \
		tests/test_persisted_compat.py tests/test_lint_config.py

fmt:
	@test -n "$(strip $(FILES))" || { printf '%s\n' 'Usage: make fmt FILES="path/to/file.py ..."'; exit 2; }
	$(PY) -m ruff format -- $(FILES)

fmt-check:
	$(PY) -m ruff format --check $(SOURCES)

# Both tools use 1 for findings and 2 for execution/configuration failures.
# Check imports first because Python also returns 1 for a missing module.
lint-advisory lint-report:
	$(PY) -m mypy --version
	$(PY) -m ruff --version
	@findings=0; \
	report() { local rc; "$$@" || { rc=$$?; if (( rc != 1 )); then exit "$$rc"; fi; findings=1; }; }; \
	report $(PY) -m mypy red_harness; \
	report $(PY) -m ruff check --extend-select UP,SIM,RUF --statistics $(SOURCES); \
	report $(PY) -m ruff format --check --output-format=concise $(SOURCES); \
	if [[ $@ == lint-advisory ]]; then exit "$$findings"; fi
