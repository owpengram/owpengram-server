# Crypto payments (buy Stars with crypto)

OwpenGram can sell Stars for crypto through the built-in **@premiumbot**:
*Stars → ⭐ Buy Stars → package → coin → invoice*. The server is its own
payment processor — no third-party service — and it is **watch-only**:

- every invoice gets a fresh deposit address derived from your wallet's
  **extended public key** (xpub), path `m/44'/60'/<account>'/0/<index>`;
- the server watches the chain over JSON-RPC and credits the Stars through the
  normal Stars ledger (reason `crypto_purchase`) once the payment has enough
  confirmations;
- the server **never has a private key or seed**. Someone who takes over the
  server cannot move the coins that were paid. Only you, with your seed phrase,
  can — see [Withdrawing the funds](#withdrawing-the-funds).

Users have no crypto balance and cannot withdraw anything: Premium is still
bought with Stars. The *operator* gets an **admin wallet** (admin panel →
*Economy → Crypto payments*, tabs *Wallet* and *Settings*, permission
`premium manage`): create the wallet, set the receiver up without a restart,
see the balances of every deposit address, and withdraw — the seed phrase is
typed into the admin page and used **only inside the browser**; the server
gets the xpub and, for a withdrawal, the already signed transactions. The
offline `cryptopay-sweep` tool remains as the most cautious alternative.

The first supported network is **Ethereum Sepolia (testnet)**: native test ETH,
plus optional ERC-20 tokens. Mainnet EVM chains (`ethereum`, `base`, `bsc`,
`polygon`) are recognised but never enabled by default. The driver interface is
chain-agnostic, so TON / USDT-TON / USDT-TRC20 can be added as new drivers later.

All settings are listed in [configuration.en.md § 10.2](configuration.en.md#102-crypto-payments-stars-bought-with-crypto).

---

## 1. Create a dedicated wallet

Use a **new seed phrase used only for this server**. Do not use your personal
wallet: index 0 of the server's addresses is the same address as that wallet's
first account, and the payments of every customer would be mixed with your own
funds.

### In the admin panel (recommended)

*Economy → Crypto payments → Settings → Create or import wallet*:

1. **Create new wallet** generates a 24-word BIP39 phrase in the browser
   (`crypto.getRandomValues`, 256 bits). It is shown **once**: write it down on
   paper. There is no copy button on purpose.
2. Re-enter 3 randomly chosen words to prove the paper copy is complete.
   Optionally add a BIP39 passphrase (then every withdrawal needs it too) and
   an account number (default 0).
3. The page derives the account key `m/44'/60'/<account>'` and shows the
   **xpub**, its key id and deposit address 0, then wipes the phrase. Check
   address 0 in another wallet restored from the same phrase (MetaMask, a
   hardware wallet…): it must match.
4. *Use this xpub* puts it into the settings form; nothing has been sent yet.

*Import existing seed* does the same from a phrase you already have.

### Offline (most cautious)

The bundled tool does the same on a machine that is **disconnected from the
network** (build it on any machine, copy the binary over):

```sh
go build -o cryptopay-sweep ./cmd/cryptopay-sweep
# on the offline machine:
./cryptopay-sweep xpub -account 0 -count 5
Enter the seed phrase (one line), then press Enter:
<type the words>
Account m/44'/60'/0' extended public key (TELESRV_CRYPTOPAY_XPUB):
xpub6C...
Deposit addresses the server will use (m/44'/60'/0'/0/<i>):
     0  0x....
     1  0x....
```

Check that address 0 matches the first account your wallet shows. If the wallet
uses a BIP39 passphrase ("25th word"), put it in a file and add
`-passphrase-file F`. A hardware wallet's or Ian Coleman's BIP39 tool's
*Account Extended Public Key* (or the *BIP32 Extended Public Key* of the
external chain `m/44'/60'/0'/0`) is accepted too.

Only the `xpub...` string ever goes to the server. Anything that looks like
private material (`xprv`, a hex private key, a seed phrase, WIF) is refused —
in `.env` (startup fails, even with the feature off) and in the admin panel.

## 2. Configure the receiver

### In the admin panel (no restart)

*Economy → Crypto payments → Settings* shows the five runtime settings —
**enabled, xpub, chains, RPC URL, confirmations** — with the value in effect,
where it comes from (*panel*, *.env* or *default*) and the `.env` value. For
each field choose *Set* (or *On/Off*), *Use .env* (drops the panel's value) or
*Keep*, then *Save and apply*: reason, dry run (validates, probes the RPC
endpoint), confirm. The change is stored in the database
(`cryptopay_settings`), recorded in the audit log (action
`cryptopay.set_settings`, actor, reason, the change with the RPC URL masked) and
applied **in-process**: the watcher restarts its loop with the new
configuration; the server does not restart.

**Precedence, per field: admin panel > `.env` > built-in default.** Everything
else (tokens, packages, rates, TTL, poll interval, late window, explorer URL)
stays `.env`-only. At startup the panel's values are applied on top of `.env`;
if they no longer validate (e.g. `.env` changed underneath), the `.env`
configuration is used and the Settings tab shows why.

The panel refuses:

- an **xpub change while invoices of the current key are open** (unpaid and
  not expired, or a payment waiting for confirmations) — wait until they
  expire or settle. Every invoice stores its own key id, index and address, so
  older invoices stay watched and payable after a key change;
- removing a chain that still has open invoices;
- an RPC endpoint whose `eth_chainId` is another chain (an unreachable one is
  only a warning: the watcher keeps retrying);
- private key material, and a stale form (somebody else saved in between).

The xpub and RPC URL are masked everywhere they are displayed.

### In `.env`

`.env` still works on its own (or the admin panel → Server → Settings, group
*Crypto payments*, which needs a restart):

```ini
TELESRV_CRYPTOPAY_ENABLED=true
TELESRV_CRYPTOPAY_CHAINS=sepolia
TELESRV_CRYPTOPAY_XPUB=xpub6C...
# optional, defaults shown:
TELESRV_CRYPTOPAY_RPC_URL=                 # Sepolia default: https://ethereum-sepolia-rpc.publicnode.com
TELESRV_CRYPTOPAY_CONFIRMATIONS=           # Sepolia default: 3
TELESRV_CRYPTOPAY_PACKAGES=100:1.99,500:8.99,1000:16.99,2500:39.99   # PLACEHOLDER prices
TELESRV_CRYPTOPAY_RATES=ETH:3000           # PLACEHOLDER: USD per 1 ETH, locked into each invoice
TELESRV_CRYPTOPAY_INVOICE_TTL=60m
TELESRV_CRYPTOPAY_POLL_INTERVAL=5s
TELESRV_CRYPTOPAY_LATE_WINDOW=72h
```

The log shows `cryptopay: watching chain` with the chain, confirmations, key id
and the derivation path. The RPC endpoint's `eth_chainId` must match the chain
(a mainnet URL configured for Sepolia is refused).

Optional Sepolia test token (Circle's test USDC):

```ini
TELESRV_CRYPTOPAY_TOKENS=sepolia:USDC:0x1c7D4B196Cb0C7B01d743Fbc6116a902379C7238:6
TELESRV_CRYPTOPAY_RATES=ETH:3000,USDC:1
```

## 3. Get Sepolia test ETH

Use any public Sepolia faucet (the big infrastructure providers and wallet
vendors run them; some ask for a sign-in or a small mainnet balance). Send the
test ETH to a **separate "customer" wallet** — e.g. MetaMask with the Sepolia
network enabled — not to the server's addresses. Test ETH has no value.

## 4. Test end to end

1. In any OwpenGram client open **@premiumbot** → *⭐ Stars* → *⭐ Buy Stars*.
   The page says *Testnet*.
2. Pick a package (e.g. *500 Stars · $8.99*), then *ETH · Sepolia (testnet)*.
   The bot posts an invoice: QR code, the exact amount (tap to copy), the deposit
   address (tap to copy), *👛 Open in wallet* (an EIP-681 `ethereum:` link with
   chain id and amount), and the expiry.
3. Pay from the customer wallet: scan the QR, tap *Open in wallet*, or paste
   address and amount. Make sure the wallet is on **Sepolia**.
4. A few seconds after the transaction is mined the invoice changes to
   *👀 Payment seen, waiting for 3 confirmations (1/3)*; *🔄 Check payment*
   refreshes it on demand.
5. After 3 blocks (~40 s) it shows *✅ 500 Stars credited*, with a link to the
   transaction, and the bot sends a separate *✅ 500 Stars credited* message.
   The Stars balance (Settings → Stars, or the bot's main menu) went up by 500;
   the Stars history shows a Fragment-style top-up "Crypto purchase".
6. In the admin panel → *Economy → Crypto payments* the invoice is listed as
   `credited` with the transaction link and confirmations.
7. The *Wallet* tab shows the deposit address with its balance; *Withdraw* it
   to the customer wallet to try the whole cycle (Sepolia, test ETH only).

Other cases worth trying:

| Case | What to do | Expected |
|---|---|---|
| Underpay + top up | Send half, then the rest to the same address before expiry | `underpaid` ("Received X of Y"), then credited |
| Overpay | Send more than asked | Package credited, status `overpaid`, surplus shown in admin; resolve it after refunding by hand |
| Late payment | Let the invoice expire, then pay (within `LATE_WINDOW`) | Credited, marked `late` (logged as a warning) |
| Restart | Restart the server while a payment is at 1/3 | Continues and credits once — state lives in Postgres |
| Manual credit | Admin → Crypto payments → *Credit* (reason required, dry run first) | Stars credited once; a second credit is a no-op |

A user can have at most 3 unpaid invoices at a time.

## Withdrawing the funds

The coins stay on the per-invoice addresses until you move them. Moving them
needs the private keys, i.e. your seed — which is exactly what the server must
not have. Each address costs one transaction fee (two with a token: the token
transfer needs some native coin for gas on that address).

### The Wallet tab

*Economy → Crypto payments → Wallet* lists every deposit address that ever had
an invoice, with its balances (native coin and configured tokens, read by the
server through its RPC endpoint; *Refresh balances* re-reads them), the totals
— for the current key and for all keys — and the incoming payments still
waiting for confirmations, with explorer links.

*Withdraw* (per chain):

1. Enter **your own** destination address (checksum verified) and *Prepare
   withdrawal*. The server builds the plan for the current key's addresses —
   per address the tokens first, then the native coin minus the fee; nonces,
   gas price (+20%), chain id — exactly like `cryptopay-sweep plan`.
2. Check the summary: **TESTNET/MAINNET** label, destination, amounts, total
   fee, gas price, number of transactions.
3. Type the seed phrase (+ passphrase, account number) and *Sign*. In the
   browser: every transaction is rebuilt from the destination **you typed** and
   refused if the server's plan says anything else; the phrase is checked
   against the server's xpub (key id) and every address against the plan;
   then the transactions are signed (legacy EIP-155, RFC 6979, low-S — the same
   bytes the offline tool produces) and the phrase and keys are wiped.
4. *Broadcast*: reason, dry run, confirm. Only the signed transactions are
   sent. The server checks each again — signed for this chain, by a deposit
   address of the configured xpub, moving the native coin or a configured token
   to the destination and nothing else — broadcasts them in order and returns
   the hashes. The audit log (action `cryptopay.withdraw`) records actor,
   reason, chain, destination, amounts, fee and transaction hashes; never a
   secret.

Addresses of an older xpub are shown but not swept: withdraw them with that
key's seed (offline tool, or switch the xpub back once no invoice is open).

### Offline: `cryptopay-sweep`

For the most cautious setup the seed never touches an online machine:

```sh
# 1. ONLINE, no seed: find the addresses holding funds, read nonces and gas price.
#    -count: how many indexes to check (at least the number of invoices in the admin panel).
./cryptopay-sweep plan -xpub xpub6C... -rpc https://ethereum-sepolia-rpc.publicnode.com \
    -chain-id 11155111 -to 0xYourOwnWallet -count 200 \
    [-token USDC:0x1c7D4B196Cb0C7B01d743Fbc6116a902379C7238:6[,SYM:0xcontract:decimals...]] -out plan.json

# 2. OFFLINE: sign. The tool re-derives every address from the seed and refuses
#    to sign if the seed/passphrase does not match the plan's xpub.
./cryptopay-sweep sign -plan plan.json -out signed.json        # asks for the seed on stdin

# 3. ONLINE, no seed: broadcast.
./cryptopay-sweep broadcast -signed signed.json -rpc https://ethereum-sepolia-rpc.publicnode.com
```

Dust smaller than the fee is left in place; a token address without gas money
is reported ("send it a little native coin, then plan again").

The admin panel and the tool share the planning and transaction code
(`internal/app/cryptopay/evm/sweep.go`). The browser's BIP39/BIP32/secp256k1
code is checked against the Go code by shared test vectors
(`internal/app/cryptopay/testdata/wallet-vectors.json`: seeds, xpubs, key ids,
addresses and byte-identical signed transactions; `go test ./cmd/cryptopay-sweep`
and `npm test` in `cmd/telesrv-admin/web`).

Restoring the seed in a normal wallet also works, but wallets stop scanning
after 20 unused addresses in a row (the BIP44 "gap limit"), and every expired,
unpaid invoice leaves an unused address — so with many invoices a wallet may not
find all of them. The admin wallet and the sweep tool walk the indexes
explicitly.

## Security notes

- **No key material on the server.** Only the xpub (in `.env` or the
  `cryptopay_settings` row) and an opaque digest of it per invoice. Never type
  the seed into the server, its `.env`, a settings field or a chat.
- **What the browser does with the seed.** The admin wallet's create, import
  and withdraw dialogs use the phrase in the page's memory only: uncontrolled
  inputs, wiped after use and when the dialog closes; never in a URL,
  `localStorage`/`sessionStorage`/IndexedDB, a request, the console or the
  clipboard. The libraries are `@scure/bip39`, `@scure/bip32`, `@noble/curves`,
  `@noble/hashes` (audited, pinned versions, bundled into the admin panel — no
  CDN).
- **Typing a seed into any web page is a risk you accept.** It is only as safe
  as the page and the computer:
  - **malicious admin JavaScript** — if the admin panel's files are replaced
    (a compromised server, a malicious update), the page could send the phrase
    anywhere. The page comes from the server you are protecting the coins
    from; the watch-only design only fully holds with the offline tool;
  - **a compromised admin computer** (malware, keyloggers, screen capture,
    remote-desktop/screen sharing);
  - **browser extensions** with access to all sites can read what you type;
    use a clean browser profile without extensions.
  Mitigations: a **dedicated wallet** that only ever holds this server's
  income, **sweep often** (so little is at risk at any time), withdraw to a
  wallet whose seed never touches a browser (e.g. a hardware wallet), and use
  the offline `cryptopay-sweep` for larger amounts.
- **Withdrawals can only go where you say.** The browser refuses to sign a
  plan whose transactions differ from the destination you typed; the server
  refuses signed transactions that are not plain sweeps to the destination
  from its own deposit addresses. A malicious server could still show a wrong
  plan (e.g. a fake token contract), but it cannot make the page sign a
  transfer of your coins to another address.
- **An xpub is not secret but it is private**: it reveals every deposit address
  and so every payment. Keep `.env` readable only by the server.
- **Whoever controls the server config controls where *future* payments go**
  (they could swap the xpub for their own — in `.env` or, with the `premium
  manage` permission, in the admin panel). Protect admin access; every panel
  change is in the audit log; check the key id and address 0 on the Settings
  tab and the `cryptopay: watching chain` log line after upgrades.
- **Trust the RPC endpoint.** The watcher believes the node it talks to. For
  real money use your own node (or a provider you trust); the public Sepolia
  default is fine for testing. Errors never log the URL (it may embed an API
  key), and the admin panel masks the RPC URL and xpub wherever it shows them
  (Server Settings, the crypto Settings tab, audit records).
- **Confirmations** protect against reorgs: a payment that disappears before it
  is deep enough is dropped and stops counting. Credits happen only at the
  configured depth and at most once per invoice (a `cryptopay_credits` row in the
  same database transaction as the Stars ledger credit).
- **Rates are fixed numbers you configure** and are locked into each invoice;
  there is no market price feed. The shipped prices and rates are placeholders.
- **Do not enable mainnet chains** before you are confident in the setup:
  mainnet needs real rates, more confirmations (Ethereum default 12) and a
  reliable RPC.
- **Account deletion** keeps the invoices for accounting but detaches them
  (`user_id = 0`); open invoices are expired and a deleted account is never
  credited. Payments that still arrive are recorded; settle them by hand.
