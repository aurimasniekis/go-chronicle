# Backup and retention

`chronicle backup` takes a consistent copy of the database. Everything it keeps is in the data directory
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

- run `chronicle backup`, which works while the server runs (below), or
- stop the server and copy the data directory (the database with its `-wal`
  file).

### `chronicle backup`

```sh
chronicle backup [-dir <data dir>/backups] [-keep 7]
```

It reads the same configuration as `serve` (`data.dir`, `data.database`, or
the `CHRONICLE_DATA_*` variables; see [configuration](configuration.md)). It
opens the database read-only without taking the lock the server holds, writes a
consistent copy (`VACUUM INTO`, which holds every transaction committed when it
started and does not block the server's writes), checks the copy with
`PRAGMA integrity_check`, and names it by UTC time:
`chronicle-20261217T031500Z.db`. It then deletes all but the newest `-keep`
copies (default 7); only files with that name pattern are ever deleted. The
path of the new copy is printed.

It writes only below the backup directory, `/data/backups` in the container,
so it runs in a read-only container; from the host, for example from a daily
timer:

```sh
docker exec chronicle chronicle backup
```

The copy does not contain the master key: back that up separately, as above.

Run it as the user the server runs as. Run as another user while the server is
stopped, it opens the database and leaves `-wal` and `-shm` files owned by
that user, which the server then cannot use; remove them or fix their owner
before starting.

A backup started in the same second as another one into the same directory
fails instead of replacing its copy. An interrupted run can leave an unfinished
copy (`chronicle-*.partial`) and its journal (`chronicle-*.partial-journal`); a
later run deletes them once neither has changed for an hour.

## Restoring

1. Stop the server.
2. Set all files of the database aside, not only the database file: `chronicle.db`,
   `chronicle.db-wal` and `chronicle.db-shm` (or the names `data.database` gives), as
   far as they exist (after a normal stop there may be no `-wal` and `-shm`). Move
   them out of the data directory instead of deleting them. After a crash the newest
   writes can be in the `-wal` file, so keep it until the restored database has been
   checked. Left next to the copy, it could be applied to it.
3. Copy the backup in place of the database file, under the name `data.database` gives.
4. Start the server with the **same master key** as when the backup was made.

Provider credentials in the backup may have changed since: an account whose
password or Google authorization is no longer valid shows as needing sign-in;
reconnect it or edit its credentials on the Calendars page. Synchronization
then catches up with the providers.

Restoring a copy taken before an upgrade is also how a release that changed the
database is rolled back; see [upgrading](installation.md#upgrading).

## Retention

Chronicle deletes old proposals, webhook deliveries, published events and the
MCP request log by itself, according to **Settings → Retention**. The settings
and their defaults are described in [configuration](configuration.md#retention),
and the rules the retention job applies in
[architecture](architecture.md#background-jobs).
