# Login history, name history and IP bans

Manual moderation tools for people who come back with a new account after a
freeze. Nothing here acts automatically: the server records a trace, and a
moderator decides what to do with it in the admin panel.

Code: `internal/app/evasion` (service), `internal/store/postgres/evasion.go`,
migration `20261230100000_login_history_ip_bans`, admin API `/v1/evasion/*`
(`internal/adminapi/evasion.go`), admin panel page "IP bans", the
"Linked & history" tab of an account and the "Name history" of a channel.

## What is stored (personal data)

| Table | Contents | Kept for |
|---|---|---|
| `login_history` | user id, session key id, IP, /24 (IPv4) or /48 (IPv6) subnet, event (signup / login / ip_change / backfill), device model, platform, OS version, app version, api_id, API layer, client language, first and last seen | `TELESRV_LOGIN_HISTORY_RETENTION` (default 90 days) after the row was last seen |
| `profile_history` | old and new first name, last name, username of users; title and username of channels/groups; time of change (written by database triggers) | the same retention; the latest change of each field is always kept |
| `ip_bans` | manual IP/subnet bans with reason, actor and expiry | until deleted by an operator |

History of **frozen accounts is kept while the freeze row says frozen** (it
is the evidence a moderator compares against). An account deleted by its
owner without a freeze gets the normal retention.

Access: admin-only. The data is shown only in the admin panel (accounts.read,
channels.read and moderation.review permissions) and the local admin API
(127.0.0.1). It is never sent to clients, other users or third parties.
Session key ids are shown as a short hash, never in full.

On first start the migration copies the current sessions' IPs and devices
(`authorizations`) into `login_history` as `backfill`, and the current names
into `profile_history`.

Settings: `TELESRV_LOGIN_HISTORY_ENABLE` (default true) and
`TELESRV_LOGIN_HISTORY_RETENTION` (24h..87600h, default 2160h).

## Linked accounts (a hint, computed on request)

When a moderator opens the "Linked & history" tab of an account (or presses
Rescan), the server compares that account with every account that shares a
signal with it and shows a score with the reasons. Nothing is stored and
nothing happens to either account. Each signal adds to the score (capped at
100):

| Signal | Weight |
|---|---|
| the very same email (Gmail dots and `+tags` ignored) | 60 |
| one session key signed in to both accounts | 60 |
| both active in one client at the same moment (multi-account client) | 40 |
| same IP | 35 |
| same mailbox name at another domain | 35 |
| same device model on the same IP | 30 |
| mailbox names equal once digits/dots are dropped | 25 |
| usernames equal once digits/underscores are dropped | 20 |
| same device model + OS version | 15 |
| mailbox names share 6+ letters | 15 |
| same /24 or /48 subnet (only without a common IP) | 10 |
| usernames share 5+ letters | 10 |

No single signal is proof. Addresses that say nothing about a person are
ignored: private, loopback and CGNAT ranges, `TELESRV_EVASION_IGNORE_NETWORKS`,
and any IP used by more than `TELESRV_EVASION_SHARED_IP_MAX_ACCOUNTS` (20)
accounts in 30 days (subnets: 5x that).

## Manual actions

All of them are admin commands with a reason, a dry run and an audit row.

- **IP bans** (page "IP bans", moderation.review): ban an IP or a subnet
  until a chosen time, no wider than /16 (IPv4) or /32 (IPv6). A ban refuses
  new sign-ups and log-ins from that network with `PHONE_NUMBER_BANNED`;
  existing sessions keep working. A ban can be lifted early.
- **Freeze network** (account page, accounts.manage): freeze the selected
  linked accounts until a date, optionally revoke their sessions and delete
  the channels and bots they own. Every per-account step is its own audited
  command. At most 50 accounts at once.

## Real client IP behind proxies

Both are off by default; a client connecting directly can never forge its
address because only the listed proxy addresses are trusted.

- **TCP (MTProto port):** `TELESRV_PROXY_PROTOCOL_TRUSTED_NETWORKS` lists
  the TCP forwarders allowed to send a PROXY protocol v1/v2 header. Example
  for a forwarder at 152.89.254.50 running haproxy:

  ```
  # haproxy.cfg on the forwarder
  frontend mtproto
      bind :443
      mode tcp
      default_backend owpengram
  backend owpengram
      mode tcp
      server s1 <server-ip>:443 send-proxy-v2
  ```

  or nginx `stream { server { listen 443; proxy_pass <server-ip>:443;
  proxy_protocol on; } }`. Then on the server:
  `TELESRV_PROXY_PROTOCOL_TRUSTED_NETWORKS=152.89.254.50`. Enable the
  forwarder side and the server side together: a forwarder that sends the
  header to a server that does not expect it breaks those connections.
  Connections from the trusted address without a header are still served.
  Until then, add the forwarder to `TELESRV_EVASION_IGNORE_NETWORKS` so its
  address is not used as a signal.

- **WebSocket (web client behind NPM/nginx):**
  `TELESRV_WEBSOCKET_TRUSTED_PROXIES` lists the reverse proxies whose
  `X-Forwarded-For` / `X-Real-IP` is believed (e.g. the docker network of
  NPM, `172.16.0.0/12`). The rightmost address not in the list is taken.
