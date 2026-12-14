// Settings tab of the crypto payments page. Crypto payments go through
// NOWPayments only: on/off, the Stars packages, the NOWPayments credentials
// and settings, and the tools for a payment whose notification never
// arrived. The API key and IPN secret are typed here once, sent to the
// server (which stores them encrypted) and never come back: the page only
// shows whether they are set and a masked hint. The request preview of the
// save dialog hides them too.

import { ArrowsRotateRight } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { Cable, Check, Coins, Copy, KeyRound, Play, Power, ShieldCheck } from "../components/icons";
import { Alert, Badge, Metric, SectionHead } from "../components/ui";
import { Disclosure, Fact, Facts, FieldRow, Segmented, Toggle, noAutofill } from "../components/settingsUi";
import { copyToClipboard } from "../clipboard";
import { formatDate, formatQuantity } from "../lib/format";
import type { CryptoPackageRow, CryptoProviderTestResult, CryptoProviderView } from "../types";

function conflictMessage(err: unknown): string | undefined {
  return /conflict|version/i.test(errorMessage(err)) ? "The crypto payment settings were changed elsewhere meanwhile: reload the page and try again." : undefined;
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

// PackagesTable: the Stars packages, fewest Stars first, one compact row each.
function PackagesTable({ rows }: { rows: CryptoPackageRow[] }) {
  if (rows.length === 0) {
    return <p className="crypto-empty">No packages.</p>;
  }
  return (
    <table className="crypto-packages">
      <thead>
        <tr>
          <th>Stars</th>
          <th>Price</th>
          <th>Per 100 ★</th>
          <th />
        </tr>
      </thead>
      <tbody>
        {rows.map((p) => {
          const price = Number(p.usd.replace(/^\$/, ""));
          const per100 = p.stars > 0 && Number.isFinite(price) ? `$${((price * 100) / p.stars).toFixed(2)}` : "—";
          return (
            <tr key={`${p.stars}-${p.added ? "a" : "c"}`} className={p.offered ? undefined : "off"}>
              <td>{formatQuantity(String(p.stars))} ★</td>
              <td className="mono">{p.usd}</td>
              <td className="mono">{per100}</td>
              <td>{p.added ? <Badge tone="good">minimum, added</Badge> : !p.offered ? <Badge>below minimum</Badge> : null}</td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

function PackagesSection({ view, onChanged }: { view: CryptoProviderView; onChanged: () => void }) {
  const setting = view.packages_setting;
  const [value, setValue] = useState<string | null>(null);
  const current = value ?? setting.value;
  const dirty = current.replace(/\s+/g, "") !== setting.value.replace(/\s+/g, "");
  const rows = view.package_rows ?? [];
  const offered = rows.filter((r) => r.offered).length;

  function done() {
    setValue(null);
    onChanged();
  }

  return (
    <section className="section-block settings-panel">
      <SectionHead
        title="Stars packages"
        text={`${offered} of ${rows.length} on sale in the apps' Top Up and Gift Stars screens, the checkout page and @premiumbot.`}
      />
      {view.minimum_note && <p className="crypto-hint">{view.minimum_note}</p>}
      <PackagesTable rows={rows} />
      <Disclosure title="Edit packages" hint={setting.source === "panel" ? "Your own list" : "The built-in default list"}>
        <div className="settings-fields">
          <FieldRow title="Packages" hint="stars:USD price, comma separated (at most 20), e.g. 500:2.37,1000:4.70.">
            <textarea
              className="mono crypto-packages-input"
              rows={3}
              value={current}
              onChange={(e) => setValue(e.target.value)}
              aria-label="Stars packages"
              name="cryptopay-packages"
              {...noAutofill}
            />
          </FieldRow>
        </div>
        <div className="settings-save-row">
          <span className="settings-save-note">{setting.source === "panel" ? <Badge>panel</Badge> : <Badge>default</Badge>}</span>
          {dirty && (
            <button className="btn" type="button" onClick={() => setValue(null)}>
              Discard
            </button>
          )}
          <ActionButton
            tone="neutral"
            label="Restore default"
            path="/api/actions/cryptopay-settings"
            disabled={setting.source !== "panel"}
            payload={() => ({ expected_version: view.settings_version, packages: { mode: "default" } })}
            onError={conflictMessage}
            onDone={done}
          />
          <ActionButton
            tone="warn"
            label="Save packages"
            icon={<ShieldCheck size={15} />}
            path="/api/actions/cryptopay-settings"
            disabled={!dirty || current.trim() === ""}
            payload={() => ({ expected_version: view.settings_version, packages: { mode: "set", value: current.trim() } })}
            onError={conflictMessage}
            onDone={done}
          />
        </div>
      </Disclosure>
    </section>
  );
}

export function CryptoSettingsTab({ onChanged }: { onChanged?: () => void }) {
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
  const [loading, setLoading] = useState(false);

  async function load() {
    setError("");
    setLoading(true);
    try {
      const v = await api.cryptoProvider();
      setView(v);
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
      <div className="crypto-page">
        {error ? <Alert>Crypto payments: {error}</Alert> : <p className="crypto-empty">Loading…</p>}
      </div>
    );
  }

  const on = view.provider === "nowpayments";
  const sb = sandbox ?? view.sandbox;
  const fee = feeByUser ?? view.fee_paid_by_user;
  const storedPayout = view.payout_currency_set ? view.payout_currency : "";
  const payoutValue = (payout ?? storedPayout).trim().toLowerCase();
  const changes: string[] = [];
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
    setSandbox(view!.sandbox);
    setFeeByUser(view!.fee_paid_by_user);
    setPayout(storedPayout);
    setApiKey("");
    setIpnSecret("");
    setClear(false);
  }

  const id = Number(invoiceID.trim().replace(/^#/, ""));
  const validInvoice = Number.isInteger(id) && id > 0;
  const broken = on && !view.active;
  const credentialsReady = view.api_key_set && view.ipn_secret_set;
  const statusLine = [
    view.sandbox ? "NOWPayments sandbox" : "NOWPayments",
    broken ? "not working" : "",
    !on && !credentialsReady ? "enter the API key and IPN secret below first" : ""
  ].filter(Boolean).join(" · ");

  return (
    <div className="crypto-page">
      <section className={`status-hero ${view.active ? "up" : broken ? "down" : "idle"}`}>
        <span className="status-hero-dot" aria-hidden="true" />
        <div className="status-hero-text">
          <strong>{on ? (view.active ? "Crypto payments are on" : "Crypto payments are on, but not working") : "Crypto payments are off"}</strong>
          <span>{statusLine}</span>
        </div>
        <div className="status-hero-actions">
          <button className="icon-btn" type="button" onClick={() => void load()} disabled={loading} aria-label="Reload" title="Reload">
            <ArrowsRotateRight className={loading ? "spin" : undefined} />
          </button>
          <ActionButton
            tone={on ? "warn" : "primary"}
            label={on ? "Turn off" : "Turn on"}
            icon={<Power size={15} />}
            path="/api/actions/cryptopay-provider"
            disabled={!on && !credentialsReady}
            payload={() => ({ expected_version: view.version, provider: on ? "off" : "nowpayments" })}
            onError={conflictMessage}
            onDone={done}
          />
        </div>
      </section>
      {view.apply_error && <Alert>{view.apply_error}</Alert>}
      {view.problems.length > 0 && <Alert>{view.problems.join("; ")}</Alert>}
      <div className="metric-row">
        <Metric label="Mode" value={view.sandbox ? "Sandbox" : "Live"} tone={view.sandbox ? "warn" : "neutral"} />
        <Metric label="Minimum payment" value={view.minimum_usd || "—"} />
        <Metric label="Open invoices" value={String(view.open_invoices)} />
        <Metric label="Needs attention" value={String(view.needs_attention)} tone={view.needs_attention > 0 ? "warn" : "neutral"} />
      </div>

      <PackagesSection view={view} onChanged={done} />

      <section className="section-block settings-panel">
        <SectionHead title="NOWPayments" text="Buyers pay on NOWPayments' page with the coin they choose; NOWPayments pays out to the wallet set in its dashboard." />
        <Facts>
          <Fact label="API key"><CredentialState set={view.api_key_set} hint={view.api_key_hint} /></Fact>
          <Fact label="IPN secret"><CredentialState set={view.ipn_secret_set} hint={view.ipn_secret_hint} /></Fact>
          <Fact label="API" mono>{view.api_base_url}</Fact>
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

        <Disclosure title="NOWPayments settings" hint="Mode, fees, payout currency and credentials" defaultOpen={broken || !credentialsReady}>
          <ol className="crypto-steps">
            <li>
              Open the NOWPayments dashboard: <span className="mono">account.nowpayments.io</span> (or <span className="mono">account-sandbox.nowpayments.io</span> for
              the sandbox).
            </li>
            <li>Create an API key under Settings › Payments › API keys, and generate the IPN secret under Settings › Payments › Instant payment notifications.</li>
            <li>Paste both below. The callback URL above is sent with every invoice, so nothing else needs to be entered there.</li>
          </ol>
          <div className="settings-fields">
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
              <FieldRow title="Remove the stored credentials" hint={on ? "Turn crypto payments off first." : "Deletes the API key and IPN secret from the server."}>
                <Toggle checked={clear} onChange={setClear} label="Remove the stored credentials" disabled={on} />
              </FieldRow>
            )}
          </div>
          {testError && <Alert>{testError}</Alert>}
          {test && <TestResult r={test} />}
          <div className="settings-save-row">
            <span className="settings-save-note">
              <KeyRound size={13} /> Credentials are stored encrypted (key TELESRV_CRYPTOPAY_WALLET_KEY in the server's .env) and never shown again.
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
    </div>
  );
}
