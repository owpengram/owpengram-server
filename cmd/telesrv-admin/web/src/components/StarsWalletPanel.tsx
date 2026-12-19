import { RefreshCw } from "./icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { DataTable, type Column } from "./DataTable";
import { Alert, Badge, Metric } from "./ui";
import { formatQuantity, formatSigned, formatUnix, toNumeric } from "../lib/format";
import type { Navigate } from "../routing";
import type { StarsWalletEntryRow, StarsWalletStatusRow } from "../types";

// wave3-money: Stars movements of a bot's or a channel's wallet. Earnings stay
// pending for TELESRV_STARS_EARNINGS_HOLD_DAYS before they can be spent.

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

  async function load(next = false) {
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: "50" });
    if (next && cursor) params.set("before_id", cursor);
    try {
      const result = await api.starsWallet(kind, id, params);
      setStatus(result.status);
      const page = result.entries ?? [];
      setEntries((current) => (next ? [...current, ...page] : page));
      setCursor(result.next_before_id ?? "");
      setHasMore(Boolean(result.has_more));
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    void load(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [kind, id]);

  const now = Date.now() / 1000;
  const columns: Column<StarsWalletEntryRow>[] = [
    { key: "date", label: "Date", firstDir: "desc", sortValue: (row) => toNumeric(row.Date), render: (row) => formatUnix(toNumeric(row.Date)) },
    {
      key: "amount",
      label: "Amount",
      align: "right",
      sortValue: (row) => toNumeric(row.Amount),
      render: (row) => <span className={toNumeric(row.Amount) < 0 ? "negative" : "positive"}>{formatSigned(row.Amount)}</span>
    },
    { key: "reason", label: "Reason", sortValue: (row) => row.Reason, render: (row) => <Badge>{reasonLabel(row.Reason)}</Badge> },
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
          <Metric label="Next release" value={toNumeric(status.NextReleaseAt) > 0 ? formatUnix(toNumeric(status.NextReleaseAt)) : "—"} />
        </div>
      )}
      <div className="toolbar">
        <button className="btn icon-text" type="button" onClick={() => void load(false)} disabled={busy}>
          <RefreshCw size={15} className={busy ? "spin" : ""} /> Refresh
        </button>
      </div>
      <DataTable columns={columns} rows={entries} rowKey={(row) => row.ID} loading={busy && entries.length === 0} empty={"No Stars movements."} />
      <div className="table-footer">
        <span>{entries.length > 0 ? `${entries.length} shown` : ""}</span>
        {hasMore && (
          <button className="btn" type="button" onClick={() => void load(true)} disabled={busy}>
            Load older
          </button>
        )}
      </div>
    </div>
  );
}
