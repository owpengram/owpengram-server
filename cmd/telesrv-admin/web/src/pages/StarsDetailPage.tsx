import { ArrowLeft, RefreshCw, User } from "../components/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { DataTable, type Column } from "../components/DataTable";
import { Alert, Badge, LoadingSurface, Metric, PageFrame } from "../components/ui";
import { displayContact, displayUsername, formatDate, formatQuantity, formatSigned, formatUnix, toNumeric } from "../lib/format";
import type { Navigate } from "../routing";
import type { StarsAccountRow, StarsLedgerEntryRow } from "../types";

const reasonLabels: Record<string, string> = {
  grant: "Starting grant",
  monthly_claim: "Monthly claim",
  adjust: "Admin",
  gift: "Gift",
  topup: "Top-up",
  refund: "Refund"
};

function reasonLabel(reason: string): string {
  return reasonLabels[reason] ?? reason.replace(/_/g, " ");
}

// One account's signed Stars history, newest first. Credits are positive,
// debits negative; "Admin" rows are grants and debits from this console.
export function StarsDetailPage({ userID, navigate }: { userID: string; navigate: Navigate }) {
  const [account, setAccount] = useState<StarsAccountRow | null>(null);
  const [entries, setEntries] = useState<StarsLedgerEntryRow[]>([]);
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
      const result = await api.starsLedger(userID, params);
      setAccount(result.account);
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
  }, [userID]);

  if (error && !account) {
    return (
      <PageFrame title={`Stars: ${userID}`}>
        <Alert>{error}</Alert>
      </PageFrame>
    );
  }
  if (!account) {
    return <LoadingSurface label={busy ? "Loading Stars history..." : "Waiting for data"} />;
  }

  const name = [account.FirstName, account.LastName].filter(Boolean).join(" ") || displayUsername(account.Username) || account.UserID;
  const columns: Column<StarsLedgerEntryRow>[] = [
    {
      key: "date",
      label: "Date",
      firstDir: "desc",
      sortValue: (row) => toNumeric(row.Date),
      render: (row) => formatUnix(toNumeric(row.Date))
    },
    {
      key: "amount",
      label: "Amount",
      align: "right",
      sortValue: (row) => toNumeric(row.Amount),
      render: (row) => <span className={toNumeric(row.Amount) < 0 ? "negative" : "positive"}>{formatSigned(row.Amount)}</span>
    },
    { key: "reason", label: "Reason", sortValue: (row) => row.Reason, render: (row) => <Badge tone={row.Reason === "adjust" ? "warn" : "neutral"}>{reasonLabel(row.Reason)}</Badge> },
    {
      key: "title",
      label: "Details",
      render: (row) => (
        <span>
          <span>{row.Title || "—"}</span>
          {row.Description && <span className="cell-sub"> {row.Description}</span>}
        </span>
      )
    },
    {
      key: "peer",
      label: "Counterparty",
      className: "mono muted-cell",
      render: (row) => (row.PeerType && toNumeric(row.PeerID) !== 0 ? `${row.PeerType} ${row.PeerID}` : "")
    }
  ];

  return (
    <PageFrame
      title={`Stars: ${name}`}
      actions={
        <>
          <button className="btn icon-text" type="button" onClick={() => navigate("/stars")}>
            <ArrowLeft size={15} /> Back to list
          </button>
          <button className="btn icon-text" type="button" onClick={() => navigate(`/accounts/${account.UserID}?tab=manage`)}>
            <User size={15} /> Account
          </button>
          <button className="btn icon-text" type="button" onClick={() => void load(false)} disabled={busy}>
            <RefreshCw size={15} className={busy ? "spin" : ""} /> Refresh
          </button>
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label="Balance" value={formatQuantity(account.Balance)} tone="good" />
        <Metric label="Ledger entries" value={formatQuantity(account.TxnCount)} />
        <Metric label="Starting grant" value={account.Granted ? "Paid" : "Not yet"} />
        <Metric label={account.SignupEmail ? "Email" : "Phone"} value={displayContact(account) || "—"} />
        <Metric label="Updated" value={formatDate(account.UpdatedAt) || "—"} />
      </div>
      {account.Deleted && <Alert>{"This account is deleted; its Stars stay on the ledger."}</Alert>}
      <DataTable columns={columns} rows={entries} rowKey={(row) => row.ID} loading={busy && entries.length === 0} empty={"No Stars movements."} />
      <div className="table-footer">
        <span>{entries.length > 0 ? `${entries.length} shown` : ""}</span>
        {hasMore && (
          <button className="btn" type="button" onClick={() => void load(true)} disabled={busy}>
            Load older
          </button>
        )}
      </div>
    </PageFrame>
  );
}
