import { ArrowLeft, Loader2, ShieldCheck } from "../components/icons";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { api, errorMessage } from "../api";
import { TargetCard, type ConfirmTarget } from "../components/ActionButton";
import { DevDetails, RelativeTime, plural } from "../components/kit";
import { RefreshButton } from "../components/Menu";
import { Modal, ModalHead } from "../components/Modal";
import { Alert, Badge, JsonBlock, LoadingSurface, PageFrame, SectionHead, SplitLayout } from "../components/ui";
import { ReportEvidence } from "../components/chat/ReportEvidence";
import { formatDate } from "../lib/format";
import { showToast } from "../lib/toast";
import type { Navigate } from "../routing";
import type { ModerationAction, ModerationAppeal, ModerationCaseDetail, ModerationDecision, ModerationReport } from "../types";
import { CaseSeverity, CaseStatus, moderationEnumLabel } from "./ModerationCasesPage";
import {
  DECISION_GROUPS,
  DECISION_OPTIONS,
  actionKindLabel,
  actionStatusLabel,
  appealStatusLabel,
  decisionButtonLabel,
  decisionIsSevere,
  decisionKindLabel,
  decisionOption,
  type DecisionPreset
} from "./moderationDecisions";
import { PeerIdentity, peerConfirmText, peerTarget, useModerationPeople } from "./moderationPeople";

type Action = { kind: string; payload: Record<string, unknown> };

// The confirmation the operator is looking at: a case decision or an appeal
// review. Both need a reason, which goes to the audit trail.
type Pending =
  | { type: "decision"; preset: DecisionPreset; actions: Action[] }
  | { type: "appeal"; appealID: number; granted: boolean };

export function ModerationCaseDetailPage({ id, navigate }: { id: number; navigate: Navigate }) {
  const [detail, setDetail] = useState<ModerationCaseDetail | null>(null);
  const [report, setReport] = useState<ModerationReport | null>(null);
  const [preset, setPreset] = useState<DecisionPreset>("no_violation");
  const [messageIDs, setMessageIDs] = useState("");
  const [ownerUserID, setOwnerUserID] = useState("");
  const [revokeMessages, setRevokeMessages] = useState(true);
  const [pending, setPending] = useState<Pending | null>(null);
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  function selectReport(next: ModerationReport | null) {
    setReport(next);
    if (!next) return;
    const ids = next.Items
      .filter((item) => item.Kind === "message")
      .map((item) => Number(item.ItemID))
      .filter((value) => Number.isSafeInteger(value) && value > 0);
    setMessageIDs(ids.join(", "));
    setOwnerUserID(String(next.ReporterUserID));
  }

  async function load() {
    setError("");
    setLoading(true);
    try {
      const next = await api.moderationCase(id);
      setDetail(next);
      const reportID = next.ReportIDs[0];
      selectReport(reportID ? await api.moderationReport(reportID) : null);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  const people = useModerationPeople(
    detail
      ? {
          users: [
            ...(detail.Case.Target.Type === "user" ? [detail.Case.Target.ID] : []),
            ...detail.Appeals.map((a) => a.AppellantUserID)
          ],
          channels: detail.Case.Target.Type === "channel" ? [detail.Case.Target.ID] : [],
          reports: detail.ReportIDs
        }
      : null
  );

  const selectedActions = useMemo(
    () => actionsForPreset(preset, detail?.Case.Target.Type, parseMessageIDs(messageIDs), Number(ownerUserID), revokeMessages),
    [preset, detail?.Case.Target.Type, messageIDs, ownerUserID, revokeMessages]
  );
  const appealRemedy = useMemo(
    () => (detail ? requiredAppealRemedy(detail) : { actions: [], label: "None", blocked: false }),
    [detail]
  );

  async function claim() {
    if (!detail) return;
    setBusy(true);
    setError("");
    try {
      await api.claimModerationCase(id, detail.Case.Version);
      await load();
      showToast("Case claimed");
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function startDecision() {
    if (!detail) return;
    if (preset === "delete_messages" && selectedActions.length === 0) {
      setError(
        detail.Case.Target.Type === "user"
          ? "To delete private messages, enter message IDs from the report evidence and the user ID of the chat owner."
          : "To delete channel messages, enter at least one message ID from the report evidence."
      );
      return;
    }
    setError("");
    setPending({ type: "decision", preset, actions: selectedActions });
  }

  // Runs the confirmed decision or appeal review; throws to keep the dialog
  // open with the error.
  async function submit(p: Pending, reason: string) {
    if (!detail) return;
    if (p.type === "decision") {
      const result = await api.decideModerationCase(id, {
        expected_version: detail.Case.Version,
        reason,
        kind: p.preset === "no_violation" ? "no_violation" : "violation",
        actions: p.actions
      });
      setDetail(result.case);
      showToast(`${decisionOption(p.preset).label}: submitted`);
    } else {
      const result = await api.reviewModerationAppeal(id, p.appealID, {
        expected_version: detail.Case.Version,
        reason,
        granted: p.granted,
        actions: p.granted ? appealRemedy.actions : []
      });
      setDetail(result.case);
      showToast(p.granted ? "Appeal granted" : "Appeal denied");
    }
  }

  if (error && !detail) return <Alert>{error}</Alert>;
  if (!detail) return <LoadingSurface label={"Loading moderation case…"} />;
  const item = detail.Case;
  const canClaim = item.Status === "open" || item.Status === "in_review" || item.Status === "appeal_review";
  const canDecide = (item.Status === "in_review" || item.Status === "action_failed") && Boolean(item.AssignedTo);
  const retry = item.Status === "action_failed";
  const canSubmitDecision = canDecide && (!retry || preset !== "no_violation");
  const pendingAppeal = detail.Appeals.find((appeal) => appeal.Status === "pending");
  const severe = decisionIsSevere(preset);
  const submitLabel = decisionButtonLabel(preset, retry);
  const reportOrder = (reportID: number) => detail.ReportIDs.length - detail.ReportIDs.indexOf(reportID);

  return (
    <PageFrame
      title={`Review case #${item.ID}`}
      actions={
        <>
          <button className="btn icon-text" type="button" onClick={() => navigate("/moderation")}>
            <ArrowLeft size={15} /> {"Back to queue"}
          </button>
          <RefreshButton onClick={() => void load()} busy={loading} />
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <SplitLayout
        main={
          <div className="stacked-sections">
            <section className="entity-head case-head">
              <PeerIdentity people={people} peer={item.Target} navigate={navigate} size={44} />
              <div className="entity-badges">
                <CaseStatus status={item.Status} />
                <CaseSeverity value={item.Severity} />
              </div>
            </section>
            <dl className="case-facts">
              <div>
                <dt>{"Reports"}</dt>
                <dd>{`${plural(item.ReportCount, "report")} from ${plural(item.DistinctReporterCount, "reporter")}`}</dd>
              </div>
              <div>
                <dt>{"Reviewer"}</dt>
                <dd>{item.AssignedTo || "—"}</dd>
              </div>
              <div>
                <dt>{"First report"}</dt>
                <dd>{formatDate(item.FirstReportAt) || "—"}</dd>
              </div>
              <div>
                <dt>{"Latest report"}</dt>
                <dd>{formatDate(item.LastReportAt) || "—"}</dd>
              </div>
              <div>
                <dt>{"Updated"}</dt>
                <dd><RelativeTime value={item.UpdatedAt} /></dd>
              </div>
            </dl>
            <section className="section-block">
              <SectionHead title={"Reported content"} text={"What the reporter sent in, frozen at the moment of the report. Up to the latest 100 reports."} />
              {detail.ReportIDs.length > 1 && (
                <nav className="profile-tabs report-tabs" aria-label={"Reports in this case"}>
                  {detail.ReportIDs.map((reportID) => {
                    const info = people.reports[String(reportID)];
                    return (
                      <button
                        key={reportID}
                        type="button"
                        className={report?.ID === reportID ? "active" : ""}
                        aria-pressed={report?.ID === reportID}
                        onClick={async () => selectReport(await api.moderationReport(reportID))}
                      >
                        {`Report ${reportOrder(reportID)}`}
                        {info && <span className="report-tab-id">{moderationEnumLabel("reason", info.reason)}</span>}
                      </button>
                    );
                  })}
                </nav>
              )}
              {report && (
                <>
                  <div className="report-meta">
                    <span className="report-reason">{moderationEnumLabel("reason", report.Reason)}</span>
                    <span>{`via ${moderationEnumLabel("source", report.Source)}`}</span>
                    {report.Option && <span className="mono">{report.Option}</span>}
                    <span className="report-meta-reporter">
                      {"Reported by"}
                      <PeerIdentity people={people} peer={{ Type: "user", ID: report.ReporterUserID }} navigate={navigate} size={24} />
                    </span>
                    <span>{formatDate(report.CreatedAt)}</span>
                  </div>
                  {report.Comment && <blockquote className="report-comment">{report.Comment}</blockquote>}
                  <ReportEvidence reportID={report.ID} navigate={navigate} />
                  <DevDetails label={"Raw report data"}>
                    <JsonBlock value={JSON.stringify(report, null, 2)} />
                  </DevDetails>
                </>
              )}
            </section>
            <section className="section-block">
              <SectionHead title={"History"} text={"Decisions, the actions they ran and appeals, newest first."} />
              <CaseTimeline detail={detail} people={people} navigate={navigate} />
              <DevDetails>
                <JsonBlock value={JSON.stringify({ version: item.Version, decisions: detail.Decisions, actions: detail.Actions, appeals: detail.Appeals }, null, 2)} />
              </DevDetails>
            </section>
          </div>
        }
        side={
          <section className="action-dock case-dock">
            <div className="dock-title">{"Decision"}</div>
            {canClaim && (
              <button className="btn primary icon-text" type="button" disabled={busy} onClick={() => void claim()}>
                <ShieldCheck size={15} /> {item.AssignedTo ? "Renew claim" : "Claim case"}
              </button>
            )}
            {!canDecide && !pendingAppeal && (
              <p className="dock-note">
                {item.AssignedTo
                  ? "No decision is open on this case right now."
                  : "Claim the case to review it. Others then see that you are on it."}
              </p>
            )}
            {canDecide && (
              <fieldset className="decision-list">
                <legend className="visually-hidden">{"Choose a decision"}</legend>
                {DECISION_GROUPS.map((group) => (
                  <div key={group} className="decision-group">
                    <div className="decision-group-title">{group}</div>
                    {DECISION_OPTIONS.filter((o) => o.group === group).map((option) => (
                      <label key={option.preset} className={`decision-option ${preset === option.preset ? "active" : ""}`.trim()}>
                        <input
                          type="radio"
                          name="case-decision"
                          value={option.preset}
                          checked={preset === option.preset}
                          onChange={() => setPreset(option.preset)}
                        />
                        <span>
                          <strong>{option.label}</strong>
                          <span className="decision-consequence">{option.consequence}</span>
                        </span>
                      </label>
                    ))}
                  </div>
                ))}
              </fieldset>
            )}
            {canDecide && preset === "delete_messages" && (
              <>
                <label className="field">
                  <span>{"Message IDs from the evidence (comma-separated)"}</span>
                  <input value={messageIDs} onChange={(event) => setMessageIDs(event.target.value)} placeholder="101, 102" />
                </label>
                {item.Target.Type === "user" && (
                  <>
                    <label className="field">
                      <span>{"Chat owner (user ID)"}</span>
                      <input value={ownerUserID} onChange={(event) => setOwnerUserID(event.target.value)} inputMode="numeric" />
                    </label>
                    <label className="field checkbox-field">
                      <input type="checkbox" checked={revokeMessages} onChange={(event) => setRevokeMessages(event.target.checked)} />
                      <span>{"Delete for both sides"}</span>
                    </label>
                  </>
                )}
                <p className="dock-note">{"Only messages that are in this case's report evidence can be deleted; the server checks every ID again."}</p>
              </>
            )}
            {retry && preset === "no_violation" && (
              <Alert>{"The earlier action ran only in part, so the case cannot be dismissed now. Choose an action to run it again; the failed attempt stays in the history."}</Alert>
            )}
            {canDecide && (
              <div className="decision-submit">
                <span className="decision-submit-choice" aria-hidden="true">{decisionOption(preset).label}</span>
                <button
                  className={`btn icon-text ${severe ? "danger" : "primary"}`}
                  type="button"
                  disabled={busy || !canSubmitDecision}
                  onClick={startDecision}
                >
                  {submitLabel}
                </button>
              </div>
            )}
            {pendingAppeal && item.AssignedTo && (
              <div className="appeal-review">
                <div className="dock-title">{`Appeal #${pendingAppeal.ID}`}</div>
                {pendingAppeal.Text && <blockquote className="report-comment">{pendingAppeal.Text}</blockquote>}
                <p className="dock-note">
                  {appealRemedy.actions.length > 0 ? `If granted, this runs: ${appealRemedy.label}.` : "If granted, nothing needs to be undone."}
                </p>
                {appealRemedy.blocked && (
                  <Alert>{"Something in this case was already deleted, which cannot be restored. Deny the appeal, or handle it by hand."}</Alert>
                )}
                <div className="appeal-buttons">
                  <button className="btn" type="button" disabled={busy} onClick={() => setPending({ type: "appeal", appealID: pendingAppeal.ID, granted: false })}>
                    {"Deny appeal"}
                  </button>
                  <button
                    className="btn primary"
                    type="button"
                    disabled={busy || appealRemedy.blocked}
                    onClick={() => setPending({ type: "appeal", appealID: pendingAppeal.ID, granted: true })}
                  >
                    {"Grant appeal"}
                  </button>
                </div>
              </div>
            )}
          </section>
        }
      />
      {pending && (
        <CaseConfirmDialog
          pending={pending}
          target={peerTarget(people, item.Target)}
          confirmText={pending.type === "decision" && pending.preset === "delete_account" ? peerConfirmText(people, item.Target) : ""}
          remedy={appealRemedy.label}
          retry={retry}
          onClose={() => setPending(null)}
          onSubmit={(reason) => submit(pending, reason)}
        />
      )}
    </PageFrame>
  );
}

function CaseConfirmDialog({
  pending,
  target,
  confirmText,
  remedy,
  retry,
  onClose,
  onSubmit
}: {
  pending: Pending;
  target: ConfirmTarget;
  confirmText: string;
  remedy: string;
  retry: boolean;
  onClose: () => void;
  onSubmit: (reason: string) => Promise<void>;
}) {
  const [reason, setReason] = useState("");
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  let title: string;
  let consequence: ReactNode;
  let severe: boolean;
  if (pending.type === "decision") {
    const option = decisionOption(pending.preset);
    title = decisionButtonLabel(pending.preset, retry);
    consequence = option.consequence;
    severe = decisionIsSevere(pending.preset);
  } else {
    title = pending.granted ? "Grant appeal" : "Deny appeal";
    consequence = pending.granted
      ? `The decision is reversed in the user's favour. ${remedy === "No recovery action needed" ? "Nothing needs to be undone." : `This runs: ${remedy}.`}`
      : "The earlier decision stands and the user is told the appeal was denied.";
    severe = false;
  }
  const norm = (v: string) => v.trim().replace(/^@/, "").toLowerCase();
  const typedOK = !confirmText || norm(typed) === norm(confirmText);
  const canRun = reason.trim().length > 0 && typedOK && !busy;

  async function run() {
    setBusy(true);
    setError("");
    try {
      await onSubmit(reason.trim());
      onClose();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal label={title} onClose={onClose} dismissible={!busy} className="command-modal confirm-modal">
      <ModalHead title={title} onClose={onClose} disabled={busy} />
      <div className="command-body">
        <TargetCard target={target} />
        <p className="confirm-consequence">{consequence}</p>
        <label className="form-field">
          <span>{"Reason"}</span>
          <textarea
            value={reason}
            onChange={(event) => setReason(event.target.value)}
            rows={3}
            placeholder={"Why? The reason goes to the case history and the audit log."}
          />
        </label>
        {confirmText && (
          <label className="form-field">
            <span>
              {"Type "}
              <strong className="confirm-type-target">{confirmText}</strong>
              {" to confirm"}
            </span>
            <input value={typed} onChange={(event) => setTyped(event.target.value)} autoComplete="off" spellCheck={false} />
          </label>
        )}
        {error && <Alert>{error}</Alert>}
      </div>
      <div className="modal-actions">
        <button className="btn" type="button" onClick={onClose} disabled={busy} data-autofocus>
          {"Cancel"}
        </button>
        <button className={`btn icon-text ${severe ? "danger" : "primary"}`} type="button" onClick={() => void run()} disabled={!canRun}>
          {busy && <Loader2 size={15} className="spin" />}
          {title}
        </button>
      </div>
    </Modal>
  );
}

type TimelineEntry =
  | { kind: "decision"; at: string; id: number; decision: ModerationDecision; actions: ModerationAction[] }
  | { kind: "appeal"; at: string; id: number; appeal: ModerationAppeal };

function actionTone(status: string): "good" | "danger" | "warn" | "neutral" {
  if (status === "succeeded") return "good";
  if (status === "failed") return "danger";
  if (status === "retry" || status === "pending" || status === "processing") return "warn";
  return "neutral";
}

function CaseTimeline({
  detail,
  people,
  navigate
}: {
  detail: ModerationCaseDetail;
  people: ReturnType<typeof useModerationPeople>;
  navigate: Navigate;
}) {
  const entries: TimelineEntry[] = [
    ...detail.Decisions.map((decision) => ({
      kind: "decision" as const,
      at: decision.CreatedAt,
      id: decision.ID,
      decision,
      actions: detail.Actions.filter((a) => a.DecisionID === decision.ID)
    })),
    ...detail.Appeals.map((appeal) => ({ kind: "appeal" as const, at: appeal.CreatedAt, id: appeal.ID, appeal }))
  ].sort((a, b) => (new Date(b.at).getTime() || 0) - (new Date(a.at).getTime() || 0) || b.id - a.id);

  if (entries.length === 0) {
    return <p className="empty-note">{"No decision yet. Claim the case, look at the evidence, then choose a decision on the right."}</p>;
  }
  return (
    <ol className="case-timeline">
      {entries.map((entry) =>
        entry.kind === "decision" ? (
          <li key={`d${entry.id}`}>
            <div className="case-timeline-head">
              <strong>{decisionKindLabel(entry.decision.Kind)}</strong>
              <span className="muted-cell">{`by ${entry.decision.Actor || "—"} · ${formatDate(entry.decision.CreatedAt)}`}</span>
            </div>
            {entry.decision.Reason && <p className="case-timeline-reason">{entry.decision.Reason}</p>}
            {entry.actions.length > 0 && (
              <ul className="case-timeline-actions">
                {entry.actions.map((action) => (
                  <li key={action.ID}>
                    <span>{actionKindLabel(action.Kind)}</span>
                    <Badge tone={actionTone(action.Status)}>{actionStatusLabel(action.Status)}</Badge>
                    {action.Attempts > 1 && <span className="muted-cell">{plural(action.Attempts, "attempt")}</span>}
                    {action.LastError && <span className="case-timeline-error">{action.LastError}</span>}
                  </li>
                ))}
              </ul>
            )}
          </li>
        ) : (
          <li key={`a${entry.id}`}>
            <div className="case-timeline-head">
              <strong>{"Appeal"}</strong>
              <Badge tone={entry.appeal.Status === "granted" ? "good" : entry.appeal.Status === "rejected" ? "neutral" : "warn"}>
                {appealStatusLabel(entry.appeal.Status)}
              </Badge>
              <span className="muted-cell">{formatDate(entry.appeal.CreatedAt)}</span>
            </div>
            <div className="case-timeline-who">
              <PeerIdentity people={people} peer={{ Type: "user", ID: entry.appeal.AppellantUserID }} navigate={navigate} size={24} />
            </div>
            {entry.appeal.Text && <p className="case-timeline-reason">{entry.appeal.Text}</p>}
            {entry.appeal.Reviewer && (
              <p className="muted-cell case-timeline-review">
                {`Reviewed by ${entry.appeal.Reviewer}${entry.appeal.ReviewedAt ? ` · ${formatDate(entry.appeal.ReviewedAt)}` : ""}`}
                {entry.appeal.ReviewReason ? `: ${entry.appeal.ReviewReason}` : ""}
              </p>
            )}
          </li>
        )
      )}
    </ol>
  );
}

function actionsForPreset(
  preset: DecisionPreset,
  targetType: string | undefined,
  messageIDs: number[],
  ownerUserID: number,
  revoke: boolean
): Action[] {
  switch (preset) {
    case "scam":
      return [{ kind: "mark_scam", payload: {} }];
    case "fake":
      return [{ kind: "mark_fake", payload: {} }];
    case "freeze":
      return [{ kind: "freeze_account", payload: {} }];
    case "scam_freeze":
      return [{ kind: "mark_scam", payload: {} }, { kind: "freeze_account", payload: {} }];
    case "fake_freeze":
      return [{ kind: "mark_fake", payload: {} }, { kind: "freeze_account", payload: {} }];
    case "delete_messages":
      if (messageIDs.length === 0) return [];
      if (targetType === "channel") {
        return [{ kind: "delete_channel_message", payload: { ids: messageIDs } }];
      }
      if (targetType === "user" && Number.isSafeInteger(ownerUserID) && ownerUserID > 0) {
        return [{ kind: "delete_private_message", payload: { owner_user_id: ownerUserID, ids: messageIDs, revoke } }];
      }
      return [];
    case "delete_account":
      return [{ kind: "delete_account", payload: {} }];
    default:
      return [];
  }
}

function parseMessageIDs(raw: string): number[] {
  const values = raw
    .split(/[,\s]+/)
    .filter(Boolean)
    .map(Number);
  if (values.length === 0 || values.some((value) => !Number.isSafeInteger(value) || value <= 0)) return [];
  return [...new Set(values)];
}

function requiredAppealRemedy(detail: ModerationCaseDetail): {
  actions: Action[];
  label: string;
  blocked: boolean;
} {
  let flagsActive = false;
  let freezeActive = false;
  let irreversible = false;
  for (const action of [...detail.Actions].sort((left, right) => left.ID - right.ID)) {
    if (action.Status !== "succeeded") continue;
    switch (action.Kind) {
      case "mark_scam":
      case "mark_fake":
        flagsActive = true;
        break;
      case "clear_peer_flags":
        flagsActive = false;
        break;
      case "freeze_account":
        freezeActive = true;
        break;
      case "unfreeze_account":
        freezeActive = false;
        break;
      case "delete_private_message":
      case "delete_channel_message":
      case "delete_account":
        irreversible = true;
        break;
    }
  }
  const actions: Action[] = [];
  const labels: string[] = [];
  if (flagsActive) {
    actions.push({ kind: "clear_peer_flags", payload: {} });
    labels.push("clear the scam / fake mark");
  }
  if (freezeActive) {
    actions.push({ kind: "unfreeze_account", payload: {} });
    labels.push("unfreeze the account");
  }
  return { actions, label: labels.join(" and ") || "No recovery action needed", blocked: irreversible };
}
