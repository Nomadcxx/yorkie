PREFIX ?= $(HOME)/.local
BINARY := bin/yorkie
INSTALLER := bin/yorkie-installer
VERSION ?= dev
DIST := dist
# The release matrix install.sh maps machines onto.
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64

.PHONY: build test race run verify install installer dist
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

installer:
	mkdir -p bin
	CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags "-X main.version=$(VERSION)" -o "$(INSTALLER)" ./cmd/installer

# dist builds the release archives: one tarball per platform with yorkie and
# yorkie-installer at the top level, plus SHA256SUMS over them. Names carry the
# version without the leading v, matching what install.sh downloads.
dist:
	@set -e; \
	rm -rf "$(DIST)"; \
	mkdir -p "$(DIST)"; \
	for platform in $(PLATFORMS); do \
		os=$${platform%/*}; arch=$${platform#*/}; \
		stage="$(DIST)/staging/$${os}_$${arch}"; \
		mkdir -p "$$stage"; \
		for command in yorkie installer; do \
			name=yorkie; [ "$$command" = installer ] && name=yorkie-installer; \
			CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -buildvcs=false -trimpath \
				-ldflags "-s -w -X main.version=$(VERSION)" -o "$$stage/$$name" ./cmd/$$command; \
		done; \
		tar -czf "$(DIST)/yorkie_$(VERSION)_$${os}_$${arch}.tar.gz" -C "$$stage" yorkie yorkie-installer; \
	done; \
	rm -rf "$(DIST)/staging"; \
	cd "$(DIST)" && sha256sum yorkie_*.tar.gz > SHA256SUMS

.PHONY: live
live:
	YORKIE_LIVE=1 YORKIE_ENV_FILE="$(CURDIR)/.env" CGO_ENABLED=0 go test -buildvcs=false ./internal/integration -run TestLiveReadOnly -v -count=1
