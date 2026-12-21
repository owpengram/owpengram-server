import { ArrowsRotateRight, Magnifier } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { DataTable, type Column } from "../components/DataTable";
import { Check, Star } from "../components/icons";
import { Alert, Badge, Metric, PageFrame } from "../components/ui";
import { Disclosure } from "../components/settingsUi";
import { displayUsername, formatDate, formatQuantity, formatRelative, toNumeric } from "../lib/format";
import { useDebounced } from "../lib/useDebounced";
import { PaymentProvidersTab } from "./PaymentProviders";
import { PaymentsPricingTab } from "./PaymentsPricing";
import { providerLabel } from "./paymentsShared";
import { permissionPremiumManage, useCan } from "../permissions";
import type { Navigate } from "../routing";
import type { CryptoInvoiceRow, CryptoPayTotals } from "../types";

const statusFilters: { value: string; label: string }[] = [
  { value: "", label: "All" },
  { value: "attention", label: "Needs attention" },
  { value: "open", label: "Open" },
  { value: "paid", label: "Paid, not credited" },
  { value: "credited", label: "Credited" },
  { value: "overpaid", label: "Overpaid" },
  { value: "expired", label: "Expired" }
];

function openExtras(row: CryptoInvoiceRow) {
  return (row.Extra ?? []).filter((x) => x.Resolution === "");
}

function statusTone(row: CryptoInvoiceRow): "neutral" | "good" | "danger" | "warn" {
  if (openExtras(row).length > 0) {
    return "warn";
  }
  switch (row.Status) {
    case "credited":
      return "good";
    case "overpaid":
      return row.SurplusResolved ? "good" : "warn";
    case "paid":
    case "underpaid":
      return "warn";
    case "expired":
      return "neutral";
    default:
      return "neutral";
  }
}

function usd(cents: string): string {
  const n = toNumeric(cents);
  return `$${(n / 100).toFixed(2)}`;
}

function shortHash(value: string): string {
  return value.length > 18 ? `${value.slice(0, 10)}…${value.slice(-6)}` : value;
}

// Payments: how buyers pay for Stars. For premium managers, the payment
// providers (each one a card with its own switch and settings,
// PaymentProviders.tsx) and the general pricing (PaymentsPricing.tsx); for
// everyone with Stars access, the transactions (Stars bought in the apps'
// Top Up / Gift Stars screens or in @premiumbot), with manual credit/resolve
// for the ones that could not be settled on their own. Invoices of the
// removed server wallet (Provider "") stay listed as history.
type PaymentsTab = "providers" | "pricing" | "transactions";

export function PaymentsPage({ navigate }: { navigate: Navigate }) {
  const canManage = useCan(permissionPremiumManage);
  const [tab, setTab] = useState<PaymentsTab>("providers");
  const current: PaymentsTab = canManage ? tab : "transactions";
  const tabs: { key: PaymentsTab; label: string }[] = [
    { key: "providers", label: "Providers" },
    { key: "pricing", label: "Pricing" },
    { key: "transactions", label: "Transactions" }
  ];
  return (
    <PageFrame title="Payments">
      {canManage && (
        <div className="tab-bar" role="tablist" aria-label="Payment sections">
          {tabs.map((t) => (
            <button key={t.key} className={`tab-btn ${current === t.key ? "active" : ""}`} type="button" role="tab" aria-selected={current === t.key} onClick={() => setTab(t.key)}>
              {t.label}
            </button>
          ))}
        </div>
      )}
      {current === "providers" && <PaymentProvidersTab />}
      {current === "pricing" && <PaymentsPricingTab />}
      {current === "transactions" && <CryptoInvoicesTab navigate={navigate} />}
    </PageFrame>
  );
}

function CryptoInvoicesTab({ navigate }: { navigate: Navigate }) {
  const [search, setSearch] = useState("");
  const query = useDebounced(search.trim());
  const [status, setStatus] = useState("");
  const [rows, setRows] = useState<CryptoInvoiceRow[]>([]);
  const [totals, setTotals] = useState<CryptoPayTotals | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const [cursor, setCursor] = useState("");
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const canManage = useCan(permissionPremiumManage);

  async function load(next = false) {
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: "50" });
    if (query) params.set("q", query);
    if (status) params.set("status", status);
    if (next && cursor) params.set("before_id", cursor);
    try {
      const result = await api.cryptoInvoices(params);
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
  }, [query, status]);

  const columns: Column<CryptoInvoiceRow>[] = [
    { key: "id", label: "Invoice", className: "mono", sortValue: (row) => toNumeric(row.ID), render: (row) => `#${row.ID}` },
    {
      key: "user",
      label: "Account",
      sortValue: (row) => toNumeric(row.UserID),
      render: (row) =>
        row.UserID === "0" ? (
          <Badge tone="danger">Deleted account</Badge>
        ) : (
          <span className="cell-lines">
            <a
              href={`/stars/${row.UserID}`}
              onClick={(event) => {
                event.preventDefault();
                navigate(`/stars/${row.UserID}`);
              }}
            >
              {row.FirstName || displayUsername(row.Username) || row.UserID}
            </a>
            <span className="cell-sub mono">{row.UserID}</span>
          </span>
        )
    },
    {
      key: "status",
      label: "Status",
      sortValue: (row) => row.Status,
      render: (row) => (
        <span className="cell-lines crypto-status">
          <span className="cell-badges">
            <Badge tone={statusTone(row)}>{row.Status}</Badge>
            {row.Late && <Badge tone="warn">late</Badge>}
            {row.Status === "overpaid" && row.SurplusResolved && <Badge>resolved</Badge>}
          </span>
          {row.Provider && row.ProviderStatus && <span className="cell-sub">{providerLabel(row.Provider)}: {row.ProviderStatus.replace(/_/g, " ")}</span>}
          {(row.Extra ?? []).map((x) => (
            <span key={x.PaymentID} className="cell-sub" title={x.Note || undefined}>
              {x.Resolution === "" && <><Badge tone="warn">paid twice</Badge>{" "}</>}
              {"Extra payment "}
              <span className="mono">{x.PaymentID}</span>
              {`: ${x.ActuallyPaid || x.PayAmount} ${x.PayCurrency.toUpperCase()}${x.Status === "partially_paid" ? " (partial)" : ""}, `}
              {x.Resolution === "credited"
                ? `credited ${formatQuantity(x.StarsCredited)} ★ by ${x.ResolvedBy}`
                : x.Resolution === "resolved"
                  ? `resolved by ${x.ResolvedBy}`
                  : "not credited"}
            </span>
          ))}
        </span>
      )
    },
    {
      key: "package",
      label: "Package",
      align: "right",
      sortValue: (row) => toNumeric(row.Stars),
      render: (row) => (
        <span className="cell-lines align-end">
          <span>{formatQuantity(row.Stars)} ★</span>
          <span className="cell-sub">{usd(row.USDCents)}</span>
        </span>
      )
    },
    {
      key: "amount",
      label: "Amount",
      align: "right",
      sortValue: (row) => Number(row.Amount) || 0,
      render: (row) =>
        row.Provider ? (
          <span className="cell-lines align-end">
            <span className="cell-badges">
              <Badge>{providerLabel(row.Provider)}</Badge>
              {row.ProviderSandbox && <Badge tone="warn">sandbox</Badge>}
            </span>
            <span className="cell-sub">{usd(row.USDCents)}</span>
          </span>
        ) : (
          <span className="cell-lines align-end" title={`Rate ${row.Rate} USD per ${row.Asset}`}>
            <Badge>server wallet (removed)</Badge>
            <span className="cell-sub"><span className="mono">{row.Amount}</span> {row.Asset} · {row.Chain}</span>
          </span>
        )
    },
    {
      key: "received",
      label: "Received",
      align: "right",
      sortValue: (row) => Number(row.Received) || 0,
      render: (row) =>
        row.Provider ? (
          row.ActuallyPaid ? (
            <span className="cell-lines align-end" title={row.OutcomeAmount ? `Payout ${row.OutcomeAmount} ${row.OutcomeCurrency.toUpperCase()}` : undefined}>
              <span><span className="mono">{row.ActuallyPaid}</span> {row.PayCurrency.toUpperCase()}</span>
              {row.OutcomeAmount && <span className="cell-sub">→ {row.OutcomeAmount} {row.OutcomeCurrency.toUpperCase()}</span>}
            </span>
          ) : (
            <span className="muted-cell">—</span>
          )
        ) : (
          <span className="cell-lines align-end">
            <span className="mono">{row.Received}</span>
            {row.Surplus !== "0" && <span className="cell-sub">+{row.Surplus} surplus</span>}
          </span>
        )
    },
    {
      key: "tx",
      label: "Transaction",
      render: (row) =>
        row.Provider ? (
          <span className="cell-lines">
            {row.ProviderPaymentID || row.TxHash ? (
              <span title={`${providerLabel(row.Provider)} payment id`}>Payment <span className="mono">{row.ProviderPaymentID || row.TxHash}</span></span>
            ) : (
              <span className="muted-cell">No payment yet</span>
            )}
            {row.ProviderInvoiceID && <span className="cell-sub">Invoice <span className="mono">{row.ProviderInvoiceID}</span></span>}
          </span>
        ) : row.TxHash ? (
          <span className="cell-lines">
            {row.TxURL ? (
              <a className="mono" href={row.TxURL} target="_blank" rel="noreferrer noopener">
                {shortHash(row.TxHash)}
              </a>
            ) : (
              <span className="mono">{shortHash(row.TxHash)}</span>
            )}
            <span className="cell-sub">{`${formatQuantity(row.TxConfirmations)} / ${row.Confirmations} confirmations`}</span>
          </span>
        ) : row.AddressURL ? (
          <a className="mono muted-cell" href={row.AddressURL} target="_blank" rel="noreferrer noopener" title={row.Address}>
            {shortHash(row.Address)}
          </a>
        ) : (
          <span className="mono muted-cell" title={row.Address}>{shortHash(row.Address)}</span>
        )
    },
    {
      key: "created",
      label: "Created",
      firstDir: "desc",
      sortValue: (row) => new Date(row.CreatedAt).getTime() || 0,
      render: (row) => <span title={`Created ${formatDate(row.CreatedAt)}, expires ${formatDate(row.ExpiresAt)}`}>{formatRelative(row.CreatedAt)}</span>
    },
    {
      key: "credited",
      label: "Credited",
      render: (row) =>
        row.CreditedAt ? (
          <span className="cell-lines" title={[formatDate(row.CreditedAt), row.Note].filter(Boolean).join(" · ")}>
            <span>{row.StarsCredited !== "0" ? `${formatQuantity(row.StarsCredited)} ★` : "Resolved"}</span>
            {row.CreditedBy && <span className="cell-sub">{row.CreditedBy}</span>}
          </span>
        ) : (
          <span className="muted-cell">—</span>
        )
    }
  ];
  if (canManage) {
    columns.push({
      key: "actions",
      label: "",
      render: (row) => {
        const credited = row.Status === "credited" || row.Status === "overpaid";
        return (
          <span className="action-stack">
            {!credited && row.UserID !== "0" && (
              <ActionButton
                compact
                tone="warn"
                label={"Credit"}
                icon={<Star size={14} />}
                path="/api/actions/cryptopay-credit"
                payload={() => ({ invoice_id: Number(row.ID) })}
                onDone={() => void load(false)}
              />
            )}
            {(!credited || (row.Status === "overpaid" && !row.SurplusResolved)) && (
              <ActionButton
                compact
                tone="neutral"
                label={"Resolve"}
                icon={<Check size={14} />}
                path="/api/actions/cryptopay-resolve"
                payload={() => ({ invoice_id: Number(row.ID) })}
                onDone={() => void load(false)}
              />
            )}
            {openExtras(row).map((x) => (
              <span key={x.PaymentID} className="action-stack">
                {row.UserID !== "0" && (
                  <ActionButton
                    compact
                    tone="warn"
                    label={"Credit extra"}
                    icon={<Star size={14} />}
                    path="/api/actions/cryptopay-provider-extra"
                    payload={() => ({ invoice_id: Number(row.ID), payment_id: x.PaymentID, action: "credit" })}
                    onDone={() => void load(false)}
                  />
                )}
                <ActionButton
                  compact
                  tone="neutral"
                  label={"Resolve extra"}
                  icon={<Check size={14} />}
                  path="/api/actions/cryptopay-provider-extra"
                  payload={() => ({ invoice_id: Number(row.ID), payment_id: x.PaymentID, action: "resolve" })}
                  onDone={() => void load(false)}
                />
              </span>
            ))}
          </span>
        );
      }
    });
  }

  return (
    <div className="crypto-page">
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label="Invoices" value={formatQuantity(totals?.Invoices ?? "0")} loading={!loaded} />
        <Metric label="Credited" value={formatQuantity(totals?.Credited ?? "0")} tone="good" loading={!loaded} />
        <Metric label="Stars sold" value={formatQuantity(totals?.StarsCredited ?? "0")} loading={!loaded} />
        <Metric label="Sales, USD" value={usd(totals?.USDCredited ?? "0")} loading={!loaded} />
        <Metric
          label="Needs attention"
          value={formatQuantity(totals?.NeedsAttention ?? "0")}
          tone={toNumeric(totals?.NeedsAttention ?? "0") > 0 ? "warn" : "neutral"}
          loading={!loaded}
        />
      </div>
      <div className="list-controls">
        <label className="searchbox">
          <Magnifier />
          <input
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder="Invoice, user ID or payment id"
            title="Search by invoice number, user ID, the provider's payment or invoice id, or an old server-wallet address or transaction hash"
            aria-label="Search payments"
          />
        </label>
        <select value={status} onChange={(event) => setStatus(event.target.value)} aria-label="Status filter">
          {statusFilters.map((f) => (
            <option key={f.value} value={f.value}>
              {f.label}
            </option>
          ))}
        </select>
        <button className="icon-btn" type="button" aria-label="Refresh" title="Refresh" onClick={() => void load(false)} disabled={busy}>
          <ArrowsRotateRight className={busy ? "spin" : undefined} />
        </button>
      </div>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.ID}
        loading={busy && !loaded}
        empty={query || status ? "No invoices match the search." : "No payments yet. Enable a payment provider on the Providers tab to start."}
      />
      <div className="table-footer">
        <span>{rows.length > 0 ? `${rows.length} shown` : ""}</span>
        {hasMore && (
          <button className="btn" type="button" onClick={() => void load(true)} disabled={busy}>
            Load more
          </button>
        )}
      </div>
      <section className="section-block settings-panel">
        <Disclosure title="How invoices are settled" hint="What Credit, Resolve and the extra-payment actions do">
          <ul className="crypto-steps">
            <li>Invoices are paid on the provider's page; partial payments and repeated deposits wait for your decision. Invoices marked “server wallet (removed)” are history from the server's former own wallet: nothing watches their addresses any more.</li>
            <li><strong>Credit</strong> settles an invoice that was not credited on its own (partially paid, expired, paid elsewhere) by crediting its Stars once.</li>
            <li><strong>Resolve</strong> marks an invoice handled without Stars, e.g. an overpayment you refunded by hand.</li>
            <li>A second provider payment for an invoice already credited (the buyer paid twice) is never credited automatically. <strong>Credit extra</strong> adds the Stars once more for that payment; <strong>Resolve extra</strong> marks it handled, e.g. refunded.</li>
          </ul>
        </Disclosure>
      </section>
    </div>
  );
}
