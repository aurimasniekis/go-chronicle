# Backup and retention

Chronicle has no backup command. Everything it keeps is in the data directory
(`data.dir`, default `./data`; `/data` in the container image), plus the
master key when it is supplied from outside, as it should be
([installation](installation.md#before-going-live)).

## What to back up

| What | Where | Why |
| --- | --- | --- |
| The database | `data.database`, default `<data dir>/chronicle.db` | Accounts, calendar configuration, synchronized events, proposals, MCP clients, webhooks, settings, people, tokens and the audit log. |
| The master key | `secrets.master_key`, or `<data dir>/master.key` when not set | It wraps the keys that seal stored credentials and secrets and that digest tokens. A database without its master key cannot be used. |
| Migration snapshots | `snapshots/` next to the database | Copies taken before migrations; useful, not required. |

Keep the master key apart from the database backups: together they give access
to every connected calendar account.

Synchronized events can be fetched again from Google and the CalDAV servers, but
proposals and their history, the audit log, MCP clients and their grants, and
the settings exist only in the database.

## Making a backup

The database uses SQLite's write-ahead log, so copying `chronicle.db` alone
while the server runs can miss recent writes. Either:

- stop the server and copy the data directory (the database with its `-wal`
  file), or
- take a consistent copy while it runs with the `sqlite3` command-line tool:

  ```sh
  sqlite3 data/chronicle.db "VACUUM INTO '/backups/chronicle-$(date +%F).db'"
  ```

## Restoring

1. Stop the server.
2. Put the backup in place of the database file and remove any `-wal` and
   `-shm` files next to it.
3. Start the server with the **same master key** as when the backup was made.

Provider credentials in the backup may have changed since: an account whose
password or Google authorization is no longer valid shows as needing sign-in;
reconnect it or edit its credentials on the Calendars page. Synchronization
then catches up with the providers.

## Retention

Chronicle deletes old proposals, webhook deliveries, published events and the
MCP request log by itself, according to **Settings → Retention**. The settings
and their defaults are described in [configuration](configuration.md#retention),
and the rules the retention job applies in
[architecture](architecture.md#background-jobs).
