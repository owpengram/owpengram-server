import { ArrowsRotateRight, Magnifier } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { DataTable, type Column } from "../components/DataTable";
import { Star } from "../components/icons";
import { Alert, Badge, Metric, PageFrame, SectionHead } from "../components/ui";
import { displayContact, displayUsername, formatDate, formatQuantity, formatRelative, toInt, toNumeric } from "../lib/format";
import { useDebounced } from "../lib/useDebounced";
import { permissionPremiumManage, useAccountIdentity, useCan } from "../permissions";
import type { Navigate } from "../routing";
import type { StarsAccountRow, StarsTotals } from "../types";

// Stars ledger audit: the accounts holding the most Stars. A search also finds
// accounts whose balance was spent down to zero.
export function StarsPage({ navigate }: { navigate: Navigate }) {
  const [search, setSearch] = useState("");
  const query = useDebounced(search.trim());
  const [rows, setRows] = useState<StarsAccountRow[]>([]);
  const [totals, setTotals] = useState<StarsTotals | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const [cursor, setCursor] = useState("");
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [allAmount, setAllAmount] = useState("100");
  const canGrant = useCan(permissionPremiumManage);

  async function load(next = false) {
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: "50" });
    if (query) params.set("q", query);
    if (next && cursor) params.set("before_id", cursor);
    try {
      const result = await api.starsTop(params);
      const page = result.rows ?? [];
      setRows((current) => (next ? [...current, ...page] : page));
      if (result.totals) setTotals(result.totals);
      setCursor(result.next_before_id ?? "");
      setHasMore(Boolean(result.has_more));
      setLoaded(true);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    void load(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query]);

  const emailServer = useAccountIdentity() === "email";
  const contactLabel = emailServer ? "Email" : "Phone";
  const columns: Column<StarsAccountRow>[] = [
    {
      key: "user",
      label: "Account",
      sortValue: (row) => displayUsername(row.Username) || row.FirstName,
      render: (row) => (
        <span>
          <span>{[row.FirstName, row.LastName].filter(Boolean).join(" ") || displayUsername(row.Username) || (row.Deleted ? "Deleted account" : "—")}</span>
          {row.Username && row.FirstName && <span className="cell-sub"> {displayUsername(row.Username)}</span>}
          {row.Deleted && <> <Badge tone="danger">Deleted</Badge></>}
        </span>
      )
    },
    { key: "id", label: "ID", className: "mono muted-cell", sortValue: (row) => Number(row.UserID), render: (row) => row.UserID },
    { key: "phone", label: contactLabel, className: "muted-cell", sortValue: (row) => displayContact(row), render: (row) => displayContact(row) },
    { key: "balance", label: "Balance", align: "right", firstDir: "desc", sortValue: (row) => toNumeric(row.Balance), render: (row) => formatQuantity(row.Balance) },
    { key: "txns", label: "Entries", align: "right", firstDir: "desc", sortValue: (row) => toNumeric(row.TxnCount), render: (row) => formatQuantity(row.TxnCount) },
    {
      key: "granted",
      label: "Starting grant",
      sortValue: (row) => (row.Granted ? 1 : 0),
      render: (row) => (row.Granted ? "Paid" : <span className="muted-cell">Not yet</span>)
    },
    {
      key: "updated",
      label: "Updated",
      firstDir: "desc",
      sortValue: (row) => new Date(row.UpdatedAt).getTime() || 0,
      render: (row) => <span title={formatDate(row.UpdatedAt)}>{formatRelative(row.UpdatedAt)}</span>
    }
  ];

  return (
    <PageFrame
      title="Stars"
      actions={
        <button className="icon-btn" type="button" aria-label="Refresh" title="Refresh" onClick={() => void load(false)} disabled={busy}>
          <ArrowsRotateRight className={busy ? "spin" : undefined} />
        </button>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label="Accounts holding Stars" value={formatQuantity(totals?.Accounts ?? "0")} loading={!loaded} />
        <Metric label="Stars in circulation" value={formatQuantity(totals?.TotalBalance ?? "0")} tone="good" loading={!loaded} />
        <Metric label="Credited by admins" value={formatQuantity(totals?.AdminCredited ?? "0")} loading={!loaded} />
        <Metric label="Debited by admins" value={formatQuantity(totals?.AdminDebited ?? "0")} tone="warn" loading={!loaded} />
      </div>
      {canGrant && (
        <section className="section-block">
          <SectionHead
            title={"Grant to everyone"}
            text={"Credits every real account (no bots, deleted or system accounts) in one transaction. Run the dry-run first to see how many accounts it reaches."}
          />
          <div className="card-body">
            <div className="attr-block">
              <label className="duration-field">
                <span>{"Stars per account"}</span>
                <input
                  aria-label={"Stars per account"}
                  value={allAmount}
                  onChange={(event) => setAllAmount(event.target.value)}
                  type="number"
                  min="1"
                  max="1000000000"
                />
              </label>
              <div className="action-stack">
                <ActionButton
                  label={"Grant to everyone"}
                  icon={<Star size={15} />}
                  tone="warn"
                  disabled={toInt(allAmount) <= 0}
                  path="/api/actions/grant-stars-all"
                  payload={() => ({ amount: toInt(allAmount) })}
                  onDone={() => void load(false)}
                />
              </div>
            </div>
          </div>
        </section>
      )}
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
        loading={busy && !loaded}
        empty={query ? "No accounts match." : "Nobody holds Stars yet."}
      />
      <div className="table-footer">
        <span>{rows.length > 0 ? `${rows.length} shown` : ""}</span>
        {hasMore && (
          <button className="btn" type="button" onClick={() => void load(true)} disabled={busy}>
            Load more
          </button>
        )}
      </div>
    </PageFrame>
  );
}
