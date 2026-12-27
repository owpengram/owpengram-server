import { ChevronDown, ChevronRight } from "@gravity-ui/icons";
import { Fragment, useState } from "react";
import { auditActionLabel, auditTargetHref, isRoutineReason } from "../lib/auditLabels";
import { withBase } from "../lib/base";
import { formatDate, formatRelative } from "../lib/format";
import type { Navigate } from "../routing";
import type { AuditLogRow } from "../types";
import { AppLink } from "./AppLink";
import { CopyValue } from "./kit";

// AuditTable is the action trail: the global Audit log page and the "Recent
// admin actions" block on account, channel and bot pages. Columns read in the
// order an operator asks: when, who, what, to whom, why. The command id,
// status details and the result JSON sit in each row's expandable detail.
//
// showTarget adds the Target column (the global page); on a detail page the
// target is the page itself.
export function AuditTable({
  rows,
  showTarget,
  navigate,
  loading = false,
  empty = "No admin actions yet."
}: {
  rows: AuditLogRow[];
  showTarget?: boolean;
  navigate?: Navigate;
  loading?: boolean;
  empty?: string;
}) {
  const [open, setOpen] = useState<Set<number>>(() => new Set());
  const cols = showTarget ? 6 : 5;

  function toggle(id: number) {
    setOpen((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  return (
    <div className="table-wrap">
      <table className="data-table audit-table">
        <thead>
          <tr>
            <th className="audit-col-time">{"Time"}</th>
            <th>{"Operator"}</th>
            <th>{"Action"}</th>
            {showTarget && <th>{"Target"}</th>}
            <th>{"Reason"}</th>
            <th className="audit-col-toggle"><span className="visually-hidden">{"Details"}</span></th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const { label, area } = auditActionLabel(row.Action);
            const expanded = open.has(row.ID);
            const href = auditTargetHref(row.TargetType, row.TargetID, row.Action);
            const targetText = row.TargetType
              ? row.TargetName || `${row.TargetType === "user" ? "Account" : row.TargetType === "channel" ? "Chat" : row.TargetType} ${row.TargetID}`
              : "";
            return (
              <Fragment key={row.ID}>
                <tr className={expanded ? "audit-row-open" : undefined}>
                  <td className="audit-col-time">
                    <time dateTime={row.CreatedAt} title={formatDate(row.CreatedAt)}>{formatRelative(row.CreatedAt)}</time>
                  </td>
                  <td>{row.Actor}</td>
                  <td>
                    {/* Two lines: the action, then its area underneath. The
                        space between them is real text, so a copy or a screen
                        reader never runs "Create bot" into "Bots". */}
                    <span className="audit-action-cell">
                      <span className="audit-action">
                        <span>{label}</span>
                        {row.Status === "failed" && <>{" "}<span className="badge danger">{"Failed"}</span></>}
                        {row.Status === "running" && <>{" "}<span className="badge warn">{"Running"}</span></>}
                        {row.DryRun && <>{" "}<span className="badge neutral">{"Dry run"}</span></>}
                        {/* A private-content view opened in silent mode: no notice to the
                            person, still audited. Marked so covert access reads at a glance. */}
                        {row.Silent && <>{" "}<span className="badge warn" title={"Silent private-view: the person was not notified"}>{"Silent"}</span></>}
                      </span>
                      {area && <>{" "}<span className="cell-sub audit-action-area">{area}</span></>}
                    </span>
                  </td>
                  {showTarget && (
                    <td>
                      {!targetText ? (
                        <span className="muted-cell">{"—"}</span>
                      ) : href && navigate ? (
                        <AppLink className="cell-link" href={href} navigate={navigate}><span>{targetText}</span></AppLink>
                      ) : href ? (
                        <a className="cell-link" href={withBase(href)}><span>{targetText}</span></a>
                      ) : (
                        targetText
                      )}
                    </td>
                  )}
                  <td className="audit-reason">
                    {isRoutineReason(row.Reason) ? <span className="muted-cell">{"Routine edit"}</span> : row.Reason || <span className="muted-cell">{"—"}</span>}
                  </td>
                  <td className="audit-col-toggle">
                    <button
                      type="button"
                      className="icon-btn"
                      aria-expanded={expanded}
                      aria-label={expanded ? "Hide details" : "Show details"}
                      title={expanded ? "Hide details" : "Show details"}
                      onClick={() => toggle(row.ID)}
                    >
                      {expanded ? <ChevronDown /> : <ChevronRight />}
                    </button>
                  </td>
                </tr>
                {expanded && (
                  <tr className="audit-detail-row">
                    <td colSpan={cols}>
                      <dl className="audit-detail">
                        <div><dt>{"Time"}</dt><dd>{formatDate(row.CreatedAt)}</dd></div>
                        <div><dt>{"Command ID"}</dt><dd><CopyValue value={row.CommandID} label={"command ID"} /></dd></div>
                        <div><dt>{"Action"}</dt><dd className="mono">{row.Action}</dd></div>
                        <div><dt>{"Status"}</dt><dd>{row.Status}{row.DryRun ? " (dry run)" : ""}</dd></div>
                        {row.Error && <div><dt>{"Error"}</dt><dd>{row.Error}</dd></div>}
                      </dl>
                      {row.Result && row.Result !== "{}" && (
                        <details className="dev-details">
                          <summary>{"Result"}</summary>
                          <pre className="json-block">{row.Result}</pre>
                        </details>
                      )}
                    </td>
                  </tr>
                )}
              </Fragment>
            );
          })}
          {rows.length === 0 && loading &&
            [0, 1, 2].map((i) => (
              <tr key={`loading-${i}`} aria-hidden="true">
                {Array.from({ length: cols }, (_unused, cell) => (
                  <td key={cell}><span className="skeleton skeleton-text" /></td>
                ))}
              </tr>
            ))}
          {rows.length === 0 && !loading && (
            <tr><td colSpan={cols} className="empty-cell">{empty}</td></tr>
          )}
        </tbody>
      </table>
    </div>
  );
}
