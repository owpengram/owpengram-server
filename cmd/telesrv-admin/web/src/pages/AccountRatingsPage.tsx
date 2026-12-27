import { Magnifier } from "@gravity-ui/icons";
import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { DataTable, type Column } from "../components/DataTable";
import { CopyValue, IdentityCell, RelativeTime } from "../components/kit";
import { RefreshButton } from "../components/Menu";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, Badge, Metric, PageFrame } from "../components/ui";
import { displayUsername, formatQuantity, toNumeric } from "../lib/format";
import { ratingName } from "./accountRatingName";
import { useDebounced } from "../lib/useDebounced";
import type { Navigate } from "../routing";
import type { AccountRatingRow } from "../types";

export function AccountRatingsPage({ navigate }: { navigate: Navigate }) {
  const [minLevel, setMinLevel] = useState("");
  const [search, setSearch] = useState("");
  // One free-text field: the backend matches a username prefix (editable or
  // collectible), a first/last name prefix, and a bare number as the user id.
  const query = useDebounced(search.trim());
  const level = useDebounced(minLevel.trim());
  const [limit, setLimit] = useState<PageSize>(50);
  const [rows, setRows] = useState<AccountRatingRow[]>([]);
  const [hasMore, setHasMore] = useState(false);
  // Keyset paging: nextCursor reaches the page after this one, history holds
  // the cursor of every page before it so "Previous" can step back.
  const [nextCursor, setNextCursor] = useState("");
  const [cursor, setCursor] = useState("");
  const [history, setHistory] = useState<string[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const requestSeq = useRef(0);

  async function fetchPage(at: string): Promise<boolean> {
    const seq = ++requestSeq.current;
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(limit) });
    if (level) params.set("min_level", level);
    if (query) params.set("q", query);
    if (at) params.set("before_id", at);
    try {
      const result = await api.accountRatings(params);
      if (seq !== requestSeq.current) return false;
      setRows(result.rows ?? []);
      setNextCursor(result.next_before_id ?? "");
      setHasMore(Boolean(result.has_more));
      setLoaded(true);
      return true;
    } catch (err) {
      if (seq === requestSeq.current) setError(errorMessage(err));
      return false;
    } finally {
      if (seq === requestSeq.current) setBusy(false);
    }
  }

  async function loadFresh() {
    setHistory([]);
    setCursor("");
    await fetchPage("");
  }

  async function loadNext() {
    if (!hasMore || !nextCursor) return;
    const at = nextCursor;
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
  }, [query, level, limit]);

  const topLevel = rows.reduce((max, row) => Math.max(max, row.Level), 0);
  const pendingCount = rows.filter((row) => toNumeric(row.PendingStars) !== 0).length;
  const avgLevel = rows.length > 0 ? (rows.reduce((sum, row) => sum + row.Level, 0) / rows.length).toFixed(1) : "0";

  // Paged by the server, highest level first; the headers do not sort.
  const columns: Column<AccountRatingRow>[] = [
    {
      key: "user",
      label: "Account",
      render: (row) => (
        <IdentityCell
          id={Number(row.UserID)}
          name={ratingName(row)}
          firstName={row.FirstName}
          lastName={row.LastName}
          username={row.Username}
        />
      )
    },
    { key: "id", label: "ID", render: (row) => <CopyValue value={row.UserID} label={"user ID"} /> },
    { key: "level", label: "Level", render: (row) => <LevelBadge level={row.Level} /> },
    { key: "stars", label: "Stars", align: "right", render: (row) => formatQuantity(row.Stars) },
    { key: "progress", label: "Progress", render: (row) => <RatingProgress row={row} /> },
    {
      key: "pending",
      label: "Pending",
      align: "right",
      render: (row) => (toNumeric(row.PendingStars) !== 0 ? formatQuantity(row.PendingStars) : "")
    },
    { key: "computed", label: "Computed", render: (row) => <RelativeTime value={row.ComputedAt} /> }
  ];

  return (
    <PageFrame
      title="Ratings"
      actions={<RefreshButton onClick={() => void loadFresh()} busy={busy} />}
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label="Top level" value={String(topLevel)} tone="good" loading={!loaded} />
        <Metric label="Average level" value={avgLevel} loading={!loaded} />
        <Metric label="With pending stars" value={String(pendingCount)} tone={pendingCount ? "warn" : "neutral"} loading={!loaded} />
      </div>
      <div className="list-controls">
        <label className="searchbox">
          <Magnifier />
          <input value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Search by name, username or ID" aria-label="Search ratings" />
        </label>
        <label className="searchbox" style={{ maxWidth: 160 }}>
          <span className="muted-cell">Level ≥</span>
          <input value={minLevel} onChange={(event) => setMinLevel(event.target.value)} type="number" min="0" placeholder="0" aria-label="Minimum level" />
        </label>
      </div>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.UserID}
        onRowClick={(row) => navigate(`/account-ratings/${row.UserID}`)}
        rowHref={(row) => `/account-ratings/${row.UserID}`}
        navigate={navigate}
        sortable={false}
        loading={busy && !loaded}
        empty={query || level ? "No accounts match." : "No ratings computed yet."}
      />
      <Pager
        start={history.length * limit}
        count={rows.length}
        note={"Highest level first"}
        limit={limit}
        onLimit={setLimit}
        hasPrev={history.length > 0}
        hasNext={hasMore}
        onPrev={() => void loadPrev()}
        onNext={() => void loadNext()}
        busy={busy}
      />
    </PageFrame>
  );
}

export function LevelBadge({ level }: { level: number }) {
  const tone = level >= 10 ? "good" : level >= 5 ? "warn" : "neutral";
  return <Badge tone={tone}>{`Level ${level}`}</Badge>;
}

export function levelProgress(row: AccountRatingRow): { percent: number; remaining: number; target: number; stars: number } {
  const stars = toNumeric(row.Stars);
  const current = toNumeric(row.CurrentLevelStars);
  const target = toNumeric(row.NextLevelStars);
  const span = target - current;
  const percent = span > 0 ? Math.min(100, Math.max(0, ((stars - current) / span) * 100)) : 0;
  return { percent, remaining: Math.max(0, target - stars), target, stars };
}

export function RatingProgress({ row }: { row: AccountRatingRow }) {
  if (!row.HasNextLevel) {
    return <span className="progress-note">Max level</span>;
  }
  const { percent, remaining, target } = levelProgress(row);
  return (
    <div className="progress-cell">
      <div className="progress-bar" role="img" aria-label={`${Math.round(percent)}%`}>
        <span style={{ width: `${percent}%` }} />
      </div>
      <small>{`${formatQuantity(String(remaining))} to go (${formatQuantity(String(target))} total)`}</small>
    </div>
  );
}
