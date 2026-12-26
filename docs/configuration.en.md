# telesrv configuration reference

This document describes every setting loaded by `internal/config`. Defaults and validation behavior in `internal/config/config.go` are authoritative. All settings require a process restart; telesrv does not hot-reload configuration.

## 1. Loading, syntax, and precedence

- `TELESRV_CONFIG` is a **process environment variable** selecting the env-style configuration file. Default: `.env` in the process working directory. An explicit empty value disables file loading. Setting it inside the file has no effect because the file has already been selected.
- Precedence is: non-empty process environment value → non-empty file value → code default. The nullable listener settings (`TELESRV_DEBUG_ADDR`, `TELESRV_BOT_API_ADDR`, `TELESRV_ADMIN_API_ADDR`, and `TELESRV_PUBLIC_LINK_WEB_ADDR`) additionally allow an explicitly empty process value to disable a non-empty file value.
- The file accepts blank lines, full-line `#` comments, optional `export `, and `KEY=VALUE`. Single- and double-quoted values are supported. Inline comments are not stripped.
- File keys must start with `TELESRV_` and contain only uppercase ASCII letters, digits, and underscores. Unknown `TELESRV_*` keys are syntactically accepted but ignored by the current binary.
- Booleans accept `1/true/TRUE/True/yes/on` and `0/false/FALSE/False/no/off`. Lists are comma-separated. Durations use Go duration syntax such as `200ms`, `30s`, `5m`, or `168h`.
- Invalid integer, float, boolean, or duration text falls back to the code default. URL, app-scheme, app-name, and login-email dependency validation fails startup instead.
- Never commit real passwords, tokens, private DSNs, or TURN secrets. Prefer a secret manager or protected service environment in production.

## 2. MTProto listener, transport, and resource budgets

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_LISTEN` | string / `0.0.0.0:2398` | MTProto TCP listen address. Must match the address/port reachable by patched clients. |
| `TELESRV_ADVERTISE_IP` | string / `127.0.0.1` | Client-reachable server IP used by media/call fallbacks. The current static Desktop DC patch does not derive its MTProto endpoint from this value. |
| `TELESRV_RSA_KEY` | path / `data/server_rsa.pem` | MTProto RSA private key. Generated when missing. Treat the file as a secret and keep it stable across restarts. |
| `TELESRV_DC` | int / `2` | Canonical server DC ID used in server-originated configuration and media/DC metadata. It does not partition key-exchange state on the current single backend. |
| `TELESRV_DEFAULT_COUNTRY_CODE` | ISO alpha-2 / `CN` | Country returned by `help.getNearestDc` for login-page preselection. Clients map `CN` to calling code `+86`, `US` to `+1`, and so on. Input is trimmed, uppercased, and validated as a country or autonomous area; malformed or unknown values fail startup. |
| `TELESRV_STRICT_DC_CHECK` | bool / `false` | Default `false` accepts every wire int32 DC label for permanent and temporary key exchange. `true` requires permanent `dc_id == TELESRV_DC` and temporary `abs(dc_id) == TELESRV_DC`; it is only a diagnostic and does not provide multi-DC isolation. |
| `TELESRV_WEBSOCKET_ENABLE` | bool / `true` | Enables MTProto-over-WebSocket demultiplexing on the MTProto listener. |
| `TELESRV_WEBSOCKET_ALLOWED_ORIGINS` | list / `http://localhost:1234,http://127.0.0.1:1234` | Browser WebSocket origin allow-list. `*` is for temporary debugging only. |
| `TELESRV_MTPROTO_MAX_CONNECTIONS` | int / `200000` | Global physical connection admission limit. Negative disables this gate. |
| `TELESRV_MTPROTO_MAX_CONNECTIONS_PER_IP` | int / `4096` | Per-source-IP physical connection limit. Negative disables this gate. |
| `TELESRV_MTPROTO_MAX_CONCURRENT_HANDSHAKES` | int / `256` | Concurrent expensive RSA/DH handshakes. Negative disables this gate. |
| `TELESRV_MTPROTO_RPC_MAX_INFLIGHT` | int / `32` | Per-connection concurrent RPC budget; non-positive values are normalized by the edge to its safe default. |
| `TELESRV_MTPROTO_RPC_QUEUE_SIZE` | int / `64` | Per-connection queued RPC budget; non-positive values use the edge default. |
| `TELESRV_MTPROTO_RPC_TIMEOUT` | duration / `30s` | End-to-end handler timeout for scheduled RPC work. |
| `TELESRV_MTPROTO_RPC_GLOBAL_WORKERS` | int / `256` | Shared fair-scheduler worker count. |
| `TELESRV_MTPROTO_RPC_GLOBAL_MAX_TASKS` | int / `8192` | Process-wide scheduled/in-flight RPC task cap. |
| `TELESRV_MTPROTO_RPC_GLOBAL_MAX_BYTES` | int64 charge bytes / `536870912` | Process-wide reserved/queued/in-flight RPC memory charge. Exact admission reserves a conservative typed-materialization charge from wire size and grows it atomically before a nested-gzip-expanded graph is decoded; grow failure rejects the complete candidate batch. This is not an equal amount of concurrently receivable wire bytes. |
| `TELESRV_MTPROTO_RPC_EXECUTION_MAX_ENTRIES` | int / `262144` | Global cap for pending owners and compact unacknowledged execution receipts. Receipts retain request identity, execution outcome, and Layer admission metadata only—never TL bodies. `msgs_ack` removes them immediately; 331 seconds is only the no-ACK safety horizon. |
| `TELESRV_MTPROTO_RPC_EXECUTION_AUTH_MAX_ENTRIES` | int / `32768` | Per-raw-auth owner/receipt cap; limits satisfy `global >= auth >= session`. |
| `TELESRV_MTPROTO_RPC_EXECUTION_SESSION_MAX_ENTRIES` | int / `16384` | Per `raw auth key + session_id` owner/receipt cap. |
| `TELESRV_MTPROTO_RPC_EXECUTION_PENDING_PER_AUTH` | int / `2048` | Additional active-owner cap per raw auth key; no greater than global pending tasks or auth entries. |
| `TELESRV_MTPROTO_INBOUND_FRAME_GLOBAL_MAX_BYTES` | int64 bytes / `536870912` | Process-wide reservation for transport wire bytes, maximum decrypted plaintext, and every live outer/nested gzip expansion, acquired before the corresponding payload allocation. |
| `TELESRV_MTPROTO_OUTBOUND_QUEUE_SIZE` | int / `128` | Per-connection normal outbound mailbox capacity. |
| `TELESRV_MTPROTO_OUTBOUND_CONTROL_QUEUE_SIZE` | int / `32` | Per-connection control-message mailbox capacity. |
| `TELESRV_MTPROTO_OUTBOUND_TRACKED_GLOBAL_MAX_BYTES` | int64 bytes / `536870912` | Sole global budget for unacknowledged logical-session bodies. Reconnects reuse the same `msg_id/seq_no/body`; ACK, destroy, or six minutes offline releases it, with no second RPC cache/spool copy. |
| `TELESRV_MTPROTO_OUTBOUND_WRITE_GLOBAL_MAX_BYTES` | int64 bytes / `536870912` | Global budget for concurrent encrypted wire/codec/obfuscation scratch. |

Nested gzip admission adds no environment setting. Code-enforced ceilings are
10 MiB of output per `gzip_packed` envelope and 32 MiB of cumulative expansion
work per transport frame across outer, nested, sibling, failed, and
authoritative-profile re-decode attempts. Releasing a live expanded buffer
returns process memory but does not refund that frame's CPU/work counter.
Retained typed graphs remain charged to the RPC scheduler budget above.

## 3. HTTP endpoints, public links, and administration

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_DEBUG_ADDR` | nullable address / `127.0.0.1:6060` | pprof/debug listener. Empty disables it. Keep loopback-only; use an SSH tunnel for production profiling. |
| `TELESRV_BOT_API_ADDR` | nullable address / empty | Minimal HTTP Bot API listener. Empty disables it. It shares MTProto app/store facts. `setWebhook` accepts any valid `http://` or `https://` host/IP and port in `1..65535`. |
| `TELESRV_ADMIN_API_ADDR` | nullable address / empty | In-process Admin write API listener. Empty disables it; production should bind loopback. |
| `TELESRV_ADMIN_API_TOKEN` | secret string / empty | Admin API bearer token. Required when the Admin API is enabled and must match the Admin UI token configuration. |
| `TELESRV_ADMIN_UI_ADDR` | address / `127.0.0.1:2600` | Standalone `cmd/telesrv-admin` listen address. |
| `TELESRV_ADMIN_UI_PASSWORD` | secret string / empty | Admin UI login password. Configure this or `TELESRV_ADMIN_UI_TOKEN`. |
| `TELESRV_ADMIN_UI_TOKEN` | secret string / empty | Alternative Admin UI login credential. Admin write calls still use the separate `TELESRV_ADMIN_API_TOKEN`. |
| `TELESRV_ADMIN_SESSION_KEY` | secret string / empty | Encrypts/signs Admin UI session cookies. Production should use at least 32 random bytes; changing it invalidates sessions. |
| `TELESRV_ADMIN_UI_PERMISSIONS` | comma-separated list / `*` | Permissions granted to an Admin UI session authenticated with `TELESRV_ADMIN_UI_PASSWORD` / `_TOKEN`. `*` grants every permission and is the default, so enabling RBAC never locks an operator out of a panel that worked before. Names use letters, digits and `._:-`, at most 64 characters, and may end in `namespace.*` to grant a whole namespace. An empty list or an unparsable name fails startup. |
| `TELESRV_UPDATE_CHECK` | boolean / `true` | Lets the admin panel ask GitHub once a day for the public `releases/latest` of `owpengram/owpengram-server` and show an "Update available" link in the sidebar when it is newer than this build (the build's own release comes from `internal/version`, or `-X telesrv/internal/version.Release=ON` in release builds). One anonymous request, nothing about this server is sent, nothing is downloaded or installed. `false` means the panel never contacts GitHub. |
| `TELESRV_ADMIN_SCOPED_TOKENS` | `name:token:perm1,perm2` entries separated by `;` / empty | Additional Admin API bearer tokens carrying a bounded permission set each, so an integration gets exactly the rights it needs instead of the unrestricted `TELESRV_ADMIN_API_TOKEN`. A token may contain neither `:` nor whitespace, every entry must list at least one permission, names and tokens must be unique, and reusing `TELESRV_ADMIN_API_TOKEN` as a scoped token is refused because it would silently widen it to every permission. Any malformed entry fails startup rather than silently granting or dropping rights. |
| `TELESRV_PUBLIC_BASE_URL` | HTTP(S) URL / `https://telesrv.net` | Client-visible canonical public-link root. Paths are allowed; credentials, query, and fragment are rejected. Local example: `http://127.0.0.1:2401`. |
| `TELESRV_PUBLIC_SITE_URL` | HTTP(S) URL / empty (`https://telegram.org`) | The server's website. The language packs point Telegram's website links (`telegram.org/tos/stars`, `/privacy`, `/faq`, `/blog/...`, `/dl`, and the bare host `telegram.org`) at it, while `t.me` links go to `TELESRV_PUBLIC_BASE_URL` (a page under that root is read by clients as a username). Empty keeps Telegram's own pages, including their subdomains (`ads.telegram.org`); a configured site replaces every `*.telegram.org` link except the developer docs and the translation platform. Same URL validation as `TELESRV_PUBLIC_BASE_URL`. Exception: `telegram.org/tos`, `/tos/stars` and `/tos/premium` go to this server's own terms pages whenever it serves them (see `TELESRV_TERMS_CONTACT`), whatever this setting is. Filled into the packs at startup; changing it re-seeds them once. |
| `TELESRV_TERMS_CONTACT` | text / empty | Contact line of this server's own terms pages, served by the public link Web listener at `<TELESRV_PUBLIC_BASE_URL>/tos` (general), `/tos/stars` and `/tos/premium`: an email address (shown as a mailto link), an http(s) URL, an `@username` (linked under `TELESRV_PUBLIC_BASE_URL`) or free text. Empty shows a placeholder. The built-in English text is a **draft** for the operator's legal review; replace any page with an HTML fragment (the page body; the title and navigation stay) in `<TELESRV_IDENTITY_DIR>/terms/tos.html`, `stars.html` or `premium.html`, read on every request. The app config carries the page URLs as `tos_url`, `stars_tos_url` and `premium_tos_url`, the language packs' `telegram.org/tos`, `/tos/stars` and `/tos/premium` links point at them, and so do the Stars payment forms' `terms_url` and @premiumbot. Only when the public link Web listener is on and `TELESRV_PUBLIC_BASE_URL` is not the code default. |
| `TELESRV_PUBLIC_APP_SCHEME` | URL scheme / `telesrv` | Automatic app-open scheme on landing pages. Must match patched client registration. `tg`, `http`, and `https` are rejected. |
| `TELESRV_PUBLIC_APP_LINK_BASE` | nullable custom URL base / empty | Optional host-based root for multi-server clients, for example `owpg://example.com`. When set, links use `owpg://example.com/oauth`, `owpg://example.com/<username>`, and equivalent route paths. Only exact `<custom-scheme>://<host>` values are accepted; ports, paths, queries, and fragments are rejected. `TELESRV_PUBLIC_APP_SCHEME` remains an accepted legacy input. |
| `TELESRV_PUBLIC_WEB_BASE_URL` | HTTP(S) URL / `https://weba.telesrv.net` | Web-client root used by public username pages. Same URL validation as `TELESRV_PUBLIC_BASE_URL`. The language packs also send users here instead of Telegram's web client (`web.telegram.org`, e.g. "Open OwpenGram on your computer or web.example.com to get a QR code"), unless the value is the built-in default; filled at startup like `TELESRV_PUBLIC_SITE_URL`. |
| `TELESRV_PUBLIC_APP_NAME` | string / `telesrv` | Public landing-page product name; trimmed, non-empty, no control characters, maximum 64 Unicode characters. |
| `TELESRV_PUBLIC_LINK_WEB_ADDR` | nullable address / empty | Username/avatar/sticker/emoji/chatlist/collectible-gift landing pages plus the hash-only moderation appeal form. Empty disables it. Production should bind loopback behind exact nginx routes. Moderation `freeze_account` actions fail closed when this listener is disabled because telesrv cannot issue a reachable appeal URL. `.env.example` enables `127.0.0.1:2401` for development. |
| `TELESRV_TELEGRAM_LOGIN_ENABLE` | bool / `false` | Mount the self-hosted Telegram Login/OIDC provider on `TELESRV_PUBLIC_LINK_WEB_ADDR`. Enabling it requires that listener and all key files below. |
| `TELESRV_TELEGRAM_LOGIN_ISSUER` | absolute origin URL / `TELESRV_PUBLIC_BASE_URL` | Exact public issuer used in discovery and tokens. HTTPS is required by default; paths, credentials, query, and fragment are rejected. The next setting permits any HTTP host/IP. |
| `TELESRV_TELEGRAM_LOGIN_ALLOW_HTTP` | bool / `false` | When enabled, permits any valid HTTP issuer, BotFather Web origin, redirect URI, and native HTTP callback, without loopback, subnet, or port restrictions. When disabled, those Web URLs still require HTTPS. |
| `TELESRV_TELEGRAM_LOGIN_SIGNING_KEYS_FILE` | path / `data/telegram-login/signing-keys.json` | JOSE private-key ring generated by `cmd/telegramloginkeygen`; active plus retiring public keys are published through JWKS. |
| `TELESRV_TELEGRAM_LOGIN_CODE_KEYS_FILE` | path / `data/telegram-login/code-keys.json` | AES-256-GCM envelope-key ring for recoverable, one-time authorization codes. |
| `TELESRV_TELEGRAM_LOGIN_SECRET_PEPPER_FILE` | path / `data/telegram-login/client-secret-pepper` | Deployment pepper for HMAC-SHA-256 client-secret hashes. The file must contain a base64 encoding of exactly 32 random bytes. |
| `TELESRV_TELEGRAM_LOGIN_REQUEST_TTL` | duration / `5m` | Pending authorization lifetime; bounded to `1m..15m`. |
| `TELESRV_TELEGRAM_LOGIN_CODE_TTL` | duration / `2m` | One-time code lifetime; bounded to `30s..10m`. |
| `TELESRV_TELEGRAM_LOGIN_ID_TOKEN_TTL` | duration / `1h` | Signed ID-token lifetime; bounded to `1m..24h`. Retiring signing keys must cover this window. |
| `TELESRV_TELEGRAM_LOGIN_TRUSTED_PROXY_CIDRS` | comma-separated CIDRs / empty | Only requests whose direct peer is in this list may supply `Forwarded`/`X-Forwarded-*` client metadata. The documented nginx deployment uses `127.0.0.1/32,::1/128`. |
| `TELESRV_TELEGRAM_LOGIN_RETENTION` | duration / `168h` | Retention after terminal request/code/revocation state; bounded to `1h..90d`. |
| `TELESRV_TELEGRAM_LOGIN_SWEEP_INTERVAL` | duration / `5m` | Retention worker interval; bounded to `10s..1h`. |
| `TELESRV_TELEGRAM_LOGIN_SWEEP_BATCH` | int / `500` | Maximum rows per retention pass; bounded to `1..1000`. |

### 3.1 Bot API webhook troubleshooting

Start by separating the three addresses below. Never use the webhook receiver domain as the Bot
API endpoint unless an explicit reverse-proxy route maps that domain to telesrv:

| Name | Setting/source | Direction and purpose |
|---|---|---|
| Bot API listener | telesrv `TELESRV_BOT_API_ADDR` | The telesrv bind address; empty disables the gateway. `0.0.0.0` is valid only for binding and is not a client request target. |
| Bot API base URL | the bot application's `TELEGRAM_API_URL` or equivalent | A client-reachable address for telesrv, for example `http://172.17.0.1:8088`. Method URLs are `<base>/bot<TOKEN>/<method>` and file URLs are `<base>/file/bot<TOKEN>/<file_path>`. |
| Webhook receiver URL | the bot application's `WEBHOOK_URL + WEBHOOK_PATH`, registered by `setWebhook` | The target to which telesrv actively POSTs updates, for example `https://bot.example.com/webhook`. It is not the Bot API base URL. |

The network direction is different too: polling is `bot application -> telesrv Bot API`, while
webhook delivery is `telesrv -> bot application webhook receiver`. Working polling proves only the
first path. It does not prove webhook DNS, outbound TCP, TLS, reverse proxy, or Docker hairpin
connectivity.

#### 1. Query the authoritative webhook state from the Bot API

Run this inside the bot application container with its actual Bot API base URL. Do not expand and
paste the token into chat, tickets, or screenshots:

```sh
curl -sS -X POST \
  "${TELEGRAM_API_URL%/}/bot${BOT_TOKEN}/getWebhookInfo" | jq
```

If the application uses a differently named variable, replace `TELEGRAM_API_URL` with the
**client-reachable address** corresponding to `TELESRV_BOT_API_ADDR`. For example, if telesrv binds
`0.0.0.0:8088`, a container on the same host might use `http://172.17.0.1:8088`; it must not request
`http://0.0.0.0:8088`.

Interpret the result as follows:

| Result | Conclusion and next step |
|---|---|
| Empty `url` | No webhook is registered on this telesrv instance. Verify that the application uses this Bot API base URL and that startup `setWebhook` succeeded. |
| Increasing `pending_update_count` | Updates reached the telesrv durable queue but are not being delivered successfully. Inspect `last_error_message`. |
| HTTP `401`/`403` in `last_error_message` | The receiver is reachable, but its webhook secret differs or an authentication layer rejected the request. |
| `dial tcp ... i/o timeout` | telesrv cannot connect to the target IP/port. Check outbound firewall rules, Docker networking, loopback/hairpin NAT, and security groups. |
| `connection refused` | The address is reachable, but nothing listens on that port or the port mapping/reverse-proxy upstream is wrong. |
| DNS/`no such host` | The webhook hostname cannot be resolved from the telesrv runtime environment. |
| TLS/`x509` error | The certificate chain, hostname, SNI, or container CA trust is wrong. HTTPS uses the system trust store. |
| Target type absent from `allowed_updates` | Newly produced updates of that type are not queued. A normal `/start` requires at least `message`. |
| Pending reaches zero but the app does not react | telesrv received a 2xx response. Inspect the receiver's internal queue, workers, dispatcher, and handlers. |

`getWebhookInfo` reports telesrv's persisted delivery facts. An application `/health` endpoint only
proves that its receiver route and workers started; it cannot replace this check.

#### 2. Validate the receiver with the correct header

The Telegram webhook secret is distinct from the Bot token, OIDC Client Secret, and other API
keys. The receiver validates `X-Telegram-Bot-Api-Secret-Token`, not `Authorization: Bearer`:

```sh
curl -i -X POST "${WEBHOOK_URL%/}${WEBHOOK_PATH}" \
  -H 'Content-Type: application/json' \
  -H "X-Telegram-Bot-Api-Secret-Token: ${WEBHOOK_SECRET_TOKEN}" \
  -d '{"update_id":2147483000}'
```

Expect an HTTP 2xx response. `401 invalid_secret_token` proves that the request reached the
application but the header was absent or did not match. Recreate/restart the application after
editing `.env`; changing the file alone neither updates the secret already registered in telesrv
nor the receiver process's startup-time secret.

#### 3. Test from the actual telesrv network namespace

A browser or official Telegram reaching the public webhook proves only public inbound
connectivity. Repeat the test from the host, container, or network namespace that actually runs
telesrv:

```sh
docker exec <telesrv-container> sh -lc \
  'getent hosts bot.example.com; curl -vk --connect-timeout 10 https://bot.example.com/health/unified'
```

If public clients work but this returns `dial tcp ...:443: i/o timeout`, a same-host public-IP
hairpin failure is a common cause. Prefer split DNS or a container host mapping so the public
hostname resolves to the reverse proxy's internal entry point inside the telesrv container while
preserving the hostname, HTTPS SNI, and certificate validation. If the reverse proxy publishes
443 on the Docker host, test first with:

```sh
curl -vk --resolve bot.example.com:443:172.17.0.1 \
  https://bot.example.com/health/unified
```

After that succeeds, a deployment may use a network-appropriate Compose entry such as:

```yaml
extra_hosts:
  - "bot.example.com:host-gateway"
```

Other fixes include attaching telesrv to the reverse proxy's Docker network, allowing the Docker
subnet to reach host port 443, or correcting cloud security-group/NAT hairpin rules. telesrv allows
an internal HTTP receiver, but use one only on a controlled shared network and only when the
application's `WEBHOOK_URL` is not also its public OIDC, payment, or media callback base. Do not
blindly replace a global public URL with an internal address to mask a routing problem.

#### 4. Close the loop after the fix

1. Restart the bot application so it calls `setWebhook` again with the current URL, secret, and
   `allowed_updates`.
2. Send a new `/start` or press a callback button.
3. Call `getWebhookInfo` again. `pending_update_count` should fall to `0`, with no new
   `last_error_date`.
4. Inspect telesrv Warning logs for `bot api webhook delivery failed`. The record contains
   `bot_user_id`, `retry_in`, and the failure reason, but must not contain the webhook URL, Bot
   token, or secret.
5. Confirm that the receiver recorded and processed the `update_id`. Delivery is at-least-once, so
   the application must safely handle duplicate updates caused by retries.

Immediately rotate any Bot token, webhook secret, OIDC Client Secret, API key, or database
password exposed in shell history, chat, or screenshots. Keep only redacted diagnostics in support
material.

### 3.2 Complete Telegram Login / OIDC setup

#### 1. Generate `data/telegram-login` once

Run this from the `telesrv` repository root:

```powershell
go run ./cmd/telegramloginkeygen -mode init -dir data/telegram-login
Get-ChildItem .\data\telegram-login
```

The same command works on Linux; restrict the generated directory afterward:

```bash
go run ./cmd/telegramloginkeygen -mode init -dir data/telegram-login
chmod 0700 data/telegram-login
chmod 0600 data/telegram-login/*
```

Initialization creates the following private files. It never prints key material and refuses to
overwrite an existing `signing-keys.json`, `code-keys.json`, or `client-secret-pepper`:

- `signing-keys.json` plus three `signing-*.pem` files: the manifest and private keys for RS256,
  ES256, and EdDSA ID-token signatures;
- `code-keys.json`: the AES-256-GCM envelope-key ring for one-time authorization codes;
- `client-secret-pepper`: a 32-byte deployment pepper used to store and verify OIDC Client Secret
  digests.

The repository ignores `data/*` by default. Never put this directory in Git, release archives,
logs, or ordinary backups. All instances must mount the same protected files and restart together
after rotation. Losing the pepper invalidates existing Client Secret verification. Losing a signing
key that is still in its publication window invalidates otherwise-live ID tokens against JWKS.

#### 2. Configure and start the Provider

This example exposes OIDC directly at `http://192.0.2.25:2401`; replace it with the server address
that clients can actually reach. Bind `0.0.0.0:2401` for direct LAN/public access, or keep
`127.0.0.1:2401` when an on-host reverse proxy is the only caller:

```env
TELESRV_PUBLIC_BASE_URL=http://192.0.2.25:2401
TELESRV_PUBLIC_LINK_WEB_ADDR=0.0.0.0:2401
TELESRV_PUBLIC_APP_SCHEME=telesrv
# Optional for multi-server clients: TELESRV_PUBLIC_APP_LINK_BASE=owpg://example.com

TELESRV_TELEGRAM_LOGIN_ENABLE=true
TELESRV_TELEGRAM_LOGIN_ISSUER=http://192.0.2.25:2401
TELESRV_TELEGRAM_LOGIN_ALLOW_HTTP=true
TELESRV_TELEGRAM_LOGIN_SIGNING_KEYS_FILE=data/telegram-login/signing-keys.json
TELESRV_TELEGRAM_LOGIN_CODE_KEYS_FILE=data/telegram-login/code-keys.json
TELESRV_TELEGRAM_LOGIN_SECRET_PEPPER_FILE=data/telegram-login/client-secret-pepper
```

For HTTPS, set the issuer and public base to the exact HTTPS origin and leave
`TELESRV_TELEGRAM_LOGIN_ALLOW_HTTP=false`. The issuer becomes the token `iss` and the root of all
discovery endpoints, so its scheme, host, and port must exactly match the address used by relying
parties. Start or restart `telesrv`, then verify the public endpoints:

```powershell
curl.exe http://192.0.2.25:2401/.well-known/openid-configuration
curl.exe http://192.0.2.25:2401/.well-known/jwks.json
curl.exe -I http://192.0.2.25:2401/js/telegram-login.js
```

The discovery `issuer` must equal the configured value, and its `authorization_endpoint`,
`token_endpoint`, and `jwks_uri` must be reachable by the relying party. A reverse proxy must pass
through `/.well-known/openid-configuration`, `/.well-known/jwks.json`, `/auth`, `/auth/status`,
`/token`, `/crossapp`, `/inapp`, `/telegram-login.js`, and `/js/telegram-login.js` unchanged.

#### 3. Create an OIDC Client with the local `@BotFather`

Create a bot with `/newbot` or select an existing bot. In the local `@BotFather`, run `/setlogin`
and choose that bot. Initial setup returns:

- `Client ID`: the bot user ID as a decimal string;
- `Client Secret`: shown once, separate from the Bot API token, and meant to be saved immediately
  in a secret manager.

After selecting a bot once, BotFather keeps that configuration session active; there is no need to
repeat `/setlogin` and the bot username for every change. Send commands one at a time or paste them
as separate lines in one message (up to 32 lines per message). This example runs the relying party
at `http://192.0.2.30:3000`:

```text
add origin http://192.0.2.30:3000
add redirect http://192.0.2.30:3000/oauth/callback
algorithm RS256
enable
```

Send `/done` after the changes succeed. BotFather closes the session and returns the final
configuration summary. Every successful change takes effect immediately, so `/cancel` only closes
the session and does not roll back changes. If a multi-line message fails partway through,
BotFather identifies the applied lines, the failed line, and the later lines that were skipped,
then keeps the selected bot active for a corrected command.

An `origin` is an exact Web origin without a path, query, or fragment; it authorizes the JS SDK,
popup CORS, and legacy `login_url`. A `redirect` is the exact full URI that receives an
Authorization Code. Wildcards and prefix matching are not supported. Use `/logininfo` to inspect
status and registrations; use `/setlogin` to add/remove URLs, change the algorithm, or disable the
client; use `/resetloginsecret` to rotate the Client Secret. Available algorithms are RS256,
ES256, EdDSA, and ES256K only when its build/key ring is present. EdDSA and ES256K accept only the
`openid` scope.

#### 4. Integrate a relying party with standard OIDC

Start by loading:

```text
http://192.0.2.25:2401/.well-known/openid-configuration
```

The standard flow is Authorization Code with PKCE S256:

1. Generate random `state`, `nonce`, and PKCE `code_verifier`; derive the S256 `code_challenge`.
2. Open the discovery `authorization_endpoint` with `client_id`, the exact `redirect_uri`,
   `response_type=code`, a `scope` containing `openid`, `state`, `nonce`, `code_challenge`, and
   `code_challenge_method=S256`.
3. After the user approves in TDesktop/Android, verify `state` at the relying-party callback and
   read the one-time code.
4. Server-side, POST `grant_type=authorization_code`, the code, the same `redirect_uri`, and
   `code_verifier` to the discovery `token_endpoint`. Confidential clients authenticate with HTTP
   Basic or `client_secret_post`.
5. Verify the ID-token signature with the discovery `jwks_uri`, then strictly validate `iss`,
   `aud`, `exp`, `nonce`, and a non-empty `sub`. Decoding without signature verification is not
   sufficient.

Supported scopes are `openid`, `profile`, `phone`, and `telegram:bot_access`. The provider does not
currently expose UserInfo, refresh tokens, or an introspection endpoint. Browser applications may
load `<issuer>/js/telegram-login.js` for the local JS SDK. A Client Secret must remain server-side.

#### 5. Verify the complete path with the Bedolaga demo

Install the demo dependencies:

```powershell
python -m venv "$env:TEMP\telesrv-bedolaga-demo-venv"
& "$env:TEMP\telesrv-bedolaga-demo-venv\Scripts\python.exe" -m pip install `
  -r .\cmd\bots\bedolagaformat\requirements.txt
```

Put the Client ID/Secret from step 3 and the same bot's Bot API token only in process environment:

```powershell
$env:TELESRV_BOT_TOKEN = "<bot_id>:<bot_api_secret>"
$env:TELESRV_BOT_API_SERVER = "http://192.0.2.25:8081"
$env:TELESRV_BOT_LOGIN_DEMO = "1"
$env:TELESRV_BOT_LOGIN_ISSUER = "http://192.0.2.25:2401"
$env:TELESRV_BOT_LOGIN_CLIENT_ID = "<Client ID returned by BotFather>"
$env:TELESRV_BOT_LOGIN_CLIENT_SECRET = "<one-time OIDC Client Secret>"
$env:TELESRV_BOT_LOGIN_PUBLIC_URL = "http://192.0.2.30:3000"
$env:TELESRV_BOT_LOGIN_LISTEN = "0.0.0.0:3000"

& "$env:TEMP\telesrv-bedolaga-demo-venv\Scripts\python.exe" `
  .\cmd\bots\bedolagaformat\demo.py --drop-pending --login-demo
```

The BotFather origin must equal `TELESRV_BOT_LOGIN_PUBLIC_URL`, and the redirect must equal
`<TELESRV_BOT_LOGIN_PUBLIC_URL>/oauth/callback`. Send `/logindemo` to the bot. The first button
tests Bot API `login_url` plus the HMAC callback; the second page tests the local JS SDK popup and
Authorization Code + PKCE/JWKS. Omitting the Client Secret leaves JS popup verification available
but explicitly disables the server-side code flow.

#### 6. Rotate keys

When rotating a signing key, retain the old public key for at least the configured ID-token TTL
plus ten minutes. Restart all instances together after the operation:

```powershell
go run ./cmd/telegramloginkeygen -mode rotate-signing -algorithm RS256 `
  -id-token-ttl 1h -publish-for 2h -dir data/telegram-login
go run ./cmd/telegramloginkeygen -mode rotate-code -dir data/telegram-login
```

Run `rotate-signing` separately for RS256, ES256, or EdDSA. `rotate-code` retains old code keys and
adds a new active key. Do not edit manifests or PEM files manually, and never generate divergent
key rings independently on different instances.

## 4. PostgreSQL, files, and seed data

Volatile codes, rate limits, and shared update/cache state are handled in-process
(`internal/store/memory`) -- the server is single-process by design, so this needs
no separate service, no address, and no password to configure.

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_POSTGRES_DSN` | secret DSN / `postgres://owpengram:owpengram@127.0.0.1:5432/owpengram?sslmode=disable` | Primary durable business database. Production must replace the development credentials and TLS policy. |
| `TELESRV_POSTGRES_MAX_CONNS` | int / `50` | pgxpool maximum connections. `<=0` delegates to pgx defaults, which are usually too small for production outbox/RPC concurrency. |
| `TELESRV_POSTGRES_MIN_CONNS` | int / `16` | pgxpool pre-warmed minimum connections. |
| `TELESRV_LANGPACK_SEED_DIR` | path / `data/langpack` | TDesktop `.strings` language-pack seed directory. |
| `TELESRV_BLOB_DIR` | path / `data/blobs` | Local development blob-backend root for media bytes. |
| `TELESRV_STICKER_SEED_DIR` | path / `data/sticker-seed` | Old sticker/reaction seed (exported Telegram folders), superseded by the system pack and sticker packs; the server no longer ships it. Read only while no system pack is installed (in practice: never, since the server ships one), and never writes a set a pack owns; nothing is ever deleted by it. See [sticker-packs.md](sticker-packs.md). |
| `TELESRV_SYSTEM_PACK_DIR` | path / `data/system-pack` | The system pack the server ships (an unpacked pack folder): animated emoji, dice, gift / status / topic emoji sets, reactions and message effects. Imported at every start before the sticker packs, repaired when a set or file of it went missing, upgraded in place when a server update brings a newer version (same set and document ids). Not optional: without it those features are missing. A system pack placed in `TELESRV_STICKER_PACKS_DIR` or uploaded in the panel is refused. |
| `TELESRV_STICKER_SEED_MAX_SETS` | int / `300` | Maximum regular sticker sets imported at startup; `<=0` means unlimited. |
| `TELESRV_CACHE_WARMUP_ENABLE` | bool / `true` | After startup, reads the small files (up to 256 KB each) of reactions, then system, emoji, sticker and mask sets from blob storage into the in-memory byte cache, until its 64 MB are used. Runs in the background with 8 parallel reads, so the ports open at once; a file that fails to read is skipped with a warning. The sticker-set metadata cache is still filled before the listeners open (Postgres only). `false`: no byte warm-up; files are cached on first request (useful with a metered S3). |
| `TELESRV_PREMIUM_PROMO_HIDE` | list / `no_ads,premium_stickers,todo,pm_noforwards,folder_tags,app_icons` | Premium features left out of the clients' Premium screen: the app config key `premium_promo_order` lists every other known feature, and `help.getPremiumPromo` drops their videos. The default hides what this server does not deliver (it shows no ads, has no full-screen premium sticker effects, and does not sell to-do lists, disabled sharing, folder tags or app icons as Premium). `none` hides nothing; an unknown id stops startup. Known ids: `stories`, `more_upload`, `double_limits`, `last_seen`, `voice_to_text`, `faster_download`, `translations`, `ai_compose`, `rich_formatting`, `animated_emoji`, `emoji_status`, `effects`, `saved_tags`, `peer_colors`, `wallpapers`, `profile_badge`, `message_privacy`, `advanced_chat_management`, `infinite_reactions`, `animated_userpics`, `business`, `no_ads`, `premium_stickers`, `todo`, `pm_noforwards`, `folder_tags`, `app_icons`. Only ids the iOS client knows are allowed, because iOS drops the whole list on an unknown id. |
| `TELESRV_STICKER_PACKS_DIR` | path / `data/sticker-packs` | Optional sticker and custom emoji packs: every `*.zip` and every folder with a `pack.json` here is imported at start, before clients connect, and from the admin panel (*Stickers / Emoji → Upload pack*, *Rescan folder*). Versioned like GIF packs: an unchanged pack is skipped, a newer version upgrades its sets in place keeping set and document ids, an older one is ignored; a broken pack is logged and skipped, never fatal. A fresh server has no sticker or emoji sets until you install packs (`owpengram-stickerpacks`, `owpengram-emojipacks`). Format, admin locks and the move from the seed: [sticker-packs.md](sticker-packs.md). |
| `TELESRV_GIF_PACKS_DIR` | path / `data/gif-packs` | GIF packs for the GIF picker (`@gif`): every `*.zip` and every folder with a `pack.json` here is imported at start and from the admin panel (*GIFs → Import packs*). Versioned: an unchanged pack is skipped, a newer version upgrades the catalog in place, an older one is ignored. A broken pack is logged and skipped, never fatal. Format and upgrade rules: [gif-packs.md](gif-packs.md). Replaces `TELESRV_GIF_SEED_DIR` (loose files, now ignored with a warning). |
| `TELESRV_CLOUD_FILES_SEED_DIR` | path / `data/cloud-files` | Seed of the cloud files channel `@tdhbcfiles`, where Telegram Desktop fetches its optional emoji sets and spellchecker dictionaries (resolve the username, `channels.getMessages` by post id, `upload.getFile`). `posts.json` lists posts (`id` plus either `text` or `file`, optional `file_name`, `mime_type`), files are relative to the directory. Build it with `scripts/cloud-files/build_cloud_files.py` (its header documents the layout and how to add the emoji sets). A missing directory turns the channel off; a missing or invalid file only drops its post; errors are logged, never fatal. The username is always reserved. |
| `TELESRV_PREMIUM_PROMO_SEED_DIR` | path / `data/premium-promo` | Exported `help.getPremiumPromo` manifest, MP4 videos, and JPEG thumbnails. A missing directory keeps the no-video fallback; an existing invalid/incomplete directory fails startup. |

The language-pack file manifest is authoritative. `data/langpack` is the processed seed the server ships; `data/langpack-upstream` is the raw Telegram snapshot it is generated from and is never served. To refresh both from Telegram, run `go run ./cmd/langpackfetch refresh data/langpack-upstream data/langpack` (or `all data/langpack-upstream` then `process data/langpack-upstream data/langpack`); after editing the text rules (`internal/app/langpack/brand_rules.json`, `neutral_limits.json`, the Premium limit rules in `premium_limits.go`), run only `process`. The process step rewrites, once and offline: ratio claims ("double the limit") into neutral wording, Premium limit numbers baked into the text into limit tokens, official Telegram links into tokens for this server's addresses (`t.me` links into its public URL, `telegram.org` website links into its website URL; except the developer docs, the translation platform and a few external services listed in `brand_rules.json`), and every "Telegram" that means the app or service into the server-name token (`Telegram Premium`/`Telegram Stars` into the Premium/Stars name tokens). Strings where "Telegram" really means Telegram (the company, its CEO, the Telegram API) are kept. Last, `internal/app/langpack/product_copy.json` replaces Telegram's descriptive copy (desktop welcome and About text, Android/iOS intro slides, invite texts, the Ask-a-Question text, the download/QR hints and the FAQ links) with OwpenGram's own text, per pack, key and language (`*` = every language): a literal "OwpenGram" there is the app, a literal "Telegram" the network it works with, `⟦name⟧` this server; tests require every rule to match the snapshot and to keep the upstream substitution placeholders. Tokens are written `⟦name⟧`, `⟦premium⟧`, `⟦stars⟧`, `⟦username⟧`, `⟦url⟧`, `⟦host⟧`, `⟦site⟧`, `⟦sitehost⟧` (optionally `⟦site:<subdomain>⟧`), `⟦count:<slot>:<n>⟧`, `⟦size:<free|premium>:<n unit>⟧`; that syntax is no client's placeholder syntax and never occurs in Telegram's text.

To add a language by hand, place `data/langpack/<pack>/<pack>_<lang>_v<version>.strings` and restart `telesrv`. The `pack` must match its first-level directory and may use the letters, digits, `-`, and `_` already used by Telegram (for example, `android_x`); `lang` is canonicalized to lowercase with hyphens (`pt_BR` becomes `pt-br`). Only the highest file version for each language is loaded. Removing a language file or an entire pack subdirectory atomically removes its database catalog and strings on the next restart. Startup streams a source-file SHA-256 first: unchanged files reuse the last atomic manifest without parsing strings or writing the database, while only new or changed files are parsed, filled and replaced through PostgreSQL `COPY`.

At startup every token is filled once with this server's values: the server name (Server identity name from the admin panel, else `OwpenGram`) and the Premium/Stars names derived from it, `TELESRV_PUBLIC_BASE_URL`, `TELESRV_PUBLIC_SITE_URL`, `TELESRV_PUBLIC_WEB_BASE_URL` (Telegram's web client links), and the Premium limits this server enforces (`TELESRV_UPLOAD_MAX_FILE_BYTES_*`, `TELESRV_CHANNELS_LIMIT_*`, `TELESRV_PUBLIC_CHANNELS_LIMIT_*` and the other two-tier limit keys; the numbers keep each language's digits, grouping and size units). Serving does no text rewriting. These values are part of every file's seed hash, so changing any of them (a rename in the admin panel takes effect on the next restart) re-seeds the packs once. A pack is stored and served with its file version, raised to one more than anything served before whenever its filled text changes (a new name or limits, re-processed rules, an older export); unchanged packs keep their version. Clients therefore fetch the new text once through `langpack.getDifference`. The first start after upgrading from the per-request projection serves every pack above that projection's epoch (`seed_states` key `langpack:projection:premium-limits`).

Telegram's copy also says Premium *doubles* each limit ("You can double this limit to {size}", "Doubled Limits"), which is false for most operator-chosen limits (256 MB to 1 GB is ×4). These strings are always served with ratio-neutral wording ("You can increase this limit to {size}", "Increased Limits"), independent of the configured numbers. The rules are one data table, `internal/app/langpack/neutral_limits.json`: per pack (`tdesktop`, `macos`, `android`, `android_x`, `ios`, `weba`, `webk`) the keys whose upstream text claims a ratio (the `lng_*_limit2` boxes, `lng_premium_summary_subtitle_double_limits`, Android/Web `LimitReached*`, `DoubledLimits`/`PremiumPreviewLimits`, iOS `Premium.Max*Text`/`Premium.DoubledLimits`/`OldChannels.TooManyCommunities*`, macOS `Premium.Limit.*.Info`/`Premium.GetPremium.Double`, …), and per language the ordered exact replacements applied to them. Placeholders and markup are never changed. A test runs the table over every seeded language and fails on any remaining or newly exported "double" claim in a Premium/limit key unless the key is allow-listed as unrelated (double tap, story resolution). The table's digest is part of the fingerprint above, so editing it bumps every pack version on the next start.

## 5. Authentication, OTP providers, SMTP, and passkeys

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_DEV_AUTH_CODE` | sensitive string / `12345` | Fixed code used by `PHONE_CODE_DELIVERY_PROVIDER=development`; do not expose this default publicly. |
| `TELESRV_AUTH_CODE_TTL` | duration / `5m` | Login/registration/email verification code lifetime; must be positive. |
| `TELESRV_AUTH_CODE_MAX_ATTEMPTS` | int / `5` | Maximum wrong attempts for one code/hash; must be positive. |
| `TELESRV_PHONE_CODE_LENGTH` | int / `5` | Random SMS-code length for the `webhook` phone provider; allowed range `4..10`. |
| `TELESRV_AUTH_CODE_PHONE_RATE_LIMIT` | int / `5` | Code issuance limit per normalized phone digest per rate window; `<=0` disables this dimension. |
| `TELESRV_AUTH_CODE_AUTH_KEY_RATE_LIMIT` | int / `20` | Code issuance limit per raw auth key per rate window; `<=0` disables this dimension. |
| `TELESRV_AUTH_CODE_RATE_WINDOW` | duration / `10m` | Shared window for phone and auth-key issuance limits. |
| `TELESRV_WELCOME_MESSAGE_PHONE_TEMPLATE` | string / built-in English copy | Fallback template for the 777000 login-notification message sent on every completed phone sign-in. Supports the `{{server_name}}` placeholder. Overridden live (no restart) by the admin panel's Server Settings page when set there; this is only the fallback. |
| `TELESRV_WELCOME_MESSAGE_EMAIL_TEMPLATE` | string / built-in English copy | Same as above, for email sign-ins. |
| `TELESRV_LOGIN_CODE_MESSAGE_TEMPLATE` | string / built-in English copy | Fallback template for the 777000 login-code delivery message -- one template for every delivery channel (SMS or email). Must contain the `{{code}}` placeholder exactly once; also supports `{{server_name}}`. Overridden live (no restart) by the admin panel's Server Settings page when set there, which rejects a save missing `{{code}}`; this env var is only the fallback. |
| `TELESRV_PHONE_CODE_DELIVERY_PROVIDER` | enum / `development` | `development` uses fixed codes; `webhook` generates random SMS codes for login, registration, and phone changes. Both modes first commit the same code to the durable 777000 dialog for existing accounts; Webhook is additive. |
| `TELESRV_EMAIL_CODE_DELIVERY_PROVIDER` | enum / `smtp` | Delivery implementation for login-email and email setup/change codes: `smtp` or `webhook`. Existing-account login-email codes are first mirrored to 777000; setup/change remains provider-only. |
| `TELESRV_OTP_WEBHOOK_URL` | absolute URL / empty | Required when any provider selects `webhook`; see [otp-delivery.md](otp-delivery.md) for the fixed v1 contract. Any valid `http://` or `https://` host/IP and port is accepted; userinfo is rejected. |
| `TELESRV_OTP_WEBHOOK_SECRET` | secret string / empty | Optional HMAC-SHA256 signing secret; enables `X-Telesrv-Signature` when non-empty. |
| `TELESRV_OTP_WEBHOOK_TIMEOUT` | duration / `5s` | Webhook HTTP timeout; must be positive when Webhook delivery is enabled. |
| `TELESRV_LOGIN_EMAIL_ENABLE` | bool / `false` | Enables login-email verification. SMTP settings are required only when the email provider is `smtp`. |
| `TELESRV_LOGIN_EMAIL_REQUIRE_SETUP` | bool / `false` | Forces accounts without a login email to configure one. Requires `TELESRV_LOGIN_EMAIL_ENABLE=true`. |
| `TELESRV_LOGIN_EMAIL_CODE_LENGTH` | int / `6` | Email verification-code length; allowed range `4..10`. |
| `TELESRV_EMAIL_ALLOWED_DOMAINS` | comma-separated domains / empty | Anti-abuse allowlist for new email identities. When non-empty, signing up with an email (`TELESRV_EMAIL_SIGNUP_ENABLE`, `auth.sendCode` with an encoded email; refused as `PHONE_NUMBER_INVALID`, which the email-signup screens show as "invalid email"), setting or changing a login email (`account.sendVerifyEmailCode`; refused as `EMAIL_INVALID`) and rebinding an email-signup account to another email (`account.sendChangePhoneCode`; `PHONE_NUMBER_INVALID`) only accept addresses whose domain is in the list. Matching is exact and case-insensitive: `mail.gmail.com` does not match `gmail.com`. Entries may carry a leading `@`; an entry without a dot fails startup. Existing accounts on other domains keep signing in. Empty (the code default) disables the check, so a self-hosted server on its own mail domain is never locked out; `.env.example` ships a commented-out list of large providers to uncomment: `gmail.com,googlemail.com,outlook.com,hotmail.com,live.com,msn.com,icloud.com,me.com,mac.com,yahoo.com,ymail.com,proton.me,protonmail.com,pm.me,tutanota.com,tuta.io,tutamail.com,gmx.com,gmx.net,gmx.de,web.de,mail.com,aol.com,zoho.com,fastmail.com,yandex.ru,yandex.com,ya.ru,mail.ru,bk.ru,inbox.ru,list.ru,ukr.net,i.ua,meta.ua,qq.com,163.com,126.com,seznam.cz,op.pl,interia.pl,wp.pl,o2.pl,duck.com,owpengram.org,hotmail.nl,hotmail.co.uk,hotmail.fr,hotmail.de,hotmail.it,outlook.co.nz,outlook.de,outlook.fr,live.co.uk,yahoo.co.uk,yahoo.it,yahoo.fr,yahoo.de,yandex.kz,yandex.ua,yandex.by,vk.com,internet.ru,interia.com,gmx.at,gmx.ch,mail.ua`. |
| `TELESRV_SMTP_HOST` | string / empty | SMTP server host; required when login email is enabled with the `smtp` provider. |
| `TELESRV_SMTP_PORT` | int / `587` | SMTP port; must be `1..65535` when the SMTP provider is used. |
| `TELESRV_SMTP_USERNAME` | sensitive string / empty | SMTP username. Also used as sender when `TELESRV_SMTP_FROM` is empty. |
| `TELESRV_SMTP_PASSWORD` | secret string / empty | SMTP password. |
| `TELESRV_SMTP_FROM` | email/string / empty | Envelope/header sender. Either this or SMTP username is required when login email is enabled. |
| `TELESRV_SMTP_FROM_NAME` | string / `telesrv` | Display name for login-email messages. |
| `TELESRV_SMTP_TLS` | enum / `starttls` | `starttls`, `tls`, or `none`; any other value fails startup. |
| `TELESRV_SMTP_TIMEOUT` | duration / `10s` | SMTP operation timeout; must be positive when the SMTP provider is used. |
| `TELESRV_PASSKEY_RP_ID` | hostname / `telesrv.net` | WebAuthn relying-party ID used for `rpIdHash`. Android Credential Manager requires alignment with hosted `assetlinks.json`. |
| `TELESRV_PASSKEY_ALLOWED_ORIGINS` | list / empty | Allowed WebAuthn origins. Empty disables explicit origin enforcement because Android APK-key-hash origins may not be known in advance. |

## 6. Maps, external media, previews, and uploads

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_MAPBOX_TOKEN` | secret string / empty | Mapbox Static Images access token for `upload.getWebFile` map previews. Empty uses deterministic placeholders. |
| `TELESRV_MAPTILE_CACHE_DIR` | path / `data/maptiles` | Disk cache for fetched map thumbnails, preserving byte-stable chunk downloads and limiting quota use. OpenStreetMap tiles live under its `osm/` subfolder, composed OSM location previews under `osm-static/`. An empty value means the default. |
| `TELESRV_MAP_TILES_ENABLED` | bool / `true` | Serves OpenStreetMap raster tiles at `GET /maptiles/{z}/{x}/{y}.png` on the public link Web listener and the same-port HTTP side, and composes location previews (`upload.getWebFile`) from them when `TELESRV_MAPBOX_TOKEN` is empty or Mapbox fails. Off: the route answers 404 and previews are deterministic placeholders. |
| `TELESRV_MAP_TILE_UPSTREAM` | URL template / `https://tile.openstreetmap.org/{z}/{x}/{y}.png` | Tile source fetched on a cache miss; must be an absolute http(s) URL containing `{z}`, `{x}` and `{y}`. |
| `TELESRV_MAP_TILE_CACHE_DAYS` | int / `30` | Days a cached tile is served before it is revalidated upstream with `If-None-Match`/`If-Modified-Since`. Must be 7..3650 (the OSM policy asks for at least 7 days). |
| `TELESRV_MAP_TILE_CACHE_MAX_MB` | int / `2048` | Disk cap for cached tiles; the oldest tiles are removed first. At least 16. |
| `TELESRV_MAP_TILE_PUBLIC_URL` | URL template / empty | Tile URL template advertised in app config `owpengram_map_tile_url`. Empty derives `<TELESRV_PUBLIC_BASE_URL>/maptiles/{z}/{x}/{y}.png`, but only when `TELESRV_PUBLIC_LINK_WEB_ADDR` is set and the base URL is not the built-in default; otherwise the key is not sent. |
| `TELESRV_MAP_TILE_ATTRIBUTION` | string / `© OpenStreetMap contributors` | Credit sent in app config `owpengram_map_attribution` and drawn on composed location previews. |
| `TELESRV_VENUE_SEARCH_ENABLED` | bool / `true` | Venue (places) search for the clients' location picker through the built-in `@geo` bot, from OpenStreetMap data; see [Venue search](#venue-search-geo). Off: `@geo` is still advertised but answers no places. |
| `TELESRV_VENUE_SEARCH_PHOTON_URL` | URL / `https://photon.komoot.io` | Photon geocoder base URL (`/api` and `/reverse` are appended; a URL ending in `/api` is accepted). Serves text search and, unless an Overpass URL is set, the nearby list. Must be an absolute http(s) URL; empty disables both. |
| `TELESRV_VENUE_SEARCH_OVERPASS_URL` | URL / empty | Optional Overpass API interpreter endpoint (e.g. your own `http://overpass.local/api/interpreter`) for the nearby list; Photon `/reverse` stays the fallback when it fails. Empty uses Photon only. The public `overpass-api.de` is not recommended: it is slow under load and permanently bans addresses it considers heavy users. |
| `TELESRV_VENUE_SEARCH_TIMEOUT` | duration / `8s` | Timeout of one upstream request (1s..1m); on timeout the picker gets no places. |
| `TELESRV_VENUE_SEARCH_RADIUS_METERS` | int / `1000` | Nearby search radius, 100..5000. With Overpass, a first 250 m query is widened to this radius only when it finds fewer than 20 places. |
| `TELESRV_VENUE_SEARCH_CACHE_TTL` | duration / `30m` | How long a lookup is reused (at least 1m). Nearby lookups are keyed by the location rounded to ~110 m, text searches by the query and a ~1 km cell. |
| `TELESRV_VENUE_SEARCH_UPSTREAM_RATE_PER_MIN` | int / `60` | Server-wide cap on upstream requests per minute (at least 1); over it, lookups answer no places instead of queueing. |
| `TELESRV_VENUE_SEARCH_USER_RATE_PER_MIN` | int / `20` | Lookups one user may make per minute; `0` means unlimited. |
| `TELESRV_BUILTIN_MINIAPPS_ENABLED` | bool / `true` | Serves the @BotFather and @PremiumBot Mini Apps at `/miniapps/botfather/` and `/miniapps/premium/` (pages, scripts and their JSON APIs under `/miniapps/api/`) on the public link Web listener and the same-port HTTP side. On startup the two bots' menu buttons are pointed at `<TELESRV_PUBLIC_BASE_URL>/miniapps/...`, but only when the base URL is `https://`, is not the built-in default and `TELESRV_PUBLIC_LINK_WEB_ADDR` is set. API requests are authenticated with the signed launch data (initData); the two bots get a random signing secret on first start (they still cannot log in). Pages may be framed only by this origin, `TELESRV_PUBLIC_WEB_BASE_URL` and `TELESRV_WEBSOCKET_ALLOWED_ORIGINS`. Off: the routes answer 404 and a menu button the server set earlier is reset. |
| `TELESRV_PUBLIC_STATS_ENABLED` | bool / `true` | Serves `GET /owpengram/public-stats` on the public link Web listener and the same-port HTTP side: JSON `{"users","online_now","messages_24h","since","version","updated_at"}` for a public website. Only rounded aggregates: people (no bots, no deleted or frozen accounts, no system accounts) to the nearest 100, accounts seen in the last 5 minutes to the nearest 10, messages people sent in the last 24 hours to the nearest 100, the UTC day of the oldest account and the release. Computed at most once per 5 minutes (`Cache-Control: public, max-age=300`); a failed computation keeps serving the last good numbers, with none it answers 503. `Access-Control-Allow-Origin: *`. Off: the path answers 404. |
| `TELESRV_EXTERNAL_MEDIA_ENABLE` | bool / `true` | Enables SSRF-protected fetching of external photo/document URLs. |
| `TELESRV_EXTERNAL_MEDIA_MAX_BYTES` | int bytes / `10485760` | Maximum response body per external-media fetch. Downstream treats `<=0` as the 10 MiB safe default. |
| `TELESRV_EXTERNAL_MEDIA_RATE_PER_MIN` | int / `60` | Global external-media fetches per minute. Downstream treats `<=0` as its default. |
| `TELESRV_WEBPAGE_PREVIEW_ENABLE` | bool / `true` | Enables SSRF-protected Web-page metadata/image fetching for link previews. |
| `TELESRV_WEBPAGE_PREVIEW_MAX_BYTES` | int bytes / `5242880` | Response cap shared by preview HTML and image fetching. Downstream treats `<=0` as the 5 MiB default. |
| `TELESRV_WEBPAGE_PREVIEW_RATE_PER_MIN` | int / `300` | Global preview upstream requests per minute; one preview may make at most two requests. |
| `TELESRV_UPLOAD_PART_TTL` | duration / `24h` | Retention for unassembled upload parts. |
| `TELESRV_UPLOAD_PART_GC_INTERVAL` | duration / `30m` | Upload-part GC polling interval. |
| `TELESRV_UPLOAD_PART_GC_BATCH` | int / `10000` | Maximum rows removed per upload-part GC batch. |
| `TELESRV_UPLOAD_INFLIGHT_MAX_BYTES` | int64 bytes / `4194304000` | Per-user unassembled upload-byte cap; `<=0` means unlimited. |
| `TELESRV_UPLOAD_INFLIGHT_MAX_PARTS` | int / `8000` | Per-user unassembled upload-part row cap; `<=0` means unlimited. |
| `TELESRV_UPLOAD_INFLIGHT_MAX_FILES` | int / `64` | Per-user concurrent unassembled `file_id` cap; `<=0` means unlimited. |

### OpenStreetMap tiles

Clients load map tiles from their account's own server, never from a tile provider directly. The server fetches each tile from `TELESRV_MAP_TILE_UPSTREAM` once, caches it on disk and serves it at `GET /maptiles/{z}/{x}/{y}.png` (`z` 0..19, `x`/`y` 0..2^z-1).

- **App config contract.** `owpengram_map_tile_url` is the absolute URL template, e.g. `https://me.owpengram.org/maptiles/{z}/{x}/{y}.png`; `owpengram_map_attribution` is `© OpenStreetMap contributors`. Both are absent when tiles are off or the public address is unknown, and clients should then show no map tiles.
- **Attribution is required.** Every client map view built on these tiles must show "© OpenStreetMap contributors" (the `owpengram_map_attribution` value), as the OSM licence and tile policy require. Composed location previews carry it in the corner.
- **OSM tile usage policy** (<https://operations.osmfoundation.org/policies/tiles/>): upstream requests send `User-Agent: OwpenGram-Server/<release> (+https://owpengram.org)` and the server's public base URL as `Referer`; tiles are cached at least 7 days and then revalidated with the upstream's `ETag`/`Last-Modified`; there is no prefetching; at most 4 upstream fetches run at once and 600 per minute in total; parallel requests for one tile share one fetch.
- **Abuse limits.** Per client IP: 10 tile requests/s (burst 300) and 1 upstream-reaching request/s (burst 60); over the limit is `429`. Behind a reverse proxy on a loopback/private address the client IP comes from `X-Forwarded-For`/`X-Real-IP`.
- **Responses.** `Cache-Control: public, max-age=604800`, `ETag`, `Last-Modified`, conditional requests answer `304`. Upstream failure with nothing cached is `502` (`504` on timeout, `503` when the fetch budget is used up) and is negatively cached for 30 s; with a stale tile cached, the stale tile is served instead.
- **Reverse proxy.** The derived URL points at `TELESRV_PUBLIC_BASE_URL`, so the proxy for that host must forward `/maptiles/` to `TELESRV_PUBLIC_LINK_WEB_ADDR` (a catch-all `location /` already does). The same route also answers on the MTProto port's HTTP side.

### Venue search (@geo)

The location picker's "nearby places" list and place search (iOS; also the iOS story location sticker) call `messages.getInlineBotResults` with the user's location on the bot named in `help.getConfig` `venue_search_username`, and in app config `stories_venue_search_username`. The server names its built-in `@geo` bot (user id 1250000019, seeded by migration `20261216000000_venue_service_bot`) in both keys and answers in-process: an empty query lists the named places nearest to the location (Photon `/reverse` with tag filters, or a self-hosted Overpass when configured; at most 50, nearest first, without ATMs, payment terminals, benches, parking, plaques and similar clutter); a text query searches Photon `/api`, biased towards the location. Results are venue messages with provider `osm`, the OSM object as venue id (`node/123`) and a Foursquare-style category as venue type (`food/coffeeshop`, `shops/default`, ...), which clients turn into the icon. The `@geo` handle is 3 characters, so no ordinary account can register it, and it is advertised even when the search is off: otherwise iOS would ask `@foursquare`, a name any user could take.

- **Usage policies.** The public Photon instance (and any public Overpass) is a shared, donated service with a fair-use policy. Requests send `User-Agent: OwpenGram-Server/<release> venue search (+https://owpengram.org)`, results are cached in memory, concurrent identical lookups share one request, at most 4 upstream requests run at once and `TELESRV_VENUE_SEARCH_UPSTREAM_RATE_PER_MIN` per minute in total. A busy server should run its own Photon (and optionally Overpass) and point the URL settings at it.
- **Failures never break the picker.** An upstream error, timeout, exhausted budget or per-user limit answers an empty result list (failed lookups are cached for 30 s), never an RPC error.
- **Attribution.** Data is © OpenStreetMap contributors (ODbL); the credit is in `@geo`'s profile.

## 7. AI compose and business automation

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_BUSINESS_AI_PROVIDER` | string / `template` | Business greeting/away reply generator. Allowed values are `template`/`quick_reply`/`quick-reply`/empty (send the account owner's own quick-reply messages; the default), `echo` (repeat the customer's text back; only for testing the pipeline, never in production), or `ai`/`compose_ai`/`ai_compose`/`aicompose`/`kimi` (reuse the `TELESRV_AI_PROVIDERS` provider chain). This setting does not accept arbitrary provider names; for example, with Ollama set `TELESRV_BUSINESS_AI_PROVIDER=ai` and select the actual provider through `TELESRV_AI_PROVIDERS=ollama,local`. |
| `TELESRV_AI_ENABLED` | bool / `true` | Enables client compose rewrite/polish. False returns no tones and hides the entry. |
| `TELESRV_AI_PROVIDERS` | list / `local` | Ordered provider chain. Empty resolves to deterministic `local`, which makes no external request. |
| `TELESRV_AI_TIMEOUT` | duration / `15s` | Total timeout for one provider call. |
| `TELESRV_AI_RATE_LIMIT` | int / `20` | Per-account compose operations per window. |
| `TELESRV_AI_RATE_WINDOW` | duration / `1m` | Compose AI rate-limit window. |
| `TELESRV_AI_LOG_CONTENT` | bool / `false` | When false, logs contain lengths/provider/status only. Enabling may expose user prompts and generated text. |
| `TELESRV_AI_PREMIUM_ONLY` | bool / `true` | Makes the AI tools Premium-only: `messages.composeMessageWithAI`, `messages.composeRichMessageWithAI`, `aicompose.createTone`/`updateTone`/`saveTone` and setting a chat style with `aicompose.setChatStyle`. Free accounts get `AICOMPOSE_FLOOD_PREMIUM`, which the clients show as a Premium upsell; `aicompose.getToneExample` returns the built-in example without running the model. Clearing a chat style stays free. |
| `TELESRV_CHATBOT_KNOWLEDGE_FILE` | path / empty | Optional UTF-8 text file (Markdown is fine) with your own knowledge for the built-in `@ChatBot`: what this server is, its rules, contacts, links. At most 12,000 characters; a missing, empty or oversized file stops startup. The text goes into the system prompt of every `@ChatBot` request, so keep it short: with a self-hosted model the whole prompt (rules, about 7,000 characters of built-in OwpenGram knowledge, your file and the chat transcript) must fit the model's context window. |
| `TELESRV_CHATBOT_KNOWLEDGE_MODE` | `append`/`replace` / `append` | `append` adds the file after the built-in OwpenGram knowledge (project, apps, downloads, self-hosting, community links); `replace` uses only the file. |
| `TELESRV_TRANSLATION_ENABLED` | bool / `true` | Enables `messages.translateText`; at least one remote or self-hosted AI provider is still required, and the local echo provider is never treated as translation. |
| `TELESRV_TRANSLATION_PROVIDERS` | list / empty | Selects provider names from `TELESRV_AI_PROVIDERS`; empty uses every configured remote provider. |
| `TELESRV_TRANSLATION_TIMEOUT` | duration / `15s` | Total timeout for one batch; batches contain at most 20 texts and use fixed provider concurrency of 4. |
| `TELESRV_TRANSLATION_RATE_LIMIT` | int / `60` | Per-account translated text items per window; a 20-item batch costs 20 to prevent provider-call amplification. |
| `TELESRV_TRANSLATION_RATE_WINDOW` | duration / `1m` | Translation rate-limit window. |
| `TELESRV_TRANSLATION_CHAT_PREMIUM_ONLY` | bool / `true` | Whole-chat translation (`messages.translateText` with more than one message id: the translate bar and auto-translate) needs Premium, except in channels with autotranslation; free accounts get `PREMIUM_ACCOUNT_REQUIRED`. Translating one message, or text sent inline, stays free. The app config always carries `translations_manual_enabled`/`translations_auto_enabled` (`enabled` when a translation provider is configured, else `disabled`). |

Chat translation sends message bodies explicitly selected by the user to the configured external provider. Default logs omit content, but deployments should still disclose the upstream processor in their privacy policy. With only `local` configured, telesrv returns `TRANSLATIONS_DISABLED` instead of presenting source text as a translation.

For each name in `TELESRV_AI_PROVIDERS`, telesrv uppercases it, converts non-alphanumeric characters to `_`, and reads the following dynamic keys. Example: provider `openai-compatible` uses suffix `OPENAI_COMPATIBLE`.

| Dynamic setting | Type / default | Description |
|---|---|---|
| `TELESRV_AI_<NAME>_KIND` | string / derived from name | Adapter kind. Built-ins: `local`, `openai_responses`, `openai_chat`, `gemini`, `anthropic`. Names `openai`, `openai_chat`/`openai-compatible`/`openai_compat`, `gemini`, and `anthropic` map to their corresponding built-in kind. |
| `TELESRV_AI_<NAME>_BASE_URL` | URL string / empty | Optional provider endpoint override. Required by some compatible/self-hosted providers. |
| `TELESRV_AI_<NAME>_API_KEY` | secret string / provider fallback | Provider credential. For known providers it falls back to the process variables below. |
| `TELESRV_AI_<NAME>_MODEL` | string / empty | Provider model identifier. External providers generally require it. |
| `TELESRV_AI_<NAME>_MAX_OUTPUT_TOKENS` | int / `1024` | Requested output-token cap. |
| `TELESRV_AI_<NAME>_TEMPERATURE` | float / `0.2` | Sampling temperature. |
| `TELESRV_AI_<NAME>_OMIT_TEMPERATURE` | bool / `false` | Omits the temperature field for models/providers that reject it. |
| `TELESRV_AI_<NAME>_THINKING` | string / empty | Provider-specific thinking/reasoning mode, normalized to lowercase; for example `disabled`. |
| `TELESRV_AI_<NAME>_MAX_CONCURRENCY` | int / `0` | At most this many requests run against the provider at once, shared by AI compose and translation. `0` = unlimited (remote APIs). Set it for a self-hosted model server, normally to its `--parallel` slot count. |
| `TELESRV_AI_<NAME>_MAX_QUEUE` | int / `16` | With `MAX_CONCURRENCY` set: how many more requests may wait for a slot. Beyond that, requests fail at once with `AICOMPOSE_TIMEOUT` / `TRANSLATION_TIMEOUT` instead of piling up; a waiting request also fails when its timeout ends. |

`openai_chat` and `openai_responses` providers with a `BASE_URL` need no API key: that is how a self-hosted OpenAI-compatible server (llama.cpp `llama-server`, Ollama, vLLM) is used, and no `Authorization` header is sent when the key is empty. `deploy/llm/` installs one on the server host; see `deploy/llm/RUNBOOK.md`.

The following fallback keys are accepted from the **process environment only**. The env file rejects them because they do not start with `TELESRV_`: `OPENAI_API_KEY`, `GEMINI_API_KEY`, and `ANTHROPIC_API_KEY`. A provider-specific `TELESRV_AI_<NAME>_API_KEY` takes precedence.

### 7.1 Voice transcription (speech-to-text)

`messages.transcribeAudio` (voice notes and round videos) and `messages.transcribeAudioFile` run on a self-hosted [whisper.cpp](https://github.com/ggml-org/whisper.cpp) `whisper-server`; `deploy/whisper/` builds, downloads a pinned model for, and runs one on `127.0.0.1:8178` under pm2. Results are cached per document, so a repeated tap or another viewer of the same message never re-runs ASR. Premium accounts transcribe without limit; other accounts get the weekly trial described in [10.1](#101-premium-only-features-server-enforced).

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_ASR_URL` | URL / empty | whisper-server base URL (`POST <url>/inference`). Empty disables transcription: clients get `TRANSCRIPTION_FAILED`. Must be an absolute http(s) URL without userinfo. |
| `TELESRV_ASR_TIMEOUT` | duration / `2m` | One job end to end: waiting for an ASR slot, ffmpeg and whisper. |
| `TELESRV_ASR_LANGUAGE` | string / `auto` | whisper's `language` field; `auto` detects it per message. |
| `TELESRV_ASR_FFMPEG` | path / `ffmpeg` | Decodes OGG/Opus voice notes and MP4 round videos to 16 kHz mono WAV (whisper.cpp cannot read Opus). Only local files and the ogg/mov/mp3/wav/flac/matroska/aac demuxers are allowed. Empty, or a binary not on `PATH` (logged at startup), sends the stored file unconverted, which only works with `whisper-server --convert`. |
| `TELESRV_ASR_MAX_DURATION` | duration / `5m` | Longer messages are refused with `MSG_VOICE_TOO_LONG`; ffmpeg also stops decoding there. `0` = no limit. |
| `TELESRV_ASR_CONCURRENCY` | int / `1` | Requests sent to whisper at once (1–64). One whisper-server decodes one request at a time. |
| `TELESRV_ASR_MAX_QUEUE` | int / `16` | Distinct messages queued or running (1–1024); beyond it a request fails at once with `TRANSCRIPTION_FAILED`. |
| `TELESRV_ASR_SYNC_WAIT` | duration / `8s` | How long `messages.transcribeAudio` waits for the text before answering `pending`; the text then arrives as `updateTranscribedAudio` (an empty text if the job failed). `0`–`20s`. |

### 7.2 On-device speech models

`messages.getTranscriptionModels` (Layer 234+) lists the models the clients download for on-device dictation and voice transcription: tinylid, Silero VAD, tinypar and the tinyasr recognizer packs from [dkaraush/tinyasr](https://github.com/dkaraush/tinyasr) (GPL-3.0; attribution in `internal/seed/speechmodels/README.md`). The manifest (`internal/seed/speechmodels`) pins 43 files to upstream commits and sha256s, about 1.4 GB in all. The server downloads them in the background after startup, one or two at a time, checks each sha256 and stores the file once in blob storage as a system document, served as upstream gzipped it. Startup never waits for this. A file already stored is skipped without network access; each failed download is retried with backoff (5 attempts) and logged, and the next restart retries what is still missing. Until a file is stored, the method does not list it. For every line the client gets the newest stored record its library version reads (iOS and desktop, version 6: 14 records; Android, version 9: 41), and an empty list when no recognizer pack is available.

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_SPEECH_MODELS_FETCH` | bool / `true` | `false`: no downloads; only files already stored or found in `TELESRV_SPEECH_MODELS_DIR` are served. |
| `TELESRV_SPEECH_MODELS_BASE_URL` | URL / empty | A mirror laid out as `<base>/<commit>/models/<file>`. Empty: `https://raw.githubusercontent.com/dkaraush/tinyasr`. Must be an absolute http(s) URL without userinfo, query or fragment. |
| `TELESRV_SPEECH_MODELS_DIR` | path / empty | Checked before any download: `<dir>/<commit>/<file>` or `<dir>/<file>` (for example `en-ru-uk.tzf.gz`), used when its sha256 matches the manifest. |

## 8. Read-model and auth-key caches

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_TEMP_KEY_CACHE_MAX_ENTRIES` | int / `262144` | Router temporary→permanent auth-key binding cache capacity. |
| `TELESRV_TEMP_KEY_CACHE_TTL` | duration / `30m` | Recheck period; exact bind/revoke invalidation handles normal writes, while TTL covers cross-process/exception paths. |
| `TELESRV_CHANNEL_ROW_CACHE_MAX` | int / `50000` | Shared channel-row cache capacity. `<=0` disables both cache and its LISTEN/NOTIFY listener. |
| `TELESRV_CHANNEL_MEMBER_CACHE_MAX` | int / `100000` | Channel member/access read-model cache capacity; `<=0` disables it. |
| `TELESRV_CHANNEL_DIALOG_CACHE_MAX` | int / `100000` | Viewer/channel dialog projection cache capacity; `<=0` disables it. |
| `TELESRV_CHANNEL_BOOST_CACHE_MAX` | int / `100000` | Channel boost read-model cache capacity; `<=0` disables it. |
| `TELESRV_CHANNEL_BOOST_CACHE_TTL` | duration / `10s` | Maximum stale window if a boost invalidation notification is missed. |

## 9. Outbox, push, limits, retention, and GC

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_OUTBOX_WORKERS` | int / `4` | Concurrent outbox workers. Stable logical sharding preserves per-user pts order. |
| `TELESRV_OUTBOX_BATCH` | int / `100` | Maximum rows claimed per poll. Larger batches improve throughput but increase DB/push bursts. |
| `TELESRV_OUTBOX_INTERVAL` | duration / `200ms` | Delay between outbox claims. |
| `TELESRV_OUTBOX_LEASE_TIMEOUT` | duration / `30s` | Time before a `dispatching` row can be reclaimed. Must exceed worst-case batch delivery time. |
| `TELESRV_OUTBOX_POISON_RETENTION` | duration / `1m` | Diagnostic retention for terminal failed delivery heads; durable update events remain recoverable through difference. |
| `TELESRV_OUTBOX_POISON_CLEANUP_INTERVAL` | duration / `15s` | Cleanup interval for terminal failed heads, independent of large-table retention. |
| `TELESRV_OUTBOUND_PUSH_TIMEOUT` | duration / `200ms` | Maximum wait for best-effort online update enqueue. |
| `TELESRV_SEND_RATE_LIMIT` | int / `30` | Per-account messages per send window; `<=0` disables send limiting. |
| `TELESRV_SEND_RATE_WINDOW` | duration / `1m` | Send-rate window. |
| `TELESRV_CATCHUP_RATE_LIMIT` | int / `0` | Per-user difference/catch-up RPCs per window; `<=0` disables the gate. |
| `TELESRV_CATCHUP_RATE_WINDOW` | duration / `1m` | Catch-up rate-limit window. |
| `TELESRV_CHANNEL_NUDGE_MAX_TARGETS` | int / `0` | Maximum targets for one channel fan-out nudge; `<=0` uses the built-in default. |
| `TELESRV_UPDATE_EVENT_RETENTION` | duration / `168h` | Durable update-log retention. Cleanup only removes events covered by protocol-safe watermarks/state. |
| `TELESRV_BOT_API_UPDATE_RETENTION` | duration / `24h` | Maximum Bot API update queue retention; acknowledged rows also have a shorter fixed grace period. |
| `TELESRV_ORPHAN_AUTH_KEY_RETENTION` | duration / `24h` | Minimum retention for handshake-created keys with no authorization/temp binding/active connection. |
| `TELESRV_RETENTION_INTERVAL` | duration / `1h` | General retention worker interval. |
| `TELESRV_RETENTION_BATCH` | int / `10000` | Maximum rows deleted by one general retention batch. |
| `TELESRV_PUBLIC_CHANNELS_LIMIT_DEFAULT` | int / `5` | Telegram's "public links" limit: how many public channels/supergroups (an editable username set) one account may own as creator. Advertised as app config `channels_public_limit_default`. Creating a channel never fails; `channels.checkUsername` / `channels.updateUsername` making a private channel public, and transferring a public channel (`messages.editChatCreator`) to an owner already at the limit, return `CHANNELS_ADMIN_PUBLIC_TOO_MUCH`, after which clients list `channels.getAdminedPublicChannels` (the user's owned public channels; `check_limit` returns the same error) to offer revoking a link. Collectible usernames do not count. Owners already above the limit keep their links. Range `1..200`. |
| `TELESRV_PUBLIC_CHANNELS_LIMIT_PREMIUM` | int / `20` | Same limit for Premium accounts (app config `channels_public_limit_premium`). Must be `>= TELESRV_PUBLIC_CHANNELS_LIMIT_DEFAULT` and `<= 200`. Note `TELESRV_PREMIUM_GRANT_MONTHS` gives new accounts Premium, and with it this limit, for that period. |
| `TELESRV_UPLOAD_MAX_FILE_BYTES_DEFAULT` | int64 / `268435456` (256 MB) | Largest single uploaded file (sum of all its parts) for accounts without Premium. Enforced on `upload.saveFilePart`/`upload.saveBigFilePart` (a part index or `file_total_parts` beyond `ceil(limit/524288)` returns `FILE_PARTS_INVALID`) and when the upload is turned into media (`FILE_TOO_BIG`). Advertised as app config `upload_max_fileparts_default = ceil(limit/524288)`. Range `1..4194304000`. Set in the admin panel under Storage & Media ("Max file size"). |
| `TELESRV_UPLOAD_MAX_FILE_BYTES_PREMIUM` | int64 / `1073741824` (1 GB) | Same limit for Premium accounts (`upload_max_fileparts_premium`). Must be `>= _DEFAULT` and `<= 4194304000`. Admin panel: Storage & Media, "Max file size with Premium". These two replace the retired single-tier `TELESRV_STORAGE_MAX_UPLOAD_FILE_BYTES`: owpengram-ctl (at startup) and the admin panel (on any settings save) move a positive old value into `_DEFAULT`, and `max(old, 1 GB)` into `_PREMIUM`, for whichever of the two is not set yet, then delete the old line; the previous file is kept as `.env.pre-migrate-<time>`. A server that still finds the old key logs a deprecation warning and applies it for that run. |
| `TELESRV_CHANNELS_LIMIT_DEFAULT` | int / `500` | Channels and supergroups (not left) one account without Premium may be a member of (app config `channels_limit_default`). Joining (`channels.joinChannel`), accepting an invite link (`messages.importChatInvite`), joining a shared folder, and creating a channel or group (`channels.createChannel`, `messages.createChat`) at the limit return `CHANNELS_TOO_MUCH`; adding a user who is at the limit (`channels.inviteToChannel`, approving a join request) returns `USER_CHANNELS_TOO_MUCH` (with several invitees, the ones at the limit are skipped). Bots are exempt. Range `1..100000`. |
| `TELESRV_CHANNELS_LIMIT_PREMIUM` | int / `1000` | Same limit for Premium accounts (`channels_limit_premium`). `>= _DEFAULT`, `<= 100000`. |
| `TELESRV_DIALOG_FILTERS_LIMIT_DEFAULT` | int / `10` | Chat folders one account without Premium may have (`dialog_filters_limit_default`). Creating one more (`messages.updateDialogFilter` with a new id, joining a shared folder) returns `DIALOG_FILTERS_TOO_MUCH`; existing folders can still be edited. Range `1..100`. |
| `TELESRV_DIALOG_FILTERS_LIMIT_PREMIUM` | int / `30` | Same limit for Premium accounts (`dialog_filters_limit_premium`). `>= _DEFAULT`, `<= 100`. |
| `TELESRV_DIALOG_FILTERS_CHATS_LIMIT_DEFAULT` | int / `100` | Chats in one folder for accounts without Premium (`dialog_filters_chats_limit_default`): pinned + included chats, and separately excluded chats. A folder edit that grows past the limit returns `FILTER_INCLUDE_TOO_MUCH`; a folder already above it (Premium expired) may be saved without growing. Range `1..200`. |
| `TELESRV_DIALOG_FILTERS_CHATS_LIMIT_PREMIUM` | int / `200` | Same limit for Premium accounts (`dialog_filters_chats_limit_premium`). `>= _DEFAULT`, `<= 200`. |
| `TELESRV_CAPTION_LENGTH_LIMIT_DEFAULT` | int / `1024` | Media caption characters for accounts without Premium and for bots (`caption_length_limit_default`). `messages.sendMedia`, `messages.sendMultiMedia`, scheduled media and `messages.editMessage` of a media message return `MEDIA_CAPTION_TOO_LONG` above it; the Bot API caption parameter uses the same value. Range `1..4096`. |
| `TELESRV_CAPTION_LENGTH_LIMIT_PREMIUM` | int / `4096` | Same limit for Premium accounts (`caption_length_limit_premium`). `>= _DEFAULT`, `<= 4096`. |
| `TELESRV_SAVED_GIFS_LIMIT_DEFAULT` | int / `200` | Saved GIFs for accounts without Premium (`saved_gifs_limit_default`). Saving one more at the limit replaces the oldest; an account above its limit (Premium expired) keeps its GIFs and each new one replaces the oldest. Range `1..1000`. |
| `TELESRV_SAVED_GIFS_LIMIT_PREMIUM` | int / `400` | Same limit for Premium accounts (`saved_gifs_limit_premium`). `>= _DEFAULT`, `<= 1000`. |
| `TELESRV_STICKERS_FAVED_LIMIT_DEFAULT` | int / `5` | Favourite stickers for accounts without Premium (`stickers_faved_limit_default`), same replace-the-oldest rule as saved GIFs. Range `1..200`. |
| `TELESRV_STICKERS_FAVED_LIMIT_PREMIUM` | int / `10` | Same limit for Premium accounts (`stickers_faved_limit_premium`). `>= _DEFAULT`, `<= 200`. |
| `TELESRV_DIALOGS_PINNED_LIMIT_DEFAULT` | int / `5` | Pinned chats in the main list for accounts without Premium (`dialogs_pinned_limit_default`). Pinning one more returns `PINNED_DIALOGS_TOO_MUCH`; reordering an existing larger set is allowed. Range `1..100`. |
| `TELESRV_DIALOGS_PINNED_LIMIT_PREMIUM` | int / `10` | Same limit for Premium accounts (`dialogs_pinned_limit_premium`). `>= _DEFAULT`, `<= 100`. |
| `TELESRV_DIALOGS_FOLDER_PINNED_LIMIT_DEFAULT` | int / `100` | Pinned chats in the archive for accounts without Premium (`dialogs_folder_pinned_limit_default`). Range `1..200`. |
| `TELESRV_DIALOGS_FOLDER_PINNED_LIMIT_PREMIUM` | int / `200` | Same limit for Premium accounts (`dialogs_folder_pinned_limit_premium`). `>= _DEFAULT`, `<= 200`. |
| `TELESRV_SAVED_DIALOGS_PINNED_LIMIT_DEFAULT` | int / `5` | Pinned Saved Messages chats for accounts without Premium (`saved_dialogs_pinned_limit_default`). Pinning one more returns `PINNED_TOO_MUCH`. Range `1..100`. |
| `TELESRV_SAVED_DIALOGS_PINNED_LIMIT_PREMIUM` | int / `100` | Same limit for Premium accounts (`saved_dialogs_pinned_limit_premium`). `>= _DEFAULT`, `<= 100`. |
| `TELESRV_ABOUT_LENGTH_LIMIT_DEFAULT` | int / `70` | Profile bio characters for accounts without Premium (`about_length_limit_default`). A changed bio above it returns `ABOUT_TOO_LONG`; an existing longer bio is kept. Range `1..255`. |
| `TELESRV_ABOUT_LENGTH_LIMIT_PREMIUM` | int / `140` | Same limit for Premium accounts (`about_length_limit_premium`). `>= _DEFAULT`, `<= 255`. |

All two-tier limits (`TELESRV_*_LIMIT_DEFAULT/_PREMIUM`, `TELESRV_UPLOAD_MAX_FILE_BYTES_*`) must be base-10
integers; Load refuses anything else. The effective values are installed at startup as `domain.CurrentPremiumLimits()`,
which every enforcement point and the app config read, so clients always see the enforced numbers. Every limit only gates
new actions: when Premium expires an account keeps what it already has and is only blocked from adding more.

Moderation report/evidence/case/decision/action/appeal rows are durable audit facts and are not removed by the
general retention worker. The same worker deletes expired sponsored impressions and appeal links in bounded seek
batches, and deletes auth-delivery diagnostics and client telemetry after their fixed 30-day privacy retention.
The raw appeal token is never persisted. Production reverse proxies must expose only `/appeal/<token>` to the
public-link listener, preserve HTTPS in `TELESRV_PUBLIC_BASE_URL`, cap request bodies, and must not log the tokenized
path. `TELESRV_PUBLIC_BASE_URL` must resolve to that proxy for moderation freeze actions.

## 10. Premium and Stars development grants

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_PREMIUM_GRANT_MONTHS` | int / `3` | Premium months granted to newly registered users; `0` disables new grants. Existing migration backfills are unaffected. |
| `TELESRV_STARS_STARTING_GRANT` | int64 / `1000` | Idempotent lazy starting Stars balance for all accounts; `0` disables automatic grant. |
| `TELESRV_STARS_MONTHLY_CLAIM_AMOUNT` | int64 / `100` | Stars the built-in @premiumbot's `/claim` command grants once per `TELESRV_STARS_MONTHLY_CLAIM_INTERVAL`; `<=0` disables the command. |
| `TELESRV_STARS_MONTHLY_CLAIM_INTERVAL` | duration / `720h` | Cooldown between successful `/claim` uses, counted from the previous claim. |
| `TELESRV_PREMIUM_SWEEP_INTERVAL` | duration / `1m` | Expired-premium cleanup/push interval. Read paths derive expiry independently. |
| `TELESRV_PREMIUM_SWEEP_BATCH` | int / `500` | Maximum expired premium rows processed per sweep. |

### 10.1 Premium-only features (server-enforced)

Features Telegram reserves for Premium are enforced by the server with Telegram's rules and error strings, so the official clients show their usual Premium offer. Expiry is graceful: nothing stored is rewritten when Premium lapses; only new actions are checked, and Premium-only appearance is projected as the default. Bots are never Premium; the built-in system accounts are exempt.

- **Custom emoji in messages**: `messageEntityCustomEmoji` from a sender without Premium is dropped (the message is sent with the plain fallback emoji, not rejected) on send, media/album captions, scheduled messages, edits, quick reply templates and the Bot API. Allowed without Premium: Saved Messages, emoji whose document is marked `free`, and emoji from the supergroup's own emoji pack.
- **Name/profile colours** (`account.updateColor`): Premium-only, as on Telegram. Without Premium only a reset to the default is accepted; any colour, background emoji or profile colour returns `PREMIUM_ACCOUNT_REQUIRED`. After expiry the stored colours stay but are shown as the default (no name colour, no emoji, no profile colour); renewing Premium brings them back.
- **Message effects**: effects whose catalog entry is `premium_required` return `PREMIUM_ACCOUNT_REQUIRED` for senders without Premium (Bot API bots may use every effect).
- **Stories**: the limits below on the user's own stories (`STORIES_TOO_MUCH`, `STORY_SEND_FLOOD_WEEKLY_<unix time>`, `STORY_SEND_FLOOD_MONTHLY_<unix time>`, also answered by `stories.canSendStory`), caption length (`MEDIA_CAPTION_TOO_LONG`), reaction areas, and `PREMIUM_ACCOUNT_REQUIRED` for 6h/12h/48h lifetimes (24h is free). Links and formatting in a non-premium caption are dropped (`stories_entities` = `premium`).
- **Voice-to-text**: Premium is unlimited; other accounts get a weekly trial (rolling 7 days, a message already counted is free to ask again). Answers carry `trial_remains_num` / `trial_remains_until_date`; an exhausted trial returns `FLOOD_WAIT_<seconds>` (what Telegram Android/iOS read as the trial cooldown) and the app config carries the account's `transcribe_audio_trial_cooldown_until`; a longer message than the trial maximum returns `MSG_VOICE_TOO_LONG`; bots get `PREMIUM_ACCOUNT_REQUIRED`.
- Video profile pictures need no gate: Telegram lets everybody set one; clients animate a Premium user's video avatar in chat lists based on `user.premium`.

Every limit is also advertised in `help.getAppConfig` under Telegram's key (named in brackets). Premium values must be `>=` the default ones.

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_STORIES_ACTIVE_LIMIT_DEFAULT` | int / `3` | Active stories without Premium (`story_expiring_limit_default`, also `stories_all_active_limit_default`). |
| `TELESRV_STORIES_ACTIVE_LIMIT_PREMIUM` | int / `100` | Same with Premium (`story_expiring_limit_premium`). |
| `TELESRV_STORIES_WEEKLY_LIMIT_DEFAULT` | int / `7` | Stories posted per rolling 7 days without Premium (`stories_sent_weekly_limit_default`). Deleted stories still count. |
| `TELESRV_STORIES_WEEKLY_LIMIT_PREMIUM` | int / `700` | Same with Premium (`stories_sent_weekly_limit_premium`). |
| `TELESRV_STORIES_MONTHLY_LIMIT_DEFAULT` | int / `30` | Stories posted per rolling 30 days without Premium (`stories_sent_monthly_limit_default`). |
| `TELESRV_STORIES_MONTHLY_LIMIT_PREMIUM` | int / `3000` | Same with Premium (`stories_sent_monthly_limit_premium`). |
| `TELESRV_STORY_CAPTION_LIMIT_DEFAULT` | int / `200` | Story caption characters without Premium (`story_caption_length_limit_default`). |
| `TELESRV_STORY_CAPTION_LIMIT_PREMIUM` | int / `2048` | Same with Premium (`story_caption_length_limit_premium`); at most `4096`. |
| `TELESRV_STORY_SUGGESTED_REACTIONS_LIMIT_DEFAULT` | int / `1` | Reaction areas on one story without Premium (`stories_suggested_reactions_limit_default`); more, up to the Premium limit, returns `PREMIUM_ACCOUNT_REQUIRED`, beyond it `LIMIT_INVALID`. |
| `TELESRV_STORY_SUGGESTED_REACTIONS_LIMIT_PREMIUM` | int / `5` | Same with Premium (`stories_suggested_reactions_limit_premium`). |
| `TELESRV_TRANSCRIBE_TRIAL_WEEKLY` | int / `2` | Voice/round messages an account without Premium may transcribe per rolling week (`transcribe_audio_trial_weekly_number`). `0` turns the trial off (Premium only). `0`–`1000`. |
| `TELESRV_TRANSCRIBE_TRIAL_DURATION_MAX` | int seconds / `300` | Longest message a trial transcription accepts (`transcribe_audio_trial_duration_max`). `1`–`86400`. |

### Composite account rating and collectible usernames

The account rating is gramsrv's own local score combining Stars received and spent, bounded account activity, and
moderation penalties; it does not claim to reproduce Telegram's private algorithm 1:1. The stored level is projected
through `userFull.stars_rating`, while `stars_my_pending_rating` and its activation date are exposed only to the
account itself so official clients can render the result without a patch. Profile reads only fetch a projection
already persisted by the background worker and reuse the existing 30-minute `userFull` projection cache; they never
recompute or write a rating synchronously. Every component remains separately explainable. Collectible (NFT)
usernames are minted by the operator; no external marketplace, wallet or chain node is configured or contacted.

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_RATING_ENABLED` | bool / `true` | Enables the local composite rating and client level projection. Disabled refuses rating writes and leaves client rating flags unset. |
| `TELESRV_RATING_PENDING_DELAY` | duration / `24h` | How long a local rating increase stays pending before it becomes the visible admin level. A decrease is always applied immediately, so a penalty is never delayed. `0` applies every change at once; must be `0..720h`. |
| `TELESRV_RATING_RECOMPUTE_INTERVAL` | duration / `15m` | Background recompute worker interval; must be positive. |
| `TELESRV_RATING_RECOMPUTE_BATCH` | int / `500` | Stale projections recomputed per cycle; must be `1..10000`. |
| `TELESRV_RATING_STALE_AFTER` | duration / `6h` | Projection age after which the worker recomputes a user; must be positive. |
| `TELESRV_RATING_WEIGHT_STARS_RECEIVED_PERMILLE` | int64 / `1000` | Weight of Stars credited to the account (gifts, reactions, paid messages received), in permille of the raw amount. |
| `TELESRV_RATING_WEIGHT_STARS_SPENT_PERMILLE` | int64 / `250` | Weight of Stars the account spent, in permille. Spending is a weaker signal than receiving. |
| `TELESRV_RATING_WEIGHT_MESSAGE_SENT` | int64 / `1` | Score per sent message. |
| `TELESRV_RATING_WEIGHT_ACCOUNT_AGE_DAY` | int64 / `2` | Score per day of account age. |
| `TELESRV_RATING_WEIGHT_GIFT_RECEIVED` | int64 / `25` | Score per collectible gift held. |
| `TELESRV_RATING_WEIGHT_MODERATION_CASE` | int64 / `150` | Penalty magnitude per upheld moderation case; the formula subtracts it. |
| `TELESRV_RATING_WEIGHT_SCAM_PENALTY` | int64 / `5000` | Flat penalty magnitude for the scam flag. |
| `TELESRV_RATING_WEIGHT_FAKE_PENALTY` | int64 / `5000` | Flat penalty magnitude for the fake flag. |
| `TELESRV_RATING_ACTIVITY_CAP` | int64 / `5000` | Upper bound of the activity component so activity alone cannot outweigh Stars and moderation; `0` leaves it uncapped. |
| `TELESRV_COLLECTIBLE_USERNAME_URL_TEMPLATE` | URL template / empty | Landing URL recorded on a minted collectible username when the mint command carries no explicit URL. Empty derives `<TELESRV_PUBLIC_BASE_URL>/nft/username/<username>`. A configured template must be an absolute http(s) URL without userinfo; it may carry the `{username}` placeholder, and without it the name is appended as the last path segment. |
| `TELESRV_COLLECTIBLE_USERNAME_SALES_ENABLED` | bool / `true` | Sells collectible usernames for Stars in the built-in @PremiumBot (main menu → Usernames). `false` hides the button, answers stale buttons with a toast and declines still-open invoices at checkout, so nothing is charged. Stars only, no TON/Fragment. |
| `TELESRV_STARS_PAID_ONLY_PREMIUM_AND_USERNAMES` | bool / `false` | Premium and @PremiumBot collectible usernames can be paid only with Stars bought for real money (`crypto_purchase`, `donation_deposit` ledger credits). The budget is those credits minus what the account already spent on Premium and @PremiumBot invoices, net of refunds; it is checked under the buyer's balance lock. Free Stars (starting grant, `/claim`) and Stars received from other users still pay for gifts and everything else. A refused payment answers `BALANCE_TOO_LOW`; @PremiumBot shows the bought-Stars budget and explains the rule. |
| `TELESRV_STARS_PAID_ONLY_BOT_PAYMENTS` | bool / `false` | Every payment a user makes to a bot or a channel (bot invoices, invoice links, Stars subscriptions to bots and channels and their renewals, later paid media) can be paid only with Stars bought for real money. The purchased budget is shared with `TELESRV_STARS_PAID_ONLY_PREMIUM_AND_USERNAMES`: bought credits minus Premium and every bot/channel payment, net of refunds, checked under the payer's balance lock. A refused payment answers `BALANCE_TOO_LOW`, the payment form says how many bought Stars the user has, and a popup explains the rule. Paid reactions are not affected. |
| `TELESRV_STARREF_ENABLED` | bool / `true` | Bot affiliate programs (BotFather → Bot Settings → Affiliate Program; "Earn Stars" / affiliate programs in the clients). `false` sends `starref_program_allowed=false` and `starref_connect_allowed=false` in the app config so clients hide the screens, hides programs in bot profiles, refuses `bots.updateStarRefProgram` and `payments.connectStarRefBot` (empty lists for the other affiliate methods), binds no new referrals and pays no commission on new payments. Commissions already on hold are still released, and history keeps showing past commissions. |
| `TELESRV_STARS_EARNINGS_HOLD_DAYS` | int / `21` | What a bot or a channel earns from users (invoices, invoice links, subscriptions, paid reactions) stays pending this many days before it becomes available. Bots spend (gifts, Premium) only the available part; refunds can use either part. Revenue screens show both. `0..365`; `0` releases at once. Existing ledger rows are available immediately. |
| `TELESRV_COLLECTIBLE_USERNAME_PRICES` | list / `4:1000,5:500,6:300,7:200,9:100` | @PremiumBot price by name length as `length:stars,...`; each entry prices names from that length up to the next entry (default: 4 chars 1000, 5 → 500, 6 → 300, 7–8 → 200, 9+ → 100). Lengths must be 4..32 and ascending, prices 1..1000000000; an invalid list fails startup. Names shorter than the first entry are not for sale, and names in `TELESRV_RESERVED_USERNAMES` or ending in `bot` (bot-only) are never sold. |

All rating weights are non-negative magnitudes and are validated even when the feature is disabled, so enabling it
later is not the moment a typo is discovered. The defaults above are exactly the shipped domain formula, so behaviour
is identical whether or not these keys are set. The final score is clamped at zero: penalties can erase a rating but
never invert it.

**Collectible username prices are stored in the smallest units of their currency**, because that is what
`fragment.collectibleInfo` carries: `amount` is "the total price in the smallest units of the currency (integer, not
float/double)" and `crypto_amount` likewise. So `USD 1000` is ten dollars, `TON 900` is 900 nanotons, and `XTR 1000` is
a thousand Stars, since Stars have no subunit. Clients divide by that exponent before drawing the price. The admin panel
is the conversion boundary: prices are typed and displayed there in whole currency units and converted on the way to the
API, so an operator never has to count zeros. An integration writing to `/api/actions/mint-collectible-username`
directly is talking to the API, not the panel, and must send smallest units itself.

### Official platform verification

Official verification is the platform badge (`user.verified` / `channel.verified`): an application is filed through the
built-in `@verifybot`, decided in the admin panel, and an approval flips that one flag on that one peer record. It is
deliberately not the third-party `botVerification` icon, where an outside organisation attaches its own mark. The
application row is the durable audit subject and is never deleted, only moved through its status machine.

Every eligibility check runs twice: once when the application is filed and again, against a freshly loaded snapshot, at
the moment of approval. A target must exist, carry a public username, be controlled by the applicant (bot owner, or
channel creator/administrator), not already be verified, not be deleted/frozen/scam/fake, and not be a built-in system
entity. A target that changed between submission and review is refused at the second gate, so the review queue cannot
be used to grant a state the submission path forbids. The flag itself is written inside the decision transaction, so
"approved" and "target verified" commit together.

Submitted links (website, social, press) are validated as plain http(s) URLs to public hosts: credentials, non-web
schemes, non-standard ports, loopback, link-local, private and other reserved address space are all refused. **The
server never fetches a submitted link** — not at submission, not during review, not from the admin panel. That is a
deliberate anti-SSRF decision, and validation is the only thing ever done to an applicant-controlled URL.

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_VERIFICATION_ENABLED` | bool / `true` | Enables official verification. Disabled refuses every verification use case explicitly; peers already carrying the badge keep it, because the flag lives on the peer record. |
| `TELESRV_VERIFICATION_ALLOW_USER_TARGETS` | bool / `false` | Accepts plain user accounts as verification subjects. Off by default: the official process verifies a public presence (bot, public channel, public supergroup), and a private account has nothing to check. |
| `TELESRV_VERIFICATION_REJECT_COOLDOWN` | duration / `720h` | Wait imposed on an applicant/target pair after a rejection, measured from the decision so a slow review never shortens it. `0` disables it; must be `0..8760h`. |
| `TELESRV_VERIFICATION_APPLY_RATE_LIMIT` | int / `3` | Applications one applicant may create per window. `0` disables the budget; must be non-negative. |
| `TELESRV_VERIFICATION_APPLY_RATE_WINDOW` | duration / `24h` | Window for the creation budget. Must be positive whenever the limit is set: a positive limit with a zero window is a limiter that never refills. |
| `TELESRV_VERIFICATION_BOT_RATE_LIMIT` | int / `30` | `@verifybot` dialog rate per applicant, independent of how many applications are actually created. `0` disables it. |
| `TELESRV_VERIFICATION_BOT_RATE_WINDOW` | duration / `1m` | Window for the bot dialog rate; must be positive whenever that limit is set. |
| `TELESRV_VERIFICATION_NOTIFY_INTERVAL` | duration / `15s` | Applicant-notification worker interval; must be positive. A decision commits with its outbox row, never with a message send, so delivery is a separate retrying cycle over durable rows. |
| `TELESRV_VERIFICATION_NOTIFY_BATCH` | int / `50` | Outbox rows delivered per cycle; must be `1..500`. |
| `TELESRV_VERIFICATION_MAX_ACTIVE_PER_USER` | int / `3` | Applications one applicant may keep open (draft, submitted, in review) at once. `0` disables the cap; must be `0..50`. |

The defaults ship the feature on with the official bar in place, so no existing deployment changes behaviour: user
accounts are not accepted, a rejection costs a month, and an applicant can neither flood the queue nor keep an
unbounded number of applications open. Every value is validated even when the feature is disabled, so enabling it
later is not the moment a typo is discovered.

### Third-party bot verification

Third-party verification is the other badge (`botVerification`, projected onto `user.bot_verification_icon`,
`channel.bot_verification_icon`, `userFull.bot_verification`, `channelFull.bot_verification`,
`chatInvite.bot_verification`, and advertised by `botInfo.verifier_settings`): an outside organisation running a
**verifier bot** marks peers with its own icon and description. The operator grants verifier status to a bot; the bot
then applies its mark through `bots.setCustomVerification`, or through the application queue its own dialog drives. It is
never a second route to the platform checkmark above, and the two mechanisms never read or write each other's state.

The icon is a custom emoji **document id**, and clients resolve it through `messages.getCustomEmojiDocuments`. An id
that names no fetchable custom emoji document therefore renders as *nothing at all*: the badge is invisible, the peer
looks unverified, and the only place the mark exists is the database. That is why the icon catalogue is operator-curated
and validated against real documents before anything is written — both when an entry is added and when a verifier is
granted an icon.

Every mutation re-derives "may this bot verify right now?" from the stored verifier row, so the per-verifier kill switch
takes effect immediately on the RPC path *and* on the review path: an application approved after the switch was flipped
is refused rather than granted. A verifier bot may only be driven by itself or by its owner, and an applicant may only
file for a peer it controls (bot owner, channel creator, or an administrator carrying `change_info`). Approvals and
revocations move the mark inside the store's decision transaction, so an approved application can never exist without
its mark.

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_BOT_VERIFICATION_ENABLED` | bool / `true` | Enables third-party bot verification. Disabled refuses every mutation explicitly (grants, revocations, applications, catalogue edits) while marks already granted keep projecting: blanking one verifier's badges is what its per-verifier kill switch is for. A deployment that wants the pre-feature wire shape leaves the service unwired instead. |
| `TELESRV_BOT_VERIFICATION_MAX_PER_VERIFIER` | int / `10000` | Peers one verifier bot may mark. Verifier status is granted per deployment rather than earned per peer, so an unbounded verifier would be an unbounded badge printer. Spent only on a *new* mark — an existing one stays re-describable at the bound. `0` disables the service bound and leaves only the storage bound, which is also the maximum accepted (`10000`). |
| `TELESRV_BOT_VERIFICATION_REQUEST_RATE_LIMIT` | int / `5` | Verification applications one applicant may file per window, across all verifier bots. Spent last among the creation checks, so a refused application costs no budget. `0` disables it; must be non-negative. |
| `TELESRV_BOT_VERIFICATION_REQUEST_RATE_WINDOW` | duration / `24h` | Window for the application budget. Must be positive whenever the limit is set: a positive limit with a zero window is a limiter that never refills. |

The application budget is deliberately looser than the official one (`TELESRV_VERIFICATION_APPLY_RATE_LIMIT=3`): a
deployment can run several verifier companies, and filing with a second one is not a retry of the first. Both keys are
validated even when the feature is disabled, and the per-verifier bound is checked against the storage bound, so a key
that cannot do what it says fails startup instead of being silently unreachable.

### 10.2 Crypto payments (Stars bought with crypto)

Users buy Stars with crypto through **NOWPayments** (a hosted payment processor) from the apps' own *Top Up Balance* / *Gift Stars* screens (a checkout page on the server, `/pay/<token>`, that hands the buyer to NOWPayments' payment page) and in @premiumbot. NOWPayments notifies the server (IPN at `<checkout origin>/pay/nowpayments/ipn`), and the Stars are credited through the ordinary Stars ledger (reason `crypto_purchase`), once per invoice. The server holds no coins and no wallet keys; the server's own receiver (server wallet, chain watchers, withdrawals) was removed. Premium is still bought with Stars. Setup and testing: [crypto-payments.md](crypto-payments.md).

Only two crypto settings live in `.env`:

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_CRYPTOPAY_WALLET_KEY` | secret / empty | Encryption key (AES-256-GCM) of the NOWPayments API key and IPN secret, which are stored encrypted in the database (the name is kept from the removed server wallet). Generated and **appended to this config file** when the credentials are first saved in the admin panel; back it up with the database. Missing or invalid is never fatal: the stored credentials cannot be opened, crypto payments stay off and the panel says why (enter the credentials again). Masked in the settings editor. |
| `TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL` | origin / see description | Origin (scheme, host, optional port; no path) of the checkout page: the payment form's url is `<origin>/pay/<token>`. Empty: the origin of `TELESRV_PUBLIC_WEB_BASE_URL` when that is set (non-empty) in `.env` or the environment and its host differs from the `TELESRV_PUBLIC_BASE_URL` host; otherwise `TELESRV_PUBLIC_BASE_URL`. Why not the public base host: the apps treat it as their t.me and turn its links into in-app links, so Telegram Desktop closed the payment window about a second after it opened. Both the MTProto/web client listener (`TELESRV_LISTEN`) and the public link listener (`TELESRV_PUBLIC_LINK_WEB_ADDR`) serve `/pay/`; the reverse proxy for the chosen host must pass `/pay/` through. An unusable value is ignored (the default is used) and reported in the log and the admin panel. |

**Everything else is configured in the admin panel only** (*Economy → Crypto payments → Settings*, permission `premium manage`). Values are stored in the database (`cryptopay_provider_settings`, `cryptopay_settings`), audited (`cryptopay.set_provider`, `cryptopay.set_settings`) and applied in-process without a restart:

| Panel setting | Built-in default | Format and constraints |
|---|---|---|
| On/off | off | Turns the apps' Top Up packages and the @premiumbot "Buy Stars" button on. Needs the NOWPayments API key and IPN secret. Off: payments already made are still credited. |
| NOWPayments API key / IPN secret | none | From the NOWPayments account; shown only as a short hint. |
| Sandbox | off | NOWPayments' test environment (its own account and keys). |
| Fees paid by the buyer | on | NOWPayments' fees are added to the price. |
| Payout currency | `usdtsol` | The NOWPayments account's payout currency (a NOWPayments ticker); the minimum payment is measured for it. |
| Stars packages | Telegram's 15 packages at a quarter of its USD prices: `100:0.51,150:0.75,250:1.21,350:1.67,500:2.37,750:3.50,1000:4.70,1500:7.00,2500:11.75,5000:23.25,10000:46.75,25000:117.25,50000:232.25,100000:464.75,150000:699.75` | Packages `stars:usd` (at most 20). Real default prices, used on mainnet too; set your own to change them. Every package list uses them: the apps' Top Up and Gift Stars screens, the checkout page and @premiumbot. The list starts at its minimum payment, checked every 6 h for the coins enabled on the NOWPayments account and its payout currency: the highest minimum among the popular coins (BTC, ETH, USDT and USDC on their main networks, TON, TRX, LTC, SOL, BNB, DOGE; the cheapest coin's when none is enabled) × 1.10. Packages below it are not offered; a minimum package at the next package's per-Star price (whole 50s of Stars) fills the gap. Only the popular coins are asked (spaced, 5xx retried); a coin that cannot be checked does not cancel the floor. Before the first check (after a restart) or while NOWPayments cannot be asked, the floor is the last one measured, else a built-in $12.00. @premiumbot sells this same list. |

**Crypto settings never stop the server:** an invalid stored value leaves crypto payments off, with an `ERROR` log line and the reason in the panel.

**Removed `.env` keys.** `TELESRV_CRYPTOPAY_ENABLED`, `_CHAINS`, `_RPC_URL`, `_XPUB`, `_CONFIRMATIONS`, `_EXPLORER_URL`, `_TOKENS`, `_PACKAGES`, `_RATES`, `_INVOICE_TTL`, `_POLL_INTERVAL` and `_LATE_WINDOW` (all for the removed server wallet) are no longer read. If one is still set, the server starts normally and logs one `config: deprecated setting` warning naming them (never their values); delete the lines.

Invoice states: `pending` → `seen` (paid, not finished at NOWPayments) → `credited`; also `expired`, and `underpaid` (partially paid) / `paid` (a repeated deposit), which need a manual check. Crediting is idempotent per invoice (`cryptopay_credits` row in the same transaction as the ledger credit). Account deletion keeps the invoices for accounting but detaches them (`user_id = 0`) and never credits them; the admin panel's Crypto payments page lists invoices (those of the removed server wallet as *server wallet (removed)*) and can credit or resolve one by hand.

### 10.3 Monetization switch (messaging-only server)

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_MONETIZATION_ENABLED` | bool / `true` | One switch for every paid feature. `false` makes the server messaging-only, as described below. Restart after changing it. |

With `TELESRV_MONETIZATION_ENABLED=false`:

- **The apps hide the paid features.** `help.getAppConfig` carries `premium_purchase_blocked=true`, `stars_purchase_blocked=true`, `stargifts_blocked=true`, `stars_gifts_enabled=false`, `giveaway_gifts_purchase_available=false`, `premium_gift_attach_menu_icon=false`, `premium_gift_text_field_icon=false`, `enable_gifts_in_profile=false`, `channel_revenue_withdrawal_enabled=false`, `stars_paid_messages_available=false`, `starref_program_allowed=false`, `starref_connect_allowed=false`, `wallet_available=false`, `stargifts_stars_resale="hidden"`, `stargifts_ton_resale="hidden"`, `stargifts_fragment_resale_enabled=false`, `stargifts_fixed_sale_enabled=false`, `stars_resale_ton_topup_enabled=false`, `onchain_stargift_offers_enabled=false`, `stars_spend_topup_invoice_disabled=true`, `stars_suggested_post_amount_max=0` and `ton_suggested_post_amount_max=0` (suggested posts stay, free only), over the code default and any database row, under a new hash so cached apps refetch. The `*_amount_max` limits of paid reactions, paid messages, paid media, subscriptions and group call messages are left as they are on purpose: `0` there crashes Telegram Desktop's paid-message slider and breaks sliders on iOS and Web K. `channelFull` drops `paid_media_allowed`, `paid_reactions_available`, `can_view_stars_revenue`, `can_view_revenue`, `stargifts_available` and the paid-messages price (`paid_messages_available` stays on a channel with Direct Messages, which share it). An account's own privacy settings show no paid-messages price and no gift button.
- **The server refuses the paid calls** with `400 MONETIZATION_DISABLED` (no app special-cases it, so none of them starts a top-up, retry or upsell): `payments.getPaymentForm`, `sendPaymentForm`, `validateRequestedInfo`, `sendStarsForm`, `exportInvoice`, `assignAppStoreTransaction`, `assignPlayMarketTransaction`, `applyGiftCode`, `launchPrepaidGiveaway`, `fulfillStarsSubscription`, `upgradeStarGift`, `transferStarGift`, `convertStarGift`, `craftStarGift`, `updateStarGiftPrice`, `updateStarGiftOnchainPrice`, `sendStarGiftOffer`, `sendStarGiftOnchainOffer`, `acceptStarGiftOnchainOffer`, `buyStarGiftOnchain`, `depositStarGift`, `withdrawStarGift`, `getStarGiftWithdrawalUrl`(`Legacy`), `getStarsRevenueWithdrawalUrl`, `withdrawStarsRevenueToWallet`, `connectStarRefBot`, `createOnrampSession`, `getOnrampQuote`, `bots.updateStarRefProgram`, `messages.sendPaidReaction`; accepting a gift offer (`payments.resolveStarGiftOffer` without `decline`); sending `inputMediaPaidMedia`; a priced subscription invite link; a paid-messages price above 0 (`channels.updatePaidMessagesPrice`). The Bot API refuses `sendInvoice`, `createInvoiceLink`, `sendPaidMedia`, `sendGift`, `giftPremiumSubscription`, `upgradeGift`, `transferGift`, `convertGiftToStars`, `transferBusinessAccountStars` and `createChatSubscriptionInviteLink` with `400 Bad Request: MONETIZATION_DISABLED`.
- **Lists answer empty** instead of failing, so purchase screens neither loop nor hang: `payments.getStarsTopupOptions`, `getStarsGiftOptions`, `getStarsGiveawayOptions`, `getPremiumGiftCodeOptions`, `getStarGifts` (an empty catalog) and `getResaleStarGifts`.
- **Grants and sales stop:** `TELESRV_STARS_STARTING_GRANT`, `TELESRV_STARS_MONTHLY_CLAIM_AMOUNT` (@premiumbot's `/claim`), `TELESRV_COLLECTIBLE_USERNAME_SALES_ENABLED`, `TELESRV_STARREF_ENABLED` and `TELESRV_WALLET_ENABLED` are treated as off, whatever they say. @premiumbot offers no crypto Top Up. A price an account set for messages from non-contacts is not charged; the message is free.
- **Nothing is deleted.** Balances, transactions, gifts, subscriptions and payment records stay; reading them (`payments.getStarsStatus`, `getStarsTransactions`, `getSavedStarGifts`, ...) keeps working. Declining offers, cancelling subscriptions and refunds still work, and crypto payments already started are still credited. Stored prices and privacy values come back when the switch is turned on again. `TELESRV_PREMIUM_GRANT_MONTHS` is not affected: set it to `0` too if new accounts should not get Premium.
- **Admin panel:** the Economy section keeps only *Ratings*; *Premium*, *Stars*, *Payments*, *Gift catalog*, *Give gifts* and *Usernames* are hidden, and a direct link to one of them says monetization is off.

## 11. Private calls, group calls, TURN, SFU, and livestream

| Setting | Type / code default | Description and constraints |
|---|---|---|
| `TELESRV_CALL_RING_TIMEOUT` | duration / `90s` | Server fallback timeout for ringing/accepted private calls; should remain aligned with the client `callRingTimeoutMs`. |
| `TELESRV_CALL_TOMBSTONE_TTL` | duration / `60s` | Terminal-call tombstone window for idempotency and late RPC absorption. |
| `TELESRV_CALL_MAX_ACTIVE_PER_USER` | int / `4` | Maximum non-terminal private calls per user. Non-positive values are normalized by the phone service. |
| `TELESRV_CALL_REGISTRY_MAX_ENTRIES` | int / `10000` | Process-wide private-call registry hard limit. At capacity, new calls fail with `CALL_OCCUPY_FAILED`; established calls are never evicted by age. |
| `TELESRV_CALL_SIGNALING_MAX_BYTES` | int bytes / `65536` | Maximum payload for one `phone.sendSignalingData`. |
| `TELESRV_CALL_SIGNALING_RATE` | int / `50` | Signaling forwards per call per second; excess is silently dropped. |
| `TELESRV_CALL_EXPIRY_INTERVAL` | duration / `1s` | Call-expiry dispatcher polling interval. |
| `TELESRV_GROUPCALL_CHECK_TTL` | duration / `45s` | Participant liveness watermark expiry. Clients and the SFU reporter refresh it. |
| `TELESRV_GROUPCALL_SWEEP_INTERVAL` | duration / `10s` | Ghost-participant sweep interval. |
| `TELESRV_GROUPCALL_MAX_PARTICIPANTS` | int / `32` | Per-room participant cap for the current small-scale implementation. |
| `TELESRV_TURN_ENABLE` | bool / `true` | Enables embedded TURN/STUN relay data in private calls. False falls back to LAN/P2P-only behavior. |
| `TELESRV_TURN_UDP_PORT` | int / `12400` | Embedded TURN/STUN UDP listen port; must differ from the SFU port and be allowed through the firewall. |
| `TELESRV_TURN_ADVERTISE_IP` | string / empty | Client-reachable relay address. Empty falls back to SFU advertise IP, then general advertise IP. |
| `TELESRV_TURN_SECRET` | secret string / empty | HMAC secret for TURN REST credentials. Empty creates a process-random secret; multi-instance/external coturn deployments must configure one stable shared secret. |
| `TELESRV_TURN_RELAY_MIN_PORT` | int / `12500` | Inclusive relay allocation port minimum. |
| `TELESRV_TURN_RELAY_MAX_PORT` | int / `12999` | Inclusive relay allocation port maximum; must not be below the minimum. Open the whole range in the firewall. |
| `TELESRV_CALL_TURN_CREDENTIAL_TTL` | duration / `6h` | Per-call TURN credential lifetime. |
| `TELESRV_CALL_FORCE_RELAY` | bool / `false` | Forces `p2p_allowed=false` to test TURN relay paths. |
| `TELESRV_SFU_ENABLE` | bool / `true` | Enables embedded group-call media forwarding. False leaves signaling-only M0 behavior. |
| `TELESRV_SFU_UDP_PORT` | int / `12399` | Pion ICE UDPMux port; allow it through the firewall. |
| `TELESRV_SFU_ADVERTISE_IP` | string / empty | Client-reachable ICE candidate IP. Empty falls back to `TELESRV_ADVERTISE_IP`; loopback silently breaks real-device media. |
| `TELESRV_LIVESTREAM_ENABLE` | bool / `true` | Enables embedded RTMP ingest plus ffmpeg segmentation for channel livestreams. |
| `TELESRV_LIVESTREAM_RTMP_ADDR` | address / `:2400` | RTMP ingest TCP listen address. |
| `TELESRV_LIVESTREAM_RTMP_URL` | URL string / empty | OBS-facing server URL. Empty derives `rtmp://<AdvertiseIP>:2400/live`. |
| `TELESRV_LIVESTREAM_FFMPEG_PATH` | path/command / `ffmpeg` | ffmpeg executable path; the default resolves through `PATH`. |
| `TELESRV_LIVESTREAM_WORK_DIR` | path / empty | Segment working directory. Empty uses the system temporary directory. |
| `TELESRV_LIVESTREAM_SEGMENT_KEEP` | int seconds / `32` | Per-stream segment duration/window retained in memory; non-positive values are normalized by the livestream service. |

## 12. Production minimum checklist

At minimum, production operators should explicitly review and override the development credentials/endpoints: PostgreSQL DSN and TLS, RSA key persistence, fixed development auth code exposure, Admin credentials/session key, OTP Webhook/SMTP secrets, AI/Mapbox API keys, TURN secret and firewall ports, public URLs/scheme alignment, and non-loopback SFU/TURN advertise addresses for real devices.
