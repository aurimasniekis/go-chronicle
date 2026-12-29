# Terraform

<!-- #region setup -->

Chronicle serves a [TerraLink](https://github.com/aurimasniekis/terraform-provider-terralink) Link named `chronicle`.
Terraform, through the `aurimasniekis/terralink` provider, manages what the web app's Calendars, MCP Clients, Webhooks
and Settings pages manage. It goes through the same services, with the same checks, permissions and audit log.

| Resource | What it is | Identity, for import |
|---|---|---|
| `tl_chronicle_calendar` | The configuration of a discovered calendar: alias, display, sync, MCP policy, restrictions, publishing | Calendar ID or alias |
| `tl_chronicle_account` | The MCP policy and restrictions of a connected account, which its calendars follow | Slug or ID |
| `tl_chronicle_mcp_client` | An MCP client, its account and calendar grants and its token | ID or slug |
| `tl_chronicle_webhook` | An outbound webhook and its signing secret | ID or slug |
| `tl_chronicle_google_client` | An extra Google OAuth client (besides `default`) accounts can be connected through | The client's name |
| `tl_chronicle_settings` | One settings section: `general`, `sync`, `approvals`, `retention`, `pulse`, `google`, `caldav` or `webhooks` | The section's name |

| Data source | What it lists |
|---|---|
| `tl_chronicle_calendars` | The calendars of the connected accounts (optionally of one account): `id`, `alias`, `name`, `account`, `account_id`, `provider`, `policy`, `primary`, `sync_enabled`, `removed` |
| `tl_chronicle_accounts` | The connected accounts: `id`, `slug`, `name`, `provider`, `identity`, `email`, `enabled`, `status`, `calendars`, `google_client` |

**Accounts are not managed by Terraform.** Connecting a Google account needs a person at Google's consent screen,
and a CalDAV account a password; both are done in the web app under **Accounts**. Calendars come from those accounts:
Terraform cannot create or remove a calendar, only adopt and configure one that Chronicle discovered.

## Set up

1. In Chronicle, create an API token under **Settings → API Tokens**. It needs `terralink:manage`, which lets a token
   manage configuration through TerraLink at all, and the permissions of what Terraform changes:

   | To manage | Permissions |
   |---|---|
   | Calendars (and the data sources) | `calendars:read`, `calendars:manage` |
   | MCP clients | `clients:read`, `clients:manage` |
   | Webhooks and the `pulse` settings | `publishing:read`, `publishing:manage` |
   | Other settings | `settings:read`, `settings:manage` |

   Only administrators hold `terralink:manage`, so only they can issue such a token.

2. Tell the provider where the definitions are, in `terralink.hcl` next to your configuration:

   ```hcl
   link "chronicle" {
     source = "https://chronicle.example.com/terralink/v1/links/chronicle/schema"
   }
   ```

   Pin the contract with `digest = "sha256:…"` once it works: Terraform then refuses to run against a Chronicle whose
   Link changed. `GET /.well-known/terralink` lists the digest. The discovery and schema endpoints need no token;
   everything else does.

3. Configure the provider:

   ```hcl
   terraform {
     required_providers {
       tl = { source = "aurimasniekis/terralink" }
     }
   }

   variable "chronicle_token" {
     type      = string
     sensitive = true
   }

   provider "tl" {
     endpoint = "https://chronicle.example.com"
     headers  = { Authorization = "Bearer ${var.chronicle_token}" }
   }
   ```

The provider has no registry release yet. Until it does, build it and point Terraform at the build with
`dev_overrides`, as the provider's quick start describes.

## Example

```hcl
data "tl_chronicle_calendars" "office" {
  account = "office"
}

# Agents may propose changes to the work calendar; deletes and conflicts wait for a person.
resource "tl_chronicle_calendar" "work" {
  calendar = "work"
  policy   = "approval_required"
  restrictions = {
    allow_delete  = false
    conflicts     = "require_approval"
    hidden_fields = ["attendees"]
  }
  publishing = {
    enabled         = true
    privacy         = "basic"
    events          = ["created", "updated", "deleted", "upcoming"]
    offsets_minutes = [15]
  }
}

# Agents see only when the personal calendar is busy.
resource "tl_chronicle_calendar" "personal" {
  calendar       = "personal"
  alias          = "home"
  color_override = "#7c3aed"
  policy         = "availability_only"
}

resource "tl_chronicle_mcp_client" "assistant" {
  name            = "Assistant"
  description     = "The team's scheduling agent"
  rate_per_minute = 60
  tools           = ["list_calendars", "get_availability", "find_free_slots", "list_events", "create_event", "get_proposal"]
  grants = {
    (tl_chronicle_calendar.work.alias)     = "propose"
    (tl_chronicle_calendar.personal.alias) = "availability"
  }
}

output "assistant_token" {
  value     = tl_chronicle_mcp_client.assistant.token
  sensitive = true
}

resource "tl_chronicle_webhook" "automation" {
  name        = "Automation"
  url         = "https://hooks.example.com/chronicle"
  calendars   = [tl_chronicle_calendar.work.alias]
  event_types = ["event.*", "proposal.applied"]
}

resource "tl_chronicle_settings" "general" {
  section = "general"
  values = jsonencode({
    timezone      = "Europe/Vilnius"
    workday_start = "08:30"
    workday_end   = "17:30"
  })
}

resource "tl_chronicle_settings" "pulse" {
  section        = "pulse"
  values         = jsonencode({ enabled = true, url = "tls://pulse.example.com:4222" })
  secret_wo      = file("chronicle.creds")
  secret_version = 1
}

resource "tl_chronicle_settings" "google" {
  section        = "google"
  values         = jsonencode({ client_id = "1234-abc.apps.googleusercontent.com", write = true })
  secret_wo      = var.google_client_secret
  secret_version = 1
}
```

<!-- #endregion setup -->

## Resources

<!-- #region resources -->

### `tl_chronicle_account`

| Attribute | | |
|---|---|---|
| `account` | required, replaces | The account to adopt: its slug or ID. |
| `policy` | required | The policy of every calendar of the account without one of its own, calendars found later included. |
| `restrictions` | optional block | As for a calendar. Left out: kept; given: what it leaves out takes the default. |
| `id`, `slug`, `name`, `account_provider`, `google_client` | computed | `google_client` is the OAuth client the account was connected through (null for CalDAV). |

Accounts are connected in the web app; the resource only adopts one. Destroying it sets the account's policy back to
`hidden` with the `approvals` settings' `default_restrictions`; calendars with a policy of their own keep it.

```hcl
resource "tl_chronicle_account" "work" {
  account = "work-google"
  policy  = "approval_required"
}
```

### `tl_chronicle_calendar`

| Attribute | | |
|---|---|---|
| `calendar` | required, replaces | The calendar to adopt: its ID or its alias at the time. |
| `policy` | optional | `hidden`, `availability_only`, `read_only`, `approval_required` or `auto_approve`: the most any MCP client may do. Left out: the calendar follows its account's policy and restrictions (`tl_chronicle_account`). |
| `display_name`, `alias`, `color_override`, `timezone_override`, `sync_enabled`, `visible` | optional | Left out: kept as the calendar has them. `timezone_override`: an IANA zone, or empty for the provider's. |
| `restrictions` | optional block | Used only with `policy`. `allow_create`, `allow_update`, `allow_delete`, `allow_attendee_changes`, `allow_series_changes`, `allow_invitations`, `allow_responses`, `allow_move_out`, `own_events_only`, `approve_destructive`, `conflicts` (`warn`, `require_approval`, `reject`), `hidden_fields`. Left out: kept; given: what it leaves out takes the default of a new calendar. |
| `publishing` | optional block | `enabled`, `privacy` (`busy`, `basic`, `full`), `events`, `offsets_minutes`, `at_start`, `at_end`. Left out: kept; given: what it leaves out takes its default (not published, `basic`, all events, no notifications). |
| `id`, `account_id`, `account_provider`, `name` | computed | The calendar's ID, its account, the account's provider and the effective name. |
| `provider_timezone`, `timezone` | computed | The provider's zone, and the zone in effect (the override, else the provider's). |
| `effective_policy` | computed | The policy in effect: `policy`, else the account's. |

Creating the resource adopts the calendar and applies the configuration. Destroying it does not remove the calendar:
the calendar follows its account's policy again and stops publishing. Alias, display name, color, time zone, sync and
visibility stay.

A change is refused with a conflict when the calendar changed in Chronicle after Terraform last read it, so a
change made in the web app is never overwritten unseen: plan again to see it. The provider's time zone is kept apart
from `timezone_override`, so discovery never undoes an override.

### `tl_chronicle_mcp_client`

| Attribute | | |
|---|---|---|
| `name` | required | A name for people. |
| `slug` | optional | Left out: made from the name when created, then kept. |
| `description`, `expires_at` (RFC 3339) | optional | |
| `enabled` | optional, default `true` | A disabled client's tokens are refused. |
| `tools` | optional | The tools the client may call; left out: all. |
| `rate_per_minute` | optional, default `120` | Tool calls per minute; 0: no limit. |
| `account_grants` | optional map | Account slug or ID → `availability`, `read`, `propose` or `write`, for every calendar of the account without a grant of its own, calendars found later included. |
| `grants` | optional map | Calendar alias or ID → `none`, `availability`, `read`, `propose` or `write`; wins over the account's grant (`none` keeps the calendar from the client). A client's access to a calendar is the lower of its grant and the calendar's policy. |
| `token` | computed, sensitive | The bearer token Terraform issued for the MCP endpoint. |
| `token_version` | optional | Raise it to issue a new token; the one Terraform issued before is revoked. |

A create or update stores the client's fields, grants and new token together: one that fails changes none of them.
Terraform has one working token per client, also when the same update is sent more than once.
A token named `terraform` that is still listed beside the one Terraform holds can be revoked in the web app.

### `tl_chronicle_webhook`

`name`, `url` (required); `slug`, `enabled` (default `true`), `calendars` (aliases or IDs; left out: every calendar that
publishes), `event_types` (names or patterns such as `event.*`; left out: all), `privacy` (default `basic`), `timeout_s`
(default 10), `max_attempts` (default 8). Computed: `secret` (sensitive), `secret_hint`. Raise `secret_version` to
replace the secret. A destination on a private network must first be allowed in the `webhooks` settings section.

### `tl_chronicle_google_client`

`name` (required, replaces: lowercase letters, digits, `-` and `_`), `client_id` (required) and `label` (optional) describe an
extra Google OAuth client; `secret_wo` is its secret (required to create; never stored by Terraform) and raising
`secret_version` sends it again. The client named `default` is the `google` settings section, and clients set by
`google.clients` in the configuration file are managed there: both are refused here, also for import. A client in use
cannot be removed, lose its secret or change its `client_id`; a new secret for the
same client is fine.

### `tl_chronicle_settings`

`section` (required, replaces) names the section; `values` is the section as JSON, written with `jsonencode()`, with
the fields of the API's `GET /api/v1/settings/<section>`. `effective` shows the whole section as Chronicle uses it.
`pulse` and `google` take their secret in `secret_wo`: the NATS `.creds` file Pulse issued for Chronicle, and the
OAuth client secret. Changing the `pulse` section needs `publishing:manage`; the others `settings:manage`.

<!-- #endregion resources -->

<!-- #region behaviour -->

## How it behaves

- **Settings as JSON.** `values` is a JSON string, best written with `jsonencode()`. It is compared by meaning, so
  spacing and key order never show as changes. A field Chronicle does not know is refused rather than dropped, and an
  error names the field.
- **Drift.** A change made in the web app or the API shows in the next plan, and `apply` puts the configuration back.
  A client, webhook or settings section removed elsewhere is created again.
  That covers clients and webhooks turned off because the account that created them, such as the owner of Terraform's
  API token, was disabled or deleted: `apply` turns them on unless `enabled = false`.
- **Secrets you give** (Pulse's credentials, Google's client secret) are write-only: `secret_wo` needs Terraform 1.11 or
  later. Terraform sends it and never stores it. Chronicle takes it when the resource is created and whenever
  `secret_version` changes, so raise it to send a new value. Creating a `pulse` or `google` section without
  `secret_wo` removes the stored secret. For `google` that is refused (409, "client_secret cannot be cleared")
  while accounts use the default client: give `secret_wo` then. Terraform cannot see a secret that was
  rotated or cleared in the web app or the API: `secret_wo` is write-only, so the
  state holds nothing to compare and the plan shows no change. Raise
  `secret_version` after such a change to send the secret again.
- **Secrets Chronicle makes** (an MCP client's token, a webhook's signing secret) are shown once, so Terraform keeps them
  in its state to hand them on: `token` and `secret`. Treat that state as secret. Raise `token_version` or
  `secret_version` to replace them. Tokens issued in the web app are left alone.
- **Settings** sections always exist. `values` gives only what you change; the rest keeps its default. Creating a
  section's resource takes the section over. Destroying it puts the defaults back, secrets included. Destroying
  `google` is refused (409, "client_secret cannot be cleared") while accounts use the default client: move
  them to another client first.
- **Names and IDs.** Calendars may be named by alias or ID in `grants`, `calendars` and `calendar`; Terraform keeps the
  form you wrote. Pass a `tl_chronicle_calendar`'s `alias` or `id` so Terraform also learns the order to apply things in.
- **Values Chronicle would rewrite are refused**, such as a name with spaces around it or two grants that name the
  same calendar, so a plan never differs from what is stored.
- **After an import**, the first plan may show differences. Chronicle cannot know what a `*_version` attribute was or
  hand out a token again: an imported client's `token` and webhook's `secret` are null until `token_version` or
  `secret_version` is raised.
- **Webhook addresses.** A token with `publishing:read` but not `publishing:manage` can refresh webhooks: `url` keeps
  the value in state while it is the stored address, and otherwise reads as its scheme and host. Where the stored address
  is itself only a scheme and host in state, a change of its path or query alone does not show with such a token. Import
  a webhook with a token that has `publishing:manage`: without it, `url` is imported as scheme and host, and the next
  plan shows a change.
- **Permissions.** Each operation needs `terralink:manage` and the token's permission for it. Without one, the provider
  reports `permission_denied` and names the permission. What Terraform does is in the audit log under the token's owner.

<!-- #endregion behaviour -->
