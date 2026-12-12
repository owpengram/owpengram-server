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
  can — see [Sweeping the funds](#sweeping-the-funds).

It is not a wallet: users have no crypto balance, there are no withdrawals or
transfers. Premium is still bought with Stars.

The first supported network is **Ethereum Sepolia (testnet)**: native test ETH,
plus optional ERC-20 tokens. Mainnet EVM chains (`ethereum`, `base`, `bsc`,
`polygon`) are recognised but never enabled by default. The driver interface is
chain-agnostic, so TON / USDT-TON / USDT-TRC20 can be added as new drivers later.

All settings are listed in [configuration.en.md § 10.2](configuration.en.md#102-crypto-payments-stars-bought-with-crypto).

---

## 1. Create a dedicated wallet and export its xpub

Use a **new seed phrase used only for this server**. Do not use your personal
wallet: index 0 of the server's addresses is the same address as that wallet's
first account, and the payments of every customer would be mixed with your own
funds.

Create the seed in any BIP39 wallet (a hardware wallet, or MetaMask/Rabby
installed in a fresh browser profile). Write the 12/24 words down on paper.

Then get the **account extended public key** for `m/44'/60'/0'`. The safest way
is the bundled offline tool, on a machine that is **disconnected from the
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

Check that address 0 matches the first account your wallet shows: then you know
the words were typed correctly and the server's addresses really belong to your
seed. If the wallet uses a BIP39 passphrase ("25th word"), put it in a file and
add `-passphrase-file F`.

Alternative: the standalone "BIP39 Mnemonic Code Converter" HTML page (Ian
Coleman), saved to disk and opened on the offline machine: coin *ETH*, tab
*BIP44*, copy *Account Extended Public Key* (starts with `xpub`). The *BIP32
Extended Public Key* (external chain `m/44'/60'/0'/0`) is accepted too.

Only the `xpub...` string ever goes to the server. The server refuses to start
if `TELESRV_CRYPTOPAY_XPUB` holds anything that looks like private material
(`xprv`, a hex private key, a seed phrase, WIF) — even with the feature off.

## 2. Configure the server

In `.env` (or the admin panel → Server → Settings, group *Crypto payments*):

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

Restart the server. The log shows `cryptopay: watching chain` with the chain,
confirmations and the derivation path. The RPC endpoint's `eth_chainId` must
match the chain (a mainnet URL configured for Sepolia is refused).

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

Other cases worth trying:

| Case | What to do | Expected |
|---|---|---|
| Underpay + top up | Send half, then the rest to the same address before expiry | `underpaid` ("Received X of Y"), then credited |
| Overpay | Send more than asked | Package credited, status `overpaid`, surplus shown in admin; resolve it after refunding by hand |
| Late payment | Let the invoice expire, then pay (within `LATE_WINDOW`) | Credited, marked `late` (logged as a warning) |
| Restart | Restart the server while a payment is at 1/3 | Continues and credits once — state lives in Postgres |
| Manual credit | Admin → Crypto payments → *Credit* (reason required, dry run first) | Stars credited once; a second credit is a no-op |

A user can have at most 3 unpaid invoices at a time.

## Sweeping the funds

The coins stay on the per-invoice addresses until you move them. Moving them
needs the private keys, i.e. your seed — which is exactly what the server must
not have. That is the trade-off of a watch-only receiver: a compromised server
cannot steal anything, but sweeping is a manual step, and each address costs one
transaction fee (two for a token: the token transfer needs some native coin for
gas on that address).

`cryptopay-sweep` does it in three steps so that the seed only ever touches an
offline machine:

```sh
# 1. ONLINE, no seed: find the addresses holding funds, read nonces and gas price.
#    -count: how many indexes to check (at least the number of invoices in the admin panel).
./cryptopay-sweep plan -xpub xpub6C... -rpc https://ethereum-sepolia-rpc.publicnode.com \
    -chain-id 11155111 -to 0xYourOwnWallet -count 200 \
    [-token USDC:0x1c7D4B196Cb0C7B01d743Fbc6116a902379C7238:6] -out plan.json

# 2. OFFLINE: sign. The tool re-derives every address from the seed and refuses
#    to sign if the seed/passphrase does not match the plan's xpub.
./cryptopay-sweep sign -plan plan.json -out signed.json        # asks for the seed on stdin

# 3. ONLINE, no seed: broadcast.
./cryptopay-sweep broadcast -signed signed.json -rpc https://ethereum-sepolia-rpc.publicnode.com
```

Per address it sweeps the token first (if any, and if the address has enough
native coin for its gas), then all remaining native coin minus the fee. Dust
smaller than the fee is left in place; a token address without gas money is
reported ("send it a little native coin, then plan again"). Transactions are
legacy EIP-155 (chain id bound), signed with RFC 6979 deterministic signatures.

Restoring the seed in a normal wallet also works, but wallets stop scanning
after 20 unused addresses in a row (the BIP44 "gap limit"), and every expired,
unpaid invoice leaves an unused address — so with many invoices a wallet may not
find all of them. The sweep tool walks the indexes explicitly.

## Security notes

- **No key material on the server.** Only the xpub (and an opaque digest of it
  in the database). Never type the seed into the server, its `.env`, the admin
  panel or a chat.
- **An xpub is not secret but it is private**: it reveals every deposit address
  and so every payment. Keep `.env` readable only by the server.
- **Whoever controls the server config controls where *future* payments go**
  (they could swap the xpub for their own). Protect admin access; check the
  `cryptopay: watching chain` log line and the addresses after upgrades.
- **Trust the RPC endpoint.** The watcher believes the node it talks to. For
  real money use your own node (or a provider you trust); the public Sepolia
  default is fine for testing. Errors never log the URL (it may embed an API
  key), and the admin Server Settings page masks `TELESRV_CRYPTOPAY_RPC_URL`
  and `TELESRV_CRYPTOPAY_XPUB` like other sensitive fields.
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
