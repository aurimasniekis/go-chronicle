# Configuration

Chronicle has two kinds of configuration:

- **Bootstrap configuration**: what the process needs before it can open
  the database (listen address, data directory, master key, logging, first
  administrator). It comes from a YAML file, `CHRONICLE_*` environment
  variables and command-line flags (`internal/config/config.go`).
- **Settings**: everything else, edited at runtime in the web interface or
  through the admin API and stored in the database (`internal/settings`).

## Bootstrap configuration

Layers, each overriding the previous: built-in defaults, the YAML file,
environment variables, flags. The file is `-config <file>` or
`CHRONICLE_CONFIG`; without either, `chronicle.yaml` in the working directory
is read if it exists. The file is decoded strictly: unknown keys are errors.
Unknown `CHRONICLE_*` environment variables are logged as warnings.

Every non-secret key is also a flag named by its dotted key, e.g.
`chronicle serve -http.listen 0.0.0.0:8090`. Secrets cannot be set by flag.

| Key | Environment variable | Default | Description |
| --- | --- | --- | --- |
| `http.listen` | `CHRONICLE_HTTP_LISTEN` | `127.0.0.1:8090` | Address to listen on. |
| `http.external_url` | `CHRONICLE_HTTP_EXTERNAL_URL` | `http://` + listen address (required with `auth.oidc`) | Origin browsers, MCP clients and OAuth callbacks use, such as `https://chronicle.example.com`. Must be an http(s) origin without a path. A listen address `:port` or `0.0.0.0:port` gives `http://localhost:port`; with TLS configured the default is `https://`. |
| `http.trusted_proxies` | `CHRONICLE_HTTP_TRUSTED_PROXIES` | none | Addresses or prefixes of reverse proxies whose `X-Forwarded-For` is believed (comma-separated in the environment). |
| `http.management_listen` | `CHRONICLE_HTTP_MANAGEMENT_LISTEN` | none | Address of a second plain-HTTP listener that serves `/metrics` **without authentication**, plus `/healthz` and `/readyz`. Its requests are not logged at info level. Bind it to a private network only. When set, `chronicle healthcheck` probes `/readyz` on it. `/metrics` on the main listener still needs the `settings:read` permission. |
| `http.tls_cert` | `CHRONICLE_HTTP_TLS_CERT` | none | PEM certificate file; enables HTTPS together with `tls_key`. Reloaded when it changes. |
| `http.tls_key` | `CHRONICLE_HTTP_TLS_KEY` | none | PEM private key file. |
| `data.dir` | `CHRONICLE_DATA_DIR` | `data` | Directory of the database, generated master key and snapshots. |
| `data.database` | `CHRONICLE_DATA_DATABASE` | `<dir>/chronicle.db` | SQLite file. |
| `secrets.master_key` | `CHRONICLE_SECRETS_MASTER_KEY`, `CHRONICLE_SECRETS_MASTER_KEY_FILE` | `<dir>/master.key` | Base64 of 32 random bytes; wraps the keys that seal stored secrets. If unset, the file is created on first start and a warning says to back it up. |
| `log.level` | `CHRONICLE_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. |
| `log.format` | `CHRONICLE_LOG_FORMAT` | `json` | `json` or `text`. |
| `bootstrap.username` | `CHRONICLE_BOOTSTRAP_USERNAME` | `admin` | Name of the first administrator. |
| `bootstrap.password` | `CHRONICLE_BOOTSTRAP_PASSWORD`, `CHRONICLE_BOOTSTRAP_PASSWORD_FILE` | none | Password of the first administrator, used only while no user exists. Without it and without users, the server logs that `chronicle create-admin` is needed. |
| `google.client_id` | `CHRONICLE_GOOGLE_CLIENT_ID` | none | Google OAuth client ID (ends in `.apps.googleusercontent.com`). When set it overrides the Google setting in the database, which becomes read-only. |
| `google.client_secret` | `CHRONICLE_GOOGLE_CLIENT_SECRET`, `CHRONICLE_GOOGLE_CLIENT_SECRET_FILE` | none | Google OAuth client secret, overriding the stored one the same way. `write` and `push` remain settings. |
| `google.clients` | none (YAML only) | none | Extra Google OAuth clients chosen when connecting an account: `name`, `label`, `client_id` and a `client_secret` reference. See [extra clients](integrations.md#extra-clients). |
| `pulse.url` | `CHRONICLE_PULSE_URL` | none | NATS URL of Pulse, such as `tls://pulse.example.com:4222`. When set it turns publishing on and overrides the `enabled` and `url` settings, which become read-only. |
| `pulse.credentials` | `CHRONICLE_PULSE_CREDENTIALS`, `CHRONICLE_PULSE_CREDENTIALS_FILE` | none | The NATS `.creds` file Pulse issued for Chronicle, as it is or in base64 (the file form suits a secret mount). Overrides the stored credentials. |
| `pulse.ca_file` | `CHRONICLE_PULSE_CA_FILE` | none | File with the PEM certificate of Pulse's CA, when it is not publicly trusted. Overrides the `ca` setting. |
| `pulse.prefix` | `CHRONICLE_PULSE_PREFIX` | none | Subject prefix of published events. Overrides the `prefix` setting, whose default is `evt.chronicle`. |
| `auth.oidc.issuer` | `CHRONICLE_AUTH_OIDC_ISSUER` | none | Issuer URL of the OpenID Connect provider, such as `https://porch.example.com`. Turns [single sign-on](#oidc-single-sign-on) on. A trailing slash is removed. |
| `auth.oidc.id` | `CHRONICLE_AUTH_OIDC_ID` | `porch` | Provider ID, part of the callback URL `<external_url>/api/v1/auth/sso/<id>/callback`: lower-case letters, digits, `-` and `_`. |
| `auth.oidc.client_id` | `CHRONICLE_AUTH_OIDC_CLIENT_ID` | none | Client ID registered at the provider. Required with an issuer. |
| `auth.oidc.client_secret` | `CHRONICLE_AUTH_OIDC_CLIENT_SECRET`, `CHRONICLE_AUTH_OIDC_CLIENT_SECRET_FILE` | none | Client secret registered at the provider. Required with an issuer. |
| `auth.oidc.label` | `CHRONICLE_AUTH_OIDC_LABEL` | `Porch` | Text of the sign-in button ("Continue with <label>"). |
| `auth.oidc.scopes` | `CHRONICLE_AUTH_OIDC_SCOPES` | `openid,email,profile` | Scopes to request; `openid` is always added. |
| `auth.oidc.provisioning` | `CHRONICLE_AUTH_OIDC_PROVISIONING` | `link` | `link`: only identities linked to an account sign in. `jit`: an unknown identity that passes `email_domains` and `groups` gets a new account. |
| `auth.oidc.jit_role` | `CHRONICLE_AUTH_OIDC_JIT_ROLE` | `viewer` | Role of accounts created by `jit`: `viewer`, `reviewer`, `manager` or `admin`. |
| `auth.oidc.email_domains` | `CHRONICLE_AUTH_OIDC_EMAIL_DOMAINS` | none | With `jit`: domains of a verified e-mail address allowed to get an account. |
| `auth.oidc.groups` | `CHRONICLE_AUTH_OIDC_GROUPS` | none | With `jit`: groups (the `groups` claim) of which a new account must have one. |
| `auth.oidc.require_second_factor` | `CHRONICLE_AUTH_OIDC_REQUIRE_SECOND_FACTOR` | `false` | Users with two-factor authentication on also send their code after single sign-on. |
| `auth.oidc.allow_private_network` | `CHRONICLE_AUTH_OIDC_ALLOW_PRIVATE_NETWORK` | `false` | Allow a provider on a private or loopback address. |

Secrets (`secrets.master_key`, `bootstrap.password`, `google.client_secret`, `pulse.credentials`,
`auth.oidc.client_secret`) may be given as the
variable, as `<NAME>_FILE` (the file's content), or as a reference
`file:/path` or `env:NAME`. In the YAML file only references are accepted. The secret of each
`google.clients` entry is a reference too, since a list has no variable form.

Generate a master key:

```sh
head -c 32 /dev/urandom | base64
```

`chronicle config` prints a commented example file; `chronicle config -env`
prints the environment table.

Example `chronicle.yaml`:

```yaml
http:
  listen: 0.0.0.0:8090
  external_url: https://chronicle.example.com
  trusted_proxies: [10.0.0.0/8]
data:
  dir: /var/lib/chronicle
secrets:
  master_key: file:/run/secrets/chronicle_master_key
log:
  level: info
  format: json
```

### Reverse proxies

- Set `http.external_url` to the public origin. It is used for the CSRF
  same-origin check, the `Secure` flag of the session cookie, the Google
  redirect URI and links to proposals.
- Set `http.trusted_proxies` so client IPs in logs, the audit log and login
  throttling are the real ones.
- MCP uses Streamable HTTP; the proxy must not buffer responses of `/mcp`
  and `/api/v1/changes` (server-sent events).

### OIDC (single sign-on)

People can sign in through one OpenID Connect provider, such as Porch, next to
their password. It is configured only here, never stored in the database:

```sh
CHRONICLE_HTTP_EXTERNAL_URL=https://chronicle.example.com
CHRONICLE_AUTH_OIDC_ISSUER=https://porch.example.com
CHRONICLE_AUTH_OIDC_CLIENT_ID=chronicle
CHRONICLE_AUTH_OIDC_CLIENT_SECRET_FILE=/run/secrets/chronicle_oidc_client_secret
CHRONICLE_AUTH_OIDC_LABEL=Porch
CHRONICLE_AUTH_OIDC_PROVISIONING=link
```

The issuer must be an `https` URL (a plain `http` issuer is refused at startup), and
`http.external_url` is required: the server will not start with `auth.oidc` without it.

Register `https://chronicle.example.com/api/v1/auth/sso/porch/callback` as the
client's redirect URI (`porch` is `auth.oidc.id`). The server checks the section at
startup and refuses to start when it is incomplete (an issuer without a client ID
or secret, an unknown provisioning mode or role, `email_domains` or `groups`
without `jit`); it logs the callback URL it uses. Provider setup, linking and
what is audited: [integrations](integrations.md#oidc-single-sign-on). Users link and
unlink their identity under Settings → Authentication; the sign-in page shows the
provider's button only while this section is configured.

## Settings

A setting can be fixed by the bootstrap configuration instead (today the Google
OAuth client and the Pulse connection, see above). The configured value wins over the stored one: the API
shows the effective value and lists the field in `managed_fields`, the web
interface shows it read-only, and changing it through the API is refused. The
database keeps whatever was stored before, and it applies again if the
configuration is removed. Terraform (`tl_chronicle_settings`) reads the effective
values too, so a configuration that sets a managed field to the managed value plans
no difference; setting it to another value is refused.

Settings are stored per section in the `settings` table, validated on
write, and versioned: `PUT` needs the section's `ETag` in `If-Match`.
Secret fields are write-only and stored sealed.

| Section | API | Read / write permission |
| --- | --- | --- |
| General | `/api/v1/settings/general` | `settings:read` / `settings:manage` |
| Synchronization | `/api/v1/settings/sync` | `settings:read` / `settings:manage` |
| Approvals | `/api/v1/settings/approvals` | `settings:read` / `settings:manage` |
| Retention | `/api/v1/settings/retention` | `settings:read` / `settings:manage` |
| Pulse | `/api/v1/settings/pulse` | `publishing:read` / `publishing:manage` |
| Google | `/api/v1/settings/google` | `settings:read` / `settings:manage` |
| Google clients | `/api/v1/settings/google/clients` | `settings:read` / `settings:manage` |
| CalDAV | `/api/v1/settings/caldav` | `settings:read` / `settings:manage` |
| Webhooks | `/api/v1/settings/webhooks` | `settings:read` / `settings:manage` |

`GET /api/v1/preferences` (`calendars:read`) returns the display part of the
general settings (service name, time zone, formats, week start, default view,
working days and hours) to everyone who may see calendars.

### General

| Setting | Default | Notes |
| --- | --- | --- |
| `service_name` | `Chronicle` | Shown in the interface. |
| `timezone` | the server's | IANA zone of the owner: default for display, availability, agendas, and for calendars without a zone when writing. Until it is saved, Chronicle uses the zone of the machine it runs on: `TZ`, else the zone `/etc/localtime` links to, else `UTC`. In a container, set `TZ` (for example `TZ=Europe/Vilnius`); zone data is built into the binary. |
| `date_format` | `iso` | `iso` (2026-03-12), `eu` (12/03/2026), `us` (03/12/2026). |
| `time_format` | `24h` | `24h` or `12h`. |
| `week_start` | `monday` | `monday`, `sunday`, `saturday`. |
| `default_view` | `week` | `week` or `agenda`. |
| `working_days` | Monday–Friday | Weekday names. |
| `workday_start`, `workday_end` | `09:00`, `17:00` | `HH:MM`; used by `find_free_slots`. |
| `meeting_minutes` | 30 | 5–1440; default duration for `find_free_slots`. |
| `buffer_minutes` | 0 | 0–240; free time kept around meetings by `find_free_slots`. |

### Synchronization (`sync`)

| Setting | Default | Notes |
| --- | --- | --- |
| `interval_minutes` | 5 | 1–1440. How often each calendar is synchronized. |
| `history_days` | 90 | 0–3650. Start of the occurrence window (series are expanded from this many days ago). |
| `future_days` | 365 | 7–3650. End of the occurrence window. |
| `reconcile_hours` | 24 | 1–720. How often a full listing replaces the incremental sync. |
| `concurrency` | 4 | 1–16 calendars at once. |
| `stale_minutes` | 30 | 5–10080, at least the interval. After this long without a successful sync, a calendar is reported stale. |
| `max_backoff_minutes` | 60 | 1–1440. Longest wait between retries of a failing calendar. |
| `publish_initial_history` | false | Publish `event.created` for everything found by a calendar's first synchronization. |

Retry delay after `n` consecutive failures: `interval × 2^(n-1)` (exponent
capped at 10), at most `max_backoff_minutes`, or the provider's
`Retry-After` if longer.

### Approvals

| Setting | Default | Notes |
| --- | --- | --- |
| `expire_hours` | 72 | 0–8760; 0 = never. Pending proposals expire after this. |
| `expire_past` | true | Expire pending proposals once their start time has passed. |
| `include_pending_in_availability` | false | Count pending proposals as busy in `get_availability`. |
| `default_restrictions` | see [mcp.md](mcp.md#restrictions) | Restrictions given to newly connected accounts, which their calendars follow. |

### Retention

| Setting | Default | Notes |
| --- | --- | --- |
| `proposals_days` | 180 | Proposals no longer pending, approved or applying; 0 = never. |
| `deliveries_days` | 30 | Succeeded and dead webhook deliveries, published events, published outbox rows; 0 = never. |
| `requests_days` | 30 | MCP request log; 0 = never. |
| `audit_days` | 365 | Audit events, cut from the oldest so the rest still verifies; 0 = never. |
| `deleted_events_days` | 30 | Events of a calendar no longer synchronized (turned off, or gone at the provider), after its last synchronization; 0 = never. Turned on again, the calendar starts over with a first synchronization. |

Retention runs every 10 minutes. Notifications and idempotency records are
always deleted after 7 days.

### Pulse, Google, CalDAV, Webhooks

See [integrations.md](integrations.md):

| Section | Defaults |
| --- | --- |
| `pulse` | `enabled: false`, `url: nats://127.0.0.1:4222`, `prefix: evt.chronicle`, `proposal_events: true`, `system_events: true`, no credentials, no CA. URL schemes `nats`, `tls`, `ws`, `wss`, without a password. |
| `google` | no client, `write: true`, `push: true` (effective only with an `https` public URL). |
| `caldav` | `allowed_networks: []`, `timeout_seconds: 30` (5–300), `allow_http: false`. |
| `webhooks` | `allowed_networks: []`, `allow_http: false`. |

Changing the Google or CalDAV settings drops cached provider clients;
changing Pulse settings reconnects; changing sync settings wakes the syncer.

## Per-calendar configuration

Set on the Calendars page (`PUT /api/v1/calendars/{id}`, `calendars:manage`,
`If-Match`):

| Field | Notes |
| --- | --- |
| `display_name`, `color_override` | Display; empty keeps the provider's name and colour. |
| `alias` | Lowercase letters, digits, `-`, `_`; how MCP clients, subjects and webhooks name the calendar. |
| `timezone_override` | IANA zone, or empty for the provider's. The provider's zone (`provider_timezone`) is kept apart and never replaces an override; `timezone` in the response is the zone in effect. |
| `sync_enabled` | Synchronize the calendar; off also hides it from clients. |
| `visible` | Shown in the web interface's calendar views. |
| `policy_source` | `account`: follow the account's policy and restrictions (`policy` and `restrictions` are then ignored); `calendar` (the default): use the ones given ([mcp.md](mcp.md#accounts-and-calendars)). |
| `policy` | MCP access level ([mcp.md](mcp.md#access-levels)); in the response, the level in effect. |
| `restrictions` | [mcp.md](mcp.md#restrictions); in the response, the ones in effect. |
| `publishing` | `enabled`, `privacy` (`busy`, `basic`, `full`), `events`, `notifications` ([integrations.md](integrations.md#what-is-published)). |
