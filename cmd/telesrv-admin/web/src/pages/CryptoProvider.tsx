// Payment provider section of the crypto wallet page: app checkouts are paid
// either on the server wallet (the chains below) or through NOWPayments'
// hosted invoice page. The NOWPayments API key and IPN secret are typed here
// once, sent to the server (which seals them with the wallet key) and never
// come back: the page only shows whether they are set and a masked hint. The
// request preview of the save dialog hides them too.

import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { Cable, Coins, Copy, KeyRound, Play, RefreshCw, ShieldCheck } from "../components/icons";
import { Alert, Badge, Metric, SectionHead, Summary } from "../components/ui";
import { copyToClipboard } from "../clipboard";
import { formatDate } from "../lib/format";
import type { CryptoProviderTestResult, CryptoProviderView } from "../types";

function conflictMessage(err: unknown): string | undefined {
  return /conflict|version/i.test(errorMessage(err)) ? "The provider settings were changed elsewhere meanwhile: reload the page and try again." : undefined;
}

function TestResult({ r }: { r: CryptoProviderTestResult }) {
  return (
    <div className="wallet-summary">
      <Summary label="API" value={r.base_url} mono />
      <Summary label="GET /v1/status" value={r.status_ok ? "OK" : r.status_error || "failed"} />
      <Summary
        label="API key (GET /v1/merchant/coins)"
        value={r.key_ok ? `accepted, ${r.coins} coins enabled${r.coins_sample?.length ? ` (${r.coins_sample.join(", ")}${r.coins > r.coins_sample.length ? ", …" : ""})` : ""}` : r.key_error || (r.status_ok ? "refused" : "not tried")}
      />
    </div>
  );
}

export function CryptoProviderSection({ onChanged }: { onChanged?: () => void }) {
  const [view, setView] = useState<CryptoProviderView | null>(null);
  const [error, setError] = useState("");
  const [provider, setProvider] = useState("");
  const [sandbox, setSandbox] = useState<boolean | null>(null);
  const [feeByUser, setFeeByUser] = useState<boolean | null>(null);
  const [payout, setPayout] = useState<string | null>(null);
  const [apiKey, setApiKey] = useState("");
  const [ipnSecret, setIpnSecret] = useState("");
  const [clear, setClear] = useState(false);
  const [test, setTest] = useState<CryptoProviderTestResult | null>(null);
  const [testError, setTestError] = useState("");
  const [testing, setTesting] = useState(false);
  const [copied, setCopied] = useState(false);
  const [invoiceID, setInvoiceID] = useState("");
  const [paymentID, setPaymentID] = useState("");
  const [sandboxCase, setSandboxCase] = useState("success");

  async function load() {
    setError("");
    try {
      const v = await api.cryptoProvider();
      setView(v);
      setProvider(v.provider);
      setSandbox(v.sandbox);
      setFeeByUser(v.fee_paid_by_user);
      setPayout(v.payout_currency_set ? v.payout_currency : "");
    } catch (err) {
      setError(errorMessage(err));
    }
  }
  useEffect(() => {
    void load();
  }, []);

  if (!view) {
    return error ? <Alert>Payment provider: {error}</Alert> : null;
  }

  const sb = sandbox ?? view.sandbox;
  const fee = feeByUser ?? view.fee_paid_by_user;
  const storedPayout = view.payout_currency_set ? view.payout_currency : "";
  const payoutValue = (payout ?? storedPayout).trim().toLowerCase();
  const changes: string[] = [];
  if (provider !== view.provider) changes.push(provider === "nowpayments" ? "use NOWPayments" : "use the server wallet");
  if (sb !== view.sandbox) changes.push(sb ? "sandbox on" : "sandbox off");
  if (fee !== view.fee_paid_by_user) changes.push(fee ? "fees paid by the buyer" : "fees paid by you");
  if (payoutValue !== storedPayout) changes.push(`payout ${payoutValue || "default"}`);
  if (apiKey.trim()) changes.push("new API key");
  if (ipnSecret.trim()) changes.push("new IPN secret");
  if (clear) changes.push("remove the credentials");

  async function runTest() {
    setTesting(true);
    setTestError("");
    setTest(null);
    try {
      setTest(await api.cryptoProviderTest({ api_key: apiKey.trim() || undefined, sandbox: sb }));
    } catch (err) {
      setTestError(errorMessage(err));
    } finally {
      setTesting(false);
    }
  }

  function done() {
    setApiKey("");
    setIpnSecret("");
    setClear(false);
    void load();
    onChanged?.();
  }

  const id = Number(invoiceID.trim().replace(/^#/, ""));
  const validInvoice = Number.isInteger(id) && id > 0;

  return (
    <>
      <SectionHead
        title="Payment provider"
        text="Where app checkouts are paid: on the server wallet (the chains below), or on NOWPayments' hosted page (many coins; NOWPayments pays out to your own wallet)."
        action={
          <button className="btn icon-text" type="button" onClick={() => void load()}>
            <RefreshCw size={15} /> Reload
          </button>
        }
      />
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label="Checkouts paid via" value={view.active ? "NOWPayments" : view.provider === "nowpayments" ? "NOWPayments (not working)" : "Server wallet"} tone={view.active ? "good" : view.provider === "nowpayments" ? "danger" : "neutral"} />
        <Metric label="NOWPayments mode" value={view.sandbox ? "Sandbox" : "Live"} tone={view.sandbox ? "warn" : "neutral"} />
        <Metric label="Open NOWPayments invoices" value={String(view.open_invoices)} />
        <Metric label="Needs attention" value={String(view.needs_attention)} tone={view.needs_attention > 0 ? "warn" : "neutral"} />
      </div>
      {view.problems.length > 0 && <Alert>NOWPayments: {view.problems.join("; ")}</Alert>}
      <div className="wallet-summary">
        <Summary label="API key" value={view.api_key_set ? `set (${view.api_key_hint || "hidden"})` : "not set"} mono />
        <Summary label="IPN secret" value={view.ipn_secret_set ? `set (${view.ipn_secret_hint || "hidden"})` : "not set"} mono />
        <Summary label="API" value={view.api_base_url} mono />
        <Summary label="Packages" value={view.packages.join(", ") || "—"} />
        {view.updated_at && <Summary label="Changed" value={`${formatDate(view.updated_at)}${view.updated_by ? ` by ${view.updated_by}` : ""}`} />}
      </div>
      <div className="wallet-summary">
        <Summary label="IPN callback URL (sent with every invoice)" value={view.ipn_callback_url || "no checkout base URL"} mono />
        {view.ipn_callback_url && (
          <button
            className="btn icon-text"
            type="button"
            onClick={() => {
              void copyToClipboard(view.ipn_callback_url).then(() => setCopied(true));
            }}
          >
            <Copy size={15} /> {copied ? "Copied" : "Copy"}
          </button>
        )}
      </div>

      <details className="wallet-advanced" open={view.provider === "nowpayments" && !view.active}>
        <summary>
          <strong>NOWPayments settings</strong> <span className="muted-cell">provider, API key, IPN secret, sandbox, test connection</span>
        </summary>
        <p className="muted-cell">
          In the NOWPayments dashboard (account.nowpayments.io, or account-sandbox.nowpayments.io for the sandbox): create an API key (Settings &gt;
          Payments &gt; API keys) and generate the IPN secret (Settings &gt; Payments &gt; Instant payment notifications), then paste both here. The
          server sends the IPN callback URL above with every invoice, so nothing else has to be entered there. Sandbox keys work only with Sandbox
          on, live keys only with it off.
        </p>
        <div className="wallet-dest">
          <label className="form-field">
            <span>Provider</span>
            <select value={provider} onChange={(e) => setProvider(e.target.value)}>
              <option value="hotwallet">Server wallet (chains below)</option>
              <option value="nowpayments">NOWPayments (hosted page)</option>
            </select>
          </label>
          <label className="form-field">
            <span>Mode</span>
            <select value={sb ? "sandbox" : "live"} onChange={(e) => setSandbox(e.target.value === "sandbox")}>
              <option value="live">Live (api.nowpayments.io)</option>
              <option value="sandbox">Sandbox (api-sandbox.nowpayments.io, test payments)</option>
            </select>
          </label>
        </div>
        <div className="wallet-dest">
          <label className="form-field">
            <span>Fees paid by buyer</span>
            <select value={fee ? "buyer" : "merchant"} onChange={(e) => setFeeByUser(e.target.value === "buyer")}>
              <option value="buyer">Yes: the buyer pays NOWPayments' network and service fees on top of the price</option>
              <option value="merchant">No: the fees come out of your payout</option>
            </select>
          </label>
          <label className="form-field">
            <span>
              Payout currency <span className="muted-cell">(as in the NOWPayments dashboard; empty = {view.payout_currency_set ? "the default" : view.payout_currency})</span>
            </span>
            <input
              className="mono"
              value={payout ?? storedPayout}
              onChange={(e) => setPayout(e.target.value)}
              placeholder="usdtsol"
              autoComplete="off"
              spellCheck={false}
            />
          </label>
        </div>
        <div className="wallet-dest">
          <label className="form-field">
            <span>API key {view.api_key_set && <span className="muted-cell">(empty = keep the stored one)</span>}</span>
            <input
              className="mono"
              type="password"
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
              placeholder={view.api_key_set ? "•••••••• stored" : "paste the API key"}
              autoComplete="off"
              spellCheck={false}
            />
          </label>
          <label className="form-field">
            <span>IPN secret {view.ipn_secret_set && <span className="muted-cell">(empty = keep the stored one)</span>}</span>
            <input
              className="mono"
              type="password"
              value={ipnSecret}
              onChange={(e) => setIpnSecret(e.target.value)}
              placeholder={view.ipn_secret_set ? "•••••••• stored" : "paste the IPN secret"}
              autoComplete="off"
              spellCheck={false}
            />
          </label>
        </div>
        {view.credentials_sealed && (
          <label className="checkline">
            <input type="checkbox" checked={clear} onChange={(e) => setClear(e.target.checked)} disabled={provider === "nowpayments"} /> Remove the stored
            credentials (switch to the server wallet first)
          </label>
        )}
        <div className="wallet-actions">
          <button className="btn icon-text" type="button" onClick={() => void runTest()} disabled={testing || (!apiKey.trim() && !view.api_key_set)}>
            <Cable size={15} /> {testing ? "Testing…" : "Test connection"}
          </button>
          <ActionButton
            tone="warn"
            label={changes.length ? `Save and apply (${changes.join(", ")})` : "Save and apply"}
            icon={<ShieldCheck size={15} />}
            path="/api/actions/cryptopay-provider"
            disabled={changes.length === 0}
            payload={() => ({
              expected_version: view.version,
              provider: provider === view.provider ? undefined : provider,
              sandbox: sb === view.sandbox ? undefined : sb,
              fee_paid_by_user: fee === view.fee_paid_by_user ? undefined : fee,
              payout_currency: payoutValue === storedPayout ? undefined : payoutValue,
              api_key: apiKey.trim() || undefined,
              ipn_secret: ipnSecret.trim() || undefined,
              clear_credentials: clear || undefined
            })}
            previewRedact={["api_key", "ipn_secret"]}
            onError={conflictMessage}
            onDone={done}
          />
        </div>
        {testError && <Alert>{testError}</Alert>}
        {test && <TestResult r={test} />}
        <p className="muted-cell">
          <KeyRound size={13} /> The credentials are stored encrypted with the server wallet key (TELESRV_CRYPTOPAY_WALLET_KEY in the server's .env;
          created there the first time if missing) and are never shown again. Stars are credited only when NOWPayments reports a payment finished
          for the invoice's full USD price; partial payments and repeated deposits are listed under “Needs attention” on the Crypto payments page
          for a manual decision.
        </p>
      </details>

      <details className="wallet-advanced">
        <summary>
          <strong>NOWPayments tools</strong> <span className="muted-cell">check a payment whose notification never arrived; sandbox test payments</span>
        </summary>
        <p className="muted-cell">
          The server reads every payment NOWPayments has told it about again every minute until it settles. If a notification never arrived at all,
          take the payment id from the NOWPayments dashboard (Payments) and check it here: it is credited once, only if it carries this invoice's
          order id (owpg-&lt;invoice&gt;) and is finished for the full price. You can also resend the IPN from the NOWPayments dashboard.
        </p>
        <div className="wallet-dest">
          <label className="form-field">
            <span>Invoice # (ours)</span>
            <input className="mono" value={invoiceID} onChange={(e) => setInvoiceID(e.target.value)} placeholder="e.g. 42" autoComplete="off" />
          </label>
          <label className="form-field">
            <span>NOWPayments payment id</span>
            <input className="mono" value={paymentID} onChange={(e) => setPaymentID(e.target.value)} placeholder="empty = re-read the known ones" autoComplete="off" />
          </label>
          <ActionButton
            tone="warn"
            label="Check payment"
            icon={<Coins size={15} />}
            path="/api/actions/cryptopay-provider-reconcile"
            disabled={!validInvoice}
            payload={() => ({ invoice_id: id, payment_id: paymentID.trim() || undefined })}
          />
        </div>
        <div className="wallet-dest">
          <label className="form-field">
            <span>Sandbox test payment</span>
            <select value={sandboxCase} onChange={(e) => setSandboxCase(e.target.value)}>
              <option value="success">success (finished: credits)</option>
              <option value="partially_paid">partially_paid (needs attention)</option>
              <option value="failed">failed</option>
              <option value="common">common (stays waiting)</option>
            </select>
          </label>
          <ActionButton
            tone="neutral"
            label="Pay sandbox invoice"
            icon={<Play size={15} />}
            path="/api/actions/cryptopay-sandbox-pay"
            disabled={!validInvoice || !view.sandbox}
            payload={() => ({ invoice_id: id, case: sandboxCase })}
          />
        </div>
        {!view.sandbox && <p className="muted-cell">Sandbox test payments need Sandbox mode (and sandbox invoices).</p>}
        {view.sandbox && (
          <p className="muted-cell">
            <Badge tone="warn">SANDBOX</Badge> Open a checkout in an app first (Top Up Stars, crypto): its NOWPayments invoice appears on the Crypto
            payments page; enter its number here.
          </p>
        )}
      </details>
    </>
  );
}
