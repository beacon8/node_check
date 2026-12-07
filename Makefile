.PHONY: build build-web build-all test race vet run-agent run-biz release release-verify clean

# Reality / uTLS 需要 sing-box 的 with_utls 构建标签；默认所有二进制和测试都带上。
GO_TAGS ?= with_utls
VERSION ?= 0.2.0
LDFLAGS ?= -s -w -X main.version=$(VERSION)

build:
	mkdir -p bin
	go build -trimpath -tags "$(GO_TAGS)" -ldflags "$(LDFLAGS)" -o bin/nodecheck-agent ./cmd/nodecheck-agent
	go build -trimpath -tags "$(GO_TAGS)" -ldflags "$(LDFLAGS)" -o bin/nodecheck-bizdemo ./cmd/nodecheck-bizdemo

build-web:
	cd web && npm install && npm run build

build-all: build-web build

test:
	go test -tags "$(GO_TAGS)" ./...

race:
	go test -tags "$(GO_TAGS)" -race ./internal/agent/ ./internal/bizdemo/ ./internal/probe/ ./internal/link/ ./internal/capability/ ./internal/netguard/

vet:
	go vet -tags "$(GO_TAGS)" ./...

release:
	VERSION="$(VERSION)" ./scripts/build-release.sh

release-verify:
	cd "dist/release/v$(VERSION)" && \
		if command -v sha256sum >/dev/null 2>&1; then sha256sum -c SHA256SUMS; else shasum -a 256 -c SHA256SUMS; fi

run-agent:
	go run ./cmd/nodecheck-agent

run-biz:
	go run ./cmd/nodecheck-bizdemo

clean:
	rm -rf bin data web/dist
