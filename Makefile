PREFIX ?= $(HOME)/.local
BINARY := bin/yorkie
VERSION ?= dev

.PHONY: build test race run verify install
build:
	mkdir -p bin
	CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags "-X main.version=$(VERSION)" -o "$(BINARY)" ./cmd/yorkie

test:
	CGO_ENABLED=0 go test -buildvcs=false -p 2 ./...

race:
	@set -e; packages=$$(CGO_ENABLED=1 go list -buildvcs=false ./...); \
	for package in $$packages; do CGO_ENABLED=1 go test -race -p 1 "$$package"; done

run: build
	"$(BINARY)" --env-file .env

verify: test build
	CGO_ENABLED=0 go vet -buildvcs=false -p 2 ./...

install: build
	install -Dm755 "$(BINARY)" "$(PREFIX)/bin/yorkie"

.PHONY: live
live:
	YORKIE_LIVE=1 YORKIE_ENV_FILE="$(CURDIR)/.env" CGO_ENABLED=0 go test -buildvcs=false ./internal/integration -run TestLiveReadOnly -v -count=1
