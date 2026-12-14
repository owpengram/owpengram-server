// The crypto payment receiver's wallet page: one button turns crypto
// payments on (the server creates and keeps its own wallet), then balances,
// withdrawals (the server signs and sends), the audited "Show recovery
// phrase", and an Advanced section with every other setting: packages,
// rates, chains, RPC, confirmations, explorer, tokens, invoice timing and
// auto-sweep. This page is the only place crypto payments are configured.
// The Payment provider section (CryptoProvider.tsx) can send app checkouts
// to NOWPayments' hosted page instead of the server wallet.
//
// No key material is created, typed or signed in this browser. The only
// secret that ever reaches it is the recovery phrase, on an explicit,
// confirmed and audited request; it lives in the action dialog's state and
// is dropped when the dialog closes.

import { ArrowsRotateRight } from "@gravity-ui/icons";
import { useEffect, useMemo, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { DataTable, type Column } from "../components/DataTable";
import { CryptoProviderSection } from "./CryptoProvider";
import { AlertTriangle, Eye, KeyRound, Power, Send, ShieldCheck } from "../components/icons";
import { Alert, Badge, LoadingSurface, Metric, SectionHead } from "../components/ui";
import { Disclosure, Fact, Facts, noAutofill } from "../components/settingsUi";
import { isEvmAddress, settingsPayload, short, type FieldMode, type FieldState } from "../lib/cryptoWallet";
import { formatDate, formatRelative } from "../lib/format";
import type {
  CryptoAddressView,
  CryptoAssetBalance,
  CryptoPaySettingsView,
  CryptoPendingView,
  CryptoSettingValue,
  CryptoSweepView,
  CryptoWalletView
} from "../types";

function nonZero(list: CryptoAssetBalance[] | null | undefined): CryptoAssetBalance[] {
  return (list ?? []).filter((b) => b.raw !== "0" && b.raw !== "");
}

function NetworkBadge({ testnet }: { testnet: boolean }) {
  return testnet ? <Badge tone="warn">Testnet</Badge> : <Badge tone="danger">Mainnet</Badge>;
}

function SourceBadge({ v }: { v: CryptoSettingValue }) {
  if (v.source === "panel") return <Badge tone="good">set here</Badge>;
  return <Badge>default</Badge>;
}

function conflictMessage(err: unknown): string | undefined {
  return /conflict|version/i.test(errorMessage(err)) ? "The settings were changed elsewhere meanwhile: reload the page and try again." : undefined;
}

export function CryptoWalletTab() {
  const [settings, setSettings] = useState<CryptoPaySettingsView | null>(null);
  const [wallet, setWallet] = useState<CryptoWalletView | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function load(refresh = false) {
    setBusy(true);
    setError("");
    try {
      const [s, w] = await Promise.all([api.cryptoPaySettings(), api.cryptoWallet(refresh)]);
      setSettings(s);
      setWallet(w);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    void load(false);
  }, []);

  if (!settings) {
    return error ? (
      <div className="crypto-page">
        <Alert>{error}</Alert>
        <div>
          <button className="btn icon-text" type="button" onClick={() => void load(false)} disabled={busy}>
            <ArrowsRotateRight className={busy ? "spin" : undefined} /> Try again
          </button>
        </div>
      </div>
    ) : (
      <LoadingSurface label="Loading crypto payment settings…" />
    );
  }

  const hot = wallet?.server_wallet;
  const reload = () => void load(true);
  return (
    <div className="crypto-page">
      {error && <Alert>{error}</Alert>}
      <StatusSection view={settings} hot={hot} onChanged={reload} />
      <CryptoProviderSection onChanged={reload} />
      {hot?.exists && <ServerWalletSection hot={hot} />}

      <section className="section-block settings-panel">
        <SectionHead
          title="Balances"
          text={wallet ? `Read from the chain ${formatRelative(wallet.fetched_at)}.` : "Not read yet."}
          action={
            <button className="btn icon-text compact-btn" type="button" onClick={() => void load(true)} disabled={busy}>
              <ArrowsRotateRight className={busy ? "spin" : undefined} /> Refresh
            </button>
          }
        />
        {wallet && !wallet.chains.length && (
          <p className="crypto-empty">
            {!hot?.exists
              ? "No wallet yet. Enable crypto payments above to create it."
              : wallet.ready
                ? "No chains are configured."
                : wallet.error || "The wallet is not ready yet."}
          </p>
        )}
        {wallet?.chains.map((cw) => <ChainSection key={cw.chain.key} cw={cw} canWithdraw={!!hot?.exists && hot.key_ready} onChanged={reload} />)}
      </section>

      {wallet && <PendingTable rows={wallet.pending} />}
      {wallet && <SweepsTable rows={wallet.sweeps ?? []} />}
      <AdvancedSection view={settings} onChanged={reload} />
    </div>
  );
}

function StatusSection({ view, hot, onChanged }: { view: CryptoPaySettingsView; hot: CryptoWalletView["server_wallet"]; onChanged: () => void }) {
  const problems = view.enable_problems ?? [];
  const walletState = hot?.exists ? (hot.key_ready ? "Server wallet ready" : "Server wallet key missing") : "No server wallet yet";
  const network = view.testnet ? "Testnet" : view.active ? "Mainnet" : "";
  return (
    <>
      <section className={`status-hero ${view.active ? "up" : "idle"}`}>
        <span className="status-hero-dot" aria-hidden="true" />
        <div className="status-hero-text">
          <strong>{view.active ? "Crypto payments are on" : "Crypto payments are off"}</strong>
          <span>{[network, walletState].filter(Boolean).join(" · ")}</span>
        </div>
        <div className="status-hero-actions">
          {!view.active ? (
            <ActionButton
              tone="primary"
              label={hot?.exists ? "Turn on" : "Enable crypto payments"}
              icon={<Power size={15} />}
              path="/api/actions/cryptopay-enable"
              payload={() => ({ expected_version: view.version })}
              onError={conflictMessage}
              onDone={onChanged}
            />
          ) : (
            <ActionButton
              tone="warn"
              label="Turn off"
              icon={<Power size={15} />}
              path="/api/actions/cryptopay-settings"
              payload={() => ({ expected_version: view.version, enabled: { mode: "set", value: "false" } })}
              onError={conflictMessage}
              onDone={onChanged}
            />
          )}
        </div>
      </section>
      {view.apply_error && <Alert>{view.apply_error}</Alert>}
      {!view.active && problems.length > 0 && <Alert>Crypto payments cannot be turned on yet: {problems.join(" ")}</Alert>}
      {(view.placeholder_packages || view.placeholder_rates) && (
        <div className="wallet-warning">
          <AlertTriangle size={15} />
          <span>
            {view.placeholder_packages && "The Stars packages are the built-in placeholder prices. "}
            {view.placeholder_rates && "The coin rates are the built-in placeholder (ETH = $3000). "}
            Set your own under Advanced before going to mainnet; mainnet refuses the placeholder rates.
          </span>
        </div>
      )}
      {!view.active && !hot?.exists && (
        <p className="crypto-footnote">
          <KeyRound size={13} />
          <span>
            Enabling creates the server's own wallet: a new recovery phrase, stored encrypted in the database with a key written to the server's .env
            (TELESRV_CRYPTOPAY_WALLET_KEY). Back up that line, or the recovery phrase: without either, the coins cannot be recovered if the server is lost.
          </span>
        </p>
      )}
    </>
  );
}

function ServerWalletSection({ hot }: { hot: NonNullable<CryptoWalletView["server_wallet"]> }) {
  return (
    <section className="section-block settings-panel">
      <SectionHead
        title="Server wallet"
        text="The server holds the keys: it receives payments and sends the withdrawals you confirm here."
        action={
          <ActionButton
            compact
            tone="danger"
            label="Show recovery phrase"
            icon={<Eye size={15} />}
            path="/api/actions/cryptopay-recovery-phrase"
            payload={() => ({})}
            disabled={!hot.key_ready}
            secretField="recovery_phrase"
            secretWords
          />
        }
      />
      {!hot.key_ready && hot.key_problem && <Alert>{hot.key_problem}</Alert>}
      <Facts>
        <Fact label="Key id" mono>{hot.key_id || "—"}</Fact>
        <Fact label="Created">{hot.created_at ? `${formatDate(hot.created_at)}${hot.created_by ? ` by ${hot.created_by}` : ""}` : "—"}</Fact>
        <Fact label="Wallet key">
          {hot.key_ready ? (
            <>
              <span className="mono">TELESRV_CRYPTOPAY_WALLET_KEY</span>
              {hot.env_file && <span className="fact-sub"> in {hot.env_file}</span>}
            </>
          ) : (
            <Badge tone="danger">missing</Badge>
          )}
        </Fact>
      </Facts>
    </section>
  );
}

function ChainSection({ cw, canWithdraw, onChanged }: { cw: CryptoWalletView["chains"][number]; canWithdraw: boolean; onChanged: () => void }) {
  const assets = useMemo(() => [cw.chain.native, ...cw.chain.tokens], [cw.chain]);
  const columns: Column<CryptoAddressView>[] = [
    { key: "index", label: "#", className: "mono", sortValue: (r) => r.index, render: (r) => r.index },
    {
      key: "address",
      label: "Address",
      sortValue: (r) => r.address,
      render: (r) =>
        r.address_url ? (
          <a className="mono" href={r.address_url} target="_blank" rel="noreferrer noopener" title={r.address}>
            {short(r.address)}
          </a>
        ) : (
          <span className="mono" title={r.address}>{short(r.address)}</span>
        )
    },
    {
      key: "key",
      label: "Key",
      sortValue: (r) => (r.current_key ? 0 : 1),
      render: (r) => (r.current_key ? <Badge tone="good">server wallet</Badge> : <Badge tone="warn">{`other key ${short(r.key_id, 8, 4)}`}</Badge>)
    },
    {
      key: "invoices",
      label: "Invoices",
      align: "right",
      sortValue: (r) => r.invoices,
      render: (r) => (
        <span>
          {r.invoices}
          {r.open_invoices > 0 && <span className="cell-sub"> · {r.open_invoices} open</span>}
        </span>
      )
    },
    ...assets.map(
      (a): Column<CryptoAddressView> => ({
        key: `bal-${a.symbol}`,
        label: a.symbol,
        align: "right",
        firstDir: "desc",
        sortValue: (r) => Number(r.balances?.find((b) => b.symbol === a.symbol)?.amount ?? 0),
        render: (r) => {
          if (r.error) return <span className="danger-text" title={r.error}>error</span>;
          const b = r.balances?.find((x) => x.symbol === a.symbol);
          return b && b.raw !== "0" ? <span className="mono">{b.amount}</span> : <span className="muted-cell">0</span>;
        }
      })
    ),
    {
      key: "last",
      label: "Last invoice",
      firstDir: "desc",
      sortValue: (r) => new Date(r.last_invoice_at).getTime() || 0,
      render: (r) => <span title={formatDate(r.last_invoice_at)}>{formatRelative(r.last_invoice_at)}</span>
    }
  ];
  return (
    <div className="crypto-chain">
      <div className="crypto-chain-head">
        <div>
          <h3>{cw.chain.name}</h3>
          <span>{`Chain id ${cw.chain.network_id} · RPC ${cw.chain.rpc_url || "public default"}`}</span>
        </div>
        <NetworkBadge testnet={cw.chain.testnet} />
      </div>
      {cw.error && <Alert>{cw.error}</Alert>}
      {cw.truncated && <Alert>Only the first addresses are listed.</Alert>}
      <div className="metric-row">
        {assets.map((a) => {
          const s = cw.sweepable?.find((b) => b.symbol === a.symbol);
          const t = cw.totals?.find((b) => b.symbol === a.symbol);
          const other = t && s && t.raw !== s.raw ? `${t.amount} incl. other keys` : "";
          return <Metric key={a.symbol} label={other ? `${a.symbol} · ${other}` : a.symbol} value={s?.amount ?? "0"} mono />;
        })}
        <Metric label="Deposit addresses" value={String(cw.addresses.length)} />
      </div>
      <DataTable columns={columns} rows={cw.addresses} rowKey={(r) => `${r.key_id}/${r.index}`} empty="No deposit addresses yet. They appear with the first invoice." />
      {canWithdraw && <WithdrawPanel chain={cw.chain.key} testnet={cw.chain.testnet} sweepable={cw.sweepable} onDone={onChanged} />}
    </div>
  );
}

function WithdrawPanel({ chain, testnet, sweepable, onDone }: { chain: string; testnet: boolean; sweepable: CryptoAssetBalance[] | null; onDone: () => void }) {
  const [to, setTo] = useState("");
  const funds = nonZero(sweepable);
  const valid = isEvmAddress(to);
  return (
    <div className="crypto-inset">
      <div className="crypto-inset-head">
        <Send size={15} />
        <strong>Withdraw</strong>
        <span>{funds.length ? funds.map((b) => `${b.amount} ${b.symbol}`).join(" + ") : "Nothing to withdraw yet"}</span>
      </div>
      <p className="crypto-hint">
        Sends everything on the server wallet's addresses on this chain to your address, minus the network fee. The dry run shows the exact
        transactions before anything is sent.
      </p>
      <div className="crypto-inline-form">
        <label className="form-field">
          <span>Destination address</span>
          <input className="mono" value={to} onChange={(e) => setTo(e.target.value)} placeholder="0x…" name={`withdraw-${chain}`} {...noAutofill} />
        </label>
        <ActionButton
          tone="danger"
          label={testnet ? "Withdraw (testnet)" : "Withdraw"}
          icon={<Send size={15} />}
          path="/api/actions/cryptopay-withdraw"
          payload={() => ({ chain, to: to.trim() })}
          disabled={!valid || funds.length === 0}
          onDone={() => {
            setTo("");
            onDone();
          }}
        />
      </div>
      {to.trim() !== "" && !valid && <p className="field-error">Enter an address of 0x and 40 hex characters.</p>}
    </div>
  );
}

function PendingTable({ rows }: { rows: CryptoPendingView[] }) {
  const columns: Column<CryptoPendingView>[] = [
    { key: "invoice", label: "Invoice", className: "mono", render: (r) => `#${r.invoice_id}` },
    { key: "amount", label: "Amount", align: "right", render: (r) => <span><span className="mono">{r.amount}</span> {r.asset}<span className="cell-sub"> {r.chain}</span></span> },
    { key: "conf", label: "Confirmations", align: "right", render: (r) => `${r.confirmations} / ${r.required}` },
    {
      key: "tx",
      label: "Transaction",
      render: (r) =>
        r.tx_url ? (
          <a className="mono" href={r.tx_url} target="_blank" rel="noreferrer noopener">{short(r.tx_hash)}</a>
        ) : (
          <span className="mono">{short(r.tx_hash)}</span>
        )
    },
    { key: "to", label: "To", render: (r) => <span className="mono" title={r.address}>{short(r.address)}</span> },
    { key: "seen", label: "Seen", render: (r) => <span title={formatDate(r.first_seen_at)}>{formatRelative(r.first_seen_at)}</span> }
  ];
  return (
    <section className="section-block settings-panel">
      <SectionHead title="Incoming payments" text="Seen on the chain, waiting for enough confirmations." />
      <DataTable columns={columns} rows={rows} rowKey={(r) => `${r.invoice_id}/${r.tx_hash}`} empty="No payments waiting for confirmations." />
    </section>
  );
}

function SweepsTable({ rows }: { rows: CryptoSweepView[] }) {
  const columns: Column<CryptoSweepView>[] = [
    { key: "when", label: "When", render: (r) => <span title={formatDate(r.created_at)}>{formatRelative(r.created_at)}</span> },
    { key: "kind", label: "Kind", render: (r) => (r.kind === "auto" ? <Badge>auto-sweep</Badge> : <Badge tone="good">{r.actor || "manual"}</Badge>) },
    { key: "amounts", label: "Amounts", render: (r) => <span className="mono">{r.amounts}</span> },
    { key: "to", label: "To", render: (r) => <span className="mono" title={r.destination}>{short(r.destination)}<span className="cell-sub"> {r.chain}</span></span> },
    { key: "fee", label: "Fee", align: "right", render: (r) => <span className="mono">{r.fee}</span> },
    {
      key: "result",
      label: "Transactions",
      render: (r) => (
        <span title={(r.tx_hashes ?? []).join("\n")}>
          {r.sent} sent{r.failed > 0 && <span className="danger-text">, {r.failed} failed</span>}
        </span>
      )
    }
  ];
  return (
    <section className="section-block settings-panel">
      <SectionHead title="Withdrawals" text="Manual withdrawals and automatic sweeps from the server wallet." />
      <DataTable columns={columns} rows={rows} rowKey={(r) => String(r.id)} empty="No withdrawals yet." />
    </section>
  );
}

// ---------------------------------------------------------------------------
// Advanced settings
// ---------------------------------------------------------------------------

const advancedFields = [
  "packages",
  "rates",
  "chains",
  "rpc_url",
  "confirmations",
  "explorer_url",
  "tokens",
  "invoice_ttl",
  "poll_interval",
  "late_window",
  "auto_sweep_to",
  "auto_sweep_min"
] as const;
type FieldName = (typeof advancedFields)[number];

const fieldLabels: Record<FieldName, string> = {
  packages: "Stars packages",
  rates: "Coin rates (USD)",
  chains: "Chains",
  rpc_url: "RPC URL",
  confirmations: "Confirmations",
  explorer_url: "Explorer",
  tokens: "Tokens",
  invoice_ttl: "Invoice lifetime",
  poll_interval: "Poll interval",
  late_window: "Late payments",
  auto_sweep_to: "Auto-sweep to",
  auto_sweep_min: "Auto-sweep above"
};

const fieldHints: Record<FieldName, string> = {
  packages: "stars:USD price, comma separated, e.g. 100:1.99,500:8.99. The apps' Top Up and Gift Stars screens show these.",
  rates: "SYMBOL:USD price of one coin, e.g. ETH:3000,USDC:1 (or chain:SYMBOL:USD). Fixed rates: update them when prices move.",
  chains: "Chain keys, e.g. sepolia (testnet) or ethereum,base. Only sepolia has a public default RPC.",
  rpc_url: "One URL for one chain, or chain=url,… . Empty = the chain's public default. Shown masked: it may contain an API key.",
  confirmations: "Blocks before a payment counts, e.g. 12 or sepolia=3,base=10. Empty = the chain's default.",
  explorer_url: "Block explorer for transaction links (https): one URL or chain=url,… . Empty = the chain's default.",
  tokens: "ERC-20 tokens accepted besides the native coin: chain:SYMBOL:contract:decimals, comma separated. Give each a rate above.",
  invoice_ttl: "How long an invoice's amount and address stay valid, 5m to 24h.",
  poll_interval: "How often each chain is checked for payments, 1s to 10m.",
  late_window: "Payments arriving this long after an invoice expired are still credited, up to 720h.",
  auto_sweep_to: "A cold address of yours: the server sends the wallet's coins there when they pass the threshold below. Empty = off.",
  auto_sweep_min: "Native coin amount that triggers the auto-sweep, e.g. 0.5."
};

const fieldGroups: { title: string; fields: FieldName[] }[] = [
  { title: "Prices", fields: ["packages", "rates"] },
  { title: "Chains", fields: ["chains", "rpc_url", "confirmations", "explorer_url", "tokens"] },
  { title: "Invoices", fields: ["invoice_ttl", "poll_interval", "late_window"] },
  { title: "Auto-sweep", fields: ["auto_sweep_to", "auto_sweep_min"] }
];

function emptyFields(): Record<FieldName, FieldState> {
  const out = {} as Record<FieldName, FieldState>;
  for (const f of advancedFields) out[f] = { mode: "keep", value: "" };
  return out;
}

function AdvancedSection({ view, onChanged }: { view: CryptoPaySettingsView; onChanged: () => void }) {
  const [fields, setFields] = useState(emptyFields);
  const values: Record<FieldName, CryptoSettingValue> = {
    packages: view.packages,
    rates: view.rates,
    chains: view.chains,
    rpc_url: view.rpc_url,
    confirmations: view.confirmations,
    explorer_url: view.explorer_url,
    tokens: view.tokens,
    invoice_ttl: view.invoice_ttl,
    poll_interval: view.poll_interval,
    late_window: view.late_window,
    auto_sweep_to: view.auto_sweep_to,
    auto_sweep_min: view.auto_sweep_min
  };
  const changes = advancedFields.filter((f) => fields[f].mode !== "keep");
  const required: FieldName[] = ["packages", "rates", "chains", "confirmations", "invoice_ttl", "poll_interval", "late_window"];
  const invalid = changes.some((f) => fields[f].mode === "set" && required.includes(f) && !fields[f].value.trim());

  function setField(name: FieldName, patch: Partial<FieldState>) {
    setFields((cur) => ({ ...cur, [name]: { ...cur[name], ...patch } }));
  }

  return (
    <section className="section-block settings-panel crypto-advanced">
      <Disclosure title="Advanced" hint="Packages, coin rates, chains, RPC, confirmations, explorer, tokens, invoice timing and auto-sweep">
        <p className="crypto-hint">
          Saved here, these apply at once, without a restart. “Default” removes your value so the built-in default applies (Sepolia testnet with
          placeholder prices).
        </p>
        <Facts>
          <Fact label="Receiving key" mono>{view.server_wallet ? `server wallet ${view.key_id ?? ""}` : "none yet (Enable crypto payments creates it)"}</Fact>
          <Fact label="Chains in effect">{(view.chain_list ?? []).map((c) => `${c.name} (${c.confirmations} conf.)`).join(", ") || "—"}</Fact>
        </Facts>
        {fieldGroups.map((group) => (
          <div key={group.title} className="crypto-setting-group">
            <h4>{group.title}</h4>
            {group.fields.map((name) => {
              const v = values[name] ?? { value: "", source: "default", default: "" };
              const f = fields[name];
              const placeholder = (name === "packages" && view.placeholder_packages) || (name === "rates" && view.placeholder_rates);
              const fallback = v.default || (name.startsWith("auto_sweep") || name === "tokens" ? "none" : "per chain");
              return (
                <div key={name} className={`crypto-setting ${f.mode !== "keep" ? "dirty" : ""}`.trim()}>
                  <div className="crypto-setting-text">
                    <strong>{fieldLabels[name]}</strong>
                    <span>{fieldHints[name]}</span>
                  </div>
                  <div className="crypto-setting-value">
                    <span className="mono">{v.value || "—"}</span>
                    <span className="crypto-setting-badges">
                      <SourceBadge v={v} />
                      {placeholder && <Badge tone="warn">placeholder</Badge>}
                    </span>
                    <span className="fact-sub">Default: <span className="mono">{fallback}</span></span>
                  </div>
                  <div className="crypto-setting-change">
                    <select
                      value={f.mode}
                      onChange={(e) => setField(name, { mode: e.target.value as FieldMode, value: f.value || (e.target.value === "set" ? v.value : "") })}
                      aria-label={`Change ${fieldLabels[name]}`}
                    >
                      <option value="keep">Keep</option>
                      <option value="set">Set…</option>
                      <option value="default" disabled={v.source !== "panel"}>Default</option>
                    </select>
                    {f.mode === "set" && (
                      <input
                        className="mono"
                        value={f.value}
                        onChange={(e) => setField(name, { value: e.target.value })}
                        placeholder={name === "rpc_url" ? "empty = the chain's public default" : name.startsWith("auto_sweep") || name === "tokens" ? "empty = none" : "value"}
                        aria-label={fieldLabels[name]}
                        name={`cryptopay-${name}`}
                        {...noAutofill}
                      />
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        ))}
        <div className="settings-save-row">
          <span className="settings-save-note">
            <KeyRound size={13} /> Payments arrive on the server wallet's addresses only; its key is TELESRV_CRYPTOPAY_WALLET_KEY in the server's .env.
          </span>
          {changes.length > 0 && (
            <button className="btn" type="button" onClick={() => setFields(emptyFields())}>
              Discard
            </button>
          )}
          <ActionButton
            tone="warn"
            label={changes.length ? `Save ${changes.length} change${changes.length === 1 ? "" : "s"}` : "Save"}
            icon={<ShieldCheck size={15} />}
            path="/api/actions/cryptopay-settings"
            disabled={changes.length === 0 || invalid}
            payload={() => settingsPayload(view.version, fields)}
            onError={conflictMessage}
            onDone={() => {
              setFields(emptyFields());
              onChanged();
            }}
          />
        </div>
      </Disclosure>
    </section>
  );
}
