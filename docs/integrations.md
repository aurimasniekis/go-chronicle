# Integrations

This document covers the calendar providers Chronicle reads from and writes
to (Google, CalDAV), the destinations it publishes to (Pulse, webhooks) and the
identity provider people can sign in with (OIDC).

<!-- #region providers -->

## Google

Chronicle uses the Google Calendar API v3 with OAuth 2.0 (authorization code
with PKCE, offline access). Implementation: `internal/connector/connector.go`,
`internal/provider/google`.

Chronicle can hold several OAuth clients, each in its own Google Cloud project:
the `default` client (Settings → Google) and any number of extra ones, such as a
project for a work organization. Each Google account is connected through one
client and keeps refreshing its tokens with it. Set up every client the same
way.

### 1. Create an OAuth client

In the Google Cloud console, for each project:

1. Enable the **Google Calendar API** for the project. Every project used as a
   client needs it.
2. Configure the OAuth consent screen. For a Google Workspace organization,
   choose user type **Internal**: only its users can connect, and the app needs
   no test users. Otherwise choose **External**; while the app is in *Testing*,
   add the Google accounts that will connect as test users.
3. Create an **OAuth client ID** of type **Web application**. Note its client ID
   (it ends in `.apps.googleusercontent.com`) and its secret.
4. Add the authorized redirect URI. Use the same one for every client:

   ```
   <external_url>/api/v1/accounts/google/callback
   ```

   for example `https://chronicle.example.com/api/v1/accounts/google/callback`.
   `<external_url>` is `http.external_url` exactly as configured. Chronicle
   works out which client a sign-in belongs to from the sign-in state, not from
   the URI, so one redirect URI serves all of them.

Google requires an https external URL; Chronicle refuses to start the flow
unless the external URL is `https://...` or contains `://localhost` or
`://127.0.0.1`.

### 2. Configure Chronicle

**Settings → Google** (`PUT /api/v1/settings/google`, `settings:manage`) holds
the default client:

| Setting | Notes |
| --- | --- |
| `client_id` | Must end in `.apps.googleusercontent.com`. |
| `client_secret` | Write-only; stored sealed. Leave empty to keep the stored one. |
| `write` | Default on. Off asks Google for read-only access; calendars of accounts connected that way are read-only for MCP clients. |
| `push` | Default on. Google notifies Chronicle when a calendar changes ([push notifications](#push-notifications)); needs an `https` public URL. |

`client_id` and `client_secret` of the default client can instead be fixed by
the server's configuration (`CHRONICLE_GOOGLE_CLIENT_ID`,
`CHRONICLE_GOOGLE_CLIENT_SECRET` or `CHRONICLE_GOOGLE_CLIENT_SECRET_FILE`; see
[configuration](configuration.md#bootstrap-configuration)). They then override
the stored values, the section lists them in `managed_fields` (the effective
`client_id`, and `has_client_secret` true; the secret itself is never returned),
the web interface shows them read-only, and a `PUT` that changes them is refused
with a 422 naming the field. `write` and `push` stay settings.

#### Extra clients

Add an extra client under Clients in **Settings → Google**, or list it in the
configuration file:

```yaml
google:
  clients:
    - name: work
      label: Work (Example Corp)
      client_id: 1234-abc.apps.googleusercontent.com
      client_secret: file:/run/secrets/google-work
```

- `name` is lowercase letters, digits, `-` and `_`, starting with a letter or a
  digit, at most 32 characters. It cannot be changed. `default` is reserved for
  the default client.
- `label` is the name shown when connecting an account (at most 100
  characters); it defaults to the name.
- Extra clients cannot be set through environment variables: a list has no
  environment form. In the file, the secret is a `file:` or `env:` reference
  (for example `env:GOOGLE_WORK_SECRET`), never the value itself.
- A client from the configuration file is managed there: the API and the web
  interface show it read-only, and changing or removing it is refused (422). If
  the file and the database both have a client of the same name, the file wins.
  The configuration refuses to start when two of its clients share a client ID,
  `google.client_id` included. A default client stored in the database cannot take the client ID of a client from
  the file either (422); if the file later adds such a client, startup warns about the clash.
- A stored client (added in the web interface or the API) keeps its secret
  sealed and never returns it. While accounts use it, it cannot be removed
  (409), its client ID cannot change (409), and its secret cannot be cleared
  (409). A new secret for the same client ID is fine. The default client's stored secret follows the same rule:
  while accounts use `default`, clearing it (`clear_client_secret`) is refused (409). A `google.client_secret`
  in the configuration already refuses any change (422).
- Terraform manages stored clients with `tl_chronicle_google_client`
  ([Terraform](terraform.md#tl_chronicle_google_client)).
- When a client is taken out of the configuration file, its accounts need a new
  sign-in. Startup logs a warning with their count.

### Push notifications

With `push` on and an `https` public URL (`http.external_url`), Chronicle
opens a Google *watch channel* for every synchronized Google calendar. Google
then POSTs to `/hooks/google` whenever an event changes, and Chronicle
synchronizes that calendar at once instead of at the next poll.

- Google delivers only to `https` addresses with a certificate from a public
  authority; Chronicle must be reachable from the internet at its public URL.
  Without that, calendars are polled every `sync.interval_minutes`, as they
  are anyway: polling stays on as a safety net for lost notifications.
- Each channel has a random token; Google echoes it in
  `X-Goog-Channel-Token`. Chronicle keeps only its hash and refuses
  notifications whose token or resource ID does not match (`403`).
  A notification says only *that* something changed; what changed is read
  through the normal synchronization.
- Channels are asked to live 7 days and are replaced a day before they end,
  or when the public URL changes. Each channel records the Google client it was
  opened with. When an account moves to another client (see
  [connect an account](#3-connect-an-account)), its channel is reopened with
  the new client, and Chronicle attempts to stop the old one with the new
  client's credentials. Google may refuse that: the old channel then lingers
  until it expires (at most 7 days), and its notifications are ignored. An
  account whose client is no longer configured is skipped until it is connected
  again. Channels of a calendar that stops being synchronized are closed, and so are
  all of them when push is turned off. A calendar Google refuses to watch (some
  shared and holiday calendars) is retried hourly and polled meanwhile.

### 3. Connect an account

On the Calendars page choose *Connect Google*. With more than one client, the
menu has an item for each usable client: pick the client the account belongs
to. The API takes it as `{"client": "<name>"}` (default `default`); listing the
clients needs `accounts:manage` (`GET /api/v1/accounts/google/clients`).
Chronicle redirects to Google and back to the callback, which must reach the
same browser session that started it.

| Scope | When |
| --- | --- |
| `https://www.googleapis.com/auth/calendar.calendarlist.readonly` | Always: lists the account's calendars. |
| `https://www.googleapis.com/auth/calendar.events` | When `write` is on. |
| `https://www.googleapis.com/auth/calendar.events.readonly` | When `write` is off. |

If the user unticks the events permission on Google's page, the account is
stored read-only. Details of the flow:

- The `state` parameter is single-use, valid for 10 minutes, stored hashed,
  and bound to the user and session that started it. Declining at Google uses
  it up. The PKCE verifier is stored sealed.
- Chronicle requests offline access with forced consent so Google always
  returns a refresh token, and stores only the refresh token (sealed).
  Access tokens are kept in memory.
- The account is identified by the primary calendar's address. Connecting
  the same Google account again updates the existing account and resets its
  status, which is how an account in `needs_reauth` is repaired.
- **One account per address.** Connecting an address that already has an
  account through another client moves that account to the other client; its
  calendars and their policies stay. The new refresh token replaces the old
  one, and Chronicle revokes the old token at Google. If Google refuses, the
  failure is logged.
- "Sign in with Google again" on an account reconnects it through the account's
  own client. If that client is gone, the usable ones are offered.
- Removing the account revokes the refresh token at Google.

### Behaviour

- Synchronization uses `events.list` with `syncToken`, `showDeleted` and
  `singleEvents=false` (series stay series). `410 Gone` means the token
  expired, and the next round lists everything.
- Updates use `PATCH` with `If-Match: <etag>` and send only the changed
  fields; `412` means the event changed meanwhile (the proposal becomes
  stale).
- `send_updates` maps to Google's `sendUpdates` (`none`, `all`,
  `externalOnly`). A move sends `none` for the copy and for the delete of the
  original, whatever was asked.
- A cancelled event without `recurringEventId` is treated as deleted; a
  cancelled instance of a series is a cancelled override.
- Event IDs of creates are derived from the proposal (see
  [calendar-model.md](calendar-model.md#creating-events)).
- `401`/`invalid_grant` puts the account into `needs_reauth`; `429` and
  rate-limit `403`s back off, honouring `Retry-After` up to an hour.

## CalDAV

Any CalDAV server (RFC 4791) with a username and password (HTTP Basic).
Tested against Radicale. Implementation: `internal/provider/caldav`.

### Connect

Calendars page → *Connect CalDAV* (`POST /api/v1/accounts/caldav`,
`accounts:manage`):

| Field | Notes |
| --- | --- |
| `url` | Server, principal or calendar-home URL, such as `https://dav.example.com/`. |
| `username`, `password` | HTTP Basic credentials; the password is stored sealed. |
| `email` | Optional: your calendar address, to find your attendee entry when answering invitations. |
| `name` | Optional display name; default from username and host. |

Discovery (RFC 6764 style) tries the URL as given, then
`/.well-known/caldav` (following one redirect on the same origin), then `/`,
and finds the principal and calendar home. Wrong credentials are reported as
such and nothing is stored.

To change the password, edit the account (`PUT /api/v1/accounts/{id}`); this
also clears `needs_reauth`. The password is checked first and stored together with the other fields: one that does not
work changes none of them.

### Outbound network policy

CalDAV URLs are chosen by people, so requests go through go-x `netpolicy`
(`internal/connector/connector.go`, `caldavPolicy`):

- Only `https` by default. Plain `http` needs **Settings → CalDAV → Allow
  plain http**; the password then travels unencrypted, so only use it on a
  trusted network.
- Only publicly routable addresses by default. Loopback, private (RFC 1918,
  IPv6 ULA), link-local (including cloud metadata), CGNAT and reserved ranges
  are refused, checked after DNS resolution on every connection.
- **Settings → CalDAV → Allowed networks** lists CIDR prefixes that are
  allowed anyway, such as `127.0.0.1/32` for a server on the same host or
  `10.0.0.0/8`.
- Requests stay on the origin of the account's URL: redirects are not
  followed (except the one `.well-known` redirect during discovery), and
  hrefs the server returns that point to another host are refused.
- **Timeout** (`timeout_seconds`, default 30, 5–300) applies to each request.

### Behaviour

- Synchronization uses `sync-collection` (RFC 6578) when the server
  supports it. Otherwise each round lists the ETags of all objects and
  fetches the changed ones (`calendar-multiget`, 100 per request). An
  invalid sync token falls back to a full listing.
- Writes use `PUT` with `If-Match` (updates) or `If-None-Match: *` (creates)
  and `DELETE` with `If-Match`; `412` makes the proposal stale.
- Chronicle edits the stored iCalendar object and keeps properties it does
  not model. New objects get the `VTIMEZONE`s they use.
- CalDAV accounts report no attendee-management capability: Chronicle does not
  ask the server to send invitations, so `send_updates` has no effect; a server
  that sends messages itself may still do so. The delete of a moved event's
  original carries `Schedule-Reply: F`.
- `401` puts the account into `needs_reauth`; `403` on a write is refused as
  forbidden; `5xx` and timeouts are retried with backoff.
- A calendar's time zone comes from the server: RFC 7809's
  `calendar-timezone-id`, else the `VTIMEZONE` of `calendar-timezone` (its
  `TZID`, `X-LIC-LOCATION`, or a Windows zone name). A calendar without one
  uses the general settings' zone; an override set on the calendar always
  wins.

### Local Radicale

`make radicale` starts Radicale on `127.0.0.1:5232` with the users
`chronicle`/`chronicle` and `other`/`other`. Allow it in **Settings →
CalDAV**: `allowed_networks: ["127.0.0.1/32"]`, `allow_http: true`.

<!-- #endregion providers -->

<!-- #region pulse -->

## Pulse

[Pulse](https://github.com/aurimasniekis/go-pulse) is an event bus on NATS.
Chronicle publishes CloudEvents-shaped messages to it through a
transactional outbox (go-x `outbox`): a message is enqueued in the same
SQLite transaction as the change that caused it, and the relay publishes it
when Pulse is reachable. Messages older than 7 days are given up.
Implementation: `internal/publish/pulse.go`, `internal/publish/publish.go`.

### Settings

**MCP & Events → Pulse** (`GET/PUT /api/v1/settings/pulse`,
`publishing:read` / `publishing:manage`):

| Setting | Default | Notes |
| --- | --- | --- |
| `enabled` | off | Nothing is enqueued while off. |
| `url` | `nats://127.0.0.1:4222` | NATS URL(s). |
| `prefix` | `evt.chronicle` | Subject prefix. |
| `proposal_events` | on | Publish `proposal.*`. |
| `system_events` | on | Publish `calendar.*`. |
| `credentials` | none | Contents of a NATS `.creds` file issued by Pulse for a client; write-only, stored sealed. Its user JWT must carry Pulse's `pulse-client` tag. |
| `clear_credentials` | false | Remove stored credentials. |
| `ca` | none | PEM of a private CA for the NATS TLS connection. |

The connection can instead be fixed by the server's configuration:
`CHRONICLE_PULSE_URL` (setting it also turns publishing on),
`CHRONICLE_PULSE_CREDENTIALS` or `CHRONICLE_PULSE_CREDENTIALS_FILE` (the `.creds`
file or its base64), `CHRONICLE_PULSE_CA_FILE` and `CHRONICLE_PULSE_PREFIX`; see
[configuration](configuration.md#bootstrap-configuration). Fields set there override
the stored ones, are listed in the section's `managed_fields` (`enabled`, `url`,
`prefix`, `ca`, `credentials`), show read-only in the web interface, and a `PUT`
that changes them is refused with a 422. `proposal_events` and `system_events` stay
settings. Chronicle refuses to start when the URL, prefix, credentials or CA do not
pass the same checks as the settings.

`GET /api/v1/publishing/pulse` shows the connection state, the Pulse client ID
named by the credentials, and the outbox backlog; `POST /api/v1/publishing/pulse/test` connects once. The readiness
check reports Pulse as an optional dependency.

<!-- #endregion pulse -->

### Subjects and types

<!-- #region event-types -->

```
<prefix>.<domain>.<action>.<calendar>
```

`<calendar>` is the calendar's alias (or ID), lower-cased, with characters
other than `a-z 0-9 _ -` replaced by `_`. Example:
`evt.chronicle.event.rescheduled.work`.

| Type (CloudEvents `type`) | Name | When |
| --- | --- | --- |
| `chronicle.event.created.v1` | `event.created` | An event appeared (synchronized or created through Chronicle). |
| `chronicle.event.updated.v1` | `event.updated` | An event changed other than its time or status. |
| `chronicle.event.rescheduled.v1` | `event.rescheduled` | Start or end changed. |
| `chronicle.event.cancelled.v1` | `event.cancelled` | An event or one occurrence was cancelled. |
| `chronicle.event.deleted.v1` | `event.deleted` | An event was removed. |
| `chronicle.event.upcoming.v1` | `event.upcoming` | An occurrence starts in a configured number of minutes. |
| `chronicle.event.started.v1` | `event.started` | An occurrence started. |
| `chronicle.event.ended.v1` | `event.ended` | An occurrence ended. |
| `chronicle.proposal.created.v1` | `proposal.created` | A client proposed a change that waits for approval. |
| `chronicle.proposal.approved.v1` | `proposal.approved` | A person or an auto-approve policy approved a proposal. |
| `chronicle.proposal.rejected.v1` | `proposal.rejected` | A person rejected a proposal. |
| `chronicle.proposal.applied.v1` | `proposal.applied` | The change reached the provider. |
| `chronicle.proposal.failed.v1` | `proposal.failed` | Applying failed, or a change with an earlier attempt was withdrawn or stopped. |
| `chronicle.proposal.stale.v1` | `proposal.stale` | The event changed after the proposal was made. |
| `chronicle.proposal.expired.v1` | `proposal.expired` | Not decided in time. |
| `chronicle.proposal.withdrawn.v1` | `proposal.withdrawn` | The client withdrew it, a person withdrew it while it waited, or it was approved by the policy and stopped before it was written. |
| `chronicle.calendar.sync_failed.v1` | `calendar.sync_failed` | Synchronizing a calendar started failing (first failure only). |
| `chronicle.calendar.sync_recovered.v1` | `calendar.sync_recovered` | A failing calendar synchronized again. |
| `chronicle.calendar.policy_changed.v1` | `calendar.policy_changed` | A calendar's MCP policy level changed, its own or its account's. |
| `chronicle.webhook.test.v1` | `webhook.test` | A webhook's test button; webhooks only, never Pulse. |

The catalogue is also served at `GET /api/v1/publishing/event-types`.

<!-- #endregion event-types -->

<!-- #region published -->

### What is published

- **`event.*`** only for calendars with publishing enabled whose event list
  includes the action (empty list: all actions). Changes found during a
  calendar's first synchronization are not published unless
  `sync.publish_initial_history` is on.
- **`event.upcoming` / `started` / `ended`** need the calendar's
  notification settings: `offsets_minutes` (up to 5 values, 1–10080),
  `at_start`, `at_end`. They are planned up to 26 hours ahead for timed,
  non-cancelled occurrences (all-day events are skipped), fired within 20
  seconds of their time, and recorded as missed if the server was down for
  more than 10 minutes past it.
- **`proposal.*`** for proposals on any calendar (setting
  `proposal_events`); content is shaped at the calendar's privacy, or busy
  when the calendar does not publish.
- **`calendar.*`** setting `system_events`.

### Privacy

Each calendar's publishing has a privacy level:

| Level | Event data contains |
| --- | --- |
| `busy` | ID, status, start, end, all-day, recurring, busy. |
| `basic` | + UID, recurrence ID, title, location. |
| `full` | + description, organizer, attendees, conference, visibility; updates also carry field-by-field before/after values. |

Events the provider marks `private` or `confidential` are never shown
beyond `busy`. Below `full`, updates carry the names of the changed fields and
the previous times only.

Proposal events follow the same rule. `proposed` and `original` are shaped at
`busy` where they are private. Until a change is applied, they are also `busy`
where the event or occurrence is private by the time the message is sent, and
`proposed` is `busy` where the change would open what is private (by making a
private event public, or an open part of a private series from one of its
occurrences onwards) or where the client asked for it to be private. Once a
change that makes an event private is applied, `original` is `busy` too; of a
change of this and future occurrences, `original` is the occurrence named,
shown as it was. An occurrence of a private series that is itself open is
published with its own text, also when the series is deleted through it.

An update of an event that was private carries no field-by-field values, also at
`full`. The summaries of the publishing screen
(`GET /api/v1/publishing/events`) name no title of what is shown as `busy`.
Messages that an earlier version stored are sent as they are, and a proposal
that such a version left waiting can show a private series' text where it
changes the series from an open occurrence onwards.

Event payload (`data`):

```json
{
  "calendar": {"id": "cal_...", "alias": "work", "name": "Work"},
  "event": {"id": "evt_...", "status": "confirmed", "start": {...}, "end": {...}, "all_day": false, "busy": true, "title": "Planning"},
  "previous": {"id": "evt_...", "start": {...}, "end": {...}, ...},
  "changed": ["start", "end"],
  "origin": {"proposal_id": "prp_...", "client_id": "mcp_..."}
}
```

<!-- #endregion published -->

<!-- #region webhooks -->

## Webhooks

Webhooks receive the same events over HTTPS POST. Configure them in **MCP &
Events → Webhooks** (`/api/v1/webhooks`, `publishing:manage`).
Implementation: `internal/publish/webhooks.go`.

| Field | Default | Notes |
| --- | --- | --- |
| `name`, `slug` | | |
| `url` | | Checked against the webhook network policy (below). |
| `enabled` | | Disabled webhooks get no deliveries, and turning one off or on drops those still queued. Turned off with the account that created it ([security](security.md#when-an-accounts-access-ends)). |
| `calendars` | `[]` | Calendar IDs. Empty: every calendar with publishing enabled (for `event.*`). Listing a calendar delivers its events even when the calendar itself does not publish them. |
| `event_types` | `[]` | Names or `path.Match` patterns such as `event.*`, `proposal.applied`. Empty: everything except `webhook.test`. |
| `privacy` | `basic` | The most a delivery reveals; the calendar's own level still applies (the lower wins). |
| `timeout_s` | 10 | 1–60. |
| `max_attempts` | 8 | 1–20. |

The secret (`whsec_...`) is shown once when the webhook is created or the
secret is rotated (`POST /api/v1/webhooks/{id}/rotate-secret`); it is stored
sealed.

### Request

```http
POST /hook HTTP/1.1
Content-Type: application/json
User-Agent: Chronicle-Webhooks
Chronicle-Event-Id: pev_01j...
Chronicle-Event-Type: event.created
Chronicle-Delivery-Id: whd_01j...
Chronicle-Signature: t=1773302400,v1=5f2b...

{"id":"pev_01j...","source":"chronicle","type":"chronicle.event.created.v1",
 "subject":"evt.chronicle.event.created.work","time":"2026-03-12T08:00:00Z",
 "specversion":"1.0","data":{...}}
```

`id` is the same for every webhook and for the Pulse message of the same
event; use it to de-duplicate. Redeliveries of one delivery keep the same
`Chronicle-Delivery-Id`.

### Signature

`Chronicle-Signature: t=<unix seconds>,v1=<hex>` where `<hex>` is
HMAC-SHA256 with the whole secret string (including `whsec_`) as key over
`<t>.<raw body>`. Verify against the raw bytes before parsing, compare in
constant time, and reject old timestamps (Chronicle's own `publish.Verify`
takes a tolerance; 5 minutes is reasonable). The timestamp is set per
attempt.

Go:

```go
func verify(secret, header string, body []byte, tolerance time.Duration) bool {
	var ts, sig string
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			ts = v
		case "v1":
			sig = v
		}
	}
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || sig == "" {
		return false
	}
	if d := time.Since(time.Unix(n, 0)); d > tolerance || d < -tolerance {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(sig))
}
```

Python:

```python
import hashlib, hmac, time

def verify(secret: str, header: str, body: bytes, tolerance: int = 300) -> bool:
    parts = dict(p.strip().split("=", 1) for p in header.split(",") if "=" in p)
    ts, sig = parts.get("t", ""), parts.get("v1", "")
    if not ts.isdigit() or not sig:
        return False
    if abs(time.time() - int(ts)) > tolerance:
        return False
    want = hmac.new(secret.encode(), f"{ts}.".encode() + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(want, sig)
```

### Delivery and retries

- Deliveries are queued in the transaction of the change and posted by a
  background worker every 5 seconds (or at once after a commit), up to 50
  per round.
- Any `2xx` is success. Anything else, a timeout, a connection error or a
  redirect (redirects are not followed) is a failure.
- After a failure the next attempt is after `min(2^attempts × 15 s, 6 h)`
  (30 s, 1 min, 2 min, 4 min, ...). After `max_attempts` the delivery is
  `dead`.
- Deliveries can be listed per webhook and redelivered
  (`POST /api/v1/webhook-deliveries/{id}/redeliver`); *Test* queues a
  `webhook.test` event.
- Succeeded and dead deliveries are deleted after
  `retention.deliveries_days`.

### Network policy

Webhook URLs use the same SSRF protection as CalDAV with their own settings
(**Settings → Webhooks**): https and public addresses only, unless
`allowed_networks` lists the private prefix or `allow_http` is on. The URL is
checked when the webhook is saved and again at every delivery, and the
address is checked after DNS resolution on every connection.

<!-- #endregion webhooks -->

<!-- #region terralink -->

## Terralink

Terralink lets Terraform manage Chronicle's configuration through the
[terraform-provider-terralink](https://github.com/aurimasniekis/terraform-provider-terralink)
gateway protocol. Implementation: `internal/terralink`, mounted in
`internal/app/app.go`; resources, attributes and HCL examples are in
[terraform.md](terraform.md). Its tests run the Terralink SDK's conformance
suite over HTTP plus per-resource tests (`internal/terralink`).

| Path | Purpose |
| --- | --- |
| `GET /.well-known/terralink` | Discovery document (no authentication). |
| `/terralink/v1/links/chronicle/...` | The `chronicle` Link (contract version 1.1.0). Schemas are public; everything else needs a bearer token. |

| Kind | Name | Manages |
| --- | --- | --- |
| Resource | `calendar` | Adopts and configures a discovered calendar: the same fields as the calendar sheet. Terraform never creates or removes calendars; they come from accounts. |
| Resource | `mcp_client` | MCP clients and their grants. |
| Resource | `google_client` | An extra Google OAuth client. Its secret is write-only and never in state. |
| Resource | `webhook` | Webhooks. |
| Resource | `settings` | Settings sections. |
| Data source | `calendars`, `accounts` | Discovered calendars and connected accounts. |

Accounts are not managed: connecting one needs a person at a consent screen
or entering a password in the web interface.

Authentication is a person's API token (Settings → API Tokens) sent as
`Authorization: Bearer <token>` in the provider's `headers`. The caller needs
`terralink:manage` (included only in the `admin` role) and the permission of
what it changes: `calendars:manage`, `clients:manage`, `publishing:manage`
(webhooks, Pulse settings) or `settings:manage`. Changes go through the same
services, validation and audit log as the admin API.

<!-- #endregion terralink -->

<!-- #region sso -->

## OIDC (single sign-on)

People can sign in through one OpenID Connect provider (Porch, or any provider
with discovery and the authorization code flow with PKCE) next to their
password and two-factor authentication, which stay available as a fallback.
Implementation: go-x `auth/oidc` and `auth/webapi`, wired in
`internal/app/sso.go`.

### 1. Register a client at the provider

- Type: confidential client (a client secret), authorization code with PKCE (S256).
- Redirect URI: `<external_url>/api/v1/auth/sso/<id>/callback`, for example
  `https://chronicle.example.com/api/v1/auth/sso/porch/callback`. `<id>` is
  `auth.oidc.id` (`porch` by default); `<external_url>` is
  `http.external_url` exactly as configured.
- Post-logout or launch URL, where the provider asks for one:
  `https://chronicle.example.com/sign-in`.
- Scopes: `openid`, `email`, `profile`.

### 2. Configure Chronicle

Set `CHRONICLE_AUTH_OIDC_ISSUER` (such as `https://porch.example.com`),
`CHRONICLE_AUTH_OIDC_CLIENT_ID` and `CHRONICLE_AUTH_OIDC_CLIENT_SECRET` or
`CHRONICLE_AUTH_OIDC_CLIENT_SECRET_FILE`; the other keys are in
[configuration](configuration.md#oidc-single-sign-on). The issuer must be the
`iss` the provider writes in its tokens and discovery document; a trailing
slash in the configured value is removed. Chronicle fetches
`<issuer>/.well-known/openid-configuration` on the first sign-in, so the
provider must be reachable from the server over https at a public address
(`auth.oidc.allow_private_network` allows a private one).

The sign-in page then shows **Continue with <label>**.

### 3. Link accounts

With `provisioning: link` (the default) only an identity that a user linked
to their account signs in; any other is refused (`sso_error=not_allowed`)
and no account is created. Identities are matched by the provider's issuer
and subject, never by e-mail address.

In the web interface, **Settings → Authentication → Single sign-on** lists the
linked identities with an **Unlink** action and has a **Link Porch** button (the
label is `auth.oidc.label`); both ask for a recent sign-in first, and with
two-factor on, for the second factor. A link that fails (for example
`linked_elsewhere`) comes back to that page with the reason.
The sign-in page shows **Continue with Porch** only when `auth.oidc` is set. The
same works with the API the web interface uses
(`/api/v1/auth`, described in `api/openapi.yaml` under *Single sign-on*):

| Endpoint | What it does |
| --- | --- |
| `POST /api/v1/auth/sso/<id>/link` | Starts a link flow and answers `{"url": ...}`; the browser goes there, the provider asks the user to sign in again, and the callback links the identity. Needs a recent sign-in (`reauth_required` otherwise), the second factor when two-factor is on, and the CSRF token. A link that cannot start (rate limited, provider unavailable) answers 429 or 503 with a problem document. |
| `GET /api/v1/auth/identities` | Lists the user's linked identities (ID, issuer, provider, label, when linked). |
| `DELETE /api/v1/auth/identities/<identity-id>` | Unlinks one, after a recent sign-in (and the second factor when two-factor is on), and ends the sessions it started. The only way to sign in to an account without a password cannot be removed. |
| `GET /api/v1/auth/sso/<id>/start?next=/path` | Signs in (a browser navigation). With `reauth=1` it reauthenticates the signed-in user instead of asking for the password. |

With `provisioning: jit` a first sign-in of an unknown identity creates an
account with `auth.oidc.jit_role` (`viewer` by default) when the identity
passes `email_domains` (a verified address in one of them) and `groups`
(one of them in the `groups` claim). Without either, everyone the provider
signs in gets an account, and the server logs a warning.

The provider is trusted to have checked its own second factor: a single
sign-on does not ask for the local TOTP code unless
`auth.oidc.require_second_factor` is on.

### Failures and audit

A refused sign-in sends the browser to `/sign-in?sso_error=<flag>`:
`not_allowed` (unknown identity, or JIT rules), `failed` (bad or replayed
state, another browser, a token that does not verify, from another issuer or
for another client), `denied` (the user or provider refused),
`unavailable` (the provider cannot be reached), `linked_elsewhere` (a link
of an identity another user holds) or `rate_limited`.

The audit log records `login` (outcome success, denied with reason
`sso_unknown_identity` or `sso_jit_<rule>`, or failure with `sso_refused`;
details `method: oidc` and the issuer), `user.signup` for a JIT account,
`identity.link`, `identity.unlink` and `session.reauth`. An entry of a
change made with an API token has `via` set to `token <id>`. Entries for
changes made under `/api/v1/auth`, such as `identity.link` and `identity.unlink`,
have `via` set to `session` and `run` set to the session's ID. A link or
account change that the account check refuses is audited with the reason
`account_changed`.

<!-- #endregion sso -->
