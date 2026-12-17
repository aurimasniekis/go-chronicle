# Changelog

All notable changes to Chronicle are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/),
and versions follow [Semantic Versioning](https://semver.org/). Release notes for tagged versions are also
generated from Conventional Commits by the release workflow.

## [Unreleased]

### Added

- Calendar aggregation from Google (OAuth, incremental sync, push notifications) and CalDAV (`sync-collection`,
  server time zones), with recurring series expanded into occurrences.
- MCP server and agent API (`/mcp`, `/agent/v1`) with per-account and per-calendar policies, restrictions and grants,
  an approval queue for proposed changes, and per-client tokens and rate limits.
- Publishing of calendar and proposal events to Pulse (NATS) and webhooks.
- Web interface (React), administration API with RBAC, audit log, retention, metrics and health checks.
- Google OAuth client and Pulse connection from configuration (`CHRONICLE_GOOGLE_CLIENT_ID`, `CHRONICLE_GOOGLE_CLIENT_SECRET[_FILE]`, `CHRONICLE_PULSE_URL`, `CHRONICLE_PULSE_CREDENTIALS[_FILE]`, `CHRONICLE_PULSE_CA_FILE`, `CHRONICLE_PULSE_PREFIX`), overriding and locking the stored settings; TerraLink reads the effective values.
- Terraform support through TerraLink (`tl_chronicle_*` resources and data sources).
- Documentation site (VitePress).
