import { Magnifier, Plus } from "@gravity-ui/icons";
import { Flame, Vault } from "../components/icons";
import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { DataTable, FilterChip, type Column } from "../components/DataTable";
import { RelativeTime } from "../components/kit";
import { RefreshButton } from "../components/Menu";
import { MintCollectibleUsernameModal } from "../components/MintCollectibleUsernameModal";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, Badge, PageFrame } from "../components/ui";
import { displayUsername, formatCurrency } from "../lib/format";
import { useDebounced } from "../lib/useDebounced";
import type { Navigate } from "../routing";
import type { CollectibleUsernameRow, CollectibleUsernameStatus } from "../types";

type StatusFilter = "all" | CollectibleUsernameStatus;

const STATUS_VIEWS: { value: StatusFilter; label: string }[] = [
  { value: "all", label: "All" },
  { value: "owned", label: "Owned" },
  { value: "vault", label: "In vault" },
  { value: "burned", label: "Burned" }
];

export function CollectibleUsernamesPage({ navigate }: { navigate: Navigate }) {
  const [status, setStatus] = useState<StatusFilter>("all");
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim().replace(/^@/, ""));
  const [limit, setLimit] = useState<PageSize>(50);
  const [rows, setRows] = useState<CollectibleUsernameRow[]>([]);
  const [hasMore, setHasMore] = useState(false);
  // Keyset paging: nextCursor reaches the page after this one, history holds
  // the cursor of every page before it so "Previous" can step back.
  const [nextCursor, setNextCursor] = useState("");
  const [cursor, setCursor] = useState("");
  const [history, setHistory] = useState<string[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [mintModalOpen, setMintModalOpen] = useState(false);
  const requestSeq = useRef(0);

  async function fetchPage(at: string): Promise<boolean> {
    const seq = ++requestSeq.current;
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(limit) });
    if (status !== "all") params.set("status", status);
    if (query) params.set("q", query);
    if (at) params.set("before_id", at);
    try {
      const result = await api.collectibleUsernames(params);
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
  }, [status, query, limit]);

  // Paged by the server, newest first; the headers do not sort.
  const columns: Column<CollectibleUsernameRow>[] = [
    { key: "username", label: "Username", primary: true, render: (row) => <strong>{displayUsername(row.Username)}</strong> },
    { key: "status", label: "Status", render: (row) => <UsernameStatus status={row.Status} /> },
    { key: "owner", label: "Owner", render: (row) => ownerLabel(row, "—") },
    { key: "price", label: "Price", className: "mono", align: "right", render: (row) => priceLabel(row) },
    { key: "transfers", label: "Transfers", align: "right", render: (row) => row.TransferCount },
    { key: "updated", label: "Updated", render: (row) => <RelativeTime value={row.UpdatedAt} /> }
  ];

  return (
    <PageFrame
      title={"Usernames"}
      actions={
        <>
          <button className="btn primary icon-text" type="button" onClick={() => setMintModalOpen(true)}>
            <Plus /> {"Mint username"}
          </button>
          <RefreshButton onClick={() => void loadFresh()} busy={busy} />
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="list-controls">
        <label className="searchbox">
          <Magnifier />
          <input value={q} onChange={(event) => setQ(event.target.value)} placeholder={"Search by username"} aria-label={"Search usernames"} />
        </label>
        {STATUS_VIEWS.map((view) => (
          <FilterChip key={view.value} label={view.label} active={status === view.value} onToggle={() => setStatus(view.value)} />
        ))}
      </div>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.ID}
        onRowClick={(row) => navigate(`/collectible-usernames/${row.ID}`)}
        rowHref={(row) => `/collectible-usernames/${row.ID}`}
        navigate={navigate}
        sortable={false}
        loading={busy && !loaded}
        empty={query || status !== "all" ? "No usernames match." : "No collectible usernames minted yet."}
      />
      <Pager
        start={history.length * limit}
        count={rows.length}
        note={query ? undefined : "Newest first"}
        limit={limit}
        onLimit={setLimit}
        hasPrev={history.length > 0}
        hasNext={hasMore}
        onPrev={() => void loadPrev()}
        onNext={() => void loadNext()}
        busy={busy}
      />

      {mintModalOpen && (
        <MintCollectibleUsernameModal
          onClose={() => setMintModalOpen(false)}
          onMinted={() => void loadFresh()}
        />
      )}
    </PageFrame>
  );
}

export function UsernameStatus({ status }: { status: CollectibleUsernameStatus }) {
  if (status === "owned") return <Badge tone="good">{"Owned"}</Badge>;
  if (status === "burned") return <Badge tone="danger"><Flame size={12} /> {"Burned"}</Badge>;
  return <Badge><Vault size={12} /> {"Vault"}</Badge>;
}

export function ownerLabel(row: CollectibleUsernameRow, vaultLabel: string): string {
  if (!row.OwnerPeerType || row.OwnerPeerID === "" || row.OwnerPeerID === "0") return vaultLabel;
  const name = displayUsername(row.OwnerUsername) || row.OwnerName || row.OwnerPeerID;
  return `${name} · ${row.OwnerPeerType}:${row.OwnerPeerID}`;
}

// priceLabel renders what a Telegram client will draw, not the stored integer:
// both legs are smallest units on the wire (see formatCurrency).
export function priceLabel(row: CollectibleUsernameRow): string {
  const base = formatCurrency(row.Amount, row.Currency);
  if (row.CryptoCurrency && row.CryptoAmount && row.CryptoAmount !== "0") {
    return `${formatCurrency(row.CryptoAmount, row.CryptoCurrency)} (${base})`;
  }
  return base;
}
