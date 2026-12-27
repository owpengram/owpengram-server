import { Check, Copy, Loader2 } from "./icons";
import type { ReactNode } from "react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { copyToClipboard } from "../clipboard";
import { showToast } from "../lib/toast";
import type { CommandResult } from "../types";
import { Avatar } from "./Avatar";
import { Modal, ModalHead } from "./Modal";
import { Alert, JsonBlock } from "./ui";

type ActionTone = "neutral" | "warn" | "danger" | "primary";

// Two tiers of confirmation (owner decision 2026-12-27):
//
//   routine      a reversible edit (a name, a flag, a catalog entry, a
//                setting). Runs at once, no dialog, no reason asked; the audit
//                log still records who did it, to what, and the request.
//   destructive  irreversible or harmful to one target (delete, freeze, mark
//                scam, revoke). One dialog: who it hits, what happens, a
//                reason, Cancel focused. With confirmText the operator types
//                the target's name/@username before the button unlocks.
//   mass         touches many accounts (broadcasts, grants to everyone,
//                backfills, purges, restart). Like destructive, plus a dry run
//                when the dialog opens whose result is shown as a summary, and
//                the operator types the number of accounts (confirmText).
//
// The default is "destructive" on purpose: a call site that forgot to say
// which tier it is gets a confirmation, never a silent mutation.
export type ActionTier = "routine" | "destructive" | "mass";

// ConfirmTarget is what the dialog shows so the operator sees whom the action
// hits: an avatar, a name and an @username, or a count for mass actions.
export type ConfirmTarget = {
  id?: number;
  kind?: "user" | "channel";
  name: string;
  username?: string;
  // A second line, e.g. "Supergroup · 1,204 members" or "ID 1234".
  detail?: string;
  firstName?: string;
  lastName?: string;
};

export function ActionButton({
  label,
  path,
  payload,
  icon,
  compact = false,
  tone = "neutral",
  tier = "destructive",
  target,
  consequence,
  confirmText,
  confirmHint,
  confirmLabel,
  successMessage,
  disabled = false,
  onDone,
  onError,
  secretField,
  previewRedact: _previewRedact,
  renderTrigger,
  title
}: {
  label: string;
  path: string;
  payload: () => Record<string, unknown>;
  icon?: ReactNode;
  compact?: boolean;
  // Look of the trigger. Neutral by default; danger is for destructive
  // triggers only.
  tone?: ActionTone;
  tier?: ActionTier;
  target?: ConfirmTarget;
  // The consequence in plain words, shown in the dialog.
  consequence?: ReactNode;
  // Text the operator must type to unlock the action (a name, an @username,
  // a number). Compared case-insensitively; a leading @ is optional.
  confirmText?: string;
  // What to call the thing they type, e.g. "the account's name".
  confirmHint?: string;
  // Label of the button inside the dialog; defaults to label.
  confirmLabel?: string;
  // Toast text after a routine edit; defaults to "Saved".
  successMessage?: string;
  // disabled keeps a form from running at all while its own validation is
  // unhappy, so the operator fixes the field instead of reading a backend
  // rejection.
  disabled?: boolean;
  onDone?: (result: CommandResult) => void;
  // renderTrigger swaps the default button for a custom one (a toggle switch)
  // while keeping the same flow. Called with the onClick the default button
  // would use.
  renderTrigger?: (onClick: () => void, disabled: boolean) => ReactNode;
  // onError lets a page replace the raw backend text for a failure the
  // operator cannot fix by editing the form (an optimistic-locking 409).
  onError?: (error: unknown) => string | undefined;
  // secretField names a key in result.details that holds a one-time secret
  // (a bot token); it is shown once in its own copy box after the action.
  secretField?: string;
  // Kept for callers; the request JSON is no longer shown to the operator.
  previewRedact?: string[];
  title?: string;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  // Result of a routine action that has something to show (a secret).
  const [shown, setShown] = useState<CommandResult | null>(null);

  async function runRoutine() {
    setBusy(true);
    try {
      const result = await api.action(path, { ...payload(), reason: "", confirm: true });
      if (result.error) {
        showToast(result.message || result.error, "danger");
        return;
      }
      onDone?.(result);
      if (secretField && result.details && typeof result.details[secretField] === "string") {
        setShown(result);
      } else {
        showToast(successMessage || "Saved");
      }
    } catch (err) {
      showToast(onError?.(err) || errorMessage(err), "danger");
    } finally {
      setBusy(false);
    }
  }

  function trigger() {
    if (tier === "routine") {
      void runRoutine();
      return;
    }
    setOpen(true);
  }

  const isDisabled = disabled || busy;
  const triggerClass = `btn ${tone === "danger" ? "danger" : tone === "warn" ? "warn" : tone === "primary" ? "primary" : ""} ${compact ? "compact-btn" : ""} ${icon || busy ? "icon-text" : ""}`.replace(/\s+/g, " ").trim();

  return (
    <>
      {renderTrigger ? renderTrigger(trigger, isDisabled) : (
        <button className={triggerClass} type="button" disabled={isDisabled} onClick={trigger} title={title} aria-busy={busy || undefined}>
          {busy ? <Loader2 size={15} className="spin" /> : icon}
          {label}
        </button>
      )}
      {open && (
        <ConfirmActionDialog
          label={label}
          path={path}
          payload={payload}
          tier={tier}
          target={target}
          consequence={consequence}
          confirmText={confirmText}
          confirmHint={confirmHint}
          confirmLabel={confirmLabel || label}
          secretField={secretField}
          onError={onError}
          onDone={onDone}
          onClose={() => setOpen(false)}
        />
      )}
      {shown && <ResultDialog label={label} result={shown} secretField={secretField} onClose={() => setShown(null)} />}
    </>
  );
}

function normalizeTyped(value: string): string {
  return value.trim().replace(/^@/, "").replace(/[\s,]/g, "").toLowerCase();
}

function ConfirmActionDialog({
  label,
  path,
  payload,
  tier,
  target,
  consequence,
  confirmText,
  confirmHint,
  confirmLabel,
  secretField,
  onError,
  onDone,
  onClose
}: {
  label: string;
  path: string;
  payload: () => Record<string, unknown>;
  tier: ActionTier;
  target?: ConfirmTarget;
  consequence?: ReactNode;
  confirmText?: string;
  confirmHint?: string;
  confirmLabel: string;
  secretField?: string;
  onError?: (error: unknown) => string | undefined;
  onDone?: (result: CommandResult) => void;
  onClose: () => void;
}) {
  const [reason, setReason] = useState("");
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [preview, setPreview] = useState<CommandResult | null>(null);
  const [previewBusy, setPreviewBusy] = useState(tier === "mass");
  const [result, setResult] = useState<CommandResult | null>(null);
  // The payload is captured once, when the dialog opens: what the dry run
  // checked is exactly what runs.
  const [initial] = useState(() => {
    try {
      return { payload: payload(), error: "" };
    } catch (err) {
      return { payload: {} as Record<string, unknown>, error: errorMessage(err) };
    }
  });
  const frozenPayload = useRef<Record<string, unknown>>(initial.payload);
  const payloadError = initial.error;

  useEffect(() => {
    if (tier !== "mass") return;
    let cancelled = false;
    // A dry run needs a reason on the server; it is replaced by the operator's
    // own reason when the action really runs.
    api
      .action(path, { ...frozenPayload.current, reason: "Dry run before confirmation", confirm: false })
      .then((r) => {
        if (!cancelled) setPreview(r);
      })
      .catch((err) => {
        if (!cancelled) setError(onError?.(err) || errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setPreviewBusy(false);
      });
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const typedOK = !confirmText || normalizeTyped(typed) === normalizeTyped(confirmText);
  const reasonOK = reason.trim().length > 0;
  const previewOK = tier !== "mass" || (preview !== null && !preview.error);
  const canRun = typedOK && reasonOK && previewOK && !busy && !payloadError && !result;

  async function run() {
    setBusy(true);
    setError("");
    try {
      const r = await api.action(path, { ...frozenPayload.current, reason: reason.trim(), confirm: true });
      if (r.error) {
        setError(r.message || r.error);
        return;
      }
      onDone?.(r);
      const secret = secretField && r.details && typeof r.details[secretField] === "string";
      if (secret) {
        setResult(r);
        return;
      }
      showToast(r.message && r.message !== "ok" ? r.message : `${label}: done`);
      onClose();
    } catch (err) {
      setError(onError?.(err) || errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  if (result) {
    return <ResultDialog label={label} result={result} secretField={secretField} onClose={onClose} />;
  }

  return (
    <Modal label={label} onClose={onClose} dismissible={!busy} className="command-modal confirm-modal">
      <ModalHead title={label} onClose={onClose} disabled={busy} />
      <div className="command-body">
        {target && <TargetCard target={target} />}
        {consequence && <p className="confirm-consequence">{consequence}</p>}
        {tier === "mass" && (
          <div className="confirm-preview" aria-live="polite">
            {previewBusy ? (
              <span className="muted-cell"><Loader2 size={14} className="spin" /> {"Checking what this would do…"}</span>
            ) : preview ? (
              <ResultSummary result={preview} heading={"Dry run"} />
            ) : null}
          </div>
        )}
        <label className="form-field">
          <span>{"Reason"}</span>
          <textarea
            value={reason}
            onChange={(event) => setReason(event.target.value)}
            rows={2}
            placeholder={"Why is this being done? It goes to the audit log."}
          />
        </label>
        {confirmText && (
          <label className="form-field">
            <span>
              {"Type "}
              <strong className="confirm-type-target">{confirmText}</strong>
              {` ${confirmHint ? `(${confirmHint}) ` : ""}to confirm`}
            </span>
            <input
              value={typed}
              onChange={(event) => setTyped(event.target.value)}
              autoComplete="off"
              spellCheck={false}
              aria-invalid={typed.length > 0 && !typedOK ? true : undefined}
            />
          </label>
        )}
        {payloadError && <Alert>{payloadError}</Alert>}
        {error && <Alert>{error}</Alert>}
      </div>
      <div className="modal-actions">
        <button className="btn" type="button" onClick={onClose} disabled={busy} data-autofocus>
          {"Cancel"}
        </button>
        <button className="btn danger icon-text" type="button" onClick={() => void run()} disabled={!canRun}>
          {busy && <Loader2 size={15} className="spin" />}
          {confirmLabel}
        </button>
      </div>
    </Modal>
  );
}

export function TargetCard({ target }: { target: ConfirmTarget }) {
  return (
    <div className="confirm-target">
      {target.id !== undefined && (
        <Avatar
          id={target.id}
          kind={target.kind ?? "user"}
          firstName={target.firstName ?? target.name}
          lastName={target.lastName ?? ""}
          title={target.name}
          username={target.username ?? ""}
          size={40}
        />
      )}
      <span className="confirm-target-text">
        <strong>{target.name}</strong>
        {(target.username || target.detail) && (
          <span className="cell-sub">
            {[target.username ? `@${target.username.replace(/^@/, "")}` : "", target.detail ?? ""].filter(Boolean).join(" · ")}
          </span>
        )}
      </span>
    </div>
  );
}

// humanKey turns "affected_accounts" / "AffectedAccounts" into "Affected accounts".
function humanKey(key: string): string {
  const spaced = key
    .replace(/_/g, " ")
    .replace(/([a-z])([A-Z])/g, "$1 $2")
    .toLowerCase()
    .trim();
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

function humanValue(value: unknown): string {
  if (typeof value === "boolean") return value ? "Yes" : "No";
  if (typeof value === "number") return value.toLocaleString("en-US");
  return String(value);
}

// ResultSummary shows a command result as words: its message and every plain
// value of its details as a labelled line. Anything nested stays reachable
// behind "Details".
export function ResultSummary({ result, heading }: { result: CommandResult; heading?: string }) {
  const details = result.details ?? {};
  const plain = Object.entries(details).filter(([, v]) => v === null || ["string", "number", "boolean"].includes(typeof v));
  const nested = Object.keys(details).length > plain.length;
  return (
    <div className={`result-box ${result.error ? "error" : ""}`.trim()}>
      {heading && <div className="result-heading">{heading}</div>}
      {(result.message || result.error) && <div className="result-message">{result.error ? `${result.message || "Failed"}: ${result.error}` : result.message}</div>}
      {plain.length > 0 && (
        <dl className="result-facts">
          {plain.map(([k, v]) => (
            <div key={k}>
              <dt>{humanKey(k)}</dt>
              <dd>{v === null ? "—" : humanValue(v)}</dd>
            </div>
          ))}
        </dl>
      )}
      {(nested || plain.length > 0) && (
        <details className="dev-details">
          <summary>{"Details"}</summary>
          <JsonBlock value={JSON.stringify(details, null, 2)} />
        </details>
      )}
    </div>
  );
}

function ResultDialog({
  label,
  result,
  secretField,
  onClose
}: {
  label: string;
  result: CommandResult;
  secretField?: string;
  onClose: () => void;
}) {
  const [copied, setCopied] = useState(false);
  const secret = secretField && result.details && typeof result.details[secretField] === "string" ? (result.details[secretField] as string) : "";
  const visible = useMemo(
    () => ({ ...result, details: Object.fromEntries(Object.entries(result.details ?? {}).filter(([k]) => k !== secretField)) }),
    [result, secretField]
  );
  return (
    <Modal label={label} onClose={onClose} className="command-modal confirm-modal">
      <ModalHead title={label} onClose={onClose} />
      <div className="command-body">
        {secret && (
          <div className="secret-reveal">
            <div className="secret-reveal-label">{"One-time secret. Copy it now: it will not be shown again."}</div>
            <div className="secret-reveal-row">
              <code className="secret-reveal-value">{"•".repeat(Math.min(secret.length, 40))}</code>
              <button
                className="btn icon-text"
                type="button"
                data-autofocus
                onClick={() => {
                  void copyToClipboard(secret).then(() => setCopied(true));
                }}
              >
                {copied ? <Check size={15} /> : <Copy size={15} />}
                {copied ? "Copied" : "Copy"}
              </button>
            </div>
          </div>
        )}
        <ResultSummary result={visible} />
      </div>
      <div className="modal-actions">
        <button className="btn" type="button" onClick={onClose}>{"Close"}</button>
      </div>
    </Modal>
  );
}
