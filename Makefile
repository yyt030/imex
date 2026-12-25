# VERSION 自动派生自最近的 git tag，无需每次发版手改。
# git describe 输出带 v 前缀（如 v0.49.0），这里用 $(TAG_DESC) 取回后以 make 的
# patsubst 去掉首字符 v，保持版本号与此前 0.49.0 一致（docker tag 亦不带 v）。
# --always：无 tag 时回退短 hash；--dirty：工作树有未提交改动时追加 -dirty；
# git 不可用时回退 dev。仍可用 `make VERSION=x.y.z` 显式覆盖。
TAG_DESC := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
VERSION ?= $(patsubst v%,%,$(TAG_DESC))
BUILD_TIME := $(shell date -u '+%Y-%m-%d_%H:%M:%S')
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")

# 交叉编译强制关闭 CGO：纯 Go 实现无需目标平台 C 工具链，
# 产物为静态链接二进制，可在任意 Linux 发行版直接运行。
CGO_ENABLED ?= 0

LDFLAGS := -s -w \
	-X github.com/imex/cmd.Version=$(VERSION) \
	-X github.com/imex/cmd.BuildTime=$(BUILD_TIME) \
	-X github.com/imex/cmd.GitCommit=$(GIT_COMMIT)

GOBUILD := CGO_ENABLED=$(CGO_ENABLED) go build -trimpath -ldflags "$(LDFLAGS)"

BINARY := imex
BUILD_DIR := bin

# 构建产物一律不压缩（含交叉编译）。产物以静态链接二进制直接交付，
# 由外层 tar.gz 打包时统一压缩（Linux/Windows 均用 tar.gz），不在 make 阶段引入 upx。

.PHONY: all build build-all linux windows clean docker vet test test-live

all: build

build:
	@mkdir -p $(BUILD_DIR)
	$(GOBUILD) -o $(BUILD_DIR)/$(BINARY) .

# 交叉编译 Linux（仅 amd64；其他架构显式指定 GOARCH，如 arm64）
linux:
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=$(CGO_ENABLED) GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY)-linux-amd64 .

windows:
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=$(CGO_ENABLED) GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY)-windows-amd64.exe .

# 发布平台交叉编译产物（Linux amd64 + Windows amd64；其他平台请在本机 make build 或显式指定 GOARCH）
build-all: linux windows

vet:
	CGO_ENABLED=$(CGO_ENABLED) go vet ./...

# -race 需要 cgo，与发布构建的 CGO_ENABLED=0 无关，这里固定为 1。
test:
	CGO_ENABLED=1 go test -race ./...

# 真实 MySQL 端到端测试。需要一个已存在的库：
#   IMEX_TEST_DSN='root:secret@tcp(127.0.0.1:3306)/imex_it' make test-live
test-live:
	@if [ -z "$$IMEX_TEST_DSN" ]; then \
		echo "IMEX_TEST_DSN is not set (e.g. 'root:secret@tcp(127.0.0.1:3306)/imex_it')"; \
		exit 2; \
	fi
	CGO_ENABLED=1 go test -race ./test/integration -run Live -v

clean:
	rm -rf $(BUILD_DIR)

docker:
	docker build --build-arg VERSION=$(VERSION) -t $(BINARY):$(VERSION) .
