# Chronicle

<!-- #region intro -->

Chronicle is a self-hosted calendar aggregation service. It keeps a local,
synchronized copy of Google Calendar and CalDAV calendars and gives AI agents
controlled access to them over MCP:

- **Aggregation.** Google accounts (OAuth 2.0 with PKCE, incremental sync with
  sync tokens) and CalDAV servers (RFC 6764 discovery, `sync-collection` or
  ETag comparison) are synchronized into one SQLite database with a
  normalized event model, recurring series expanded into occurrences.
- **MCP policies per account and calendar.** Every calendar has an access level
  (`hidden`, `availability_only`, `read_only`, `approval_required`,
  `auto_approve`) and restrictions, set per account and overridable per
  calendar. Each MCP client gets grants per account or per calendar;
  what it may do is the lower of the grant, the policy and what the provider
  allows Chronicle's account to do.
- **Approval queue.** Every change an agent asks for is a proposal. Depending
  on the policy it is applied at once or waits for a person, who can approve,
  edit and approve, or reject it. Proposals made against an event that changed
  since become stale instead of overwriting the newer change.
- **Publishing.** Event changes, upcoming/started/ended notifications,
  proposal decisions and calendar health are published to
  [Pulse](https://github.com/aurimasniekis/go-pulse) (NATS) through a
  transactional outbox, and to signed webhooks, at a per-calendar privacy
  level.
- **Terraform.** Calendar configuration, MCP clients, webhooks and settings
  can be managed with Terraform through
  [Terralink](docs/terraform.md).

The server is one static Go binary with the web interface embedded.

<!-- #endregion intro -->

<!-- #region quick-start -->

## Quick start

### Docker Compose

The compose file builds the image from this repository and starts a Radicale
CalDAV server next to it for trying things out.

```sh
CHRONICLE_BOOTSTRAP_PASSWORD='choose-a-password' \
  docker compose -f deploy/docker-compose.yml up --build
```

Open <http://localhost:8090> and sign in as `admin` with that password (the
default in the compose file is `change-me-now`). The first administrator is
created from `bootstrap.password` only while no user exists.

The bundled Radicale has the users `chronicle`/`chronicle` and `other`/`other`
and is reachable from Chronicle as `http://radicale:5232/`. Because it uses
plain HTTP on a private Docker network, allow both under
**Settings → CalDAV** first: turn on *Allow plain http* and add the compose
network's range to the allowed networks (for example `172.16.0.0/12`).

The image stores everything in the `/data` volume, including the generated
master key. For real use set `CHRONICLE_SECRETS_MASTER_KEY` (or
`CHRONICLE_SECRETS_MASTER_KEY_FILE`) so the key that seals credentials is kept
outside the data volume; see [docs/configuration.md](docs/configuration.md).

### From source

Requires Go (see `go.mod`), Node.js 24 and pnpm.

```sh
make web build                       # build the web interface, then bin/chronicle
CHRONICLE_BOOTSTRAP_PASSWORD='choose-a-password' ./bin/chronicle serve
```

`make build` alone embeds whatever is in `internal/webui/dist`; run `make web`
first so the interface is included. The server listens on `127.0.0.1:8090` by
default and keeps its state in `./data`.

Other commands of the binary:

| Command | What it does |
| --- | --- |
| `chronicle serve` | Run the server. |
| `chronicle create-admin [-username admin]` | Create an administrator; the password is read from one line of standard input. |
| `chronicle config [-env]` | Print an example configuration file, or the table of environment variables. |
| `chronicle openapi` | Print the OpenAPI document of the admin API. |
| `chronicle version [-json]` | Print version information. |
| `chronicle healthcheck` | Probe `/readyz` at `CHRONICLE_HTTP_LISTEN` (default `127.0.0.1:8090`) and exit non-zero when not ready. |

Every command that opens the server accepts `-config <file>` (default
`chronicle.yaml` if present) and flags for each configuration key.

<!-- #endregion quick-start -->

<!-- #region first-steps -->

## First steps

1. **Connect an account** (Calendars page, needs `accounts:manage`).
   - *Google:* first set the OAuth client in **Settings → Google**; see
     [docs/integrations.md](docs/integrations.md#google). Then *Connect
     Google* and grant access on Google's page.
   - *CalDAV:* enter the server or calendar-home URL, username and password.
     Private addresses and plain HTTP must be allowed in **Settings → CalDAV**.

   Calendars found on the account are synchronized, but start **hidden** from
   MCP clients and unpublished.
2. **Set policies.** Open a calendar on the Calendars page and choose its MCP
   policy and restrictions, and, if wanted, publishing.
3. **Add an MCP client** (MCP & Events → MCP clients). Creating a client shows
   its first token once. Grant it calendars (`availability`, `read`,
   `propose` or `write`); a new client sees nothing until it has grants.
4. **Connect an agent.** The MCP endpoint is `<external_url>/mcp` (Streamable
   HTTP) and authenticates with the client token as a bearer token. A typical
   client configuration:

   ```json
   {
     "mcpServers": {
       "chronicle": {
         "type": "http",
         "url": "https://chronicle.example.com/mcp",
         "headers": { "Authorization": "Bearer chronicle_mcp_..." }
       }
     }
   }
   ```

   The same operations are available as a plain HTTP API at
   `<external_url>/agent/v1`. See [docs/mcp.md](docs/mcp.md).
5. **Review proposals** on the Approvals page, which is the home page for
   anyone with `proposals:read`.

<!-- #endregion first-steps -->

<!-- #region web-interface -->

## Web interface

| Screen | Contents |
| --- | --- |
| **Approvals** (`/`) | The proposal queue with status filters; a proposal's detail shows the field-by-field changes, the client's justification, conflicts, a timeline of the day around the event and the proposal's history. Reviewers approve, edit and approve, reject, or retry failed proposals. |
| **Calendar** (`/calendar`) | Week and agenda views of the synchronized calendars with a mini month and a calendar list; an event sheet with the event's details. Private events appear as busy blocks without `events:private`. |
| **Calendars** (`/calendars`) | Connected accounts (status, test, refresh, synchronize, edit, remove) and connecting new Google or CalDAV accounts. A calendar's sheet sets its display name, alias, colour, time zone, synchronization, visibility, MCP policy, restrictions and publishing, and shows its sync state. |
| **MCP & Events** (`/integrations`) | Tabs for MCP clients (details, grants, tokens, request log), Pulse (connection settings, status, outbox), webhooks (configuration, deliveries, test, secret rotation), published events and the event catalogue. |
| **Settings** (`/settings`) | General, Synchronization, Approvals, Retention, Google, CalDAV and Webhooks settings; Users & Access, Authentication (password, two-factor, recovery codes, sessions), API Tokens; Audit Logs and System Health. |

Pages and actions are shown according to the signed-in user's role
(`viewer`, `reviewer`, `manager`, `admin`; see
[docs/security.md](docs/security.md#people-roles-and-sessions)).

<!-- #endregion web-interface -->

## Documentation

The documentation is also published as a website,
<https://aurimasniekis.github.io/go-chronicle/>, built from these files
(`make site`; see [Publishing the site](site/development/publishing.md)).

| Document | Contents |
| --- | --- |
| [docs/installation.md](docs/installation.md) | Running Chronicle for real: the container image, the binary, going live, upgrading. |
| [docs/backup.md](docs/backup.md) | What to back up, restoring, retention. |
| [docs/architecture.md](docs/architecture.md) | Components, data flow, storage and background jobs. |
| [docs/calendar-model.md](docs/calendar-model.md) | Normalized events, time zones, recurrence, scopes and occurrences. |
| [docs/mcp.md](docs/mcp.md) | MCP tools, access levels, outcomes, idempotency and rate limits. |
| [docs/integrations.md](docs/integrations.md) | Google, CalDAV, Pulse and webhooks. |
| [docs/security.md](docs/security.md) | Threat model and mitigations. |
| [docs/configuration.md](docs/configuration.md) | Bootstrap configuration and runtime settings. |
| [docs/development.md](docs/development.md) | Building, testing and the development server. |
| [docs/implementation-plan.md](docs/implementation-plan.md) | What is done and what remains. |
| [api/openapi.yaml](api/openapi.yaml) | OpenAPI document of the admin API (`/api/v1`). |

See also [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

## License

Apache License 2.0; see [LICENSE](LICENSE) and [NOTICE](NOTICE).
