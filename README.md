<p align="center">
  <img src="site/public/logo.svg" alt="" width="72" height="72">
</p>

<h1 align="center">Chronicle</h1>

<p align="center">
  <strong>Your calendars in one place. Agents ask before they change them.</strong><br>
  A self-hosted calendar aggregation service: one Go binary on SQLite with an embedded web UI that keeps Google and
  CalDAV calendars in sync, an MCP server with per-account and per-calendar policies, and an approval queue for every
  change an agent wants to make.
</p>

<p align="center">
  <a href="https://aurimasniekis.github.io/go-chronicle/">Documentation</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="docs/installation.md">Install</a> ·
  <a href="docs/mcp.md">Connect an agent</a> ·
  <a href="#known-limits">Known limits</a>
</p>

<picture><source media="(prefers-color-scheme: dark)" srcset="site/public/screenshots/approvals-dark.png"><img src="site/public/screenshots/approvals-light.png" alt="The approval queue: three changes a scheduling assistant proposed on the Work calendar, and the selected one: a new event, the assistant's reason, the meeting it conflicts with and the day around it"></picture>

## What it does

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

The screenshots are the real web interface with invented calendars on a throwaway Radicale server
(`make site-shots`); the phone pictures are a 390 px wide browser window, not a phone. They follow GitHub's light or
dark theme.

| | |
|---|---|
| <picture><source media="(prefers-color-scheme: dark)" srcset="site/public/screenshots/proposal-dark.png"><img src="site/public/screenshots/proposal-light.png" alt="A proposal to move the design review: the assistant's reason, the old and new times, and the day around it"></picture><br>**A proposal, with the agent's reason and the day around it** | <picture><source media="(prefers-color-scheme: dark)" srcset="site/public/screenshots/calendar-dark.png"><img src="site/public/screenshots/calendar-light.png" alt="The week view of the Work, Personal and Family calendars"></picture><br>**The week across every calendar** |
| <picture><source media="(prefers-color-scheme: dark)" srcset="site/public/screenshots/account-policy-dark.png"><img src="site/public/screenshots/account-policy-light.png" alt="The MCP policy of an account: an access level and restrictions for every calendar that does not set its own"></picture><br>**One policy for the whole account** | <picture><source media="(prefers-color-scheme: dark)" srcset="site/public/screenshots/mcp-client-dark.png"><img src="site/public/screenshots/mcp-client-light.png" alt="An MCP client's calendars: a grant for the account, with Family and Personal set on their own, and the access that results"></picture><br>**What each MCP client may do** |

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="site/public/screenshots/phone-approvals-dark.png"><img src="site/public/screenshots/phone-approvals-light.png" alt="The approval queue in a phone-sized window" width="220"></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="site/public/screenshots/phone-proposal-dark.png"><img src="site/public/screenshots/phone-proposal-light.png" alt="A proposal in a phone-sized window" width="220"></picture>
</p>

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
2. **Set policies.** On the Calendars page, set the account's MCP policy and
   restrictions (*MCP policy* on the account); they cover every calendar of
   the account, also those it gets later. A calendar that needs something
   else sets its own in its sheet, where publishing is set too.
3. **Add an MCP client** (MCP & Events → MCP clients). Creating a client shows
   its first token once. Grant it an account or single calendars
   (`availability`, `read`, `propose` or `write`); a calendar's grant wins
   over its account's. A new client sees nothing until it has grants.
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
| **Calendars** (`/calendars`) | Connected accounts (status, test, refresh, synchronize, edit, remove) and connecting new Google or CalDAV accounts. An account's MCP policy and restrictions apply to all its calendars; a calendar's sheet sets its display name, alias, colour, time zone, synchronization, visibility, publishing, and either follows the account's policy or sets its own, and shows its sync state. |
| **MCP & Events** (`/integrations`) | Tabs for MCP clients (details, grants per account or calendar, tokens, request log), Pulse (connection settings, status, outbox), webhooks (configuration, deliveries, test, secret rotation), published events and the event catalogue. |
| **Settings** (`/settings`) | General, Synchronization, Approvals, Retention, Google, CalDAV and Webhooks settings; Users & Access, Authentication (password, two-factor, recovery codes, sessions), API Tokens; Audit Logs and System Health. |

Pages and actions are shown according to the signed-in user's role
(`viewer`, `reviewer`, `manager`, `admin`; see
[docs/security.md](docs/security.md#people-roles-and-sessions)).

<!-- #endregion web-interface -->

<!-- #region known-limits -->

## Known limits

Not verified:

- **Nothing here has run against the real Google Calendar API.** The Google provider and push notifications are
  written from Google's documentation and tested against a fake HTTP server built from the same reading. Push
  notifications also need an HTTPS external URL that Google can reach.
- **CalDAV has been run against Radicale only**, not iCloud, Fastmail, Nextcloud or other servers.
- **Publishing to a real Pulse/NATS server has not been run**; the outbox and the event contents are tested.
- **A real MCP client (Claude, Cursor) has not been connected.** The MCP endpoint and the agent API are tested end to
  end in the test suite.

By design or not yet done (see [the implementation plan](docs/implementation-plan.md#remaining)):

- Moves between calendars are a create and a delete; recurring events cannot be moved between calendars, nor cancelled events to Google.
- CalDAV scheduling (iTIP/iMIP) is not implemented: attendee changes do not send invitations on CalDAV.
- Rate limits are in memory and reset at restart.
- Back up with `chronicle backup`, which runs while the server does. Keep the master key separately: the copy does not contain it ([backup](docs/backup.md)).
- Version 0.1.0 is the first tagged release. Its archives and images (`ghcr.io/aurimasniekis/chronicle`,
  `docker.io/aurimasniekis/chronicle`, tags `0.1.0` and `0.1`) are built from version tags; see `CHANGELOG.md`.

<!-- #endregion known-limits -->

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

## Development

```sh
make check      # vet, golangci-lint, gofmt and race tests
make radicale   # a local CalDAV server for the integration and end-to-end tests
make e2e        # Playwright against the real binary
make site       # build the documentation site
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for the rules, [docs/development.md](docs/development.md) for the details,
[CHANGELOG.md](CHANGELOG.md) for what changed and [SECURITY.md](SECURITY.md) to report a vulnerability.

## License

Apache License 2.0; see [LICENSE](LICENSE) and [NOTICE](NOTICE).
