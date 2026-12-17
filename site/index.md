---
layout: home

hero:
  name: Chronicle
  text: Your calendars, under your rules.
  tagline: A self-hosted calendar aggregation service. It keeps a synchronized copy of Google Calendar and CalDAV calendars and gives AI agents controlled access to them over MCP, with every change they ask for waiting in an approval queue when you want it to.
  image:
    src: /logo.svg
    alt: Chronicle logo, a calendar page in front of a second one
  actions:
    - theme: brand
      text: Quick start
      link: /guide/quick-start
    - theme: alt
      text: What is Chronicle?
      link: /guide/introduction
    - theme: alt
      text: MCP tools
      link: /reference/mcp-tools

features:
  - title: One copy of every calendar
    details: Google accounts (OAuth with PKCE, incremental sync tokens) and CalDAV servers (discovery, sync-collection or ETag comparison) are synchronized into one SQLite database, with recurring series expanded into occurrences.
    link: /guide/accounts
  - title: Per-calendar MCP policies
    details: Every calendar is hidden, availability only, read only, approval required or auto approve, with restrictions on top. Each agent gets per-calendar grants, and what it may do is the lowest of grant, policy and provider.
    link: /guide/approvals
  - title: An approval queue
    details: Every change an agent asks for is a proposal. A person approves, edits and approves, or rejects it, with the field-by-field diff and the agent's reason in front of them. A proposal made against an event that changed since becomes stale instead of overwriting it.
    link: /guide/approvals
  - title: Built for agents
    details: Eighteen MCP tools over Streamable HTTP, and the same operations as a plain HTTP API, with idempotency keys, rate limits, a request log and event content marked as untrusted.
    link: /guide/mcp
  - title: Events for your automations
    details: Event changes, upcoming, started and ended notifications, proposal decisions and calendar health go to Pulse through a transactional outbox, and to signed webhooks, at a privacy level you choose per calendar.
    link: /guide/publishing
  - title: Configuration as code
    details: Calendar policies, MCP clients, webhooks and settings can be managed with Terraform through Terralink, with the same checks, permissions and audit log as the web interface.
    link: /guide/terraform
  - title: Yours to run
    details: One static binary with the web interface embedded, one data directory and a master key that seals every credential. Roles, two-factor sign-in, API tokens, a tamper-evident audit log, health checks and metrics.
    link: /operators/install
  - title: Honest about what is missing
    details: What is done, what remains and the known defects are listed in one place, and kept in step with the code.
    link: /development/status
---

<div class="chronicle-home">

## A look at the web interface

These are screenshots of the Chronicle web interface, taken by `site/scripts/take-shots.mjs` against a throwaway Radicale
CalDAV server filled with sample calendars and events, and a sample MCP client proposing changes through the agent API.
None of it is anyone's real calendar. The interface has a dark and a light theme; the pictures follow the site's.

<div class="chronicle-gallery">
<Shot name="approvals" alt="The Approvals page: the queue of pending proposals from an MCP client, and the selected one: a new event, the client's justification, the conflict it would cause and the day around it" caption="The approval queue" />
<Shot name="calendar" alt="The Calendar page: a week of events from the Work, Personal and Family calendars, with a mini month and the calendar list" caption="The week view of the synchronized calendars" />
<Shot name="account-policy" alt="The MCP policy of the Home server account: approval required and the restrictions, for every calendar that does not set its own; Family and Personal set their own" caption="An account's MCP policy, for all its calendars" />
<Shot name="calendar-policy" alt="The Work calendar's sheet: its name, alias, colour, time zone, synchronization, and its MCP policy following the account's" caption="A calendar that follows its account's policy" />
<Shot name="mcp-client" alt="The MCP & Events page with an MCP client's sheet open on its grants: write for the Home server account, Family and Personal granted on their own, and the effective access of each" caption="An MCP client and its grants" />
</div>

</div>
