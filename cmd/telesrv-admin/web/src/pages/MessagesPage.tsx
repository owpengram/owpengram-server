import { ChevronRight, Comments, Magnifier, Megaphone, Persons } from "@gravity-ui/icons";
import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { Avatar } from "../components/Avatar";
import { DataTable, type Column } from "../components/DataTable";
import { IdentityCell, RelativeTime } from "../components/kit";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, PageFrame } from "../components/ui";
import { channelKind, displayContact, displayName, formatNumber } from "../lib/format";
import { useDebounced } from "../lib/useDebounced";
import type { Navigate } from "../routing";
import type { AccountRow, ChannelRow } from "../types";

// Messages is where reading starts: pick a person to go through their chats,
// or a group/channel to read it. The reading itself happens on the profile,
// behind the password re-check, so every opening lands in the audit log.

type Tab = "private" | "groups";

// Both lists page by keyset: a cursor is the last row's sort key and id.
type Cursor = { id: number; at: number };
const zeroCursor: Cursor = { id: 0, at: 0 };

export function MessagesPage({ navigate, tab, onTab }: { navigate: Navigate; tab: Tab; onTab: (tab: Tab) => void }) {
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim());
  const [limit, setLimit] = useState<PageSize>(50);
  const [accounts, setAccounts] = useState<AccountRow[]>([]);
  const [channels, setChannels] = useState<ChannelRow[]>([]);
  const [next, setNext] = useState<Cursor | null>(null);
  // history holds the cursor of every page before the current one.
  const [history, setHistory] = useState<Cursor[]>([]);
  const [cursor, setCursor] = useState<Cursor>(zeroCursor);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const requestSeq = useRef(0);

  async function fetchPage(at: Cursor): Promise<boolean> {
    const seq = ++requestSeq.current;
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(limit) });
    if (query) params.set("q", query);
    if (at.id || at.at) {
      params.set("before_id", String(at.id));
      params.set(tab === "private" ? "before_active_us" : "before_updated_us", String(at.at));
    }
    try {
      if (tab === "private") {
        const r = await api.accounts(params);
        if (seq !== requestSeq.current) return false;
        setAccounts(r.rows ?? []);
        setNext(r.has_more ? { id: r.next_before_id, at: r.next_before_active_us } : null);
      } else {
        const r = await api.channels(params);
        if (seq !== requestSeq.current) return false;
        setChannels(r.rows ?? []);
        setNext(r.has_more ? { id: r.next_before_id, at: r.next_before_updated_us } : null);
      }
      return true;
    } catch (err) {
      if (seq === requestSeq.current) setError(errorMessage(err));
      return false;
    } finally {
      if (seq === requestSeq.current) setBusy(false);
    }
  }

  useEffect(() => {
    setHistory([]);
    setCursor(zeroCursor);
    void fetchPage(zeroCursor);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab, query, limit]);

  async function goNext() {
    if (!next || busy) return;
    const at = next;
    if (await fetchPage(at)) {
      setHistory((prev) => [...prev, cursor]);
      setCursor(at);
    }
  }

  async function goPrev() {
    if (history.length === 0 || busy) return;
    const at = history[history.length - 1];
    if (await fetchPage(at)) {
      setHistory((prev) => prev.slice(0, -1));
      setCursor(at);
    }
  }

  const count = tab === "private" ? accounts.length : channels.length;
  const chatsHref = (id: number) => `/accounts/${id}?tab=chats`;
  const peopleColumns: Column<AccountRow>[] = [
    {
      key: "name",
      label: "Account",
      render: (row) => (
        <IdentityCell id={row.ID} name={displayName(row) === "-" ? `User ${row.ID}` : displayName(row)} firstName={row.FirstName} lastName={row.LastName} username={row.Username} />
      )
    },
    { key: "contact", label: "Phone or email", render: (row) => displayContact(row) || <span className="muted-cell">—</span> },
    { key: "active", label: "Last active", render: (row) => <RelativeTime value={row.LastActiveAt} /> },
    {
      key: "open",
      label: "",
      align: "right",
      render: (row) => (
        <button className="btn compact-btn icon-text" type="button" onClick={() => navigate(chatsHref(row.ID))}>
          <Comments width={14} height={14} /> {"Open chats"}
        </button>
      )
    }
  ];
  const pageStart = history.length * limit;

  return (
    <PageFrame title={"Messages"}>
      <div className="picker-page">
        <div className="tab-bar" role="tablist" aria-label={"Message sections"}>
          <button className={`tab-btn ${tab === "private" ? "active" : ""}`} type="button" role="tab" aria-selected={tab === "private"} onClick={() => onTab("private")}>
            {"People"}
          </button>
          <button className={`tab-btn ${tab === "groups" ? "active" : ""}`} type="button" role="tab" aria-selected={tab === "groups"} onClick={() => onTab("groups")}>
            {"Groups and channels"}
          </button>
        </div>
        <div className="picker-bar">
          <label className="searchbox messages-picker-search">
            <Magnifier />
            <input
              value={q}
              onChange={(event) => setQ(event.target.value)}
              placeholder={tab === "private" ? "Search by name, username, phone, email or ID" : "Search by title, username or ID"}
              aria-label={"Search"}
              autoFocus
            />
          </label>
          <p className="picker-hint">
            {tab === "private"
              ? "Pick an account to go through its chats. You'll be asked for your password, and the opening is written to the audit log."
              : "Pick a group or channel to read it. You'll be asked for your password, and the opening is written to the audit log."}
          </p>
        </div>
        {error && <Alert>{error}</Alert>}
        {tab === "private" ? (
          // The same list as Accounts, with "Open chats" as the row's job.
          <DataTable
            columns={peopleColumns}
            rows={accounts}
            rowKey={(row) => row.ID}
            onRowClick={(row) => navigate(chatsHref(row.ID))}
            rowHref={(row) => chatsHref(row.ID)}
            navigate={navigate}
            sortable={false}
            loading={busy && accounts.length === 0}
            empty={query ? "No accounts match." : "No accounts yet."}
          />
        ) : (
          <>
            <ul className={`picker-grid ${busy ? "loading" : ""}`}>
              {channels.map((row) => (
                <li key={row.ID}>
                  <button type="button" className="picker-item" onClick={() => navigate(`/channels/${row.ID}?tab=messages`)}>
                    <Avatar id={row.ID} kind="channel" title={row.Title} size={44} />
                    <span className="picker-item-body">
                      <strong>
                        {row.Megagroup ? <Persons className="messenger-kind" /> : <Megaphone className="messenger-kind" />}
                        {row.Title || `Chat ${row.ID}`}
                      </strong>
                      <span>{[channelKind(row), row.Username ? `@${row.Username.replace(/^@/, "")}` : "", `${formatNumber(row.ParticipantsCount)} ${row.ParticipantsCount === 1 ? "member" : "members"}`].filter(Boolean).join(" · ")}</span>
                    </span>
                    <ChevronRight />
                  </button>
                </li>
              ))}
            </ul>
            {!busy && !error && count === 0 && <div className="chat-empty">{query ? "No groups or channels match." : "No groups or channels yet."}</div>}
          </>
        )}
        <Pager
          start={pageStart}
          count={count}
          note={query ? undefined : tab === "private" ? "Most recently active first" : "Most recently updated first"}
          limit={limit}
          onLimit={setLimit}
          hasPrev={history.length > 0}
          hasNext={Boolean(next)}
          onPrev={() => void goPrev()}
          onNext={() => void goNext()}
          busy={busy}
        />
      </div>
    </PageFrame>
  );
}
