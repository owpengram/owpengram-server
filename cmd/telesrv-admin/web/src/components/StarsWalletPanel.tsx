import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { DataTable, type Column } from "./DataTable";
import { RefreshButton } from "./Menu";
import { Pager } from "./Pager";
import { Alert, Badge, Metric } from "./ui";
import { formatQuantity, formatSigned, formatUnix, toNumeric } from "../lib/format";
import type { Navigate } from "../routing";
import type { StarsWalletEntryRow, StarsWalletStatusRow } from "../types";

// wave3-money: Stars movements of a bot's or a channel's wallet. Earnings stay
// pending for TELESRV_STARS_EARNINGS_HOLD_DAYS before they can be spent.

const LEDGER_PAGE = 50;

const reasonLabels: Record<string, string> = {
  bot_invoice: "Invoice payment",
  bot_refund: "Refund",
  bot_spend: "Spend",
  bot_subscription: "Subscription",
  channel_subscription: "Subscription",
  reaction: "Paid reaction",
  paid_media: "Paid media",
  premium: "Premium",
  gift: "Gift"
};

function reasonLabel(reason: string): string {
  return reasonLabels[reason] ?? reason.replace(/_/g, " ");
}

export function StarsWalletPanel({ kind, id, navigate }: { kind: "bots" | "channels"; id: number; navigate: Navigate }) {
  const [status, setStatus] = useState<StarsWalletStatusRow | null>(null);
  const [entries, setEntries] = useState<StarsWalletEntryRow[]>([]);
  const [cursor, setCursor] = useState("");
  const [hasMore, setHasMore] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  // Keyset paging: nextCursor reaches the older page; history holds the
  // cursor of every newer page so Previous can step back.
  const [nextCursor, setNextCursor] = useState("");
  const [history, setHistory] = useState<string[]>([]);

  async function fetchPage(at: string): Promise<boolean> {
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(LEDGER_PAGE) });
    if (at) params.set("before_id", at);
    try {
      const result = await api.starsWallet(kind, id, params);
      setStatus(result.status);
      setEntries(result.entries ?? []);
      setNextCursor(result.next_before_id ?? "");
      setHasMore(Boolean(result.has_more));
      return true;
    } catch (err) {
      setError(errorMessage(err));
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function load() {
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
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [kind, id]);

  const now = Date.now() / 1000;
  const columns: Column<StarsWalletEntryRow>[] = [
    { key: "date", label: "Date", render: (row) => formatUnix(toNumeric(row.Date)) },
    {
      key: "amount",
      label: "Amount",
      align: "right",
     
      render: (row) => <span className={toNumeric(row.Amount) < 0 ? "negative" : "positive"}>{formatSigned(row.Amount)}</span>
    },
    { key: "reason", label: "Reason", render: (row) => <Badge>{reasonLabel(row.Reason)}</Badge> },
    {
      key: "hold",
      label: "Status",
      render: (row) =>
        toNumeric(row.HoldUntil) > now ? <Badge tone="warn">{`Pending until ${formatUnix(toNumeric(row.HoldUntil))}`}</Badge> : <span className="muted-cell">{"—"}</span>
    },
    {
      key: "peer",
      label: "Counterparty",
      render: (row) =>
        row.PeerType === "user" && toNumeric(row.PeerID) > 0 ? (
          <button type="button" className="link-btn" onClick={() => navigate(`/accounts/${row.PeerID}`)}>{`User ${row.PeerID}`}</button>
        ) : row.PeerType && toNumeric(row.PeerID) > 0 ? (
          <span className="mono muted-cell">{`${row.PeerType} ${row.PeerID}`}</span>
        ) : (
          ""
        )
    },
    { key: "key", label: "Charge / key", className: "mono muted-cell", render: (row) => row.Key || "" }
  ];

  return (
    <div className="stacked-sections">
      {error && <Alert>{error}</Alert>}
      {status && (
        <div className="metric-row">
          <Metric label="Balance" value={formatQuantity(status.Balance)} tone="good" />
          <Metric label="Available" value={formatQuantity(status.Available)} />
          <Metric label="Pending" value={formatQuantity(status.Pending)} />
          <Metric label="Lifetime revenue" value={formatQuantity(status.OverallRevenue)} />
        </div>
      )}
      {status && toNumeric(status.NextReleaseAt) > 0 && (
        <p className="metric-row-note">{`Next pending Stars become available ${formatUnix(toNumeric(status.NextReleaseAt))}.`}</p>
      )}
      <div className="toolbar">
        <RefreshButton onClick={() => void load()} busy={busy} />
      </div>
      <DataTable sortable={false} columns={columns} rows={entries} rowKey={(row) => row.ID} loading={busy && entries.length === 0} empty={"No Stars movements."} />
      <Pager
        start={history.length * LEDGER_PAGE}
        count={entries.length}
        note={"Newest first"}
        hasPrev={history.length > 0}
        hasNext={hasMore}
        onPrev={() => void loadPrev()}
        onNext={() => void loadNext()}
        busy={busy}
      />
    </div>
  );
}
