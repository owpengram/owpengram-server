// Pricing tab of the Payments page: the settings every provider shares --
// the currency and the Stars packages on sale. Provider settings (keys,
// test mode, fees) live on each provider's card.

import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { SaveBar } from "../components/kit";
import { Alert, Badge, SectionHead } from "../components/ui";
import { Disclosure, Fact, Facts, FieldRow, noAutofill, useRoutineSave } from "../components/settingsUi";
import { formatQuantity } from "../lib/format";
import type { CryptoPackageRow, PaymentsOverview } from "../types";
import { conflictMessage } from "./paymentsShared";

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

export function PaymentsPricingTab() {
  const [view, setView] = useState<PaymentsOverview | null>(null);
  const [error, setError] = useState("");
  const [value, setValue] = useState<string | null>(null);
  const { busy: saving, save } = useRoutineSave();

  async function load() {
    setError("");
    try {
      setView(await api.payments());
    } catch (err) {
      setError(errorMessage(err));
    }
  }
  useEffect(() => {
    void load();
  }, []);

  if (!view) {
    return <div className="crypto-page">{error ? <Alert>Payments: {error}</Alert> : <p className="crypto-empty">Loading…</p>}</div>;
  }

  const pricing = view.pricing;
  const setting = pricing.packages_setting;
  const current = value ?? setting.value;
  const dirty = current.replace(/\s+/g, "") !== setting.value.replace(/\s+/g, "");
  const rows = pricing.package_rows ?? [];
  const offered = rows.filter((r) => r.offered).length;

  function done() {
    setValue(null);
    void load();
  }

  return (
    <div className="crypto-page">
      {error && <Alert>{error}</Alert>}
      {pricing.apply_error && <Alert>{pricing.apply_error}</Alert>}
      <section className="section-block settings-panel">
        <SectionHead title="General" text="Shared by every payment provider." />
        <Facts>
          <Fact label="Currency">{pricing.currency} <span className="fact-sub">(prices are set in US dollars)</span></Fact>
          <Fact label="Smallest payment">
            {pricing.minimum_usd ? (
              <span>
                {pricing.minimum_usd} <span className="fact-sub">set by the enabled providers' own minimums</span>
              </span>
            ) : (
              <span className="muted-cell">No minimum in force{view.available ? "" : " (no provider is taking payments)"}</span>
            )}
          </Fact>
        </Facts>
      </section>

      <section className="section-block settings-panel">
        <SectionHead
          title="Stars packages"
          text={`${offered} of ${rows.length} on sale in the apps' Top Up and Gift Stars screens, the checkout page and @premiumbot.`}
        />
        {pricing.minimum_note && <p className="crypto-hint">{pricing.minimum_note}</p>}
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
                name="payments-packages"
                {...noAutofill}
              />
            </FieldRow>
          </div>
          <div className="settings-save-row">
            <span className="settings-save-note">{setting.source === "panel" ? <Badge>panel</Badge> : <Badge>default</Badge>}</span>
            <ActionButton
              tier="routine"
              tone="neutral"
              label="Restore default"
              successMessage="Default packages restored"
              path="/api/actions/cryptopay-settings"
              disabled={setting.source !== "panel"}
              payload={() => ({ expected_version: pricing.settings_version, packages: { mode: "default" } })}
              onError={conflictMessage}
              onDone={done}
            />
          </div>
          <SaveBar
            dirty={dirty}
            busy={saving}
            onSave={() =>
              void save("/api/actions/cryptopay-settings", { expected_version: pricing.settings_version, packages: { mode: "set", value: current.trim() } }, "Packages saved", conflictMessage)
                .then((ok) => { if (ok) done(); })
            }
            onDiscard={() => setValue(null)}
            saveLabel="Save packages"
            disabled={current.trim() === ""}
          />
        </Disclosure>
      </section>
    </div>
  );
}
