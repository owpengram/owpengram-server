# Backup and restore

`owpengram-ctl` can back up an installation, check a backup, and put it back
on the same machine or a new one. It needs no Docker and no PostgreSQL client
tools when you use the built-in PostgreSQL.

```sh
owpengram-ctl backup [--out DIR] [--no-media]
owpengram-ctl verify BUNDLE
owpengram-ctl restore BUNDLE [--force]
```

Run them from the install folder, or pass `-root PATH` before the command,
as with every other `owpengram-ctl` command.

## What a backup contains

A backup is a plain folder, `owpengram-backup-<UTC time>/`, created under
`backups/` by default:

| File              | Contents |
|-------------------|----------|
| `MANIFEST.json`   | When the backup was made, by which release, the database mode and schema version, and the file counts, sizes and SHA-256 of every part |
| `SHA256SUMS`      | Checksums in `sha256sum` format, so `sha256sum -c SHA256SUMS` works too |
| `postgres.tar.gz` | Built-in PostgreSQL: a copy of its data folder (`data/postgres/data`) |
| `postgres.sql.gz` | External PostgreSQL, instead of the above: a `pg_dump` in plain SQL |
| `media.tar`       | Local media (`data/blobs`). Left out with `--no-media` and when media is in S3 |
| `data.tar.gz`     | The rest of `data/`: language packs, sticker and GIF seeds, and so on |
| `config.tar.gz`   | `.env` and the server's keys (RSA key, identity keys, Telegram-login keys) |

Caches and temporary files are not included: the PostgreSQL binaries, their
download cache, map tiles, and unfinished uploads.

> **The backup holds secrets.** `.env` has passwords and API keys,
> `config.tar.gz` has the server's private keys, and the database holds every
> message. Files are written readable by the owner only (0600, folder 0700).
> Encrypt the folder before it leaves the machine, for example
> `tar -c owpengram-backup-… | age -r … > backup.tar.age`, and never publish it.

## Downtime

**With the built-in PostgreSQL, the server is offline while the database is
copied.** The built-in PostgreSQL ships without `pg_dump`, so the backup
copies its data folder while it is stopped. That copy is always consistent,
but the backup has to stop it first:

1. The backup asks the running `owpengram-ctl` to pause. It stops
   `owpengram-server` and the built-in PostgreSQL. The supervisor itself and
   the admin panel keep running.
2. The database folder is copied and compressed.
3. The pause is released at once, and `owpengram-ctl` starts PostgreSQL and
   the server again. Clients reconnect on their own.

The offline time is about how long it takes to read and gzip the database
folder. `backup` prints it, and `MANIFEST.json` records it as
`db_offline_seconds`. Media and the rest of `data/` are copied **after** the
server is back up, while it runs. Every file the database refers to is
therefore already on disk. A file uploaded during the media copy may or may
not be included.

The pause works under pm2 and systemd too: the supervisor is never stopped,
so the process manager has nothing to restart. If the backup process dies
mid-copy, the supervisor notices that the pause's owner is gone and starts
everything again.

An `owpengram-ctl` started from a release older than this feature cannot
pause. The backup then fails after two minutes with a message saying so.
Restart `owpengram-ctl` once on the new release.

If `owpengram-ctl` is not running at all, the backup copies the database
folder directly. It refuses if PostgreSQL still seems to be running there
(`postmaster.pid` exists).

**With an external PostgreSQL there is no downtime.** The backup runs
`pg_dump` from `PATH` with `--clean --if-exists --no-owner --no-privileges`.
Install the PostgreSQL client tools, of the server's major version or newer.
Without them the backup stops with an error and writes nothing.

## Verify

```sh
owpengram-ctl verify backups/owpengram-backup-20261208-153000
```

`verify` checks four things:

- It hashes every file again against `SHA256SUMS`.
- It reads every archive to the end, through gzip and tar.
- It compares file and byte counts with `MANIFEST.json`.
- It checks that the database part really is a PostgreSQL data folder, or a
  complete `pg_dump`.

It lists every missing, corrupt or inconsistent part and exits non-zero if
there is one. Run it after copying a backup to another disk or host.

## Restore

```sh
owpengram-ctl stop                 # and stop pm2/systemd from restarting it
owpengram-ctl restore backups/owpengram-backup-20261208-153000
owpengram-ctl                      # or start your pm2/systemd unit again
```

- `owpengram-ctl`, the server and the admin panel **must be stopped**. Restore
  refuses otherwise. Under pm2 or systemd, stop the unit, not just the
  process.
- The bundle is verified first. A damaged bundle is never restored.
- Every check runs before anything is written. A refused restore changes
  nothing.
- Paths are taken from the `.env` inside the backup: that is the
  configuration the server runs with afterwards.
- **Without `--force`, only an empty install is restored.** Any of the
  following stops the restore, and every item is listed:
  - a non-empty database folder;
  - a non-empty media folder;
  - an existing `.env` or key file that differs from the backup.

  Files identical to the backup do not count.
- **With `--force`, nothing is deleted.** Whatever would be replaced is
  renamed to `<name>.pre-restore-<time>`:
  - the database folder becomes `data/postgres/data.pre-restore-…`;
  - the media folder becomes `data/blobs.pre-restore-…`;
  - `.env` becomes `.env.pre-restore-…`;
  - single files in `data/` are renamed the same way.

  Delete these yourself once the restored server works.
- An external PostgreSQL is restored with `psql` from `PATH`, in one
  transaction. A database that already has tables needs `--force`. The dump
  then drops and recreates its own objects, and those **cannot** be moved
  aside, so back that database up first, or restore into a new empty
  database.
- The server applies any newer migrations when it starts. A backup from a
  newer release than the one installed is flagged: install that release or a
  newer one.

To move to a new machine, install the same or a newer release there, copy
the bundle over, and run `restore`. Paths in `.env` are relative to the
install folder by default, so they carry over. Key files configured with
absolute paths are restored to those same paths.

## Limits

- Media in S3 or MinIO is **not** backed up. Use the storage provider's own
  tools, such as bucket versioning, replication, or `mc mirror`. The backup
  notes this in `MANIFEST.json`.
- An external PostgreSQL needs `pg_dump` for backup and `psql` for restore.
- Seed folders moved outside `data/` with `TELESRV_*_SEED_DIR` are not
  included. They come with every release.
- Symlinks and special files are skipped and counted in the manifest. That
  includes tablespaces outside the data folder, which the built-in
  PostgreSQL never creates.
- Backups are not encrypted, rotated or uploaded anywhere by the tool.
  Schedule `owpengram-ctl backup` with cron or Task Scheduler, and delete
  old bundles yourself.
