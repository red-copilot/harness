SHELL := /bin/bash

GO ?= go
NPM ?= npm
DOCKER ?= docker
DIST_DIR ?= dist
BIN_DIR := $(DIST_DIR)/bin
IMAGE ?= red-harness-v6:local

.PHONY: build test race vet web docker demo fmt

build: web
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN_DIR)/harnessd ./cmd/harnessd
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN_DIR)/harnessctl ./cmd/harnessctl
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN_DIR)/harness-tsec ./cmd/harness-tsec
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN_DIR)/harness-worker ./cmd/harness-worker

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

web:
	$(NPM) --prefix web ci
	$(NPM) --prefix web run build

docker:
	$(DOCKER) build -t $(IMAGE) .

demo:
	bash examples/v6/demo.sh

fmt:
	gofmt -w $$(git ls-files '*.go')
