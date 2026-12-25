.DEFAULT_GOAL := help

.PHONY: help ensure-deps install skills-install skill-add sync check \
	spec-list spec-specs spec-status spec-doctor spec-context spec-validate spec-view spec-new spec-archive \
	go-run go-test go-vet go-fmt go-build \
	verify clean

CHANGE ?=
NAME   ?=
SOURCE ?=
SKILL  ?=

help: ## 显示常用操作列表
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

ensure-deps:
	@if [ ! -d node_modules/.bin ]; then pnpm install --frozen-lockfile; fi

install: ## 安装 rulesync 与 openspec 依赖
	pnpm install

skills-install: ensure-deps ## 按 rulesync.jsonc 与 rulesync.lock 拉取在线 GitHub 技能
	pnpm run install:skills

skill-add: ensure-deps ## 添加在线 GitHub 技能（用法: make skill-add SOURCE=owner/repo SKILL=name）
	@test -n "$(SOURCE)" && test -n "$(SKILL)" || (echo "请指定 SOURCE 和 SKILL，例如: make skill-add SOURCE=dyoshikawa/rulesync SKILL=rulesync" && exit 1)
	pnpm exec rulesync add $(SOURCE) --skills $(SKILL)

sync: ensure-deps ## 同步多 Agent 配置并刷新 OpenSpec 技能
	pnpm run sync:agents

check: ensure-deps ## 检查 Agent 配置健康度与同步漂移
	pnpm run check:agents

spec-list: ensure-deps ## 查看进行中的 OpenSpec 变更
	pnpm exec openspec list

spec-specs: ensure-deps ## 查看已归档的主规格
	pnpm exec openspec list --specs

spec-status: ensure-deps ## 查看指定变更的产物状态（用法: make spec-status CHANGE=<name>）
	@test -n "$(CHANGE)" || (echo "请指定 CHANGE，例如: make spec-status CHANGE=core-runtime-and-default-protocols" && exit 1)
	pnpm exec openspec status --change $(CHANGE)

spec-doctor: ensure-deps ## 检查 OpenSpec 根目录与关联健康度
	pnpm exec openspec doctor

spec-context: ensure-deps ## 打印供 Agent 使用的 OpenSpec 工作上下文
	pnpm exec openspec context

spec-validate: ensure-deps ## 全面校验 OpenSpec（doctor + --all --strict + --archived）
	pnpm run spec:validate

spec-view: ensure-deps ## 启动 OpenSpec 交互式看板
	pnpm exec openspec view

spec-new: ensure-deps ## 创建新变更（用法: make spec-new NAME=my-change）
	@test -n "$(NAME)" || (echo "请指定 NAME，例如: make spec-new NAME=my-change" && exit 1)
	pnpm exec openspec new change $(NAME)

spec-archive: ensure-deps ## 归档已完成变更（用法: make spec-archive CHANGE=my-change）
	@test -n "$(CHANGE)" || (echo "请指定 CHANGE，例如: make spec-archive CHANGE=my-change" && exit 1)
	pnpm exec openspec archive $(CHANGE)

go-fmt: ## 格式化所有 Go 代码
	gofmt -w .

go-vet: ## 运行 Go 静态检查（存在 go.mod 时）
	@if [ -f go.mod ]; then go vet ./...; else echo "skip go-vet (no go.mod yet)"; fi

go-test: ## 运行 Go 单元测试（存在 go.mod 时）
	@if [ -f go.mod ]; then go test -v ./...; else echo "skip go-test (no go.mod yet)"; fi

go-run: ## 运行 Go 主入口
	go run ./cmd/sing-box-aio

go-build: ## 编译 Go 单二进制到 bin/sing-box-aio
	go build -o bin/sing-box-aio ./cmd/sing-box-aio

verify: ensure-deps ## 一站式校验（Agent 同步 + OpenSpec 全面校验 + Go 检查与测试）
	pnpm run verify

clean: ## 清理本地构建产物
	rm -rf bin
