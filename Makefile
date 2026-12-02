.PHONY: all ui build test vet clean dev-agent dev-web

GOFLAGS := -trimpath
LDFLAGS := -s -w
export CGO_ENABLED := 0

all: ui build

ui:
	cd web && npm ci && npm run build

build:
	go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o bin/ ./cmd/...

test:
	go test ./...

vet:
	go vet ./...

clean:
	rm -rf bin web/.svelte-kit
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete

# Local development without touching the system (in-memory fake):
dev-agent: build
	mkdir -p .dev
	bin/hoskia-agent --dry-run --config /dev/null --socket .dev/agent.sock --state-db .dev/state.db

dev-web: build
	bin/hoskia-web --config /dev/null --socket .dev/agent.sock --sessions-db .dev/sessions.db --listen 127.0.0.1:8083 --insecure-cookies
