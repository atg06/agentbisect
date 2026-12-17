BINARY  := agentbisect
PKG     := ./cmd/agentbisect
DIST    := dist
VERSION ?= 0.1.0
LDFLAGS := -s -w -X main.version=$(VERSION)
GOFLAGS := -trimpath

.PHONY: all build test race lint fmt cross clean

all: build test

build:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o bin/$(BINARY) $(PKG)

test:
	go test ./... -count=1

race:
	go test -race ./... -count=1

lint:
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed:"; gofmt -l .; exit 1; }
	go vet ./...

fmt:
	gofmt -w .

# Six release binaries: linux/darwin/windows x amd64/arm64.
cross:
	@mkdir -p $(DIST)
	@for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do \
		os=$${t%/*}; arch=$${t#*/}; ext=""; \
		[ "$$os" = windows ] && ext=.exe; \
		out=$(DIST)/$(BINARY)_$${os}_$${arch}$$ext; \
		echo "build $$out"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $$out $(PKG) || exit 1; \
	done

clean:
	rm -rf bin $(DIST)
