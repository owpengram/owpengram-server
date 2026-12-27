import { Magnifier } from "@gravity-ui/icons";
import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { Avatar } from "../components/Avatar";
import { DataTable, FilterChip, type Column } from "../components/DataTable";
import { ActionButton } from "../components/ActionButton";
import { Users } from "../components/icons";
import { RefreshButton } from "../components/Menu";
import { Pager, type PageSize } from "../components/Pager";
import { RelativeTime } from "../components/kit";
import { Alert, Badge, PageFrame } from "../components/ui";
import { ScamFakeBadges } from "../components/flags";
import { channelKind, displayUsername } from "../lib/format";
import { useDebounced } from "../lib/useDebounced";
import { permissionChannelsManage, useCan } from "../permissions";
import type { Navigate } from "../routing";
import type { ChannelListResponse, ChannelRow } from "../types";

type Cursor = { beforeID: number; beforeUpdatedUS: number };
type ChannelFilter = "channels" | "groups" | "verified";

const zeroCursor: Cursor = { beforeID: 0, beforeUpdatedUS: 0 };

// Filters are applied by the server over every chat (and combine with the
// search), so paging walks the filtered set. The key is the query flag.
const FILTERS: { key: ChannelFilter; label: string }[] = [
  { key: "channels", label: "Channels" },
  { key: "groups", label: "Groups" },
  { key: "verified", label: "Verified" }
];

export function ChannelsPage({ navigate }: { navigate: Navigate }) {
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim());
  const [limit, setLimit] = useState<PageSize>(50);
  const [data, setData] = useState<ChannelListResponse | null>(null);
  // history holds the cursor used to reach every page before the current
  // one, so "Previous" can pop back without re-deriving offsets -- keyset
  // pagination has no notion of "page N" to jump back to otherwise.
  const [history, setHistory] = useState<Cursor[]>([]);
  const [cursor, setCursor] = useState<Cursor>(zeroCursor);
  const [busy, setBusy] = useState(false);
  const canManage = useCan(permissionChannelsManage);
  const [error, setError] = useState("");
  const [filters, setFilters] = useState<Set<ChannelFilter>>(new Set());
  // Responses can land out of order while typing; only the latest counts.
  const requestSeq = useRef(0);

  async function fetchPage(at: Cursor) {
    const seq = ++requestSeq.current;
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(limit) });
    if (query) params.set("q", query);
    for (const f of FILTERS) if (filters.has(f.key)) params.set(f.key, "1");
    if (at.beforeID || at.beforeUpdatedUS) {
      params.set("before_id", String(at.beforeID));
      params.set("before_updated_us", String(at.beforeUpdatedUS));
    }
    try {
      const result = await api.channels(params);
      if (seq !== requestSeq.current) return null;
      setData(result);
      return result;
    } catch (err) {
      if (seq === requestSeq.current) setError(errorMessage(err));
      return null;
    } finally {
      if (seq === requestSeq.current) setBusy(false);
    }
  }

  async function loadFresh() {
    setHistory([]);
    setCursor(zeroCursor);
    await fetchPage(zeroCursor);
  }

  async function loadNext() {
    if (!data?.has_more) return;
    const at = { beforeID: data.next_before_id, beforeUpdatedUS: data.next_before_updated_us };
    if (await fetchPage(at)) {
      setHistory((prev) => [...prev, cursor]);
      setCursor(at);
    }
  }

  async function loadPrev() {
    if (history.length === 0) return;
    const at = history[history.length - 1];
    if (await fetchPage(at)) {
      setHistory((prev) => prev.slice(0, -1));
      setCursor(at);
    }
  }

  useEffect(() => {
    void loadFresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, limit, filters]);

  function toggleFilter(key: ChannelFilter) {
    setFilters((current) => {
      const next = new Set(current);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  const rows = data?.rows ?? [];
  const pageStart = history.length * limit;

  // The list is paged by the server (most recently updated first), so the
  // headers do not sort: sorting one page would look like a global order.
  const columns: Column<ChannelRow>[] = [
    {
      key: "title",
      label: "Name",
      render: (row) => (
        <span className="cell-identity">
          <Avatar id={row.ID} kind="channel" title={row.Title} size={28} />
          <span>
            <span>{row.Title || "—"}</span>
            {row.Username && <span className="cell-sub"> {displayUsername(row.Username)}</span>}
          </span>
        </span>
      )
    },
    { key: "kind", label: "Kind", render: (row) => channelKind(row) },
    { key: "id", label: "ID", className: "mono muted-cell", render: (row) => row.ID },
    { key: "members", label: "Members", align: "right", render: (row) => row.ParticipantsCount.toLocaleString("en-US") },
    { key: "admins", label: "Admins", align: "right", render: (row) => row.AdminsCount.toLocaleString("en-US") },
    { key: "updated", label: "Updated", render: (row) => <RelativeTime value={row.UpdatedAt} /> },
    {
      key: "status",
      label: "Status",
      render: (row) => (
        <span className="cell-badges">
          {row.Verified && <Badge tone="good">{"Verified"}</Badge>}
          <ScamFakeBadges scam={row.Scam} fake={row.Fake} />
        </span>
      )
    }
  ];

  return (
    <PageFrame
      title={"Groups and channels"}
      actions={<RefreshButton onClick={() => void loadFresh()} busy={busy} />}
    >
      {error && <Alert>{error}</Alert>}
      <div className="list-controls">
        <label className="searchbox">
          <Magnifier />
          <input value={q} onChange={(event) => setQ(event.target.value)} placeholder={"Search by title, username or ID"} aria-label={"Search groups and channels"} />
        </label>
        {FILTERS.map((f) => (
          <FilterChip key={f.key} label={f.label} active={filters.has(f.key)} count={data?.filter_counts?.[f.key]} onToggle={() => toggleFilter(f.key)} />
        ))}
      </div>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.ID}
        onRowClick={(row) => navigate(`/channels/${row.ID}`)}
        rowHref={(row) => `/channels/${row.ID}`}
        navigate={navigate}
        sortable={false}
        loading={busy && !data}
        empty={query || filters.size > 0 ? "Nothing matches." : "No groups or channels yet."}
      />
      <Pager
        start={pageStart}
        count={rows.length}
        note={query ? undefined : "Most recently updated first"}
        limit={limit}
        onLimit={setLimit}
        hasPrev={history.length > 0}
        hasNext={Boolean(data?.has_more)}
        onPrev={() => void loadPrev()}
        onNext={() => void loadNext()}
        busy={busy}
      />
      {canManage && <ChannelBulkActions onDone={() => void loadFresh()} />}
    </PageFrame>
  );
}

// ChannelBulkActions holds the actions that touch every account on the
// server. They sit collapsed at the bottom of the page, out of the way of the
// list, and nothing is fetched until the operator opens the section.
function ChannelBulkActions({ onDone }: { onDone: () => void }) {
  const [open, setOpen] = useState(false);
  const [reach, setReach] = useState<number | null>(null);
  const [reachError, setReachError] = useState("");

  // The number of accounts the backfill would join is only known from its
  // dry run, and the confirmation asks the operator to type that number, so
  // the dry run is made when the section opens. The dialog runs it once more
  // and shows the full summary.
  useEffect(() => {
    if (!open || reach !== null) return;
    let cancelled = false;
    setReachError("");
    api
      .action("/api/actions/auto-subscribe-backfill", { reason: "Dry run before confirmation", confirm: false })
      .then((result) => {
        if (cancelled) return;
        const accounts = Number(result.details?.accounts);
        if (result.error || !Number.isFinite(accounts)) {
          setReachError(result.error || result.message || "Could not count the accounts this would reach.");
          return;
        }
        setReach(accounts);
      })
      .catch((err) => {
        if (!cancelled) setReachError(errorMessage(err));
      });
    return () => {
      cancelled = true;
    };
  }, [open, reach]);

  return (
    <details className="dev-details bulk-actions" onToggle={(event) => setOpen((event.target as HTMLDetailsElement).open)}>
      <summary>{"Bulk actions"}</summary>
      <div className="dev-details-body">
        <div className="bulk-action">
          <div className="bulk-action-text">
            <strong>{"Join existing users to auto-subscribe channels"}</strong>
            <p>
              {"Adds every existing account to the channels set in TELESRV_AUTOSUBSCRIBE_CHANNELS, as if they had just signed up. Accounts that are already members are skipped."}
            </p>
            {reach !== null && <p className="bulk-action-reach">{`Reaches ${reach.toLocaleString("en-US")} ${reach === 1 ? "account" : "accounts"}.`}</p>}
            {reachError && <Alert>{reachError}</Alert>}
          </div>
          <ActionButton
            label={"Join existing users"}
            icon={<Users size={15} />}
            tier="mass"
            disabled={reach === null || reach === 0}
            confirmText={reach !== null ? String(reach) : undefined}
            confirmHint={"the number of accounts"}
            consequence={
              reach !== null
                ? `Every one of these ${reach.toLocaleString("en-US")} accounts becomes a member of the auto-subscribe channels. Each of them sees the channels in their chat list; it cannot be undone in one step.`
                : undefined
            }
            path="/api/actions/auto-subscribe-backfill"
            payload={() => ({})}
            onDone={() => {
              setReach(null);
              onDone();
            }}
          />
        </div>
      </div>
    </details>
  );
}
