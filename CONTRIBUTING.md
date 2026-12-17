# Contributing to Chronicle

Thanks for helping. This file lists the conventions; how to build, run and
test is in [docs/development.md](docs/development.md).

## Before you start

- For anything larger than a small fix, open an issue first so the approach
  can be agreed on.
- Security problems are not reported in issues; see [SECURITY.md](SECURITY.md).

## Commits

Commit messages follow [Conventional Commits 1.0.0](https://www.conventionalcommits.org/en/v1.0.0/):

```
<type>(<optional scope>): <description>

<optional body>
```

Types used in this repository include `feat`, `fix`, `docs`, `test`,
`build`, `ci`, `refactor`, `perf` and `chore`. Examples from the history:

```
feat: calendar core, providers, sync engine and admin API
test: end-to-end approval scenarios against a CalDAV server
build: Makefile, container image, compose example and CI
```

Mark breaking changes with `!` after the type or a `BREAKING CHANGE:` footer.

## Go code

- Format with `gofmt`. `make lint` fails when a file under `cmd`,
  `internal` or `migrations` is not formatted.
- `make lint` also runs `go vet` and golangci-lint (the version pinned in the
  Makefile, configuration in `.golangci.yml`).
- `make check` runs `lint` and the race-enabled test suite; run it before
  sending a change.
- Database changes are new files in `migrations/` (`NNNN_name.sql`); never
  edit a migration that has been released.
- Handlers return `apperr` errors; any other error becomes an opaque 500.
- Every admin API operation names exactly one permission
  (`internal/identity/permissions.go`).

## Tests

- Add or update tests with every behaviour change.
- Unit tests run with `make test` / `make race`.
- Changes to the CalDAV adapter, synchronization or proposals should also
  pass `make integration` against the local Radicale (`make radicale`).
- Web changes: `make web-check` (type check, lint, unit tests); `make e2e`
  for the Playwright tests.

## Generated files

- `api/openapi.yaml` is generated from the registered operations. After
  changing the admin API run `make gen`, which also regenerates the
  TypeScript types of the web interface. CI fails when `api/openapi.yaml` is
  out of date.

## Documentation

Update `docs/` when behaviour, configuration or the API changes. Describe
only what the code does; mark planned work as not yet implemented.

The documentation website in `site/` includes `docs/`, `README.md`, this
file and `SECURITY.md` rather than copying them, so edit the files here, not
under `site/`. `make site` builds it and fails on a dead link, including a
link to a heading that no page shows; see
[Publishing the site](site/development/publishing.md).

## License

By contributing you agree that your contributions are licensed under the
Apache License 2.0.
