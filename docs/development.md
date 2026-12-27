# Development

## Requirements

- Go (version in `go.mod`)
- Node.js 24 and pnpm (web interface)
- Docker (Radicale for integration tests; container image)
- Python 3 (only for `make seed`)

## Layout

| Path | Contents |
| --- | --- |
| `cmd/chronicle` | The binary. |
| `internal/...` | Server packages; see [architecture.md](architecture.md#components). |
| `internal/apptest` | Application tests: the whole server against a real CalDAV server. |
| `internal/storetest` | Test helpers for a store on a temporary database. |
| `migrations` | SQL migrations, embedded and run at start. |
| `api/openapi.yaml` | Generated OpenAPI document of the admin API. |
| `web` | The web interface (React, TanStack Router and Query, Vite). Built into `internal/webui/dist` and embedded. |
| `web/e2e` | Playwright browser tests. |
| `deploy` | `docker-compose.yml` and the Radicale configuration. |
| `scripts` | `dev-backend.sh`, `dev-seed.py`. |

## Make targets

| Target | What it does |
| --- | --- |
| `make build` | `bin/chronicle`, static (`CGO_ENABLED=0`), with `main.version` from `git describe`, `main.commit` and `main.date` (commit date, UTC) from Git. Embeds whatever is in `internal/webui/dist`. |
| `make web` | Installs web dependencies (`pnpm install --frozen-lockfile`) and builds the interface into `internal/webui/dist`. |
| `make test` | `go test ./...` |
| `make race` | `go test -race -count=1 -timeout 20m ./...` |
| `make integration` | CalDAV adapter and application tests against Radicale (`RADICALE_URL`, default `http://127.0.0.1:5232/`). |
| `make lint` | `go vet`, golangci-lint (pinned version, run with `go run`), and a `gofmt` check of `cmd`, `internal`, `migrations`. |
| `make check` | `lint` + `race`. |
| `make all` | `check` + `build`. |
| `make gen` | Regenerates `api/openapi.yaml` and the web interface's API types. |
| `make image` | Docker image `chronicle:dev`, with the same version, commit and date passed as build args. |
| `make radicale` / `make radicale-stop` | Start/stop Radicale in Docker as `chronicle-radicale` on `127.0.0.1:5232`. |
| `make web-types` | `pnpm gen:api`: `web/src/lib/api/schema.gen.ts` from `api/openapi.yaml`. |
| `make web-check` | Web type check, ESLint, Vitest. |
| `make e2e` | `make web build`, then the Playwright tests. |
| `make dev` | Development server (below). |
| `make seed` | Fills Radicale with calendars and events and connects them to the development server. |

## Development server

```sh
make radicale     # once: a local CalDAV server
make dev          # backend on 127.0.0.1:8097, Vite on 127.0.0.1:5173
make seed         # in another terminal: sample calendars and events
```

Open <http://127.0.0.1:5173> and sign in as `admin` / `chronicle-dev`.

`make dev` runs `scripts/dev-backend.sh` (builds and runs `chronicle serve`)
and Vite, which proxies the API to the backend and reloads web changes at
once. The backend uses:

| Variable | Value |
| --- | --- |
| `CHRONICLE_HTTP_LISTEN` | `127.0.0.1:8097` |
| `CHRONICLE_HTTP_EXTERNAL_URL` | the Vite origin (`http://$(DEV_HOST):$(DEV_PORT)`) |
| `CHRONICLE_HTTP_TRUSTED_PROXIES` | `127.0.0.1/32` |
| `CHRONICLE_DATA_DIR` | `.data/dev` |
| `CHRONICLE_BOOTSTRAP_PASSWORD` | `chronicle-dev` |
| `CHRONICLE_LOG_FORMAT` | `text` |

Sign-in works only at the origin the server believes in. To use another
address: `make dev DEV_HOST=192.0.2.10 DEV_PORT=9595`.

`scripts/dev-seed.py` creates calendars and events in Radicale with CalDAV
(`MKCALENDAR`, `PUT`; time zone Europe/Vilnius), allows `127.0.0.1/32` and
plain http in the CalDAV settings, and connects the account through
Chronicle's API, which then synchronizes it. Environment overrides:
`RADICALE_URL`, `RADICALE_USER`, `RADICALE_PASSWORD`, `CHRONICLE_URL`
(default `http://127.0.0.1:8097`), `CHRONICLE_USER`, `CHRONICLE_PASSWORD`,
`CHRONICLE_ORIGIN`.

To start over, stop the server and delete `.data/dev`.

## Tests

### Go unit tests

`make test` / `make race`. Notable suites:

| Package | Covers |
| --- | --- |
| `internal/calendar` | Recurrence expansion, overrides, splitting series, DST, recurrence keys. |
| `internal/policy` | Effective access and decisions. |
| `internal/provider/google` | Against a fake Google API: paging, sync tokens and deletions, idempotent creates, patches with only changes and `If-Match`, error classification, read-only accounts. |
| `internal/identity` | People and roles. |
| `internal/store` | Store size collector. |

### Integration tests (Radicale)

```sh
make radicale
make integration
```

Both suites skip unless `CHRONICLE_TEST_CALDAV_URL` is set.

- `internal/provider/caldav` (`radicale_test.go`): discovery, wrong
  password is an authentication error, other origins refused, create / sync /
  update / delete, recurring scopes across a DST change, answering
  invitations.
- `internal/apptest` (`scenarios_test.go`): the whole server with real HTTP:
  a create needs approval and an idempotent retry returns the same proposal
  (a different request with the same key gets 409); a client cannot approve;
  a stale proposal is not applied; a rejected delete keeps the event;
  auto-approve; hidden and availability-only calendars; the MCP endpoint
  (401 without or with a bad token, `tools/list`, `tools/call`).
  `client_caller_test.go` changes a client's access right before a write, for
  every operation; its Google half runs without a CalDAV server.
  `terralink_caller_test.go` does the same for every TerraLink resource, and
  `jobs_test.go` runs the background jobs with no request behind them. A write
  that names no caller fails a test and is logged as an error.
  `TestWritesGoThroughTheStore` (`internal/store/caller_test.go`) fails on any
  use of the writer connection outside the files it lists, each with a reason.

### Web

```sh
make web-check    # tsc, eslint, vitest
make e2e          # Playwright
```

The Playwright tests start a real `bin/chronicle serve` per spec file and
browser project, each on a free port with a fresh data directory under
`web/.e2e` (`CHRONICLE_BIN` and `E2E_DATA_DIR` override). Projects: desktop
(1440×900), laptop (1024×768), phone (390×844), all Chromium, time zone
Europe/Vilnius. The approval flow (an MCP client proposes, a person approves
in the browser, the event reaches CalDAV) runs only with
`CHRONICLE_TEST_CALDAV_URL` set:

```sh
CHRONICLE_TEST_CALDAV_URL=http://127.0.0.1:5232/ make e2e
```

On a host that needs extra Chromium flags, set `E2E_CHROMIUM_ARGS` to them,
separated by spaces (for example `--no-sandbox`); they go to every project.

## Generated files

After changing admin API operations or their types:

```sh
make gen
```

This writes `api/openapi.yaml` (`chronicle openapi`, from a throw-away
database) and regenerates `web/src/lib/api/schema.gen.ts`. Commit both. CI
fails when `api/openapi.yaml` differs from what the code produces.

The agent API's OpenAPI document is not written to a file; it is built at
start and turned into the MCP tools.

## Migrations

Add `migrations/NNNN_name.sql`. Migrations run in order at start; a snapshot
of the database is written to `<data dir>/snapshots/` first (the last three
are kept). Tables are `STRICT`; times are Unix milliseconds.

## CI

`.github/workflows/ci.yml` (actions pinned by commit SHA, like go-playhead
and go-orbit):

| Job | Steps |
| --- | --- |
| Go | `gofmt`, `go vet`, golangci-lint, starts Radicale, checks `api/openapi.yaml` is current, race tests including the CalDAV and application tests, `govulncheck`, a static build. |
| Web | Checks the API types are current, type check, lint, unit tests, build, `pnpm audit`. |
| E2E | Starts Radicale, `make e2e` (Playwright with `CHRONICLE_TEST_CALDAV_URL`); uploads the report on failure. |
| Docker | Builds the image, runs `chronicle version`, checks LICENSE and NOTICE are in it. |

## Releases

A `v*` tag runs `.github/workflows/release.yml`: GoReleaser (`.goreleaser.yml`)
builds archives for Linux, macOS and Windows on amd64 and arm64 with
checksums into a draft GitHub release, and the multi-arch image is pushed to
`ghcr.io/aurimasniekis/chronicle` and `docker.io/aurimasniekis/chronicle`
(with provenance and SBOM; the `DOCKERHUB_TOKEN` secret). Record changes in
`CHANGELOG.md`.

## Container image

`Dockerfile`: the web interface is built with Node 24, the server with Go
and `CGO_ENABLED=0`, and the result is a distroless static image running as
non-root with `CHRONICLE_HTTP_LISTEN=0.0.0.0:8090`,
`CHRONICLE_DATA_DIR=/data`, a `/data` volume, port 8090 and a health check
(`chronicle healthcheck`). `/data` is created in the image and owned by the non-root user (65532), so a
fresh named volume is writable. The CI `docker` job runs the image the way deployment does (a fresh volume,
`--read-only` with a tmpfs `/tmp`, `--cap-drop ALL`, `no-new-privileges`, the master key from a file) and fails
unless `/readyz` answers on port 8090.
