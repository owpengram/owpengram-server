import { ArrowsRotateRight, Snowflake } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { formatDate, formatRelative } from "../lib/format";
import { permissionModerationReview, useCan } from "../permissions";
import type { Navigate } from "../routing";
import type { AccountEvasion, EvasionLink, EvasionPeer, EvasionRestriction } from "../types";
import { ActionButton } from "./ActionButton";
import { AppLink } from "./AppLink";
import { DataTable, type Column } from "./DataTable";
import {
  FreezeNetworkModal,
  LinkActionBadge,
  LinkReviewButtons,
  LoginHistoryTable,
  NameHistoryTable,
  PeerCell,
  ReasonChips,
  ReviewBadge,
  ScoreBadge,
  permissionAccountsManage
} from "./evasion";
import { ShieldAlert } from "./icons";
import { Alert, Badge, LoadingSurface, SectionHead } from "./ui";

// RestrictedBanner sits above the account tabs while the account is in
// restricted mode (it can read but not start chats, create channels or add
// members), with the way out next to it.
export function RestrictedBanner({
  restriction,
  navigate,
  onDone
}: {
  restriction: EvasionRestriction;
  navigate: Navigate;
  onDone: () => void;
}) {
  const canClear = useCan(permissionModerationReview);
  return (
    <div className="evasion-banner">
      <ShieldAlert size={18} />
      <div className="evasion-banner-text">
        <strong>{"Restricted mode"}</strong>
        <span>
          {"Linked to "}
          {restriction.linked_user_id && restriction.linked_user_id !== "0" ? (
            <AppLink href={`/accounts/${restriction.linked_user_id}`} navigate={navigate}>{`account #${restriction.linked_user_id}`}</AppLink>
          ) : "another account"}
          {restriction.score ? ` (score ${restriction.score})` : ""}
          {restriction.reason ? ` · ${restriction.reason}` : ""}
          {` · since ${formatDate(restriction.created_at)}`}
          {restriction.created_by ? ` by ${restriction.created_by}` : ""}
        </span>
        <span className="muted-cell">{"It can message only its contacts, bots and system accounts, and cannot create channels, groups or bots or add members."}</span>
      </div>
      {canClear && (
        <ActionButton
          label={"Clear restriction"}
          tone="warn"
          path="/api/actions/evasion-clear-restriction"
          payload={() => ({ user_id: restriction.user_id })}
          onDone={onDone}
        />
      )}
    </div>
  );
}

type LinkRow = { other: EvasionPeer; link: EvasionLink; stored: boolean };

function otherSide(link: EvasionLink, subject: string): EvasionPeer {
  return link.user_id === subject ? link.linked : link.user;
}

// AccountEvasionPanel is the account page's "Linked & history" tab: stored and
// freshly scanned links to other accounts, the sign-in trail and the name
// history. The live scan runs each time the tab opens.
export function AccountEvasionPanel({
  userID,
  subject,
  navigate,
  onChanged
}: {
  userID: number;
  subject: EvasionPeer;
  navigate: Navigate;
  onChanged: () => void;
}) {
  const [data, setData] = useState<AccountEvasion | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [freezeOpen, setFreezeOpen] = useState(false);
  const canFreeze = useCan(permissionAccountsManage);

  async function load() {
    setBusy(true);
    setError("");
    try {
      setData(await api.accountEvasion(userID, true));
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    setData(null);
    setSelected(new Set());
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [userID]);

  function refresh() {
    void load();
    onChanged();
  }

  if (error && !data) return <Alert>{error}</Alert>;
  if (!data) return <LoadingSurface label={"Scanning for linked accounts"} />;

  const me = String(userID);
  const rows: LinkRow[] = [];
  const seen = new Set<string>();
  for (const link of data.links ?? []) {
    const other = otherSide(link, me);
    if (seen.has(other.user_id)) continue;
    seen.add(other.user_id);
    rows.push({ other, link, stored: true });
  }
  for (const link of data.live ?? []) {
    const other = otherSide(link, me);
    if (seen.has(other.user_id)) continue;
    seen.add(other.user_id);
    rows.push({ other, link, stored: false });
  }

  function toggle(id: string) {
    setSelected((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  const columns: Column<LinkRow>[] = [
    {
      key: "pick",
      label: "",
      width: "34px",
      render: (row) => (
        <input
          type="checkbox"
          aria-label={`Select account ${row.other.user_id}`}
          checked={selected.has(row.other.user_id)}
          onChange={() => toggle(row.other.user_id)}
        />
      )
    },
    { key: "account", label: "Account", sortValue: (row) => row.other.name, render: (row) => <PeerCell peer={row.other} navigate={navigate} /> },
    { key: "score", label: "Score", firstDir: "desc", sortValue: (row) => row.link.score, render: (row) => <ScoreBadge score={row.link.score} /> },
    { key: "reasons", label: "Why", render: (row) => <ReasonChips reasons={row.link.reasons} /> },
    {
      key: "status",
      label: "Status",
      sortValue: (row) => (row.stored ? row.link.review || "open" : "live"),
      render: (row) => row.stored ? (
        <span className="evasion-status">
          <ReviewBadge review={row.link.review} />
          <LinkActionBadge action={row.link.action} />
          {row.link.reviewed_by && <span className="cell-sub">{`by ${row.link.reviewed_by}`}</span>}
        </span>
      ) : <Badge>{"Live scan"}</Badge>
    },
    {
      key: "seen",
      label: "Last seen",
      firstDir: "desc",
      sortValue: (row) => new Date(row.link.last_seen_at).getTime() || 0,
      render: (row) => row.link.last_seen_at
        ? <span title={formatDate(row.link.last_seen_at)}>{formatRelative(row.link.last_seen_at)}</span>
        : <span className="muted-cell">—</span>
    },
    { key: "actions", label: "", render: (row) => row.stored ? <LinkReviewButtons link={row.link} onDone={refresh} /> : null }
  ];

  const candidates = [subject, ...rows.map((row) => row.other)];
  const initial = [subject.user_id, ...selected];
  const loginRows = data.login_history ?? [];
  const nameRows = data.name_history ?? [];
  const retention = data.retention_days > 0 ? `kept for ${data.retention_days} days` : "kept until removed";

  return (
    <div className="stacked-sections">
      <section className="section-block">
        <SectionHead
          title={"Linked accounts"}
          text={`${rows.length} found · stored links from the linking engine plus a fresh scan. A link is a lead, not a verdict: shared Wi-Fi, carrier NAT and families look alike.`}
          action={
            <span className="evasion-head-actions">
              <button className="icon-btn" type="button" aria-label={"Rescan"} title={"Rescan"} onClick={() => void load()} disabled={busy}>
                <ArrowsRotateRight className={busy ? "spin" : undefined} />
              </button>
              {canFreeze && (
                <button className="btn danger icon-text" type="button" onClick={() => setFreezeOpen(true)}>
                  <Snowflake width={15} height={15} />
                  {selected.size ? `Freeze network (${selected.size + 1})` : "Freeze network"}
                </button>
              )}
            </span>
          }
        />
        {error && <Alert>{error}</Alert>}
        {data.live_error && <Alert>{`Live scan failed: ${data.live_error}`}</Alert>}
        <DataTable
          columns={columns}
          rows={rows}
          rowKey={(row) => row.other.user_id}
          defaultSort={{ key: "score", dir: "desc" }}
          loading={busy && rows.length === 0}
          empty={"No linked accounts found."}
        />
      </section>

      <section className="section-block">
        <SectionHead title={"Login history"} text={`${loginRows.length} records · one row per session and IP · ${retention}`} />
        <LoginHistoryTable rows={loginRows} />
      </section>

      <section className="section-block">
        <SectionHead title={"Name history"} text={`${nameRows.length} changes to name and username · ${retention}`} />
        <NameHistoryTable rows={nameRows} />
      </section>

      {freezeOpen && (
        <FreezeNetworkModal
          candidates={candidates}
          initial={initial}
          navigate={navigate}
          onClose={() => setFreezeOpen(false)}
          onDone={refresh}
        />
      )}
    </div>
  );
}
