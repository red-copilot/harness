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

# Executor images: the vulnerability knowledge bases (nuclei templates,
# exploitdb) and, separately, the optional controlled channel. Metasploit adds
# over a gigabyte, so it stays out of the default image.
BENCH_IMAGE ?= harness/pi-kali:bench
C2_IMAGE    ?= harness/pi-kali:c2

image-bench:
	$(DOCKER) build --network host -t $(BENCH_IMAGE) sandbox/docker/pi-kali-bench

image-c2:
	$(DOCKER) build --network host -t $(C2_IMAGE) sandbox/docker/pi-kali-c2

demo:
	bash examples/v6/demo.sh

fmt:
	gofmt -w $$(git ls-files '*.go')
