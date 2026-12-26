import { ArrowsRotateRight, Snowflake } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { useCan } from "../permissions";
import type { Navigate } from "../routing";
import type { AccountEvasion, EvasionLink, EvasionPeer } from "../types";
import { DataTable, type Column } from "./DataTable";
import {
  FreezeNetworkModal,
  LoginHistoryTable,
  NameHistoryTable,
  PeerCell,
  ReasonChips,
  ScoreBadge,
  permissionAccountsManage
} from "./evasion";
import { Alert, LoadingSurface, SectionHead } from "./ui";

type LinkRow = { other: EvasionPeer; link: EvasionLink };

function otherSide(link: EvasionLink, subject: string): EvasionPeer {
  return link.user_id === subject ? link.linked : link.user;
}

// AccountEvasionPanel is the account page's "Linked & history" tab: a fresh
// scan for accounts that look linked to this one (a hint for the moderator,
// nothing is stored or done automatically), the sign-in trail and the name
// history. The scan runs each time the tab opens.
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
  for (const link of data.live ?? []) {
    const other = otherSide(link, me);
    if (seen.has(other.user_id)) continue;
    seen.add(other.user_id);
    rows.push({ other, link });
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
    ...(canFreeze ? [{
      key: "pick",
      label: "",
      width: "34px",
      render: (row: LinkRow) => (
        <input
          type="checkbox"
          className="row-pick"
          aria-label={`Select account ${row.other.user_id}`}
          checked={selected.has(row.other.user_id)}
          onChange={() => toggle(row.other.user_id)}
        />
      )
    }] : []),
    { key: "account", label: "Account", sortValue: (row) => row.other.name, render: (row) => <PeerCell peer={row.other} navigate={navigate} /> },
    { key: "score", label: "Score", firstDir: "desc", sortValue: (row) => row.link.score, render: (row) => <ScoreBadge score={row.link.score} /> },
    { key: "reasons", label: "Why", render: (row) => <ReasonChips reasons={row.link.reasons} /> }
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
          text={`${rows.length} found by a fresh scan of shared IPs, devices, sessions and similar emails or usernames.`}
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
        <p className="evasion-hint">
          {"The score is only a hint for a moderator; nothing is done automatically. Shared Wi-Fi, carrier NAT and families look alike."}
        </p>
        {error && <Alert>{error}</Alert>}
        {data.live_error && <Alert>{`Scan failed: ${data.live_error}`}</Alert>}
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
