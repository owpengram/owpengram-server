import { ArrowLeft, User } from "../components/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { DataTable, type Column } from "../components/DataTable";
import { RefreshButton } from "../components/Menu";
import { Pager } from "../components/Pager";
import { Alert, Badge, LoadingSurface, Metric, PageFrame } from "../components/ui";
import { displayContact, displayUsername, formatDate, formatQuantity, formatSigned, formatUnix, toNumeric } from "../lib/format";
import type { Navigate } from "../routing";
import type { StarsAccountRow, StarsLedgerEntryRow } from "../types";

const LEDGER_PAGE = 50;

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
      const result = await api.starsLedger(userID, params);
      setAccount(result.account);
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
  }, [userID]);

  if (error && !account) {
    return (
      <PageFrame title={`Stars: account ${userID}`}>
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
     
     
      render: (row) => formatUnix(toNumeric(row.Date))
    },
    {
      key: "amount",
      label: "Amount",
      align: "right",
     
      render: (row) => <span className={toNumeric(row.Amount) < 0 ? "negative" : "positive"}>{formatSigned(row.Amount)}</span>
    },
    { key: "reason", label: "Reason", render: (row) => <Badge tone={row.Reason === "adjust" ? "warn" : "neutral"}>{reasonLabel(row.Reason)}</Badge> },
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
          <RefreshButton onClick={() => void load()} busy={busy} />
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label="Balance" value={formatQuantity(account.Balance)} tone="good" />
        <Metric label="Ledger entries" value={formatQuantity(account.TxnCount)} />
      </div>
      <p className="metric-row-note">
        {[
          account.Granted ? "Starting grant paid" : "Starting grant not paid yet",
          displayContact(account) ? `${account.SignupEmail ? "Email" : "Phone"} ${displayContact(account)}` : "",
          account.UpdatedAt ? `Balance updated ${formatDate(account.UpdatedAt)}` : ""
        ]
          .filter(Boolean)
          .join(" · ")}
      </p>
      {account.Deleted && <Alert>{"This account is deleted; its Stars stay on the ledger."}</Alert>}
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
    </PageFrame>
  );
}
