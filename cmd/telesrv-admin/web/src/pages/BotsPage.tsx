import { Magnifier, Plus } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { Avatar } from "../components/Avatar";
import { BotAPIStats } from "../components/BotAPIStats";
import { CreateBotModal } from "../components/CreateBotModal";
import { DataTable, FilterChip, type Column } from "../components/DataTable";
import { IdentityCell, RelativeTime } from "../components/kit";
import { RefreshButton } from "../components/Menu";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, Badge, PageFrame } from "../components/ui";
import { ScamFakeBadges } from "../components/flags";
import { displayUsername } from "../lib/format";
import { useDebounced } from "../lib/useDebounced";
import type { Navigate } from "../routing";
import type { BotListResponse, BotRow } from "../types";

type Cursor = { beforeID: number };
type BotFilter = "verified" | "system" | "user";

// Filters are applied by the server over every bot (and combine with the
// search), so paging walks the filtered set. The key is the query flag.
const FILTERS: { key: BotFilter; label: string }[] = [
  { key: "verified", label: "Verified" },
  { key: "system", label: "System" },
  { key: "user", label: "User-made" }
];

const zeroCursor: Cursor = { beforeID: 0 };

export function BotsPage({ navigate }: { navigate: Navigate }) {
  const [q, setQ] = useState("");
  const [limit, setLimit] = useState<PageSize>(50);
  const [data, setData] = useState<BotListResponse | null>(null);
  // history holds the cursor used to reach every page before the current
  // one, so "Previous" can pop back without re-deriving offsets -- keyset
  // pagination has no notion of "page N" to jump back to otherwise.
  const [history, setHistory] = useState<Cursor[]>([]);
  const [cursor, setCursor] = useState<Cursor>(zeroCursor);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [createModalOpen, setCreateModalOpen] = useState(false);
  const [filters, setFilters] = useState<Set<BotFilter>>(new Set());
  // Search runs as the operator types, once the input settles.
  const query = useDebounced(q.trim());

  async function fetchPage(query: string, at: Cursor) {
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(limit) });
    if (query.trim()) {
      params.set("q", query.trim());
    }
    for (const f of FILTERS) if (filters.has(f.key)) params.set(f.key, "1");
    if (at.beforeID) {
      params.set("before_id", String(at.beforeID));
    }
    try {
      const result = await api.bots(params);
      setData(result);
      return result;
    } catch (err) {
      setError(errorMessage(err));
      return null;
    } finally {
      setBusy(false);
    }
  }

  async function loadFresh() {
    setHistory([]);
    setCursor(zeroCursor);
    await fetchPage(query, zeroCursor);
  }

  async function loadNext() {
    if (!data?.has_more) return;
    const at = { beforeID: data.next_before_id };
    const result = await fetchPage(query, at);
    if (result) {
      setHistory((prev) => [...prev, cursor]);
      setCursor(at);
    }
  }

  async function loadPrev() {
    if (history.length === 0) return;
    const at = history[history.length - 1];
    const result = await fetchPage(query, at);
    if (result) {
      setHistory((prev) => prev.slice(0, -1));
      setCursor(at);
    }
  }

  useEffect(() => {
    void loadFresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, limit, filters]);

  const rows = data?.rows ?? [];
  const pageStart = history.length * limit;

  function toggleFilter(key: BotFilter) {
    setFilters((current) => {
      const next = new Set(current);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  // Paged by the server, newest first; the headers do not sort.
  const columns: Column<BotRow>[] = [
    {
      key: "name",
      label: "Bot",
      render: (row) => (
        <span className="cell-identity">
          <Avatar id={row.ID} firstName={row.FirstName} username={row.Username} size={28} />
          <span>
            <span>{row.FirstName || displayUsername(row.Username) || "—"}</span>
            {row.Username && <span className="cell-sub"> {displayUsername(row.Username)}</span>}
          </span>
        </span>
      )
    },
    { key: "id", label: "ID", className: "mono muted-cell", render: (row) => row.ID },
    {
      key: "owner",
      label: "Owner",
      render: (row) => {
        if (row.OwnerUserID <= 0) return <span className="muted-cell">—</span>;
        const name = `${row.OwnerFirstName ?? ""} ${row.OwnerLastName ?? ""}`.trim();
        return (
          <IdentityCell
            id={row.OwnerUserID}
            name={name || displayUsername(row.OwnerUsername ?? "") || `User ${row.OwnerUserID}`}
            firstName={row.OwnerFirstName}
            lastName={row.OwnerLastName}
            username={row.OwnerUsername}
            sub={`ID ${row.OwnerUserID}`}
            href={`/accounts/${row.OwnerUserID}`}
            navigate={navigate}
            size={24}
          />
        );
      }
    },
    { key: "created", label: "Created", render: (row) => <RelativeTime value={row.CreatedAt} /> },
    {
      key: "status",
      label: "Status",
      render: (row) => (
        <span className="cell-badges">
          {row.System && <Badge tone="warn">{"System"}</Badge>}
          {row.Verified && <Badge tone="good">{"Verified"}</Badge>}
          <ScamFakeBadges scam={row.Scam} fake={row.Fake} />
        </span>
      )
    }
  ];

  return (
    <PageFrame
      title={"Bots"}
      actions={
        <>
          <button className="btn primary icon-text" type="button" onClick={() => setCreateModalOpen(true)}>
            <Plus /> {"Create bot"}
          </button>
          <RefreshButton onClick={() => void loadFresh()} busy={busy} />
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="list-controls">
        <label className="searchbox">
          <Magnifier />
          <input value={q} onChange={(event) => setQ(event.target.value)} placeholder={"Search by name, username or ID"} aria-label={"Search bots"} />
        </label>
        {FILTERS.map((f) => (
          <FilterChip key={f.key} label={f.label} active={filters.has(f.key)} count={data?.filter_counts?.[f.key]} onToggle={() => toggleFilter(f.key)} />
        ))}
      </div>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.ID}
        onRowClick={(row) => navigate(`/bots/${row.ID}`)}
        rowHref={(row) => `/bots/${row.ID}`}
        navigate={navigate}
        sortable={false}
        loading={busy && !data}
        empty={query || filters.size > 0 ? "No bots match." : "No bots yet."}
      />
      <Pager
        start={pageStart}
        count={rows.length}
        note={query ? undefined : "Newest first"}
        limit={limit}
        onLimit={setLimit}
        hasPrev={history.length > 0}
        hasNext={Boolean(data?.has_more)}
        onPrev={() => void loadPrev()}
        onNext={() => void loadNext()}
        busy={busy}
      />

      <BotAPIStats onOpenBot={(id) => navigate(`/bots/${id}`)} />

      {createModalOpen && (
        <CreateBotModal
          onClose={() => setCreateModalOpen(false)}
          // The token is shown once in ActionButton's own result dialog, which
          // stays open over the form until the operator closes it.
          onCreated={() => void loadFresh()}
        />
      )}
    </PageFrame>
  );
}
