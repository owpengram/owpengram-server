# OwpenGram server -- prebuilt release

Downloaded, not `git clone`d -- this archive already has everything the
server needs to run.

## Quick start

**Linux and macOS:**

```bash
./start.sh
```

**Windows:** double-click `start.bat`, or from a terminal:

```bat
start.bat
```

**macOS only -- first launch.** The binaries are not signed or notarized, so
Gatekeeper blocks them when the archive came from a browser. Remove the
quarantine flag once, then start as usual:

```bash
xattr -dr com.apple.quarantine .
./start.sh
```

The program stays in the foreground and runs the server and its admin panel
until you stop it (Ctrl+C, or closing the window). The first run creates
`.env` (generating admin credentials) and prints the admin panel URL and
password -- open that URL: the admin panel walks you through the rest. The
first thing it asks is where to keep data:

- **Database** -- the built-in PostgreSQL (the default; nothing to install,
  it runs and stops with the server) or your own PostgreSQL, given as a
  connection string.
- **Media** -- local disk (a folder) or S3-compatible storage (AWS S3,
  MinIO, ...).

**Windows only -- built-in PostgreSQL.** The built-in PostgreSQL is a native
MSVC build, so Windows needs the **Microsoft Visual C++ Redistributable
(2015-2022, x64)**: install `vc_redist.x64.exe` from
https://aka.ms/vs/17/release/vc_redist.x64.exe . Without it the PostgreSQL
start fails with `exit status 0xc0000135` (a missing DLL). Only the
built-in/local PostgreSQL needs this; your own PostgreSQL, or Linux/macOS,
needs nothing extra.

Everything is checked before it is saved, then the server starts. After that
come the server's name, network address, bot API and your own admin account.

Everything else -- changing those choices later, restarting the server,
updating -- is done in the admin panel too. The server stops when this
program does.

From another terminal these also work:

```
./start.sh status     (or: start.bat status)
./start.sh stop
./start.sh restart
./start.sh logs
```

## What's in here

```
bin/                       owpengram-server, owpengram-admin-panel
owpengram-ctl(.exe)        process control CLI -- start.sh/.bat just wraps it
start.sh / start.bat       the launcher you actually run
.env.example               config template (owpengram-ctl copies from this)
data/langpack/              language pack strings shipped with every install
data/system-pack/           system pack: animated emoji, dice, reactions,
                            message effects (imported at every start)
data/premium-promo/         the Premium screen's promo videos
data/pgcache/                pre-bundled built-in PostgreSQL binaries (its first
                            start needs no network access)
deploy/docker-compose.yml  optional: PostgreSQL + MinIO in Docker, for anyone
                            who would rather run those themselves (see below)
```

## Updating

The admin panel shows **Update available** in the sidebar when a newer
release is published (it asks GitHub once a day; set `TELESRV_UPDATE_CHECK=false`
in `.env` to switch that off). Press **Update** there, or run
`owpengram-ctl update`: the server downloads the release archive for your
platform from GitHub, checks it against the SHA-256 digest GitHub publishes
for it, and replaces only what a release ships -- `bin/`, `owpengram-ctl`,
`.env.example`, `README.md`, the start scripts, `deploy/docker-compose.yml`,
`data/langpack`, `data/system-pack`, `data/premium-promo` and `data/pgcache`. Your `.env`, the
database and uploaded media are never touched. The server and the admin
panel then restart on the new version; database migrations run on their own
at start. The new `owpengram-ctl` itself is used the next time you start it.

To update by hand instead: stop the server, download the archive for your
platform from the release page, and replace `owpengram-ctl` and the `bin/`
folder in your existing install.

Keep a copy of `data/` before updating.

## Using your own PostgreSQL / S3 (Docker, for example)

The server never starts Docker. If you want PostgreSQL or MinIO in
containers, start them yourself (`deploy/docker-compose.yml` is an example:
`docker compose -f deploy/docker-compose.yml up -d`) and, in the admin
panel's setup, choose "My own PostgreSQL" / S3 and enter their addresses.
They must be running before the server is.

## Full documentation

https://github.com/owpengram/owpengram-server
