// NOWPayments' settings panel (Payments › Providers › NOWPayments): its
// keys, options and tools. Switching it on and off is the card's switch
// (PaymentProviders.tsx), not here. The API key and IPN secret are typed
// here once, sent to the server (which stores them encrypted) and never come
// back: the page only shows whether they are set and a masked hint. The
// request preview of the save dialog hides them too.

import type { ReactNode } from "react";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { SaveBar, plural } from "../components/kit";
import { Cable, Check, Coins, Copy, KeyRound, Play } from "../components/icons";
import { Alert, Badge } from "../components/ui";
import { Disclosure, Fact, Facts, FieldRow, Segmented, Toggle, noAutofill, useRoutineSave } from "../components/settingsUi";
import { copyToClipboard } from "../clipboard";
import { formatDate } from "../lib/format";
import type { CryptoProviderTestResult, CryptoProviderView } from "../types";
import { conflictMessage, type ProviderPanelProps } from "./paymentsShared";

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
        <Fact label="Service">{r.status_ok ? <Badge tone="good">reachable</Badge> : <Badge tone="danger">{r.status_error || "not reachable"}</Badge>}</Fact>
        <Fact label="API key">{r.key_ok ? <span className="good-text">{keyText}</span> : <span className="danger-text">{keyText}</span>}</Fact>
      </Facts>
    </div>
  );
}

function CredentialState({ set, hint }: { set: boolean; hint?: string }) {
  return set ? (
    <span>
      <Badge tone="good">saved</Badge> <span className="mono fact-sub">{hint || "hidden"}</span>
    </span>
  ) : (
    <Badge tone="warn">not set</Badge>
  );
}

function PanelSection({ title, text, children }: { title: string; text?: string; children: ReactNode }) {
  return (
    <section className="provider-section">
      <div className="provider-section-head">
        <h3>{title}</h3>
        {text && <p>{text}</p>}
      </div>
      {children}
    </section>
  );
}

export function NowPaymentsSettings({ provider, onChanged }: ProviderPanelProps) {
  const [view, setView] = useState<CryptoProviderView | null>(null);
  const [error, setError] = useState("");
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
  const { busy: saving, save } = useRoutineSave();

  async function load() {
    setError("");
    try {
      const v = await api.cryptoProvider();
      setView(v);
      setSandbox(v.sandbox);
      setFeeByUser(v.fee_paid_by_user);
      setPayout(v.payout_currency_set ? v.payout_currency : "");
    } catch (err) {
      setError(errorMessage(err));
    }
  }
  useEffect(() => {
    void load();
  }, [provider.settings_version]);

  if (!view) {
    return error ? <Alert>NOWPayments: {error}</Alert> : <p className="crypto-empty">Loading…</p>;
  }

  const on = view.enabled;
  const sb = sandbox ?? view.sandbox;
  const fee = feeByUser ?? view.fee_paid_by_user;
  const storedPayout = view.payout_currency_set ? view.payout_currency : "";
  const payoutValue = (payout ?? storedPayout).trim().toLowerCase();
  const changes: string[] = [];
  if (sb !== view.sandbox) changes.push(sb ? "test mode on" : "test mode off (live payments)");
  if (fee !== view.fee_paid_by_user) changes.push(fee ? "fees paid by the buyer" : "fees paid by you");
  if (payoutValue !== storedPayout) changes.push(`payout ${payoutValue || "default"}`);
  if (apiKey.trim()) changes.push("new API key");
  if (ipnSecret.trim()) changes.push("new IPN secret");
  if (clear) changes.push("remove the saved keys");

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
    onChanged();
  }

  function discard() {
    setSandbox(view!.sandbox);
    setFeeByUser(view!.fee_paid_by_user);
    setPayout(storedPayout);
    setApiKey("");
    setIpnSecret("");
    setClear(false);
  }

  const id = Number(invoiceID.trim().replace(/^#/, ""));
  const validInvoice = Number.isInteger(id) && id > 0;
  const credentialsReady = view.api_key_set && view.ipn_secret_set;

  return (
    <div className="provider-panel-body">
      {view.apply_error && <Alert>{view.apply_error}</Alert>}
      {view.problems.length > 0 && <Alert>{view.problems.join("; ")}</Alert>}

      <PanelSection title="About" text={provider.summary}>
        {provider.fees && <p className="crypto-hint">{provider.fees}</p>}
        <Facts>
          <Fact label="Status">{provider.state_text}</Fact>
          <Fact label="Mode">{view.sandbox ? <Badge tone="warn">Test mode (sandbox)</Badge> : <Badge>Live</Badge>}</Fact>
          {view.minimum_usd && <Fact label="Smallest payment">{view.minimum_usd}</Fact>}
          {view.updated_at && <Fact label="Last changed">{`${formatDate(view.updated_at)}${view.updated_by ? ` by ${view.updated_by}` : ""}`}</Fact>}
        </Facts>
      </PanelSection>

      <PanelSection title="Connect" text="Where to get the keys:">
        <ol className="crypto-steps">
          {provider.setup.map((step) => (
            <li key={step}>{step}</li>
          ))}
        </ol>
        <div className="settings-fields">
          <FieldRow title="API key" hint={<CredentialState set={view.api_key_set} hint={view.api_key_hint} />}>
            <input
              className="mono"
              type="password"
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
              placeholder={view.api_key_set ? "Leave empty to keep the saved key" : "Paste the API key"}
              aria-label="API key"
              name="np-api-key"
              {...noAutofill}
              autoComplete="new-password"
            />
          </FieldRow>
          <FieldRow title="IPN secret" hint={<CredentialState set={view.ipn_secret_set} hint={view.ipn_secret_hint} />}>
            <input
              className="mono"
              type="password"
              value={ipnSecret}
              onChange={(e) => setIpnSecret(e.target.value)}
              placeholder={view.ipn_secret_set ? "Leave empty to keep the saved secret" : "Paste the IPN secret"}
              aria-label="IPN secret"
              name="np-ipn-secret"
              {...noAutofill}
              autoComplete="new-password"
            />
          </FieldRow>
          <FieldRow title="Callback URL" hint="Sent with every invoice automatically. Shown here for reference.">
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
              <span className="muted-cell">The server has no checkout address yet (TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL)</span>
            )}
          </FieldRow>
        </div>
        <div className="provider-test-row">
          <button className="btn icon-text" type="button" onClick={() => void runTest()} disabled={testing || (!apiKey.trim() && !view.api_key_set)}>
            <Cable size={15} /> {testing ? "Testing…" : "Test connection"}
          </button>
          <span className="crypto-hint">Checks the service and the API key{apiKey.trim() ? " you typed" : ""}. Changes nothing.</span>
        </div>
        {testError && <Alert>{testError}</Alert>}
        {test && <TestResult r={test} />}
      </PanelSection>

      <PanelSection title="Options">
        <div className="settings-fields">
          <FieldRow
            title="Test mode"
            hint={sb ? "Sandbox: test payments only, no real money. Needs sandbox keys." : "Live: real payments. Needs live keys."}
          >
            <Segmented
              label="Mode"
              value={sb ? "sandbox" : "live"}
              options={[
                { value: "live", label: "Live" },
                { value: "sandbox", label: "Test (sandbox)" }
              ]}
              onChange={(v) => setSandbox(v === "sandbox")}
            />
          </FieldRow>
          <FieldRow title="Who pays the fees" hint={fee ? "The buyer pays the service and network fees on top of the price." : "The fees come out of your payout."}>
            <Segmented
              label="Fees"
              value={fee ? "buyer" : "merchant"}
              options={[
                { value: "buyer", label: "Buyer" },
                { value: "merchant", label: "You" }
              ]}
              onChange={(v) => setFeeByUser(v === "buyer")}
            />
          </FieldRow>
          <FieldRow
            title="Payout currency"
            hint={`The currency set as your payout wallet in the NOWPayments dashboard; used to work out the smallest payment. Empty = ${view.payout_currency || "the default"}.`}
          >
            <input className="mono" value={payout ?? storedPayout} onChange={(e) => setPayout(e.target.value)} placeholder="usdtsol" aria-label="Payout currency" name="np-payout" {...noAutofill} />
          </FieldRow>
          {view.credentials_sealed && (
            <FieldRow title="Remove the saved keys" hint={on ? "Disable NOWPayments first." : "Deletes the API key and IPN secret from the server."}>
              <Toggle checked={clear} onChange={setClear} label="Remove the saved keys" disabled={on} />
            </FieldRow>
          )}
        </div>
      </PanelSection>

      <p className="settings-save-note provider-key-note">
        <KeyRound size={13} /> Keys are stored encrypted on the server and never shown again.
      </p>
      <SaveBar
        dirty={changes.length > 0}
        busy={saving}
        onSave={() =>
          void save(
            "/api/actions/cryptopay-provider",
            {
              expected_version: view.version,
              sandbox: sb === view.sandbox ? undefined : sb,
              fee_paid_by_user: fee === view.fee_paid_by_user ? undefined : fee,
              payout_currency: payoutValue === storedPayout ? undefined : payoutValue,
              api_key: apiKey.trim() || undefined,
              ipn_secret: ipnSecret.trim() || undefined,
              clear_credentials: clear || undefined
            },
            "NOWPayments settings saved",
            conflictMessage
          ).then((ok) => { if (ok) done(); })
        }
        onDiscard={discard}
        saveLabel={`Save ${plural(changes.length, "change")}`}
        message={`Will save: ${changes.join(", ")}.`}
      />
      {!credentialsReady && <p className="crypto-hint">Enter both keys and save them, then enable NOWPayments with the switch on its card.</p>}

      <Disclosure title="Tools" hint="Check a payment whose notification never arrived; test payments">
        <p className="crypto-hint">
          The server re-reads every payment NOWPayments told it about once a minute until it settles. If a notification never arrived, take the payment
          id from the NOWPayments dashboard (Payments) and check it here: it is credited once, and only if it carries this invoice's order id
          (owpg-&lt;invoice&gt;) and is finished for the full price. You can also resend the notification from the NOWPayments dashboard.
        </p>
        <div className="settings-fields">
          <FieldRow title="Invoice" hint="The invoice number, from the Transactions tab.">
            <input className="mono" value={invoiceID} onChange={(e) => setInvoiceID(e.target.value)} placeholder="e.g. 42" aria-label="Invoice number" name="np-invoice" {...noAutofill} />
          </FieldRow>
          <FieldRow title="Check a payment" hint="Empty payment id = re-read the payments already known for the invoice.">
            <span className="unit-input">
              <input className="mono" value={paymentID} onChange={(e) => setPaymentID(e.target.value)} placeholder="NOWPayments payment id" aria-label="NOWPayments payment id" name="np-payment" {...noAutofill} />
              <ActionButton
                compact
                tier="destructive"
                tone="neutral"
                consequence="Reads the payment from NOWPayments and, if it is finished for the full price and carries this invoice's order id, credits the invoice's Stars once."
                confirmLabel="Check and credit"
                label="Check"
                icon={<Coins size={15} />}
                path="/api/actions/cryptopay-provider-reconcile"
                disabled={!validInvoice}
                payload={() => ({ invoice_id: id, payment_id: paymentID.trim() || undefined })}
              />
            </span>
          </FieldRow>
          <FieldRow
            title="Test payment"
            hint={view.sandbox ? "Open a checkout in an app first (Top Up Stars); its invoice appears on the Transactions tab." : "Needs test mode, and an invoice created in it."}
          >
            <span className="unit-input">
              <select value={sandboxCase} onChange={(e) => setSandboxCase(e.target.value)} aria-label="Test payment outcome" disabled={!view.sandbox}>
                <option value="success">Finished (credits)</option>
                <option value="partially_paid">Partially paid</option>
                <option value="failed">Failed</option>
                <option value="common">Stays waiting</option>
              </select>
              <ActionButton
                compact
                tier="destructive"
                tone="neutral"
                consequence="Asks the NOWPayments test service to report a payment with the chosen outcome for this invoice. A finished test payment credits its Stars."
                confirmLabel="Send test payment"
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
    </div>
  );
}
