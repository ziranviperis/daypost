# Daypost 常用命令
#
# 用法：make help

SHELL   := /bin/bash
GO      ?= go
BIN     ?= bin/daypost
DB      ?= ./data/daypost.db
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: help run build test vet fmt tidy check clean db-shell db-inspect docker docker-down

help:
	@echo "Daypost"
	@echo ""
	@echo "  make run          启动服务（需先准备 .env）"
	@echo "  make build        编译到 $(BIN)"
	@echo "  make test         运行全部测试"
	@echo "  make vet          静态检查"
	@echo "  make fmt          格式化 Go 代码"
	@echo "  make check        fmt + vet + test"
	@echo "  make tidy         整理依赖"
	@echo "  make db-shell     打开 SQLite 交互终端（$(DB)）"
	@echo "  make db-inspect   打印数据库关键内容"
	@echo "  make docker       构建并启动容器"
	@echo "  make clean        清理构建产物与本地数据"

run:
	$(GO) run ./cmd/server

build:
	CGO_ENABLED=0 $(GO) build -trimpath -tags 'osusergo netgo' \
		-ldflags "-s -w -X main.version=$(VERSION)" -o $(BIN) ./cmd/server

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -w .

check: fmt vet test

tidy:
	$(GO) mod tidy

db-shell:
	sqlite3 $(DB)

db-inspect:
	./scripts/db-inspect.sh $(DB)

docker:
	docker compose up -d --build

docker-down:
	docker compose down

clean:
	rm -rf bin
	@echo "已清理 bin/；如需清理数据请手动删除 ./data"
