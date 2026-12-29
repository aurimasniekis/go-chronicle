# Installation

Chronicle is one static binary with the web interface embedded, and keeps all
of its state in one data directory. This document covers running it for real
use; to try it out first, see the [quick start](../README.md#quick-start).

Version 0.1.0 is the first tagged release: its archives are on the
[releases page](https://github.com/aurimasniekis/go-chronicle/releases), and its images are below. To build from the
repository instead, see [From source](#from-source).

## Container image

The image is published for `linux/amd64` and `linux/arm64` as `docker.io/aurimasniekis/chronicle` and
`ghcr.io/aurimasniekis/chronicle`, tagged with the full version and the minor line (`0.1.0` and `0.1` for the first
release). Pin the full version in production.

The `Dockerfile` builds the web interface with Node 24 and the server with Go
(`CGO_ENABLED=0`) into a distroless static image that runs as a non-root user. To build it from the repository:

```sh
make image                     # docker build -t chronicle:dev .
```

| Property | Value |
| --- | --- |
| Entry point | `chronicle serve` |
| Listen address | `CHRONICLE_HTTP_LISTEN=0.0.0.0:8090` (port 8090) |
| Data | `CHRONICLE_DATA_DIR=/data`, a volume (`/data` is owned by the non-root user, so a fresh named volume is writable) |
| Health check | `chronicle healthcheck`, which asks `/readyz` at the address in `CHRONICLE_HTTP_LISTEN`, or on `CHRONICLE_HTTP_MANAGEMENT_LISTEN` when that is set |

Run it with a volume for the data, the master key kept outside that volume,
and the public address the server is reached at:

```sh
head -c 32 /dev/urandom | base64 > master.key     # once; keep it safe
sudo chown 65532:65532 master.key                 # the container runs as uid 65532
sudo chmod 0400 master.key                        # only its owner can read it

docker run -d --name chronicle \
  -p 127.0.0.1:8090:8090 \
  -v chronicle-data:/data \
  -v "$PWD/master.key:/run/secrets/chronicle_master_key:ro" \
  -e CHRONICLE_SECRETS_MASTER_KEY_FILE=/run/secrets/chronicle_master_key \
  -e CHRONICLE_HTTP_EXTERNAL_URL=https://chronicle.example.com \
  -e CHRONICLE_BOOTSTRAP_PASSWORD='choose-a-password' \
  docker.io/aurimasniekis/chronicle:0.4.0
```

The `chronicle-data` volume is created on first use and is owned by the non-root user, so the server can write its
database there. The container's uid 65532 must read the key, and no other user on the host needs to. Keep the key out
of version control and out of the data volume.

Other ways to give the key to the container, depending on where it runs:

- **Rootless Docker.** Container uid 65532 is a subordinate uid on the host, so chown the key to that uid instead. The
  range for your user starts at the first number in its `/etc/subuid` line, and container uid N is host uid
  `start + N - 1`, which makes 65532 `start + 65531`:

  ```sh
  start=$(awk -F: -v u="$(id -un)" '$1 == u { print $2; exit }' /etc/subuid)
  sudo chown "$((start + 65531))" master.key
  sudo chmod 0400 master.key
  ```

- **Compose, Swarm or Kubernetes.** Mount the key as a secret whose file the platform makes readable by uid 65532 only,
  with the owner, group and mode set in the secret's definition (for example Swarm's secret `uid`, `gid` and `mode`
  options, or a Kubernetes secret volume with `defaultMode` and `fsGroup`).
- **A secret store.** Have it write the key to a file the container can read, with the same ownership. Avoid
  `CHRONICLE_SECRETS_MASTER_KEY` in the environment for real use: `docker inspect` shows it.
- **Quick local trial only.** `chmod 644 master.key` lets every user on the machine read the key. Use it only to try
  Chronicle on a machine you alone use, never with real calendars.

`chronicle healthcheck` reads only the `CHRONICLE_HTTP_LISTEN` variable (an
unspecified host becomes `127.0.0.1`; without the variable it asks
`127.0.0.1:8090`), so change the listen address with that variable rather than
with a flag or the YAML file.

`deploy/docker-compose.yml` runs the same image next to a Radicale CalDAV
server for trying things out; it keeps the generated master key in the data
volume, which is not what you want for real use.

## From source

Requires Go (see `go.mod`), Node.js 24 and pnpm.

```sh
make web build        # the web interface, then bin/chronicle
```

`bin/chronicle` is a static binary with no runtime dependencies. Copy it to
the server and run `chronicle serve` under a service manager, with the
configuration in `chronicle.yaml` in its working directory, a file given with
`-config`, or `CHRONICLE_*` environment variables
([configuration](configuration.md#bootstrap-configuration)). Without
`data.dir` the state goes to `./data`.

## Before going live

- **External URL.** Set `http.external_url` to the origin people and MCP
  clients use, such as `https://chronicle.example.com`. Sign-in, the CSRF
  check, the session cookie's `Secure` flag and the Google redirect URI all
  depend on it.
- **TLS.** Run behind a reverse proxy that terminates TLS, or give
  `http.tls_cert` and `http.tls_key`. Google refuses to connect accounts
  unless the external URL is https (or `localhost`).
- **Reverse proxy.** List the proxy in `http.trusted_proxies`, and do not let
  it buffer `/mcp` and `/api/v1/changes`
  ([reverse proxies](configuration.md#reverse-proxies)).
- **Master key.** Supply `secrets.master_key` from outside the data
  directory. Without it Chronicle creates `<data dir>/master.key` on first
  start and logs a warning. Losing the key makes every stored credential
  unreadable ([credential storage](security.md#credential-storage)).
- **First administrator.** `bootstrap.password` creates the first
  administrator only while no user exists. Alternatively run
  `chronicle create-admin`, which reads the password from one line of
  standard input. Sign in, then add a second factor under
  **Settings → Authentication**.
- **Monitoring.** `/healthz` and `/readyz` need no sign-in; `/metrics` needs
  `settings:read` ([health and metrics](architecture.md#health-and-metrics)).
  To scrape without a token, set `CHRONICLE_HTTP_MANAGEMENT_LISTEN` to a private
  address: it serves `/metrics`, `/healthz` and `/readyz` without authentication.
  Alert on `chronicle_pulse_outbox_pending` growing: Pulse events are waiting.

## Upgrading

Build the new version and restart the server with the same data directory and
master key. Database migrations run at start. The entry for a release in
CHANGELOG.md names the migrations it runs, if any. Going back depends on whether
the update ran one.

**If the update ran a migration**, a copy of the database is written to the
`snapshots` directory next to the database file before the migration changes
anything, and the three most recent copies are kept. To go back after a failed
upgrade, stop the server, set all files of the database aside and put the
snapshot in place of the database file, as in [restoring](backup.md#restoring),
and start the previous build.

Rolling back is not a downgrade. Migrations are not undone by starting an
earlier build, which refuses to start on a database with a migration it does
not know: v0.1.1 and earlier after migration 0008 (several Google clients),
v0.2.1 and earlier after 0009 (creators of MCP clients and webhooks) or 0010
(the client that created an event). To roll back past one, stop the server and
restore a copy taken before the upgrade: the snapshot in `snapshots/` next to
the database, or a backup from `chronicle backup` taken before upgrading (see
[backup](backup.md#restoring)). Only the three most recent snapshots are kept,
and whatever was changed after the copy is lost with it, so keep a backup of
your own before upgrading. That includes access removed since the upgrade: an
account disabled, a token revoked, or an MCP client or webhook turned off after
the copy was made works again, and has to be disabled, revoked or turned off
again.

**If the update ran no migration**, start the previous build on the same data
directory, without a snapshot: the database is the same for both builds. Do not
restore a snapshot or a backup then, as an older copy loses the changes made
since it was taken.

Only one process can open the database at a time: a second `chronicle serve`
on the same data directory is refused.
