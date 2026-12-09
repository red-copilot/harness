SHELL := /bin/bash

PY ?= python3
PIP ?= $(PY) -m pip
NPM ?= npm
DOCKER ?= docker
IMAGE ?= red-harness:local
PKG := red-harness-py

.PHONY: install test web docker demo fmt

install:
	$(PIP) install -e $(PKG)

test:
	cd $(PKG) && PYTHONPATH=. $(PY) -m pytest tests -q

web:
	$(NPM) --prefix web ci
	$(NPM) --prefix web run build

docker:
	$(DOCKER) build -t $(IMAGE) .

demo:
	cd $(PKG) && PYTHONPATH=. $(PY) -m red_harness run --config ../examples/run.yaml

fmt:
	$(PY) -m compileall -q $(PKG)/red_harness
