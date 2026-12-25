import { useEffect, useMemo, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { APIError, api, errorMessage } from "../api";
import { formatDate, formatRelative } from "../lib/format";
import { permissionModerationReview, useCan } from "../permissions";
import type { Navigate } from "../routing";
import type { CommandResult, EvasionLink, EvasionLinkReason, EvasionLoginRecord, EvasionPeer, EvasionProfileChange } from "../types";
import { ActionButton } from "./ActionButton";
import { AppLink } from "./AppLink";
import { DataTable, type Column } from "./DataTable";
import { Snowflake } from "@gravity-ui/icons";
import { CheckCircle2, CircleAlert, Loader2, Play, X, XCircle } from "./icons";
import { Alert, Badge, SectionHead } from "./ui";

// Shared pieces of the ban-evasion screens: the account page's "Linked
// accounts" block, the Ban evasion page and the moderation queue all draw the
// same peer cells, score badges and reason chips.

export const permissionAccountsManage = "accounts.manage";

const reasonLabels: Record<string, string> = {
  same_email: "Same email address",
  shared_session: "Same session key",
  co_active_client: "Active in the same client at once",
  same_ip: "Same IP",
  same_subnet: "Same subnet",
  same_device: "Same device and OS",
  same_device_same_ip: "Same device on the same IP",
  email_same_name: "Email with the same name",
  email_stem: "Similar email (same stem)",
  email_similar: "Similar email",
  username_stem: "Similar username (same stem)",
  username_similar: "Similar username"
};

export function reasonLabel(code: string): string {
  return reasonLabels[code] ?? code.replace(/_/g, " ");
}

export function ReasonChips({ reasons }: { reasons: EvasionLinkReason[] | null | undefined }) {
  if (!reasons?.length) return <span className="muted-cell">—</span>;
  return (
    <span className="evasion-reasons">
      {reasons.map((reason, index) => (
        <span
          key={`${reason.code}-${index}`}
          className="evasion-reason"
          title={[reason.detail, `+${reason.weight}`].filter(Boolean).join(" · ")}
        >
          {reasonLabel(reason.code)}
          {reason.detail ? <span className="evasion-reason-detail">{reason.detail}</span> : null}
        </span>
      ))}
    </span>
  );
}

export function ScoreBadge({ score }: { score: number }) {
  const tone = score >= 50 ? "danger" : score >= 30 ? "warn" : "neutral";
  return <span className={`evasion-score ${tone}`} title={"Link score, 0-100"}>{score}</span>;
}

const actionLabels: Record<string, string> = { flag: "Flagged", restrict: "Restricted", freeze: "Frozen" };

export function LinkActionBadge({ action }: { action: string }) {
  if (!action) return null;
  const tone = action === "freeze" ? "danger" : action === "restrict" ? "warn" : "neutral";
  return <Badge tone={tone}>{actionLabels[action] ?? action}</Badge>;
}

export function ReviewBadge({ review }: { review: string }) {
  if (review === "confirmed") return <Badge tone="danger">{"Confirmed"}</Badge>;
  if (review === "dismissed") return <Badge tone="good">{"Dismissed"}</Badge>;
  return <Badge>{"Open"}</Badge>;
}

export function PeerMarkers({ peer }: { peer: EvasionPeer }) {
  return (
    <>
      {peer.deleted && <Badge>{"Deleted"}</Badge>}
      {peer.frozen && (
        <span title={peer.frozen_until ? `Frozen until ${formatDate(peer.frozen_until)}` : undefined}>
          <Badge tone="danger">{"Frozen"}</Badge>
        </span>
      )}
      {peer.restricted && <Badge tone="warn">{"Restricted"}</Badge>}
      {peer.bot && <Badge>{"Bot"}</Badge>}
    </>
  );
}

export function PeerCell({ peer, navigate }: { peer: EvasionPeer; navigate: Navigate }) {
  const name = peer.found ? peer.name || "Deleted account" : "Unknown account";
  return (
    <span className="evasion-peer">
      <AppLink href={`/accounts/${peer.user_id}`} navigate={navigate} className="evasion-peer-name">{name}</AppLink>
      <span className="cell-sub mono">
        {peer.username ? `@${peer.username} · ` : ""}
        {peer.user_id}
      </span>
      <span className="evasion-peer-markers"><PeerMarkers peer={peer} /></span>
    </span>
  );
}

// LinkReviewButtons confirms or dismisses a stored link through the usual
// reason + dry-run + confirm flow.
export function LinkReviewButtons({ link, onDone }: { link: EvasionLink; onDone: () => void }) {
  const canReview = useCan(permissionModerationReview);
  if (!canReview) return null;
  const payload = (review: string) => () => ({ user_id: link.user_id, linked_user_id: link.linked_user_id, review });
  return (
    <span className="evasion-row-actions">
      {link.review !== "confirmed" && (
        <ActionButton label={"Confirm"} compact tone="warn" icon={<CheckCircle2 size={14} />} path="/api/actions/evasion-review-link" payload={payload("confirmed")} onDone={onDone} />
      )}
      {link.review !== "dismissed" && (
        <ActionButton label={"Dismiss"} compact tone="neutral" icon={<XCircle size={14} />} path="/api/actions/evasion-review-link" payload={payload("dismissed")} onDone={onDone} />
      )}
    </span>
  );
}

const eventLabels: Record<string, string> = {
  signup: "Sign-up",
  login: "Sign-in",
  ip_change: "New IP",
  backfill: "Imported"
};

export function LoginHistoryTable({ rows }: { rows: EvasionLoginRecord[] }) {
  const columns: Column<EvasionLoginRecord>[] = [
    {
      key: "first",
      label: "First seen",
      firstDir: "desc",
      sortValue: (r) => new Date(r.first_seen_at).getTime() || 0,
      render: (r) => <span title={formatDate(r.first_seen_at)}>{formatRelative(r.first_seen_at)}</span>
    },
    {
      key: "last",
      label: "Last seen",
      firstDir: "desc",
      sortValue: (r) => new Date(r.last_seen_at).getTime() || 0,
      render: (r) => <span title={formatDate(r.last_seen_at)}>{formatRelative(r.last_seen_at)}</span>
    },
    { key: "event", label: "Event", sortValue: (r) => r.event, render: (r) => <Badge tone={r.event === "signup" ? "warn" : "neutral"}>{eventLabels[r.event] ?? r.event}</Badge> },
    { key: "ip", label: "IP", className: "mono", sortValue: (r) => r.ip, render: (r) => r.ip || <span className="muted-cell">—</span> },
    { key: "subnet", label: "Subnet", className: "mono muted-cell", sortValue: (r) => r.subnet, render: (r) => r.subnet || "—" },
    { key: "device", label: "Device", sortValue: (r) => r.device_model, render: (r) => r.device_model || <span className="muted-cell">—</span> },
    { key: "os", label: "OS", sortValue: (r) => r.system_version, render: (r) => r.system_version || <span className="muted-cell">—</span> },
    { key: "app", label: "App", sortValue: (r) => r.app_version, render: (r) => r.app_version || <span className="muted-cell">—</span> },
    { key: "platform", label: "Platform", sortValue: (r) => r.platform, render: (r) => r.platform || <span className="muted-cell">—</span> },
    { key: "lang", label: "Lang", sortValue: (r) => r.lang_code, render: (r) => r.lang_code || <span className="muted-cell">—</span> },
    { key: "layer", label: "Layer", align: "right", sortValue: (r) => r.layer, render: (r) => r.layer || <span className="muted-cell">—</span> },
    { key: "session", label: "Session", className: "mono muted-cell", sortValue: (r) => r.session, render: (r) => r.session || "—" }
  ];
  return (
    <DataTable
      columns={columns}
      rows={rows}
      rowKey={(r) => r.id}
      defaultSort={{ key: "last", dir: "desc" }}
      empty={"No sign-ins recorded yet."}
    />
  );
}

const fieldLabels: Record<string, string> = {
  first_name: "First name",
  last_name: "Last name",
  username: "Username",
  title: "Title"
};

export function NameHistoryTable({ rows }: { rows: EvasionProfileChange[] }) {
  const columns: Column<EvasionProfileChange>[] = [
    {
      key: "when",
      label: "Changed",
      firstDir: "desc",
      sortValue: (r) => new Date(r.changed_at).getTime() || 0,
      render: (r) => <span title={formatDate(r.changed_at)}>{formatDate(r.changed_at)}</span>
    },
    { key: "field", label: "Field", sortValue: (r) => r.field, render: (r) => fieldLabels[r.field] ?? r.field },
    {
      key: "old",
      label: "Old value",
      sortValue: (r) => r.old_value,
      render: (r) => r.old_value ? <span className="evasion-old-value">{r.old_value}</span> : <span className="muted-cell">{"(initial)"}</span>
    },
    { key: "new", label: "New value", sortValue: (r) => r.new_value, render: (r) => r.new_value || <span className="muted-cell">{"(empty)"}</span> }
  ];
  return (
    <DataTable
      columns={columns}
      rows={rows}
      rowKey={(r) => r.id}
      defaultSort={{ key: "when", dir: "desc" }}
      empty={"No name changes recorded."}
    />
  );
}

// ---- Freeze network -------------------------------------------------------

type FreezeAccountResult = {
  user_id: string;
  frozen: boolean;
  sessions_revoked: number;
  channels: string[] | null;
  bots: string[] | null;
  errors?: string[] | null;
};

const MAX_NETWORK = 50;

function defaultFreezeUntil(): string {
  return "2035-01-01";
}

// FreezeNetworkModal freezes a set of linked accounts in one command. It runs
// the same reason -> dry run -> confirm steps as ActionButton, but shows the
// dry run as a per-account table, since the point of the dry run here is to
// check what each account will lose.
export function FreezeNetworkModal({
  candidates,
  initial,
  onClose,
  onDone,
  navigate
}: {
  candidates: EvasionPeer[];
  initial: string[];
  onClose: () => void;
  onDone: () => void;
  navigate: Navigate;
}) {
  const [chosen, setChosen] = useState<Set<string>>(() => new Set(initial));
  const [until, setUntil] = useState(defaultFreezeUntil);
  const [appealURL, setAppealURL] = useState("https://owpengram.org");
  const [revokeSessions, setRevokeSessions] = useState(true);
  const [deleteChannels, setDeleteChannels] = useState(true);
  const [deleteBots, setDeleteBots] = useState(true);
  const [reason, setReason] = useState("");
  const [result, setResult] = useState<CommandResult | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const peers = useMemo(() => {
    const byID = new Map<string, EvasionPeer>();
    for (const peer of candidates) if (!byID.has(peer.user_id)) byID.set(peer.user_id, peer);
    return [...byID.values()];
  }, [candidates]);

  function toggle(id: string) {
    setChosen((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
    setResult(null);
  }

  // Any change to the form makes the last dry run stale.
  function edit<T>(setter: (v: T) => void) {
    return (value: T) => {
      setter(value);
      setResult(null);
    };
  }

  const untilDate = until ? new Date(`${until}T00:00:00Z`) : null;
  const untilValid = Boolean(untilDate && !Number.isNaN(untilDate.getTime()) && untilDate.getTime() > Date.now());
  const tooMany = chosen.size > MAX_NETWORK;
  const formError = chosen.size === 0
    ? "Choose at least one account."
    : tooMany
      ? `At most ${MAX_NETWORK} accounts per network freeze.`
      : !untilValid
        ? "The freeze end date must be in the future."
        : "";

  async function run(confirm: boolean) {
    if (!reason.trim()) {
      setError("Please enter an operation reason");
      return;
    }
    if (formError) {
      setError(formError);
      return;
    }
    setBusy(true);
    setError("");
    try {
      const body = {
        user_ids: [...chosen],
        freeze_until: untilDate!.toISOString(),
        freeze_appeal_url: appealURL.trim(),
        revoke_sessions: revokeSessions,
        delete_channels: deleteChannels,
        delete_bots: deleteBots,
        reason,
        confirm
      };
      const commandResult = await api.action("/api/actions/evasion-freeze-network", body);
      setResult(commandResult);
      if (confirm) onDone();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const accounts = (result?.details?.accounts as FreezeAccountResult[] | undefined) ?? [];
  const peerByID = new Map(peers.map((p) => [p.user_id, p]));
  const canConfirm = Boolean(result?.dry_run && !result.error);
  const executed = Boolean(result && !result.dry_run && !result.error);

  return createPortal(
    <div className="modal-backdrop" role="presentation">
      <section className="modal command-modal evasion-freeze-modal" role="dialog" aria-modal="true" aria-label={"Freeze network"}>
        <div className="modal-head">
          <div>
            <div className="eyebrow">{"Action Flow"}</div>
            <h2>{"Freeze network"}</h2>
          </div>
          <button className="icon-btn" type="button" onClick={onClose} aria-label={"Close"}><X size={15} /></button>
        </div>
        <div className="command-body">
          <div className="command-steps">
            <div className={`command-step ${reason.trim() && !formError ? "done" : "active"}`}>
              <span>1</span><strong>{"Accounts and reason"}</strong>
            </div>
            <div className={`command-step ${result?.dry_run ? "done" : reason.trim() && !formError ? "active" : ""}`}>
              <span>2</span><strong>{"Dry-run check"}</strong>
            </div>
            <div className={`command-step ${executed ? "done" : canConfirm ? "active" : ""}`}>
              <span>3</span><strong>{"Confirm execution"}</strong>
            </div>
          </div>

          <div className="evasion-freeze-list">
            <div className="evasion-freeze-list-head">
              <strong>{`Accounts (${chosen.size} of ${peers.length} selected)`}</strong>
              <span className="muted-cell">{`Up to ${MAX_NETWORK} per command`}</span>
            </div>
            {peers.map((peer) => (
              <label key={peer.user_id} className="evasion-freeze-item">
                <input type="checkbox" checked={chosen.has(peer.user_id)} onChange={() => toggle(peer.user_id)} disabled={busy || executed} />
                <span className="evasion-freeze-name">{peer.found ? peer.name || "Deleted account" : "Unknown account"}</span>
                <span className="cell-sub mono">{peer.username ? `@${peer.username} · ` : ""}{peer.user_id}</span>
                <PeerMarkers peer={peer} />
              </label>
            ))}
          </div>

          <div className="evasion-form-grid">
            <label className="form-field">
              <span>{"Frozen until"}</span>
              <input type="date" value={until} onChange={(e) => edit(setUntil)(e.target.value)} disabled={busy || executed} />
            </label>
            <label className="form-field">
              <span>{"Appeal URL"}</span>
              <input type="url" value={appealURL} onChange={(e) => edit(setAppealURL)(e.target.value)} placeholder="https://..." disabled={busy || executed} />
            </label>
          </div>
          <div className="evasion-toggles">
            <label className="checkline"><input type="checkbox" checked={revokeSessions} onChange={(e) => edit(setRevokeSessions)(e.target.checked)} disabled={busy || executed} /> {"Sign out every session"}</label>
            <label className="checkline"><input type="checkbox" checked={deleteChannels} onChange={(e) => edit(setDeleteChannels)(e.target.checked)} disabled={busy || executed} /> {"Delete channels and groups they own"}</label>
            <label className="checkline"><input type="checkbox" checked={deleteBots} onChange={(e) => edit(setDeleteBots)(e.target.checked)} disabled={busy || executed} /> {"Delete bots they own"}</label>
          </div>

          <label className="form-field">
            <span>{"Operation reason"}</span>
            <textarea value={reason} onChange={(event) => setReason(event.target.value)} rows={3} placeholder={"Describe why these accounts are being frozen"} disabled={busy || executed} />
          </label>

          {formError && !error && <p className="evasion-hint">{formError}</p>}
          {error && <Alert>{error}</Alert>}

          {result && (
            <div className="result-box">
              <div className="result-title">
                {result.error ? <CircleAlert size={16} /> : <CheckCircle2 size={16} />}
                <strong>{result.message || result.error || "Action result"}</strong>
              </div>
              <div className="result-line"><span>{"Command ID"}</span><strong>{result.command_id}</strong></div>
              <div className="result-line"><span>{"Status"}</span><strong>{result.status}</strong></div>
              <div className="result-line"><span>{"Dry-run"}</span><strong>{result.dry_run ? "Yes" : "No"}</strong></div>
              {accounts.length > 0 && (
                <div className="table-wrap">
                  <table className="data-table evasion-freeze-result">
                    <thead>
                      <tr>
                        <th>{"Account"}</th>
                        <th>{"Freeze"}</th>
                        <th className="num">{"Sessions"}</th>
                        <th className="num">{"Channels"}</th>
                        <th className="num">{"Bots"}</th>
                        <th>{"Problems"}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {accounts.map((row) => {
                        const peer = peerByID.get(row.user_id);
                        return (
                          <tr key={row.user_id}>
                            <td>
                              <AppLink href={`/accounts/${row.user_id}`} navigate={navigate}>{peer?.name || `#${row.user_id}`}</AppLink>
                              <span className="cell-sub mono"> {row.user_id}</span>
                            </td>
                            <td>{row.frozen ? <Badge tone="danger">{result.dry_run ? "Will freeze" : "Frozen"}</Badge> : <Badge>{"Already frozen"}</Badge>}</td>
                            <td className="num">{row.sessions_revoked}</td>
                            <td className="num">{row.channels?.length ?? 0}</td>
                            <td className="num">{row.bots?.length ?? 0}</td>
                            <td>{row.errors?.length ? <span className="evasion-errors">{row.errors.join("; ")}</span> : <span className="muted-cell">—</span>}</td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
              {result.error && <div className="result-message">{result.error}</div>}
            </div>
          )}
        </div>
        <div className="modal-actions">
          <button className="btn" type="button" onClick={onClose}>{"Close"}</button>
          <button className="btn icon-text" type="button" onClick={() => void run(false)} disabled={busy || executed}>
            {busy ? <Loader2 size={15} className="spin" /> : <Play size={15} />}
            {result ? "Run dry-run again" : "Run dry-run first"}
          </button>
          <button className="btn danger icon-text" type="button" onClick={() => void run(true)} disabled={busy || !canConfirm}>
            <Snowflake width={15} height={15} />
            {"Confirm freeze"}
          </button>
        </div>
      </section>
    </div>,
    document.body
  );
}

export function SettingsStrip({ children }: { children: ReactNode }) {
  return <div className="evasion-settings">{children}</div>;
}

// ChannelNameHistorySection lists a channel's or group's title and username
// changes. Older servers without /v1/evasion answer 503; the section then
// stays hidden instead of showing an error on the channel page.
export function ChannelNameHistorySection({ channelID }: { channelID: number }) {
  const [rows, setRows] = useState<EvasionProfileChange[] | null>(null);
  const [error, setError] = useState("");
  const [hidden, setHidden] = useState(false);

  useEffect(() => {
    let cancelled = false;
    setRows(null);
    setError("");
    setHidden(false);
    api.channelNameHistory(channelID)
      .then((result) => {
        if (!cancelled) setRows(result.changes ?? []);
      })
      .catch((err) => {
        if (cancelled) return;
        if (err instanceof APIError && (err.status === 503 || err.status === 404)) setHidden(true);
        else setError(errorMessage(err));
      });
    return () => {
      cancelled = true;
    };
  }, [channelID]);

  if (hidden) return null;
  return (
    <section className="section-block">
      <SectionHead title={"Name history"} text={rows ? `${rows.length} changes to title and username` : "Loading"} />
      {error && <Alert>{error}</Alert>}
      {rows && <NameHistoryTable rows={rows} />}
    </section>
  );
}
