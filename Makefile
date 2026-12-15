SHELL := /bin/bash
.DEFAULT_GOAL := help

BACKEND_PORT ?= 8020
FRONTEND_PORT ?= 3020
HEALTH_PATH ?= /healthz
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo v0.1.0)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_DATE ?= $(shell date -u +%Y-%m-%d)
GOCMD ?= go
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(BUILD_DATE)

.PHONY: help install dev build build-go build-web lint lint-go lint-web test test-go check clean docker-build

help: ## 显示可用命令
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

install: ## 安装前后端依赖（幂等）
	$(GOCMD) mod download
	cd web && pnpm install --frozen-lockfile

dev: ## 一条命令启动前后端，Ctrl-C 一起退出
	BACKEND_PORT=$(BACKEND_PORT) FRONTEND_PORT=$(FRONTEND_PORT) HEALTH_PATH=$(HEALTH_PATH) bash scripts/dev.sh

build: build-web build-go ## 构建前后端产物

build-web: ## 构建前端（产物内嵌到二进制）
	cd web && pnpm build

build-go: ## 构建单二进制
	mkdir -p bin
	CGO_ENABLED=0 $(GOCMD) build -trimpath -ldflags "$(LDFLAGS)" -o bin/preview-deployer ./cmd/preview-deployer

lint: lint-go lint-web ## 静态检查

lint-go: ## Go 静态检查
	$(GOCMD) vet ./...
	test -z "$$(gofmt -l .)"

lint-web: ## 前端类型检查
	cd web && pnpm typecheck

test: test-go ## 运行全部测试

test-go: ## Go 单元测试
	$(GOCMD) test ./... -count=1

check: lint test build ## CI 与提交前统一入口

clean: ## 清理构建产物与临时文件
	rm -rf bin web/dist .dev data/*.db data/*.db-*

docker-build: ## 构建容器镜像
	docker build -t preview-deployer:$(VERSION) .
