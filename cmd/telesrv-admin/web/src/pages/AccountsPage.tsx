import { Magnifier, SealCheck, Smartphone, StarFill } from "@gravity-ui/icons";
import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { Avatar } from "../components/Avatar";
import { DataTable, FilterChip, type Column } from "../components/DataTable";
import { RelativeTime } from "../components/kit";
import { RefreshButton } from "../components/Menu";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, Badge, Metric, PageFrame } from "../components/ui";
import { displayName, displayPhone, displayUsername, formatNumber, formatUnix } from "../lib/format";
import { accountStatus } from "../lib/accountStatus";
import { useDebounced } from "../lib/useDebounced";
import type { Navigate } from "../routing";
import type { AccountListResponse, AccountRow, AccountStatsResponse } from "../types";

type Cursor = { beforeID: number; beforeActiveUS: number };
type AccountFilter = "premium" | "verified" | "frozen" | "email";

const zeroCursor: Cursor = { beforeID: 0, beforeActiveUS: 0 };

// Filters are applied by the server over every account (and combine with the
// search), so paging walks the filtered set instead of filtering each page.
// param is the /api/accounts query flag; count is the chip's server-wide total.
type AccountFilterCounts = NonNullable<AccountStatsResponse["filters"]>;
const FILTERS: { key: AccountFilter; label: string; param: string; count: keyof AccountFilterCounts }[] = [
  { key: "premium", label: "Premium", param: "premium", count: "premium" },
  { key: "verified", label: "Verified", param: "verified", count: "verified" },
  { key: "frozen", label: "Frozen", param: "frozen", count: "frozen" },
  { key: "email", label: "Has email", param: "has_email", count: "has_email" }
];

export function AccountsPage({ navigate }: { navigate: Navigate }) {
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim());
  const [limit, setLimit] = useState<PageSize>(50);
  const [data, setData] = useState<AccountListResponse | null>(null);
  const [stats, setStats] = useState<AccountStatsResponse | null>(null);
  // history holds the cursor used to reach every page before the current
  // one, so "Previous" can pop back without re-deriving offsets -- keyset
  // pagination has no notion of "page N" to jump back to otherwise.
  const [history, setHistory] = useState<Cursor[]>([]);
  const [cursor, setCursor] = useState<Cursor>(zeroCursor);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [filters, setFilters] = useState<Set<AccountFilter>>(new Set());
  // Responses can land out of order while typing; only the latest counts.
  const requestSeq = useRef(0);

  async function fetchPage(at: Cursor) {
    const seq = ++requestSeq.current;
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(limit) });
    if (query) params.set("q", query);
    for (const f of FILTERS) if (filters.has(f.key)) params.set(f.param, "1");
    if (at.beforeID || at.beforeActiveUS) {
      params.set("before_id", String(at.beforeID));
      params.set("before_active_us", String(at.beforeActiveUS));
    }
    try {
      const result = await api.accounts(params);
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
    const at = { beforeID: data.next_before_id, beforeActiveUS: data.next_before_active_us };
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

  async function loadStats() {
    try {
      setStats(await api.accountStats());
    } catch {
      // Stats are a header nicety; a failure here shouldn't block the list.
    }
  }

  useEffect(() => {
    void loadFresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, limit, filters]);

  useEffect(() => {
    void loadStats();
  }, []);

  function toggleFilter(key: AccountFilter) {
    setFilters((current) => {
      const next = new Set(current);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  const rows = data?.rows ?? [];
  const pageStart = history.length * limit;

  // Every account has a phone (an email-signup account's is a +888 placeholder,
  // an old phone sign-up's is the number it registered with) and most have an
  // email: the signup email, else the login email.
  const contactColumns: Column<AccountRow>[] = [
    { key: "phone", label: "Phone", render: (row) => displayPhone(row.Phone) || <span className="muted-cell">—</span> },
    {
      key: "email",
      label: "Email",
      render: (row) => row.SignupEmail || row.LoginEmail || <span className="muted-cell">—</span>
    }
  ];

  const columns: Column<AccountRow>[] = [
    {
      key: "name",
      label: "Account",
      render: (row) => (
        <span className="cell-identity">
          <Avatar id={row.ID} firstName={row.FirstName} lastName={row.LastName} username={row.Username} size={28} />
          <span className="cell-identity-text">
            <span className="cell-identity-name">
              <span>{displayName(row)}</span>
              {row.Verified && (
                <span className="account-mark verified" title={"Verified"} aria-label={"Verified"}>
                  <SealCheck width={14} height={14} />
                </span>
              )}
              {row.PremiumUntil > 0 && (
                <span className="account-mark premium" title={`Premium until ${formatUnix(row.PremiumUntil)}`} aria-label={"Premium"}>
                  <StarFill width={13} height={13} />
                </span>
              )}
            </span>
            {row.Username && <span className="cell-sub">{displayUsername(row.Username)}</span>}
          </span>
        </span>
      )
    },
    { key: "id", label: "ID", className: "mono muted-cell", render: (row) => row.ID },
    ...contactColumns,
    {
      key: "active",
      label: "Last active",
      render: (row) => <RelativeTime value={row.LastActiveAt} />
    },
    { key: "devices", label: "Devices", align: "right", render: (row) => row.DeviceCount },
    {
      key: "status",
      label: "Status",
      // Moderation state only; Premium and Verified sit by the name.
      render: (row) => <AccountStatus row={row} />
    }
  ];

  return (
    <PageFrame
      title={"Accounts"}
      actions={
        <>
          <button className="btn icon-text" type="button" onClick={() => navigate("/accounts/shared-devices")}>
            <Smartphone /> {"Shared devices"}
          </button>
          <RefreshButton
            busy={busy}
            onClick={() => {
              void loadFresh();
              void loadStats();
            }}
          />
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label={"Accounts"} value={stats ? formatNumber(stats.total) : "…"} loading={!stats} />
        <Metric label={"Online now"} value={stats ? formatNumber(stats.online) : "…"} tone="good" loading={!stats} />
        {/* Deleted accounts are not in the total above; shown so a drop in it is explained. */}
        {stats?.deleted ? <Metric label={"Deleted"} value={formatNumber(stats.deleted)} /> : null}
      </div>
      <div className="list-controls">
        <label className="searchbox">
          <Magnifier />
          <input
            value={q}
            onChange={(event) => setQ(event.target.value)}
            placeholder={"Search by name, username, phone, email or ID"}
            aria-label={"Search accounts"}
          />
        </label>
        {FILTERS.map((f) => (
          <FilterChip
            key={f.key}
            label={f.label}
            active={filters.has(f.key)}
            count={stats?.filters?.[f.count]}
            onToggle={() => toggleFilter(f.key)}
          />
        ))}
      </div>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.ID}
        onRowClick={(row) => navigate(`/accounts/${row.ID}`)}
        rowHref={(row) => `/accounts/${row.ID}`}
        navigate={navigate}
        sortable={false}
        loading={busy && !data}
        empty={query || filters.size > 0 ? "No accounts match." : "No accounts yet."}
      />
      <Pager
        start={pageStart}
        count={rows.length}
        note={query ? undefined : "Most recently active first"}
        limit={limit}
        onLimit={setLimit}
        hasPrev={history.length > 0}
        hasNext={Boolean(data?.has_more)}
        onPrev={() => void loadPrev()}
        onNext={() => void loadNext()}
        busy={busy}
      />
    </PageFrame>
  );
}

function AccountStatus({ row }: { row: AccountRow }) {
  const status = accountStatus(row);
  if (status === "Active") return <span className="muted-cell">{"Active"}</span>;
  return <Badge tone="danger">{status}</Badge>;
}
