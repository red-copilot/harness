SHELL := /bin/bash

PY ?= python3
PIP ?= $(PY) -m pip
DOCKER ?= docker
IMAGE ?= red-harness:local

.PHONY: install test docker demo fmt

install:
	$(PIP) install -e .

test:
	PYTHONPATH=. $(PY) -m pytest tests -q

docker:
	$(DOCKER) build -t $(IMAGE) .

demo:
	PYTHONPATH=. $(PY) -m red_harness run --config examples/run.yaml

fmt:
	$(PY) -m compileall -q red_harness
