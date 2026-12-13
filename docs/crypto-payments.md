# Crypto payments (buy Stars with crypto)

Users buy Stars with on-chain coins, and the server is its own payment
processor: no third-party service, no card provider.

- **In the apps:** *Settings → Stars → Top Up Balance* (and *Gift Stars* in a
  chat) lists the Stars packages. Choosing one opens the server's checkout
  page in the app. There the user picks a coin, sends the exact amount to the
  address shown (QR code, copy buttons, *Open in wallet*), and watches the
  status. Once the payment has enough confirmations, the Stars are added and
  the app shows the purchase as done.
- **In @premiumbot:** *⭐ Buy Stars → package → coin → invoice* works as
  before, as a chat flow.

Each invoice gets its own deposit address. The server watches the chain over
JSON-RPC and credits the Stars through the normal Stars ledger (reason
`crypto_purchase`) at the configured depth, at most once per invoice. A gift
credits the recipient. Users have no crypto balance and cannot withdraw;
Premium is still bought with Stars.

The first supported network is **Ethereum Sepolia (testnet)**: native test ETH,
plus optional ERC-20 tokens. The mainnet EVM chains (`ethereum`, `base`, `bsc`,
`polygon`) are recognised, but they are never on by default. The driver
interface is not tied to one chain, so TON / USDT-TON / USDT-TRC20 can be
added later.

All settings: [configuration.en.md § 10.2](configuration.en.md#102-crypto-payments-stars-bought-with-crypto).

---

## 1. Turn it on: one button

In the admin panel, open *Economy → Crypto payments → Wallet & settings*
(permission `premium manage`) and click **Enable crypto payments**. Like every
action in the panel, it asks for a reason, then runs a dry run, then waits for
your confirmation.

The first time, this creates the **server wallet**:

- **The recovery phrase:** a new 24-word BIP39 phrase from the operating
  system's random generator.
- **How the phrase is stored:** encrypted with AES-256-GCM in the database
  (`cryptopay_wallets`). The plain phrase is never stored, logged or sent
  anywhere.
- **The encryption key:** `TELESRV_CRYPTOPAY_WALLET_KEY`. If it is not set,
  it is generated and **appended to the server's `.env`** (the file named by
  `TELESRV_CONFIG`, else `.env` in the working directory). It takes effect at
  once; no restart is needed.
- **Deposit addresses:** derived from the account key `m/44'/60'/0'`, one per
  invoice: `m/44'/60'/0'/0/<index>`.

The defaults are made for testing:

| Setting | Default |
|---|---|
| Chain | Sepolia |
| RPC | The public Sepolia RPC |
| Confirmations | 3 |
| Packages | Placeholder: `100:1.99,500:8.99,1000:16.99,2500:39.99` |
| Rate | Placeholder: `ETH:3000` |

The panel marks the placeholders. A mainnet chain refuses the placeholder
rates.

**Back up right away.** Either of these is enough to recover the coins:

- **The wallet key:** the `TELESRV_CRYPTOPAY_WALLET_KEY` line of `.env`,
  together with a database backup.
- **The recovery phrase:** click *Show recovery phrase* and write the 24 words
  on paper.

Without either, a lost server means lost coins.

*Turn crypto payments off* stops new invoices and hides the packages in the
apps. Open invoices are still watched and credited.

If something prevents enabling, the panel lists the reasons. A bad setting,
in `.env` or in the panel, **never stops the server**: crypto payments stay
off, an `ERROR` line is logged, and the panel shows why.

### Advanced

The collapsed *Advanced* section holds these settings:

- **Stars packages** (`stars:usd`, at most 8)
- **Coin rates** (`SYMBOL:usd`, fixed numbers locked into each invoice; there
  is no market feed)
- **Chains**
- **RPC URL** (shown masked)
- **Confirmations**
- **Auto-sweep**

For each setting you can:

- *Set* a new value.
- *Use .env*, which drops the panel's value.
- *Keep* it as it is.

Then click *Save and apply*. Again: reason, dry run, which checks the values
and probes the RPC endpoint, then confirm.

Changes are stored in `cryptopay_settings` and audited as
`cryptopay.set_settings`. They apply in-process, without a restart.
**Precedence, per field: admin panel > `.env` > built-in default.** Tokens,
invoice TTL, poll interval, late window and explorer URL are `.env` only.

### `.env` only (optional)

Everything also works from `.env` (see `.env.example`, section *Crypto
payments*). `TELESRV_CRYPTOPAY_XPUB` is the old **watch-only** mode, for a
server without a server wallet. The server only gets an extended public key,
and you sweep the funds yourself with `cryptopay-sweep` (see below). The
panel no longer accepts an xpub.

## 2. Test end to end (Sepolia)

1. Get Sepolia test ETH from any public faucet into a separate "customer"
   wallet (e.g. MetaMask on Sepolia). Test ETH has no value.
2. In an app: *Settings → Stars → Top Up Balance → 500 Stars*. The payment
   form opens the checkout page (`<checkout origin>/pay/<token>`, see
   *Reverse proxy* in section 4). Choose
   *ETH · Sepolia (testnet)*.
3. Pay the exact amount to the address. You can scan the QR code, use *Open in
   wallet* (an EIP-681 link), or copy and paste.
4. The page shows *waiting for confirmations (1 of 3)*, then *Payment
   received*. *I have paid — check now* looks at the chain at once.
5. The balance goes up by 500 and the history shows a "Crypto purchase".
   @premiumbot also sends a receipt. A gift goes to the friend, who gets a
   message from @premiumbot.
6. In the admin panel, *Crypto payments → Invoices* lists the invoice as
   `credited`. *Wallet & settings* shows the deposit address with its balance.
7. Withdraw it back to the customer wallet: see the next section.

Other cases worth trying:

| Case | What to do | Expected |
|---|---|---|
| Underpay + top up | Send half, then the rest to the same address before expiry | `underpaid` ("send the remaining …"), then credited |
| Overpay | Send more than asked | Package credited, status `overpaid`, surplus shown in admin; resolve it after refunding by hand |
| Late payment | Let the invoice expire, then pay (within `LATE_WINDOW`) | Credited, marked `late` (logged as a warning) |
| Restart | Restart the server while a payment is at 1/3 | Continues and credits once: the state is in Postgres |
| Manual credit | Admin → Crypto payments → *Credit* (reason required, dry run first) | Stars credited once; a second credit does nothing |
| Close the app during the payment | Pay, close the checkout | The Stars still arrive (the watcher credits them; the apps get `updateStarsBalance`) |

A user can have at most 3 unpaid @premiumbot invoices at a time. A checkout
page can create at most 5 invoices, one per coin change.

## 3. Withdrawing the funds

The coins stay on the per-invoice addresses until you move them.

### The Wallet & settings tab

The tab shows:

- every deposit address with its balances (*Refresh balances* reads them
  again);
- the incoming payments still waiting for confirmations;
- the withdrawals made so far.

To withdraw, enter **your own** destination address and click *Withdraw*:

1. **Reason.**
2. **Dry run.** The server plans the sweep with the same code as
   `cryptopay-sweep`: tokens first, then the native coin minus the fee, with
   nonces, gas price +20% and the chain id. It signs the transactions and
   checks them, but **sends nothing**. The result shows:
   - TESTNET or MAINNET;
   - the destination;
   - the amounts and the total fee;
   - every transaction.
3. **Confirm.** The server signs again and broadcasts.

The audit log (`cryptopay.withdraw`) records actor, reason, chain,
destination, amounts, fee and transaction hashes. The table *Withdrawals*
(`cryptopay_sweeps`) lists every sweep.

Each address costs one transaction fee, two with a token: the token transfer
needs some native coin for gas on that address. Dust smaller than the fee
stays in place.

**Auto-sweep (optional).** In *Advanced*, set *Auto-sweep to* (a cold address
of yours) and *Auto-sweep above* (a native-coin amount, e.g. `0.5`). Every 30
minutes, the server checks the server wallet's balance on each chain. Above
the threshold, it sends everything to that address (kind `auto` in the
Withdrawals table and the log).

### Older watch-only keys

Invoices created under a watch-only xpub (`.env`, or the old panel setting)
are still watched and credited, and their addresses are listed. These
addresses are marked *watch-only*, and only their own recovery phrase can
move their coins, offline:

```sh
go build -o cryptopay-sweep ./cmd/cryptopay-sweep
# 1. ONLINE, no seed: find the addresses holding funds, read nonces and gas price.
./cryptopay-sweep plan -xpub xpub6C... -rpc https://ethereum-sepolia-rpc.publicnode.com \
    -chain-id 11155111 -to 0xYourOwnWallet -count 200 -out plan.json
# 2. OFFLINE: sign (asks for the seed on stdin; refuses a seed that does not match the xpub).
./cryptopay-sweep sign -plan plan.json -out signed.json
# 3. ONLINE, no seed: broadcast.
./cryptopay-sweep broadcast -signed signed.json -rpc https://ethereum-sepolia-rpc.publicnode.com
```

The tool also works with the server wallet's recovery phrase (account 0). The
shared test vectors (`internal/app/cryptopay/testdata/wallet-vectors.json`)
check that the server wallet and the tool derive the same keys and sign the
same bytes.

## 4. How the app Top Up works (for client developers)

- **Packages.** `payments.getStarsTopupOptions` and
  `payments.getStarsGiftOptions` return the packages in USD, with no
  `store_product`. The lists are empty while crypto payments are off.
- **The payment form.** `payments.getPaymentForm` for an
  `inputInvoiceStars` top-up or gift purpose opens a **checkout**: a random
  256-bit token, stored only as its SHA-256. The server binds it to the
  account, the package, the gift recipient and the form id, with an expiry.
  The answer is a `payments.paymentForm` with these fields:
  - the built-in @premiumbot as bot and provider;
  - `USD` with one price;
  - no requested info, shipping, tips or saved credentials;
  - `url = <checkout origin>/pay/<token>`: `TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL`,
    by default the web client's address (`TELESRV_PUBLIC_WEB_BASE_URL`) when it
    is set and on another host than the public base URL, else the public base
    URL.
- **The checkout page.** It shows the coins, the amount, the address, a QR
  code and the live status. When the invoice is credited, it posts
  `payment_form_submit` with these credentials:
  `{"type":"owpengram_crypto","checkout":"<token>"}`. It posts them through
  `TelegramWebviewProxy.postEvent` (Telegram Desktop, Android, iOS) and
  through `postMessage` to the parent frame (the web client).
- **Submitting.** `payments.sendPaymentForm` accepts the credentials only for
  the account and form id the checkout belongs to, and only once the Stars
  were credited. It answers `payments.paymentResult` with
  `updateStarsBalance`. A repeated submit changes nothing. The watcher had
  already credited the Stars and pushed `updateStarsBalance` itself, so the
  balance updates even if the app was closed.
- **Reverse proxy.** The page is served under `/pay/` by both the public
  web listener (`TELESRV_PUBLIC_LINK_WEB_ADDR`, like `/miniapps/`) and the
  MTProto port that serves the web client (`TELESRV_LISTEN`). The reverse
  proxy in front of the checkout origin must pass `/pay/` through.
  The page sets its own CSP: scripts only from itself, and framing only by
  itself, the checkout origin and the web client's origins
  (`TELESRV_PUBLIC_WEB_BASE_URL`, `TELESRV_WEBSOCKET_ALLOWED_ORIGINS`); no
  `X-Frame-Options`.
- **Why not the public base URL.** The public base URL is the server's t.me:
  the apps turn links on its host into in-app links. Telegram Desktop closes
  its payment window as soon as the page navigates to such a link, so a
  checkout on that host closed about a second after "Pay" (desktop fixed in
  the client too, but older builds remain). Point the checkout at the web
  client's host, or set `TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL`.

## Security notes

- **This is a hot wallet: the server can move the funds.** That is the price
  of one-button setup and in-panel withdrawals. Whoever controls the server
  can take the coins that are on it: someone with root on the machine, or
  someone with the database **and** the `.env` key. Keep little on it:
  withdraw often, or set the auto-sweep to a cold wallet (e.g. a hardware
  wallet) whose keys never touch the server.
- **Where the secrets are.**
  - The recovery phrase is only in the database, encrypted.
  - The key is only in `.env` (or the process environment). The admin
    panel's server settings editor masks it.
  - The phrase is decrypted in memory only to sign, and to answer *Show
    recovery phrase*.
  - The panel reveals the phrase only after a reason and a dry run, and only
    to the confirmed request. The audit log records who asked; the phrase
    itself never enters the command result, the audit row or the
    `admin_commands` table. The browser holds it only in the open dialog.
- **Back up both the database and the key, separately.** The key alone or the
  database alone is useless to a thief. Lose both, and the funds are lost
  unless you wrote the phrase down.
- **Withdrawals go only to the address you type.** The server refuses its own
  deposit addresses, the zero address and a bad EIP-55 checksum. The dry run
  shows every transaction before anything is sent.
- **Admin access is wallet access.** The `premium manage` permission can
  withdraw and reveal the phrase. Protect admin accounts, and read the audit
  log.
- **Trust the RPC endpoint.** The watcher believes the node it talks to. For
  real money, use your own node or a provider you trust. Errors never log the
  RPC URL (it may contain an API key), and the panel masks it.
- **Confirmations** protect against reorgs: a payment that disappears before
  it is deep enough stops counting.
- **Rates are fixed numbers you set**, locked into each invoice. The shipped
  prices and rates are placeholders, and mainnet refuses the placeholder
  rates.
- **Account deletion** keeps invoices for accounting but detaches them
  (`user_id = 0`), expires open ones and deletes open checkouts. A gift paid
  for a recipient who deleted the account is credited to the buyer.
- **App store rules.** Selling digital goods (Stars) through your own
  checkout inside an app distributed through Google Play or the App Store can
  break those stores' payment policies. The sideloaded / own-site builds are
  not affected.
