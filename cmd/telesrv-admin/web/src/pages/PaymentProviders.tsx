// Providers tab of the Payments page: every payment provider the server has,
// as a card with its own on/off switch and its own settings. Providers are
// listed in the server's order (by name): none is "the" provider. Switching
// one off stops new payments through it only; payments already started
// there still complete, and its settings stay.
//
// A provider's settings panel is looked up by id (providerPanels). A new
// provider needs its panel here and nothing else on this page.

import { ArrowsRotateRight, CreditCard, Wallet } from "@gravity-ui/icons";
import type { ComponentType, ReactNode } from "react";
import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { ChevronDown, Coins, ExternalLink, X } from "../components/icons";
import { Alert, Badge } from "../components/ui";
import type { PaymentProvider, PaymentsOverview } from "../types";
import { NowPaymentsSettings } from "./NowPaymentsSettings";
import { conflictMessage, type ProviderPanelProps } from "./paymentsShared";

const providerPanels: Record<string, ComponentType<ProviderPanelProps>> = {
  nowpayments: NowPaymentsSettings
};

export function KindIcon({ kind, size = 20 }: { kind: string; size?: number }) {
  if (kind === "card") return <CreditCard width={size} height={size} />;
  if (kind === "crypto") return <Coins size={size} />;
  return <Wallet width={size} height={size} />;
}

const stateLabel: Record<string, string> = {
  enabled: "Enabled",
  disabled: "Disabled",
  not_configured: "Not configured",
  problem: "Needs attention"
};

function stateTone(state: string): "good" | "warn" | "danger" | "neutral" {
  switch (state) {
    case "enabled":
      return "good";
    case "problem":
      return "danger";
    case "not_configured":
      return "warn";
    default:
      return "neutral";
  }
}

// ProviderSwitch: the on/off switch. It opens the usual reason / dry-run /
// confirm flow; switching on needs the provider set up first.
function ProviderSwitch({ p, onDone }: { p: PaymentProvider; onDone: () => void }) {
  const turnOn = !p.enabled;
  const blocked = turnOn && !p.configured;
  return (
    <ActionButton
      tier="routine"
      tone="neutral"
      successMessage={`${p.name} ${turnOn ? "enabled" : "disabled"}`}
      label={`${turnOn ? "Enable" : "Disable"} ${p.name}`}
      path="/api/actions/payments-provider-enabled"
      disabled={blocked}
      payload={() => ({ provider: p.id, enabled: turnOn, expected_version: p.settings_version })}
      onError={conflictMessage}
      onDone={onDone}
      renderTrigger={(open, disabled) => (
        <label
          className={`switch provider-switch ${disabled ? "disabled" : ""}`}
          title={blocked ? "Configure it first: enter its keys" : turnOn ? "Enable" : "Disable"}
        >
          <input
            type="checkbox"
            checked={p.enabled}
            disabled={disabled}
            aria-label={`${p.name} enabled`}
            onChange={(e) => {
              e.preventDefault();
              open();
            }}
          />
          <span className="switch-track" aria-hidden="true" />
        </label>
      )}
    />
  );
}

function ProviderCard({ p, selected, onConfigure, onChanged }: { p: PaymentProvider; selected: boolean; onConfigure: () => void; onChanged: () => void }) {
  const counts: ReactNode[] = [];
  if (p.open_invoices > 0) counts.push(<span key="o">{`${p.open_invoices} open`}</span>);
  if (p.needs_attention > 0) counts.push(<span key="a" className="warn-text">{`${p.needs_attention} need attention`}</span>);
  return (
    <article className={`provider-card state-${p.state} ${selected ? "selected" : ""}`.trim()}>
      <header className="provider-card-head">
        <span className={`provider-icon kind-${p.kind}`} aria-hidden="true">
          <KindIcon kind={p.kind} />
        </span>
        <span className="provider-title">
          <strong>{p.name}</strong>
          <span>{p.kind_label}</span>
        </span>
        <ProviderSwitch p={p} onDone={onChanged} />
      </header>
      <div className="provider-state">
        <Badge tone={stateTone(p.state)}>{stateLabel[p.state] ?? p.state}</Badge>
        {p.test_mode && (p.enabled || p.configured) && <Badge tone="warn">Test mode</Badge>}
        <span className="provider-state-text">{p.state_text}</span>
      </div>
      <p className="provider-summary">{p.summary}</p>
      {p.enabled && p.problems.length > 0 && <p className="provider-problem">{p.problems.join("; ")}</p>}
      <footer className="provider-card-foot">
        <button className={`btn ${selected ? "" : "primary"} icon-text`} type="button" onClick={onConfigure} aria-expanded={selected}>
          {selected ? "Close settings" : p.configured ? "Configure" : "Set up"}
          <ChevronDown size={14} className={selected ? "flip" : undefined} />
        </button>
        {counts.length > 0 && <span className="provider-counts">{counts}</span>}
        {p.website && (
          <a className="provider-link" href={p.website} target="_blank" rel="noreferrer noopener">
            Website <ExternalLink size={12} />
          </a>
        )}
      </footer>
    </article>
  );
}

export function PaymentProvidersTab() {
  const [view, setView] = useState<PaymentsOverview | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [selected, setSelected] = useState("");
  const panelRef = useRef<HTMLDivElement>(null);

  async function load() {
    setError("");
    setLoading(true);
    try {
      setView(await api.payments());
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
  }, []);
  useEffect(() => {
    if (selected) panelRef.current?.scrollIntoView({ behavior: "smooth", block: "start" });
  }, [selected]);

  if (!view) {
    return <div className="crypto-page">{error ? <Alert>Payments: {error}</Alert> : <p className="crypto-empty">Loading…</p>}</div>;
  }

  const enabled = view.providers.filter((p) => p.enabled);
  const broken = enabled.filter((p) => !p.ready);
  const methods = view.methods.map((m) => `${m.title}${m.test_mode ? " (test)" : ""}`);
  const current = view.providers.find((p) => p.id === selected);
  const Panel = current ? providerPanels[current.id] : undefined;

  let heroTitle = "Payments are off";
  let heroText = "No provider is enabled. The apps show that payments are not available on this server.";
  if (view.available) {
    heroTitle = broken.length > 0 ? "Payments are on, with a problem" : "Payments are on";
    heroText = `Buyers can pay with: ${methods.join(", ")}.`;
  } else if (enabled.length > 0) {
    heroTitle = "Payments are not working";
    heroText = "The enabled providers cannot take payments right now. Open their settings to see why.";
  }

  return (
    <div className="crypto-page">
      <section className={`status-hero ${view.available ? (broken.length ? "down" : "up") : enabled.length ? "down" : "idle"}`}>
        <span className="status-hero-dot" aria-hidden="true" />
        <div className="status-hero-text">
          <strong>{heroTitle}</strong>
          <span>{heroText}</span>
        </div>
        <div className="status-hero-actions">
          <button className="icon-btn" type="button" onClick={() => void load()} disabled={loading} aria-label="Reload" title="Reload">
            <ArrowsRotateRight className={loading ? "spin" : undefined} />
          </button>
        </div>
      </section>
      {error && <Alert>{error}</Alert>}
      {view.pricing.apply_error && <Alert>{view.pricing.apply_error}</Alert>}

      <div className="provider-grid">
        {view.providers.map((p) => (
          <ProviderCard
            key={p.id}
            p={p}
            selected={p.id === selected}
            onConfigure={() => setSelected(p.id === selected ? "" : p.id)}
            onChanged={() => void load()}
          />
        ))}
      </div>
      <p className="crypto-hint">
        Each provider is switched on and off on its own and keeps its settings while it is off. Turning a provider off stops new payments through
        it; payments buyers already started there still complete. More providers (for example card payments) appear here when a server update adds
        them.
      </p>

      {current && (
        <div ref={panelRef} className="provider-panel">
          <div className="provider-panel-head">
            <span className={`provider-icon kind-${current.kind}`} aria-hidden="true">
              <KindIcon kind={current.kind} />
            </span>
            <span className="provider-title">
              <strong>{`${current.name} settings`}</strong>
              <span>{current.kind_label}</span>
            </span>
            <button className="icon-btn" type="button" onClick={() => setSelected("")} aria-label="Close settings" title="Close">
              <X size={15} />
            </button>
          </div>
          {Panel ? <Panel provider={current} onChanged={() => void load()} /> : <p className="crypto-empty">This provider has no settings in this panel yet.</p>}
        </div>
      )}
    </div>
  );
}
