import { Copy, Check, Loader2 } from "./icons";
import { useEffect, useState, type ReactNode } from "react";
import { copyToClipboard } from "../clipboard";
import { formatDate, formatRelative } from "../lib/format";
import type { Navigate } from "../routing";
import { AppLink } from "./AppLink";
import { Avatar } from "./Avatar";

// Small shared pieces added by the 2026-12-27 admin critique pass.

// DevDetails hides raw internals (access hashes, PTS, raw JSON, unix times)
// behind one collapsed "Developer details" disclosure, so the page leads with
// what an operator reads and the internals stay one click away.
export function DevDetails({ children, label = "Developer details" }: { children: ReactNode; label?: string }) {
  return (
    <details className="dev-details">
      <summary>{label}</summary>
      <div className="dev-details-body">{children}</div>
    </details>
  );
}

// CopyValue shows an ID once, with a copy button next to it.
export function CopyValue({ value, label }: { value: string | number; label?: string }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const t = window.setTimeout(() => setCopied(false), 1500);
    return () => window.clearTimeout(t);
  }, [copied]);
  const text = String(value);
  return (
    <span className="copy-value">
      <span className="mono">{text}</span>
      <button
        type="button"
        className="copy-value-btn"
        aria-label={copied ? "Copied" : `Copy ${label ?? text}`}
        title={copied ? "Copied" : "Copy"}
        onClick={() => {
          void copyToClipboard(text).then(() => setCopied(true));
        }}
      >
        {copied ? <Check size={13} /> : <Copy size={13} />}
      </button>
    </span>
  );
}

// RelativeTime is "5 min ago" with the exact date in the tooltip.
export function RelativeTime({ value }: { value: string }) {
  const rel = formatRelative(value);
  if (!rel) return <span className="muted-cell">—</span>;
  return (
    <time dateTime={value} title={formatDate(value)}>
      {rel}
    </time>
  );
}

// IdentityCell names a person or a chat: avatar, name, @username and any
// moderation badges, linked to its page when href is given. Used wherever a
// row is about someone, so operators read people, not IDs.
export function IdentityCell({
  id,
  kind = "user",
  name,
  username,
  firstName,
  lastName,
  href,
  navigate,
  badges,
  sub,
  size = 28
}: {
  id: number;
  kind?: "user" | "channel";
  name: string;
  username?: string;
  firstName?: string;
  lastName?: string;
  href?: string;
  navigate?: Navigate;
  badges?: ReactNode;
  // A second line when there is no username (e.g. "ID 1234").
  sub?: ReactNode;
  size?: number;
}) {
  const body = (
    <span className="cell-identity">
      <Avatar id={id} kind={kind} firstName={firstName ?? name} lastName={lastName ?? ""} title={name} username={username ?? ""} size={size} />
      <span className="cell-identity-text">
        <span className="cell-identity-name">
          <span>{name || (kind === "user" ? `User ${id}` : `Chat ${id}`)}</span>
          {badges}
        </span>
        {username ? <span className="cell-sub">{`@${username.replace(/^@/, "")}`}</span> : sub ? <span className="cell-sub">{sub}</span> : null}
      </span>
    </span>
  );
  if (href && navigate) {
    return (
      <AppLink className="cell-link" href={href} navigate={navigate}>
        {body}
      </AppLink>
    );
  }
  return body;
}

// SaveBar is the one save control for settings-type forms. It appears, stuck
// to the bottom of the viewport, as soon as the form differs from what is
// saved, with Discard and Save; nothing is shown while the form is clean.
export function SaveBar({
  dirty,
  busy = false,
  onSave,
  onDiscard,
  saveLabel = "Save changes",
  message,
  disabled = false
}: {
  dirty: boolean;
  busy?: boolean;
  onSave: () => void;
  onDiscard?: () => void;
  saveLabel?: string;
  message?: ReactNode;
  disabled?: boolean;
}) {
  if (!dirty && !busy) return null;
  return (
    <div className="save-bar" role="region" aria-label={"Unsaved changes"}>
      <span className="save-bar-text">{message ?? "You have unsaved changes."}</span>
      <div className="save-bar-actions">
        {onDiscard && (
          <button className="btn" type="button" onClick={onDiscard} disabled={busy}>
            {"Discard"}
          </button>
        )}
        <button className="btn primary icon-text" type="button" onClick={onSave} disabled={busy || disabled}>
          {busy && <Loader2 size={15} className="spin" />}
          {saveLabel}
        </button>
      </div>
    </div>
  );
}

// plural writes "1 report" / "3 reports".
export function plural(count: number, one: string, many?: string): string {
  return `${count.toLocaleString("en-US")} ${count === 1 ? one : many ?? `${one}s`}`;
}
