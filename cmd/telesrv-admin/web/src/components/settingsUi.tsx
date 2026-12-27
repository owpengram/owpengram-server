import { ChevronDown, CircleInfo } from "@gravity-ui/icons";
import { useCallback, useState } from "react";
import type { ReactNode } from "react";
import { api, errorMessage } from "../api";
import { showToast } from "../lib/toast";

// Small building blocks shared by the settings-style pages (Sign-in method,
// crypto payments): one setting per row, pick-one cards, segmented choices,
// key/value facts and a collapsible section. Styles are in 06-refresh.css.

// FieldRow: the setting's name and explanation on the left, its control on
// the right -- the same row the .env editor draws. `tip` puts a longer
// explanation behind an info icon next to the name instead of under it.
export function FieldRow({ title, hint, tip, children }: { title: string; hint?: ReactNode; tip?: string; children: ReactNode }) {
  return (
    <div className="settings-field">
      <div className="settings-field-text">
        <span className="storage-row-title">
          {title}
          {tip && <InfoTip text={tip} />}
        </span>
        {hint && <span className="settings-field-desc">{hint}</span>}
      </div>
      <div className="settings-field-control">{children}</div>
    </div>
  );
}

// InfoTip: an info icon that shows `text` on hover or keyboard focus.
export function InfoTip({ text }: { text: string }) {
  return (
    <span className="info-tip" tabIndex={0} role="note" aria-label={text}>
      <CircleInfo aria-hidden="true" />
      <span className="info-tip-bubble" aria-hidden="true">{text}</span>
    </span>
  );
}

export function ChoiceCard({ active, icon, title, text, badge, onClick }: { active: boolean; icon?: ReactNode; title: string; text: string; badge?: string; onClick: () => void }) {
  return (
    <button type="button" className={`choice-card ${active ? "active" : ""}`.trim()} onClick={onClick} aria-pressed={active}>
      {icon && <span className="choice-card-icon">{icon}</span>}
      <span className="choice-card-text">
        <strong>
          {title}
          {badge && <span className="choice-card-badge">{badge}</span>}
        </strong>
        <span>{text}</span>
      </span>
      <span className="choice-card-radio" aria-hidden="true" />
    </button>
  );
}

export function Segmented<T extends string>({
  value,
  options,
  onChange,
  label,
  disabled
}: {
  value: T;
  options: { value: T; label: string }[];
  onChange: (v: T) => void;
  label: string;
  disabled?: boolean;
}) {
  return (
    <div className="segmented" role="radiogroup" aria-label={label}>
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          className={value === o.value ? "active" : ""}
          disabled={disabled}
          onClick={() => onChange(o.value)}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

export function Toggle({ checked, onChange, label, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: string; disabled?: boolean }) {
  return (
    <label className="switch">
      <input type="checkbox" checked={checked} disabled={disabled} onChange={(event) => onChange(event.target.checked)} aria-label={label} />
      <span className="switch-track" aria-hidden="true" />
    </label>
  );
}

// Facts: read-only key/value pairs, one per row.
export function Facts({ children }: { children: ReactNode }) {
  return <dl className="facts">{children}</dl>;
}

export function Fact({ label, children, mono }: { label: string; children: ReactNode; mono?: boolean }) {
  return (
    <div className="fact">
      <dt>{label}</dt>
      <dd className={mono ? "mono" : undefined}>{children}</dd>
    </div>
  );
}

// Disclosure: a titled section that opens on click, for settings most
// operators never need.
export function Disclosure({ title, hint, defaultOpen, children }: { title: string; hint?: string; defaultOpen?: boolean; children: ReactNode }) {
  return (
    <details className="disclosure" open={defaultOpen}>
      <summary>
        <span className="disclosure-text">
          <strong>{title}</strong>
          {hint && <span>{hint}</span>}
        </span>
        <ChevronDown className="disclosure-chevron" />
      </summary>
      <div className="disclosure-body">{children}</div>
    </details>
  );
}

export const noAutofill = {
  autoComplete: "off",
  spellCheck: false,
  "data-1p-ignore": "",
  "data-lpignore": "true",
  "data-bwignore": "true"
} as const;

// useRoutineSave runs a settings save behind a SaveBar: a routine edit, so no
// reason and no confirmation step -- the server records it in the audit log
// as a routine edit. save() resolves true when the server applied it; a
// refusal is shown as a toast and returned as false.
export function useRoutineSave() {
  const [busy, setBusy] = useState(false);
  const save = useCallback(async (
    path: string,
    payload: Record<string, unknown>,
    successMessage = "Saved",
    onError?: (err: unknown) => string | undefined
  ): Promise<boolean> => {
    setBusy(true);
    try {
      const result = await api.action(path, { ...payload, command_id: "", reason: "", confirm: true });
      if (result.error) {
        showToast(onError?.(result.error) || result.message || result.error, "danger");
        return false;
      }
      showToast(successMessage);
      return true;
    } catch (err) {
      showToast(onError?.(err) || errorMessage(err), "danger");
      return false;
    } finally {
      setBusy(false);
    }
  }, []);
  return { busy, save };
}
