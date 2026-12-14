# Crypto payments (buy Stars with crypto)

Users buy Stars with crypto through **NOWPayments**, a hosted payment
processor: the buyer picks a coin and pays on NOWPayments' page, NOWPayments
notifies the server, and the server credits the Stars. The server holds no
coins and no wallet keys.

- **In the apps:** *Settings → Stars → Top Up Balance* (and *Gift Stars* in a
  chat) lists the Stars packages. Choosing one opens the server's checkout
  page in the app, which hands the buyer to NOWPayments' payment page. Once
  NOWPayments reports the payment as finished, the Stars are added and the
  app shows the purchase as done.
- **In @premiumbot:** *⭐ Buy Stars → package* posts an invoice message with a
  *Pay* button that opens the same NOWPayments page.

The Stars are credited through the normal Stars ledger (reason
`crypto_purchase`), at most once per invoice. A gift credits the recipient.
Users have no crypto balance and cannot withdraw; Premium is still bought
with Stars.

Crypto payments are configured **only in the admin panel**. `.env` holds just
the credentials key (written automatically) and, optionally, the checkout
URL: [configuration.en.md § 10.2](configuration.en.md#102-crypto-payments-stars-bought-with-crypto).

> The server's own crypto receiver (server wallet, deposit addresses, chain
> watchers, withdrawals, auto-sweep, coin rates) was removed. Its invoices
> stay readable in *Crypto payments → Invoices* as *server wallet
> (removed)*; its database tables are kept but no longer used.

---

## 1. Set up NOWPayments

1. Create a NOWPayments merchant account. Choose the payout currency and
   address there, and create an **API key** and an **IPN secret**
   (*Store settings → Instant payment notifications*).
2. In the admin panel open *Economy → Crypto payments → Settings*
   (permission `premium manage`).
3. Enter the API key and the IPN secret. Copy the **IPN callback URL** shown
   there (`<checkout origin>/pay/nowpayments/ipn`) into NOWPayments' IPN
   settings.
4. Optional: *Sandbox* (NOWPayments' test environment, separate account and
   keys), *Fees paid by the buyer* (on by default: NOWPayments' fees are
   added to the price) and the *Payout currency* (a NOWPayments ticker, e.g.
   `usdtsol`; the minimum payment is measured for it).
5. Turn crypto payments **on**. Like every action in the panel, it asks for a
   reason, runs a dry run (which also tests the connection), then waits for
   your confirmation.

**The credentials are stored encrypted** (AES-256-GCM) in the database
(`cryptopay_provider_settings`). The encryption key is
`TELESRV_CRYPTOPAY_WALLET_KEY` (the name is kept from the removed server
wallet). If it is not set, it is generated and **appended to the server's
`.env`** (the file named by `TELESRV_CONFIG`, else `.env` in the working
directory) the first time credentials are saved; no restart is needed. Back it
up with the database. Without it the stored credentials cannot be opened:
crypto payments stay off and the panel says why; enter the credentials again
to fix it.

Turning crypto payments **off** hides the packages in the apps and the @premiumbot
*Buy Stars* button. Invoices already paid are still credited (IPN and the
poller keep running for open NOWPayments invoices).

A bad setting **never stops the server**: crypto payments stay off, an
`ERROR` line is logged, and the panel shows why.

### Stars packages and the minimum payment

The Settings tab lists the packages as a table (Stars, price, offered). The
default list is Telegram's 15 packages at a quarter of its USD prices, from
`100:0.51` to `150000:699.75`; *Edit packages* sets your own (`stars:usd`,
comma-separated, at most 20) or restores the default.

NOWPayments refuses payments below its minimum, so the list starts at a
**minimum payment**: the highest minimum among the popular coins enabled on
the account (BTC, ETH, USDT and USDC on their main networks, TON, TRX, LTC,
SOL, BNB, DOGE) for the payout currency, × 1.10, checked every 6 hours.
Packages below it are not offered; a minimum package at the next package's
per-Star price fills the gap. Before the first check, the floor is a built-in
$12.00. The panel explains the current minimum in one line under the table.

### Tools

- **Test connection:** checks the API key against NOWPayments.
- **Check a payment:** reads a payment of an invoice from NOWPayments (the
  payment id from the NOWPayments dashboard) and credits it if it is
  finished, for a notification that never arrived.
- **Sandbox test payment:** in sandbox mode, a test payment for an invoice to
  check the whole path.
- **Invoices tab:** every invoice with its status; *Credit* or *Resolve* one
  by hand (reason and dry run first; crediting is idempotent).

**Upgrading from a server that had `TELESRV_CRYPTOPAY_*` lines in `.env`:**
only `TELESRV_CRYPTOPAY_WALLET_KEY` (now the credentials key) and
`TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL` are still read. The others (`_ENABLED`,
`_CHAINS`, `_RPC_URL`, `_XPUB`, `_CONFIRMATIONS`, `_EXPLORER_URL`, `_TOKENS`,
`_PACKAGES`, `_RATES`, `_INVOICE_TTL`, `_POLL_INTERVAL`, `_LATE_WINDOW`) are
ignored: the server starts normally and logs one warning naming them.

## 2. How a payment is credited

- **IPN:** NOWPayments posts the payment status to the IPN callback URL,
  signed with the IPN secret (HMAC-SHA512). The server reads the payment
  back from NOWPayments' API; a `finished` full payment credits the invoice.
- **Return URL:** when the buyer comes back from NOWPayments' page, the
  server asks NOWPayments about the payment at once.
- **Poller:** every payment the server already knows of (from an IPN, the
  return URL or *Check a payment*) is re-read every minute (every 10 minutes
  once untouched for an hour, for up to 8 days), so a lost later IPN still
  credits; invoices nobody paid expire. A payment whose id the server never
  learnt can only be found with *Check a payment* (the id from the
  NOWPayments dashboard).

Invoice states: `pending` → `seen` (payment received, not finished) →
`credited`; also `expired`, and `underpaid` (partially paid) / `paid`
(a repeated deposit) for a payment that needs a manual check ("needs
attention" in the panel: credit or resolve it by hand). A user can have at most 3
unpaid invoices at a time.

## 3. How the app Top Up works (for client developers)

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
- **The checkout page.** It creates the NOWPayments invoice, opens its page,
  and shows the live status. When the invoice is credited, it posts
  `payment_form_submit` with these credentials:
  `{"type":"owpengram_crypto","checkout":"<token>"}`. It posts them through
  `TelegramWebviewProxy.postEvent` (Telegram Desktop, Android, iOS) and
  through `postMessage` to the parent frame (the web client).
- **Submitting.** `payments.sendPaymentForm` accepts the credentials only for
  the account and form id the checkout belongs to, and only once the Stars
  were credited. It answers `payments.paymentResult` with
  `updateStarsBalance`. A repeated submit changes nothing. The server had
  already credited the Stars and pushed `updateStarsBalance` itself, so the
  balance updates even if the app was closed.
- **Reverse proxy.** The page is served under `/pay/` by both the public
  web listener (`TELESRV_PUBLIC_LINK_WEB_ADDR`, like `/miniapps/`) and the
  MTProto port that serves the web client (`TELESRV_LISTEN`). The reverse
  proxy in front of the checkout origin must pass `/pay/` through (the IPN
  callback is under it too). The page sets its own CSP: scripts only from
  itself, and framing only by itself, the checkout origin and the web
  client's origins (`TELESRV_PUBLIC_WEB_BASE_URL`,
  `TELESRV_WEBSOCKET_ALLOWED_ORIGINS`); no `X-Frame-Options`.
- **Why not the public base URL.** The public base URL is the server's t.me:
  the apps turn links on its host into in-app links. Telegram Desktop closes
  its payment window as soon as the page navigates to such a link, so a
  checkout on that host closed about a second after "Pay" (desktop fixed in
  the client too, but older builds remain). Point the checkout at the web
  client's host, or set `TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL`.

## Security notes

- **The server holds no coins.** Payouts go from NOWPayments to the address
  set in the NOWPayments account.
- **The API key and IPN secret** are only in the database, encrypted with the
  `.env` key; the panel shows only a short hint of each, and the audit log
  only a fingerprint of a new value.
- **IPN notifications are verified** with the IPN secret; an unsigned or
  wrongly signed one is refused. The amount credited is always the invoice's
  package, never a number from the notification.
- **Account deletion** keeps invoices for accounting but detaches them
  (`user_id = 0`), expires open ones and deletes open checkouts. A gift paid
  for a recipient who deleted the account is credited to the buyer.
- **App store rules.** Selling digital goods (Stars) through your own
  checkout inside an app distributed through Google Play or the App Store can
  break those stores' payment policies. The sideloaded / own-site builds are
  not affected.
