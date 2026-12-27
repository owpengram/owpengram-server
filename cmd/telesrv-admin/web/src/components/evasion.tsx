import { useEffect, useMemo, useState } from "react";
import { APIError, api, errorMessage } from "../api";
import { formatDate, formatRelative } from "../lib/format";
import type { Navigate } from "../routing";
import type { CommandResult, EvasionLinkReason, EvasionLoginRecord, EvasionPeer, EvasionProfileChange } from "../types";
import { AppLink } from "./AppLink";
import { DataTable, type Column } from "./DataTable";
import { Snowflake } from "@gravity-ui/icons";
import { Loader2 } from "./icons";
import { DevDetails } from "./kit";
import { Modal, ModalHead } from "./Modal";
import { showToast } from "../lib/toast";
import { Alert, Badge, JsonBlock, SectionHead } from "./ui";

// Shared pieces of the account trace screens: the account page's "Linked &
// history" tab and the channel name history. The linked-accounts score is a
// hint for a moderator; nothing here acts on its own.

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

export function PeerMarkers({ peer }: { peer: EvasionPeer }) {
  return (
    <>
      {peer.deleted && <Badge>{"Deleted"}</Badge>}
      {peer.frozen && (
        <span title={peer.frozen_until ? `Frozen until ${formatDate(peer.frozen_until)}` : undefined}>
          <Badge tone="danger">{"Frozen"}</Badge>
        </span>
      )}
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

// FreezeNetworkModal freezes a set of linked accounts in one command -- a mass
// action. "Check" runs a dry run and shows it as a per-account table (the point
// is to see what each account will lose); the freeze then unlocks once the
// operator types the number of accounts.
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
  const [typed, setTyped] = useState("");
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
    setTyped("");
  }

  // Any change to the form makes the last dry run stale.
  function edit<T>(setter: (v: T) => void) {
    return (value: T) => {
      setter(value);
      setResult(null);
      setTyped("");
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
      setError("Enter a reason first: it goes to the audit log.");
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
      if (confirm && !commandResult.error) {
        onDone();
        showToast(`${chosen.size === 1 ? "1 account" : `${chosen.size} accounts`} frozen`);
        onClose();
        return;
      }
      setResult(commandResult);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const accounts = (result?.details?.accounts as FreezeAccountResult[] | undefined) ?? [];
  const peerByID = new Map(peers.map((p) => [p.user_id, p]));
  const checked = Boolean(result?.dry_run && !result.error);
  const typedOK = typed.trim() === String(chosen.size);

  return (
    <Modal label={"Freeze network"} onClose={onClose} dismissible={!busy} className="command-modal evasion-freeze-modal">
      <ModalHead title={"Freeze network"} onClose={onClose} disabled={busy} />
        <div className="command-body">
          <p className="confirm-consequence">
            {"Every chosen account is frozen until the date below: it cannot send messages or join chats. Check first to see what each account loses."}
          </p>

          <div className="evasion-freeze-list">
            <div className="evasion-freeze-list-head">
              <strong>{`Accounts (${chosen.size} of ${peers.length} selected)`}</strong>
              <span className="muted-cell">{`Up to ${MAX_NETWORK} per command`}</span>
            </div>
            {peers.map((peer) => (
              <label key={peer.user_id} className="evasion-freeze-item">
                <input type="checkbox" checked={chosen.has(peer.user_id)} onChange={() => toggle(peer.user_id)} disabled={busy} />
                <span className="evasion-freeze-name">{peer.found ? peer.name || "Deleted account" : "Unknown account"}</span>
                <span className="cell-sub mono">{peer.username ? `@${peer.username} · ` : ""}{peer.user_id}</span>
                <PeerMarkers peer={peer} />
              </label>
            ))}
          </div>

          <div className="evasion-form-grid">
            <label className="form-field">
              <span>{"Frozen until"}</span>
              <input type="date" value={until} onChange={(e) => edit(setUntil)(e.target.value)} disabled={busy} />
            </label>
            <label className="form-field">
              <span>{"Appeal URL"}</span>
              <input type="url" value={appealURL} onChange={(e) => edit(setAppealURL)(e.target.value)} placeholder="https://..." disabled={busy} />
            </label>
          </div>
          <div className="evasion-toggles">
            <label className="checkline"><input type="checkbox" checked={revokeSessions} onChange={(e) => edit(setRevokeSessions)(e.target.checked)} disabled={busy} /> {"Sign out every session"}</label>
            <label className="checkline"><input type="checkbox" checked={deleteChannels} onChange={(e) => edit(setDeleteChannels)(e.target.checked)} disabled={busy} /> {"Delete channels and groups they own"}</label>
            <label className="checkline"><input type="checkbox" checked={deleteBots} onChange={(e) => edit(setDeleteBots)(e.target.checked)} disabled={busy} /> {"Delete bots they own"}</label>
          </div>

          <label className="form-field">
            <span>{"Reason"}</span>
            <textarea value={reason} onChange={(event) => setReason(event.target.value)} rows={3} placeholder={"Why are these accounts being frozen? It goes to the audit log."} disabled={busy} />
          </label>

          {formError && !error && <p className="evasion-hint">{formError}</p>}
          {error && <Alert>{error}</Alert>}

          {result && (
            <div className={`result-box ${result.error ? "error" : ""}`.trim()}>
              <div className="result-heading">{"What will happen"}</div>
              {(result.message || result.error) && <div className="result-message">{result.error ? `${result.message || "Failed"}: ${result.error}` : result.message}</div>}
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
              <DevDetails>
                <JsonBlock value={JSON.stringify(result, null, 2)} />
              </DevDetails>
            </div>
          )}
          {checked && (
            <label className="form-field">
              <span>
                {"Type "}
                <strong className="confirm-type-target">{String(chosen.size)}</strong>
                {" (the number of accounts) to confirm"}
              </span>
              <input value={typed} onChange={(event) => setTyped(event.target.value)} inputMode="numeric" autoComplete="off" />
            </label>
          )}
        </div>
        <div className="modal-actions">
          <button className="btn" type="button" onClick={onClose} disabled={busy} data-autofocus>{"Cancel"}</button>
          {!checked ? (
            <button className="btn icon-text" type="button" onClick={() => void run(false)} disabled={busy}>
              {busy && <Loader2 size={15} className="spin" />}
              {"Check what will happen"}
            </button>
          ) : (
            <button className="btn danger icon-text" type="button" onClick={() => void run(true)} disabled={busy || !typedOK}>
              {busy ? <Loader2 size={15} className="spin" /> : <Snowflake width={15} height={15} />}
              {chosen.size === 1 ? "Freeze 1 account" : `Freeze ${chosen.size} accounts`}
            </button>
          )}
        </div>
    </Modal>
  );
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
