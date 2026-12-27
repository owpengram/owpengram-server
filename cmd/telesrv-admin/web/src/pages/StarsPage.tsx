import { Magnifier } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { DataTable, type Column } from "../components/DataTable";
import { Star } from "../components/icons";
import { RefreshButton } from "../components/Menu";
import { Pager } from "../components/Pager";
import { Alert, Badge, Metric, PageFrame } from "../components/ui";
import { displayContact, displayUsername, formatDate, formatQuantity, formatRelative, toInt } from "../lib/format";
import { useDebounced } from "../lib/useDebounced";
import { permissionPremiumManage, useAccountIdentity, useCan } from "../permissions";
import type { Navigate } from "../routing";
import type { StarsAccountRow, StarsTotals } from "../types";
import { grantAllTotal } from "./economyMath";

const PAGE = 50;

// Stars ledger audit: the accounts holding the most Stars. A search also finds
// accounts whose balance was spent down to zero.
export function StarsPage({ navigate }: { navigate: Navigate }) {
  const [search, setSearch] = useState("");
  const query = useDebounced(search.trim());
  const [rows, setRows] = useState<StarsAccountRow[]>([]);
  const [totals, setTotals] = useState<StarsTotals | null>(null);
  const [hasMore, setHasMore] = useState(false);
  // Keyset paging: nextCursor reaches the page after this one; history holds
  // the cursor of every page before it, so Previous can step back.
  const [nextCursor, setNextCursor] = useState("");
  const [cursor, setCursor] = useState("");
  const [history, setHistory] = useState<string[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  // Empty on purpose: a bulk grant's size is always the operator's own number.
  const [allAmount, setAllAmount] = useState("");
  const [reach, setReach] = useState<number | null>(null);
  const [reachError, setReachError] = useState("");
  const canGrant = useCan(permissionPremiumManage);

  async function fetchPage(at: string): Promise<boolean> {
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(PAGE) });
    if (query) params.set("q", query);
    if (at) params.set("before_id", at);
    try {
      const result = await api.starsTop(params);
      setRows(result.rows ?? []);
      if (result.totals) setTotals(result.totals);
      setNextCursor(result.next_before_id ?? "");
      setHasMore(Boolean(result.has_more));
      setLoaded(true);
      return true;
    } catch (err) {
      setError(errorMessage(err));
      return false;
    } finally {
      setBusy(false);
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

  async function loadReach() {
    setReachError("");
    try {
      setReach((await api.starsGrantAllReach()).accounts);
    } catch (err) {
      setReachError(errorMessage(err));
    }
  }

  useEffect(() => {
    void loadFresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query]);

  const perAccount = toInt(allAmount);
  const total = grantAllTotal(reach ?? 0, perAccount);

  const emailServer = useAccountIdentity() === "email";
  const contactLabel = emailServer ? "Email" : "Phone";
  const columns: Column<StarsAccountRow>[] = [
    {
      key: "user",
      label: "Account",
      render: (row) => (
        <span>
          <span>{[row.FirstName, row.LastName].filter(Boolean).join(" ") || displayUsername(row.Username) || (row.Deleted ? "Deleted account" : "—")}</span>
          {row.Username && row.FirstName && <span className="cell-sub"> {displayUsername(row.Username)}</span>}
          {row.Deleted && <> <Badge tone="danger">Deleted</Badge></>}
        </span>
      )
    },
    { key: "id", label: "ID", className: "mono muted-cell", render: (row) => row.UserID },
    { key: "phone", label: contactLabel, className: "muted-cell", render: (row) => displayContact(row) },
    { key: "balance", label: "Balance", align: "right", render: (row) => formatQuantity(row.Balance) },
    { key: "txns", label: "Entries", align: "right", render: (row) => formatQuantity(row.TxnCount) },
    {
      key: "granted",
      label: "Starting grant",
      render: (row) => (row.Granted ? "Paid" : <span className="muted-cell">Not yet</span>)
    },
    {
      key: "updated",
      label: "Updated",
      render: (row) => <span title={formatDate(row.UpdatedAt)}>{formatRelative(row.UpdatedAt)}</span>
    }
  ];

  return (
    <PageFrame title="Stars" actions={<RefreshButton onClick={() => void loadFresh()} busy={busy} />}>
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label="Accounts holding Stars" value={formatQuantity(totals?.Accounts ?? "0")} loading={!loaded} />
        <Metric label="Stars in circulation" value={formatQuantity(totals?.TotalBalance ?? "0")} tone="good" loading={!loaded} />
        <Metric label="Credited by admins" value={formatQuantity(totals?.AdminCredited ?? "0")} loading={!loaded} />
        <Metric label="Debited by admins" value={formatQuantity(totals?.AdminDebited ?? "0")} tone="warn" loading={!loaded} />
      </div>
      <div className="list-controls">
        <label className="searchbox">
          <Magnifier />
          <input value={search} onChange={(event) => setSearch(event.target.value)} placeholder={emailServer ? "Search by name, username, email or ID" : "Search by name, username, phone or ID"} aria-label="Search Stars accounts" />
        </label>
      </div>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.UserID}
        onRowClick={(row) => navigate(`/stars/${row.UserID}`)}
        rowHref={(row) => `/stars/${row.UserID}`}
        navigate={navigate}
        sortable={false}
        loading={busy && !loaded}
        empty={query ? "No accounts match." : "Nobody holds Stars yet."}
      />
      <Pager
        start={history.length * PAGE}
        count={rows.length}
        note={query ? undefined : "Largest balance first"}
        hasPrev={history.length > 0}
        hasNext={hasMore}
        onPrev={() => void loadPrev()}
        onNext={() => void loadNext()}
        busy={busy}
      />
      {canGrant && (
        <details
          className="dev-details bulk-actions"
          onToggle={(event) => {
            if ((event.currentTarget as HTMLDetailsElement).open && reach === null) void loadReach();
          }}
        >
          <summary>{"Bulk actions"}</summary>
          <div className="dev-details-body">
            <div className="bulk-action">
              <h3>{"Grant to everyone"}</h3>
              <p className="bulk-action-text">
                {"Credits the same number of Stars to every real account (no bots, deleted or system accounts) in one transaction."}
              </p>
              <div className="bulk-action-row">
                <label className="duration-field">
                  <span>{"Stars per account"}</span>
                  <input
                    aria-label={"Stars per account"}
                    value={allAmount}
                    onChange={(event) => setAllAmount(event.target.value)}
                    type="number"
                    min="1"
                    max="1000000000"
                    placeholder={"e.g. 50"}
                  />
                </label>
                <ActionButton
                  label={"Grant to everyone"}
                  icon={<Star size={15} />}
                  tier="mass"
                  disabled={perAccount <= 0 || !reach}
                  path="/api/actions/grant-stars-all"
                  payload={() => ({ amount: perAccount })}
                  target={{ name: `${(reach ?? 0).toLocaleString("en-US")} accounts`, detail: "Every real account on this server" }}
                  consequence={`Each account gets ${perAccount.toLocaleString("en-US")} Stars: ${(reach ?? 0).toLocaleString("en-US")} × ${perAccount.toLocaleString("en-US")} = ${total.toLocaleString("en-US")} Stars in total. They cannot be taken back in one step.`}
                  confirmText={total.toLocaleString("en-US")}
                  confirmHint={"the total Stars"}
                  confirmLabel={`Grant ${total.toLocaleString("en-US")} Stars`}
                  onDone={() => void loadFresh()}
                />
              </div>
              <p className="bulk-action-reach" aria-live="polite">
                {reachError
                  ? `Could not count the accounts: ${reachError}`
                  : reach === null
                    ? "Counting accounts…"
                    : perAccount > 0
                      ? `Reaches ${reach.toLocaleString("en-US")} accounts: ${total.toLocaleString("en-US")} Stars in total.`
                      : `Reaches ${reach.toLocaleString("en-US")} accounts.`}
              </p>
            </div>
          </div>
        </details>
      )}
    </PageFrame>
  );
}
