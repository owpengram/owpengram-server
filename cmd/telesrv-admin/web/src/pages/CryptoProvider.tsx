// Payment provider section of the crypto wallet page: app checkouts are paid
// either on the server wallet (the chains below) or through NOWPayments'
// hosted invoice page. The NOWPayments API key and IPN secret are typed here
// once, sent to the server (which seals them with the wallet key) and never
// come back: the page only shows whether they are set and a masked hint. The
// request preview of the save dialog hides them too.

import { ArrowsRotateRight } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { Cable, Check, Coins, Copy, KeyRound, Play, ShieldCheck } from "../components/icons";
import { Alert, Badge, Metric, SectionHead } from "../components/ui";
import { Disclosure, Fact, Facts, FieldRow, Segmented, Toggle, noAutofill } from "../components/settingsUi";
import { copyToClipboard } from "../clipboard";
import { formatDate } from "../lib/format";
import type { CryptoProviderTestResult, CryptoProviderView } from "../types";

function conflictMessage(err: unknown): string | undefined {
  return /conflict|version/i.test(errorMessage(err)) ? "The provider settings were changed elsewhere meanwhile: reload the page and try again." : undefined;
}

function TestResult({ r }: { r: CryptoProviderTestResult }) {
  const keyText = r.key_ok
    ? `Accepted · ${r.coins} coins enabled${r.coins_sample?.length ? ` (${r.coins_sample.join(", ")}${r.coins > r.coins_sample.length ? ", …" : ""})` : ""}`
    : r.key_error || (r.status_ok ? "Refused" : "Not tried");
  return (
    <div className="crypto-inset">
      <div className="crypto-inset-head">
        <Cable size={15} />
        <strong>Connection test</strong>
        <span className="mono">{r.base_url}</span>
      </div>
      <Facts>
        <Fact label="API status">{r.status_ok ? <Badge tone="good">OK</Badge> : <Badge tone="danger">{r.status_error || "failed"}</Badge>}</Fact>
        <Fact label="API key">{r.key_ok ? <span className="good-text">{keyText}</span> : <span className="danger-text">{keyText}</span>}</Fact>
      </Facts>
    </div>
  );
}

function CredentialState({ set, hint }: { set: boolean; hint?: string }) {
  return set ? (
    <span>
      <Badge tone="good">set</Badge> <span className="mono fact-sub">{hint || "hidden"}</span>
    </span>
  ) : (
    <Badge tone="warn">not set</Badge>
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
  const [loading, setLoading] = useState(false);

  async function load() {
    setError("");
    setLoading(true);
    try {
      const v = await api.cryptoProvider();
      setView(v);
      setProvider(v.provider);
      setSandbox(v.sandbox);
      setFeeByUser(v.fee_paid_by_user);
      setPayout(v.payout_currency_set ? v.payout_currency : "");
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
  }, []);

  if (!view) {
    return (
      <section className="section-block settings-panel">
        <SectionHead title="Payment provider" />
        {error ? <Alert>Payment provider: {error}</Alert> : <p className="crypto-empty">Loading…</p>}
      </section>
    );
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

  function discard() {
    setProvider(view!.provider);
    setSandbox(view!.sandbox);
    setFeeByUser(view!.fee_paid_by_user);
    setPayout(storedPayout);
    setApiKey("");
    setIpnSecret("");
    setClear(false);
  }

  const id = Number(invoiceID.trim().replace(/^#/, ""));
  const validInvoice = Number.isInteger(id) && id > 0;
  const brokenNowPayments = view.provider === "nowpayments" && !view.active;

  return (
    <section className="section-block settings-panel">
      <SectionHead
        title="Payment provider"
        text="Where app checkouts are paid: on the server wallet (the chains below), or on NOWPayments' hosted page, which takes many coins and pays out to your own wallet."
        action={
          <button className="icon-btn" type="button" onClick={() => void load()} disabled={loading} aria-label="Reload" title="Reload">
            <ArrowsRotateRight className={loading ? "spin" : undefined} />
          </button>
        }
      />
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric
          label="Checkouts paid via"
          value={view.active ? "NOWPayments" : brokenNowPayments ? "NOWPayments (not working)" : "Server wallet"}
          tone={view.active ? "good" : brokenNowPayments ? "danger" : "neutral"}
        />
        <Metric label="NOWPayments mode" value={view.sandbox ? "Sandbox" : "Live"} tone={view.sandbox ? "warn" : "neutral"} />
        <Metric label="Open NOWPayments invoices" value={String(view.open_invoices)} />
        <Metric label="Needs attention" value={String(view.needs_attention)} tone={view.needs_attention > 0 ? "warn" : "neutral"} />
      </div>
      {view.problems.length > 0 && <Alert>NOWPayments: {view.problems.join("; ")}</Alert>}

      <Facts>
        <Fact label="API key"><CredentialState set={view.api_key_set} hint={view.api_key_hint} /></Fact>
        <Fact label="IPN secret"><CredentialState set={view.ipn_secret_set} hint={view.ipn_secret_hint} /></Fact>
        <Fact label="API" mono>{view.api_base_url}</Fact>
        <Fact label="Packages">{view.packages.join(", ") || "—"}</Fact>
        <Fact label="IPN callback URL">
          {view.ipn_callback_url ? (
            <span className="fact-copy">
              <span className="mono">{view.ipn_callback_url}</span>
              <button
                className="btn compact-btn icon-text"
                type="button"
                onClick={() => {
                  void copyToClipboard(view.ipn_callback_url).then(() => setCopied(true));
                }}
              >
                {copied ? <Check size={14} /> : <Copy size={14} />} {copied ? "Copied" : "Copy"}
              </button>
            </span>
          ) : (
            <span className="muted-cell">No checkout base URL yet</span>
          )}
        </Fact>
        {view.updated_at && <Fact label="Last changed">{`${formatDate(view.updated_at)}${view.updated_by ? ` by ${view.updated_by}` : ""}`}</Fact>}
      </Facts>

      <Disclosure title="NOWPayments settings" hint="Provider, mode, fees, payout currency and credentials" defaultOpen={brokenNowPayments}>
        <ol className="crypto-steps">
          <li>
            Open the NOWPayments dashboard: <span className="mono">account.nowpayments.io</span> (or <span className="mono">account-sandbox.nowpayments.io</span> for
            the sandbox).
          </li>
          <li>Create an API key under Settings › Payments › API keys, and generate the IPN secret under Settings › Payments › Instant payment notifications.</li>
          <li>Paste both below. The callback URL above is sent with every invoice, so nothing else needs to be entered there.</li>
        </ol>
        <div className="settings-fields">
          <FieldRow title="Provider" hint="Where the apps' checkout sends the buyer.">
            <Segmented
              label="Provider"
              value={provider === "nowpayments" ? "nowpayments" : "hotwallet"}
              options={[
                { value: "hotwallet", label: "Server wallet" },
                { value: "nowpayments", label: "NOWPayments" }
              ]}
              onChange={setProvider}
            />
          </FieldRow>
          <FieldRow title="Mode" hint={sb ? "api-sandbox.nowpayments.io: test payments only. Sandbox keys work only here." : "api.nowpayments.io: real payments. Live keys work only here."}>
            <Segmented
              label="Mode"
              value={sb ? "sandbox" : "live"}
              options={[
                { value: "live", label: "Live" },
                { value: "sandbox", label: "Sandbox" }
              ]}
              onChange={(v) => setSandbox(v === "sandbox")}
            />
          </FieldRow>
          <FieldRow title="Network and service fees" hint={fee ? "The buyer pays NOWPayments' fees on top of the price." : "The fees come out of your payout."}>
            <Segmented
              label="Fees"
              value={fee ? "buyer" : "merchant"}
              options={[
                { value: "buyer", label: "Buyer pays" },
                { value: "merchant", label: "You pay" }
              ]}
              onChange={(v) => setFeeByUser(v === "buyer")}
            />
          </FieldRow>
          <FieldRow title="Payout currency" hint={`As set in the NOWPayments dashboard. Empty = ${view.payout_currency_set ? "the default" : view.payout_currency || "the default"}.`}>
            <input className="mono" value={payout ?? storedPayout} onChange={(e) => setPayout(e.target.value)} placeholder="usdtsol" aria-label="Payout currency" name="np-payout" {...noAutofill} />
          </FieldRow>
          <FieldRow title="API key" hint={view.api_key_set ? "Stored. Leave empty to keep it." : "Not set yet."}>
            <input
              className="mono"
              type="password"
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
              placeholder={view.api_key_set ? "Keep the stored key" : "Paste the API key"}
              aria-label="API key"
              name="np-api-key"
              {...noAutofill}
              autoComplete="new-password"
            />
          </FieldRow>
          <FieldRow title="IPN secret" hint={view.ipn_secret_set ? "Stored. Leave empty to keep it." : "Not set yet."}>
            <input
              className="mono"
              type="password"
              value={ipnSecret}
              onChange={(e) => setIpnSecret(e.target.value)}
              placeholder={view.ipn_secret_set ? "Keep the stored secret" : "Paste the IPN secret"}
              aria-label="IPN secret"
              name="np-ipn-secret"
              {...noAutofill}
              autoComplete="new-password"
            />
          </FieldRow>
          {view.credentials_sealed && (
            <FieldRow title="Remove the stored credentials" hint={provider === "nowpayments" ? "Switch the provider to the server wallet first." : "Deletes the API key and IPN secret from the server."}>
              <Toggle checked={clear} onChange={setClear} label="Remove the stored credentials" disabled={provider === "nowpayments"} />
            </FieldRow>
          )}
        </div>
        {testError && <Alert>{testError}</Alert>}
        {test && <TestResult r={test} />}
        <div className="settings-save-row">
          <span className="settings-save-note">
            <KeyRound size={13} /> Credentials are stored encrypted with the server wallet key and never shown again.
          </span>
          {changes.length > 0 && (
            <button className="btn" type="button" onClick={discard}>
              Discard
            </button>
          )}
          <button className="btn icon-text" type="button" onClick={() => void runTest()} disabled={testing || (!apiKey.trim() && !view.api_key_set)}>
            <Cable size={15} /> {testing ? "Testing…" : "Test connection"}
          </button>
          <ActionButton
            tone="warn"
            label={changes.length ? `Save ${changes.length} change${changes.length === 1 ? "" : "s"}` : "Save"}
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
        {changes.length > 0 && <p className="crypto-hint">{`Will ${changes.join(", ")}.`}</p>}
        <p className="crypto-hint">
          Stars are credited only when NOWPayments reports a payment finished for the invoice's full USD price. Partial payments and repeated deposits
          are listed under “Needs attention” on the Invoices tab for your decision.
        </p>
      </Disclosure>

      <Disclosure title="NOWPayments tools" hint="Check a payment whose notification never arrived; sandbox test payments">
        <p className="crypto-hint">
          The server re-reads every payment NOWPayments told it about once a minute until it settles. If a notification never arrived, take the payment
          id from the NOWPayments dashboard (Payments) and check it here: it is credited once, and only if it carries this invoice's order id
          (owpg-&lt;invoice&gt;) and is finished for the full price. You can also resend the IPN from the NOWPayments dashboard.
        </p>
        <div className="settings-fields">
          <FieldRow title="Invoice" hint="Our invoice number, from the Invoices tab.">
            <input className="mono" value={invoiceID} onChange={(e) => setInvoiceID(e.target.value)} placeholder="e.g. 42" aria-label="Invoice number" name="np-invoice" {...noAutofill} />
          </FieldRow>
          <FieldRow title="Check a payment" hint="Empty payment id = re-read the payments already known for the invoice.">
            <span className="unit-input">
              <input className="mono" value={paymentID} onChange={(e) => setPaymentID(e.target.value)} placeholder="NOWPayments payment id" aria-label="NOWPayments payment id" name="np-payment" {...noAutofill} />
              <ActionButton
                compact
                tone="warn"
                label="Check"
                icon={<Coins size={15} />}
                path="/api/actions/cryptopay-provider-reconcile"
                disabled={!validInvoice}
                payload={() => ({ invoice_id: id, payment_id: paymentID.trim() || undefined })}
              />
            </span>
          </FieldRow>
          <FieldRow
            title="Sandbox test payment"
            hint={view.sandbox
              ? "Open a checkout in an app first (Top Up Stars, crypto); its invoice appears on the Invoices tab."
              : "Needs Sandbox mode, and an invoice created in it."}
          >
            <span className="unit-input">
              <select value={sandboxCase} onChange={(e) => setSandboxCase(e.target.value)} aria-label="Sandbox outcome" disabled={!view.sandbox}>
                <option value="success">Finished (credits)</option>
                <option value="partially_paid">Partially paid</option>
                <option value="failed">Failed</option>
                <option value="common">Stays waiting</option>
              </select>
              <ActionButton
                compact
                tone="neutral"
                label="Pay"
                icon={<Play size={15} />}
                path="/api/actions/cryptopay-sandbox-pay"
                disabled={!validInvoice || !view.sandbox}
                payload={() => ({ invoice_id: id, case: sandboxCase })}
              />
            </span>
          </FieldRow>
        </div>
      </Disclosure>
    </section>
  );
}
