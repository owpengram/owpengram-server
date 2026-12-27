import { CircleAlert } from "./icons";
import type { ReactNode } from "react";
import { createPortal } from "react-dom";
import { usePageHeaderSlots } from "./pageHeader";
import { displayUsername } from "../lib/format";
import type { AccountUsername } from "../types";

type Tone = "neutral" | "good" | "danger" | "warn";

// PageFrame no longer draws a heading of its own: the title and actions go to
// the top bar (see pageHeader.tsx), which is the one place a page is named.
// eyebrow is still accepted so existing callers compile, and is ignored --
// it only ever restated the title.
export function PageFrame({
  title,
  children,
  actions
}: {
  title: string;
  eyebrow?: string;
  children: ReactNode;
  actions?: ReactNode;
}) {
  const slots = usePageHeaderSlots();
  return (
    <div className="page-frame">
      {slots.title && createPortal(<span className="page-title-portal">{title}</span>, slots.title)}
      {actions && slots.actions && createPortal(<>{actions}</>, slots.actions)}
      {children}
    </div>
  );
}

export function QueryPanel({ children }: { children: ReactNode }) {
  return <div className="query-panel">{children}</div>;
}

export function SplitLayout({ main, side }: { main: ReactNode; side: ReactNode }) {
  return (
    <div className="split-layout">
      <div className="split-main">{main}</div>
      <aside className="split-side">{side}</aside>
    </div>
  );
}

export function SectionHead({ title, text, action }: { title: string; text?: string; action?: ReactNode }) {
  return (
    <div className="section-head">
      <div>
        <h2>{title}</h2>
        {text && <p>{text}</p>}
      </div>
      {action && <div className="section-action">{action}</div>}
    </div>
  );
}

export function Alert({ children }: { children: ReactNode }) {
  return <div className="alert" role="alert"><CircleAlert size={16} /> <span>{children}</span></div>;
}

export function Badge({ children, tone = "neutral" }: { children: ReactNode; tone?: Tone }) {
  return <span className={`badge ${tone}`}>{children}</span>;
}

export function StatusItem({ label, value, tone }: { label: string; value: string; tone: "neutral" | "good" | "warn" }) {
  return (
    <div className={`status-item ${tone}`}>
      <span>{label}</span>
      <strong>{value}</strong>
    </div>
  );
}

export function Metric({
  label,
  value,
  tone = "neutral",
  mono = false,
  loading = false,
  title
}: {
  label: string;
  value: string;
  tone?: Tone;
  mono?: boolean;
  loading?: boolean;
  // What the figure counts, shown as a tooltip.
  title?: string;
}) {
  return (
    <div className={`metric ${tone}`} title={title}>
      <span>{label}</span>
      <strong className={mono ? "mono" : ""} aria-busy={loading || undefined}>
        {loading ? <span className="skeleton skeleton-text" aria-label="Loading" /> : value}
      </strong>
    </div>
  );
}

export function Summary({ label, value, mono = false }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="summary-item">
      <span>{label}</span>
      <strong className={mono ? "mono" : ""}>{value}</strong>
    </div>
  );
}

// AuditTable lives in its own file; re-exported here because pages import it
// from ui.
export { AuditTable } from "./AuditTable";

export function EmptyRow({ colSpan }: { colSpan: number }) {
  return <tr><td colSpan={colSpan} className="empty-cell">{"No results"}</td></tr>;
}

// Placeholder rows for a table that has nothing yet *because it is still
// loading* -- distinct from EmptyRow, which asserts the query genuinely
// returned nothing. Showing "No results" during the first fetch reads as a
// wrong answer rather than a pending one.
export function LoadingRow({ colSpan, rows = 3 }: { colSpan: number; rows?: number }) {
  return (
    <>
      {Array.from({ length: rows }, (_, row) => (
        <tr key={row} aria-busy="true">
          {Array.from({ length: colSpan }, (_unused, cell) => (
            <td key={cell}>
              <span className="skeleton skeleton-text" aria-label={cell === 0 ? "Loading" : undefined} />
            </td>
          ))}
        </tr>
      ))}
    </>
  );
}

export function LoadingSurface({ label }: { label: string }) {
  return <section className="surface"><div className="loading-line">{label}</div></section>;
}

export function JsonBlock({ value }: { value: string }) {
  return <pre className="json-block">{value || "{}"}</pre>;
}

// UsernameCell renders a peer's editable username with its collectible usernames
// branching off underneath, in the order clients project them.
//
// An inactive collectible is shown rather than hidden: the peer still owns it, it
// just does not resolve publicly, and an operator looking for "where did that name
// go" needs to see it. It is marked instead of dropped.
// Pass an empty username to render the branch on its own, which is what the
// detail header does: it already shows the editable slot on the line above.
export function UsernameCell({ username, collectibles }: { username?: string; collectibles?: AccountUsername[] | null }) {
  const main = displayUsername(username ?? "");
  const branch = collectibles ?? [];
  if (branch.length === 0) {
    return <>{main || "-"}</>;
  }
  return (
    <>
      {main}
      <ul className="username-branch">
        {branch.map((item) => (
          <li key={item.Username} className={item.Active ? "" : "inactive"}>
            <span>{displayUsername(item.Username)}</span>
            {!item.Active && <em>{"inactive"}</em>}
          </li>
        ))}
      </ul>
    </>
  );
}
