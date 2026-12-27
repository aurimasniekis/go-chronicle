SHELL := /bin/bash
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# The full commit and its committer date (RFC 3339, UTC), as GoReleaser stamps them. Blank outside a Git checkout.
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null)
DATE ?= $(shell TZ=UTC git log -1 --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd 2>/dev/null)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)
GO ?= go
GOLANGCI := $(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
RADICALE_URL ?= http://127.0.0.1:5232/

.PHONY: all build test race integration lint gen check image radicale radicale-stop

all: check build

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/chronicle ./cmd/chronicle

test:
	$(GO) test ./...

race:
	$(GO) test -race -count=1 -timeout 20m ./...

# Tests against a real CalDAV server (make radicale).
integration:
	CHRONICLE_TEST_CALDAV_URL=$(RADICALE_URL) $(GO) test -count=1 ./internal/provider/caldav/ ./internal/apptest/

lint:
	$(GO) vet ./...
	$(GOLANGCI) run ./...
	@test -z "$$(gofmt -l cmd internal migrations)" || (echo "gofmt needed:"; gofmt -l cmd internal migrations; exit 1)

# Regenerate committed files derived from code.
gen:
	$(GO) run ./cmd/chronicle openapi > api/openapi.yaml
	$(MAKE) web-types

check: lint race

# The container image: web interface and server in one static binary.
image:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -t chronicle:dev .

# A local CalDAV server for development and integration tests, with the
# users chronicle/chronicle and other/other.
radicale:
	docker run -d --name chronicle-radicale -p 127.0.0.1:5232:5232 \
		-v $(CURDIR)/deploy/radicale/config:/config/config:ro \
		-v $(CURDIR)/deploy/radicale/users:/config/users:ro \
		tomsquest/docker-radicale:latest

radicale-stop:
	docker stop chronicle-radicale

# ---- Web interface (needs Node and pnpm) ----
WEB := cd web && pnpm

.PHONY: web web-types web-check e2e dev seed

web/node_modules: web/package.json web/pnpm-lock.yaml
	$(WEB) install --frozen-lockfile
	@touch $@

web: web/node_modules
	$(WEB) run build

web-types: web/node_modules
	$(WEB) run gen:api

web-check: web/node_modules
	$(WEB) run typecheck
	$(WEB) run lint
	$(WEB) run test

e2e: web build
	$(WEB) run e2e

# The server behind Vite's dev server, which reloads web changes at once.
# Sign-in works only at the address opened, so name it for other machines:
# make dev DEV_HOST=192.0.2.10 DEV_PORT=9595
DEV_HOST ?= 127.0.0.1
DEV_PORT ?= 5173
dev: web/node_modules
	@trap 'kill 0' EXIT; \
	DEV_PUBLIC=http://$(DEV_HOST):$(DEV_PORT) ./scripts/dev-backend.sh & \
	cd web && CHRONICLE_API=http://127.0.0.1:8097 pnpm exec vite --host $(DEV_HOST) --port $(DEV_PORT) --strictPort

# Calendars and events in the local Radicale, connected to the dev server.
seed:
	./scripts/dev-seed.py

# ---- Documentation website (site/, VitePress; needs Node and pnpm) ----
# Built from docs/, README.md, CONTRIBUTING.md, SECURITY.md and api/openapi.yaml; the build fails on a dead link, a
# link to a heading no page shows, or a missing screenshot. Output: site/.vitepress/dist.

.PHONY: site site-dev site-check site-shots

site:
	cd site && pnpm install --frozen-lockfile && pnpm run build

site-dev:
	cd site && pnpm install --frozen-lockfile && pnpm run dev

# The screenshot references alone, without a build.
site-check:
	cd site && pnpm run check:shots

# Retake the screenshots in site/public/screenshots from the real web interface, with sample calendars on a throwaway
# Radicale in Docker (needs bin/chronicle with the interface, the web and site dependencies and Playwright's Chromium:
# make web build, cd web && pnpm exec playwright install chromium).
site-shots: web/node_modules
	cd site && pnpm install --frozen-lockfile
	node site/scripts/take-shots.mjs
