# Ban evasion protection

A frozen user can register a new account in minutes. This feature keeps a
login trace of every account, links new accounts to frozen ones, and gives
moderators tools to act on a whole network of accounts at once.

Code: `internal/app/evasion` (engine), `internal/store/postgres/evasion.go`,
migration `20261230100000_ban_evasion`, admin API `/v1/evasion/*`
(`internal/adminapi/evasion.go`), admin panel page "Ban evasion" and the
"Linked & history" tab of an account.

## What is stored (personal data)

| Table | Contents | Kept for |
|---|---|---|
| `login_history` | user id, session key id, IP, /24 (IPv4) or /48 (IPv6) subnet, event (signup / login / ip_change / backfill), device model, platform, OS version, app version, api_id, API layer, client language, first and last seen | `TELESRV_LOGIN_HISTORY_RETENTION` (default 90 days) after the row was last seen |
| `profile_history` | old and new first name, last name, username of users; title and username of channels/groups; time of change | the same retention; the latest change of each field is always kept |
| `account_links` | pairs of accounts that look like one person, score, reasons, action taken, moderator review | until deleted by an operator |
| `evasion_restrictions` | accounts in restricted mode, why, who cleared it | until deleted by an operator |
| `ip_bans` | manual IP/subnet bans with expiry | until deleted by an operator |
| `member_add_events` | how many people an account added to a group/channel and when | 48 hours |

History of **frozen accounts and accounts in restricted mode is kept
indefinitely** (they are the evidence the linking compares against). An
account deleted by its owner without a freeze gets the normal retention.

Access: admin-only. The data is shown only in the admin panel (accounts.read
/ moderation.review permissions) and the local admin API (127.0.0.1). It is
never sent to clients, other users or third parties. Session key ids are
shown as a short hash, never in full.

On first start the migration copies the current sessions' IPs and devices
(`authorizations`) into `login_history` as `backfill`, and the current names
into `profile_history`.

## How linking works

On every sign-up and log-in (asynchronously, never slowing the login) the
account is compared with frozen accounts that share a signal with it. Each
signal adds to a score (capped at 100):

| Signal | Weight |
|---|---|
| the very same email (Gmail dots and `+tags` ignored) | 60 |
| one session key signed in to both accounts | 60 |
| both active in one client at the same moment (multi-account client) | 40 |
| same IP | 35 |
| same device model on the same IP | 30 |
| same mailbox name at another domain | 35 |
| mailbox names equal once digits/dots are dropped | 25 |
| usernames equal once digits/underscores are dropped | 20 |
| same device model + OS version | 15 |
| mailbox names share 6+ letters | 15 |
| same /24 or /48 subnet (only without a common IP) | 10 |
| usernames share 5+ letters | 10 |

Addresses that say nothing about a person are ignored: private, loopback and
CGNAT ranges, `TELESRV_EVASION_IGNORE_NETWORKS`, and any IP used by more
than `TELESRV_EVASION_SHARED_IP_MAX_ACCOUNTS` accounts in 30 days (subnets:
5x that). There are no hard IP bans by default.

Actions (thresholds in `.env`, 0 turns one off):

- `TELESRV_EVASION_FLAG_SCORE` (30): the link is stored and shown in the
  admin panel ("Ban evasion" -> Flags, and on both accounts).
- `TELESRV_EVASION_RESTRICT_SCORE` (50): restricted mode until a moderator
  clears it: no creating channels, groups or bots (`USER_RESTRICTED`), no
  adding people to groups/channels and private messages only to contacts,
  bots and system accounts (`PEER_FLOOD`). A cleared restriction is never
  re-applied automatically for the same link.
- `TELESRV_EVASION_FREEZE_SCORE` (0 = off): automatic freeze with reason
  "ban evasion: linked to <id>", until the original freeze ends, audit-logged
  as actor `ban-evasion`. Only once per pair of accounts (an admin lift
  sticks) and never for a link a moderator dismissed. Recommended: turn on
  (e.g. 85) only after reviewing the flags for a while.

Moderators can also: open any account's live scan (every account, frozen or
not, that shares a signal), confirm or dismiss links, clear restrictions,
"Freeze network" (freeze the selected linked accounts, revoke their
sessions, delete the channels and bots they own; dry run first), add IP or
subnet bans with an expiry (no wider than /16 IPv4 or /32 IPv6; they refuse
new sign-ups and log-ins, existing sessions keep working), and see report
cases grouped when their targets are linked.

## Limits

- `TELESRV_SIGNUP_LIMIT_PER_IP_PER_DAY` (10) and
  `TELESRV_SIGNUP_LIMIT_PER_SUBNET_PER_DAY` (30): new accounts per 24 hours;
  over the limit sign-up gets `FLOOD_WAIT_3600`. Shared, private and
  ignored addresses are not limited.
- `TELESRV_MEMBER_ADD_LIMIT_PER_DAY` (50): people one account may add to
  groups/channels per 24 hours, counting only people who do not have the
  adder in their contacts (`PEER_FLOOD` over the limit).

## Doxxing threats

Messages (private, groups, channels, captions, edits) are matched against
doxxing-threat patterns in Russian, Ukrainian and English ("задокшу",
"пробью", "солью данные", "знаю где ты живешь", "I will dox you", ...). A
match files an automatic moderation report against the sender (at most one
per user per 24 hours) naming the matched pattern. It never blocks the
message and never bans anyone.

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
