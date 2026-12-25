import { ArrowsRotateRight, Ban as BanIcon } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { APIError, api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { DataTable, FilterChip, type Column } from "../components/DataTable";
import { Alert, Badge, PageFrame } from "../components/ui";
import { formatDate, formatRelative } from "../lib/format";
import type { EvasionIPBan } from "../types";

const expiryPresets = [
  { days: 1, label: "1 day" },
  { days: 7, label: "7 days" },
  { days: 30, label: "30 days" },
  { days: 90, label: "90 days" },
  { days: 365, label: "1 year" }
];

function dateInputValue(daysAhead: number): string {
  const d = new Date(Date.now() + daysAhead * 86400_000);
  const local = new Date(d.getTime() - d.getTimezoneOffset() * 60_000);
  return local.toISOString().slice(0, 16);
}

// A loose shape check so an obvious typo is caught before the dry run; the
// server does the real parsing (and refuses networks that are too wide).
function looksLikeNetwork(value: string): boolean {
  const v = value.trim();
  if (!v) return false;
  return /^[0-9.]+(\/\d{1,2})?$/.test(v) || /^[0-9a-fA-F:]+(\/\d{1,3})?$/.test(v);
}

// IPBansPage lists the manual IP / subnet bans that refuse sign-ups and
// sign-ins, and adds or lifts them through the reason + dry-run + confirm flow.
export function IPBansPage() {
  const [all, setAll] = useState(false);
  const [rows, setRows] = useState<EvasionIPBan[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [unavailable, setUnavailable] = useState(false);
  const [network, setNetwork] = useState("");
  const [expires, setExpires] = useState(() => dateInputValue(30));

  async function load() {
    setBusy(true);
    setError("");
    try {
      setRows((await api.evasionIPBans(all)).bans ?? []);
      setLoaded(true);
      setUnavailable(false);
    } catch (err) {
      if (err instanceof APIError && err.status === 503) setUnavailable(true);
      else setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [all]);

  const expiresAt = new Date(expires);
  const expiresValid = !Number.isNaN(expiresAt.getTime()) && expiresAt.getTime() > Date.now();
  const networkValid = looksLikeNetwork(network);

  const columns: Column<EvasionIPBan>[] = [
    { key: "network", label: "IP / network", className: "mono", sortValue: (r) => r.network, render: (r) => r.network },
    { key: "reason", label: "Reason", sortValue: (r) => r.reason, render: (r) => r.reason || <span className="muted-cell">—</span> },
    { key: "actor", label: "Added by", sortValue: (r) => r.actor, render: (r) => r.actor || <span className="muted-cell">—</span> },
    {
      key: "created",
      label: "Added",
      firstDir: "desc",
      sortValue: (r) => new Date(r.created_at).getTime() || 0,
      render: (r) => <span title={formatDate(r.created_at)}>{formatRelative(r.created_at)}</span>
    },
    {
      key: "expires",
      label: "Expires",
      sortValue: (r) => new Date(r.expires_at).getTime() || 0,
      render: (r) => formatDate(r.expires_at) || <span className="muted-cell">—</span>
    },
    {
      key: "state",
      label: "State",
      sortValue: (r) => (r.active ? 0 : 1),
      render: (r) => r.active
        ? <Badge tone="danger">{"Active"}</Badge>
        : r.lifted_at
          ? <span title={formatDate(r.lifted_at)}><Badge tone="good">{"Lifted"}</Badge>{r.lifted_by && <span className="cell-sub">{` by ${r.lifted_by}`}</span>}</span>
          : <Badge>{"Expired"}</Badge>
    },
    {
      key: "actions",
      label: "",
      render: (r) => r.active ? (
        <ActionButton label={"Lift"} compact tone="warn" path="/api/actions/evasion-ip-ban-lift" payload={() => ({ id: r.id })} onDone={() => void load()} />
      ) : null
    }
  ];

  return (
    <PageFrame
      title={"IP bans"}
      actions={
        <button className="icon-btn" type="button" aria-label={"Refresh"} title={"Refresh"} onClick={() => void load()} disabled={busy}>
          <ArrowsRotateRight className={busy ? "spin" : undefined} />
        </button>
      }
    >
      {unavailable && <Alert>{"The server has no IP ban API yet (no /v1/evasion). Update owpengram-server."}</Alert>}
      <div className="stacked-sections">
        <section className="section-block evasion-ipban-form">
          <div className="evasion-form-grid">
            <label className="form-field">
              <span>{"IP or CIDR"}</span>
              <input value={network} onChange={(e) => setNetwork(e.target.value)} placeholder={"203.0.113.7 or 203.0.113.0/24"} spellCheck={false} />
            </label>
            <label className="form-field">
              <span>{"Expires"}</span>
              <input type="datetime-local" value={expires} onChange={(e) => setExpires(e.target.value)} />
            </label>
          </div>
          <div className="evasion-presets">
            {expiryPresets.map((preset) => (
              <button key={preset.days} type="button" className="btn compact-btn" onClick={() => setExpires(dateInputValue(preset.days))}>{preset.label}</button>
            ))}
            <span className="list-controls-spacer" />
            <ActionButton
              label={"Add IP ban"}
              icon={<BanIcon width={15} height={15} />}
              tone="danger"
              disabled={!networkValid || !expiresValid}
              path="/api/actions/evasion-ip-ban"
              payload={() => ({ network: network.trim(), expires_at: expiresValid ? expiresAt.toISOString() : "" })}
              onDone={() => {
                setNetwork("");
                void load();
              }}
            />
          </div>
          <p className="evasion-hint">
            {network && !networkValid ? "That does not look like an IP address or CIDR range. " : ""}
            {!expiresValid ? "The expiry must be in the future. " : ""}
            {"A ban refuses sign-ups and sign-ins from that address; sessions already signed in keep working. At most a /16 for IPv4 or a /32 for IPv6. The operation reason is stored as the ban reason."}
          </p>
        </section>

        <div className="list-controls">
          <FilterChip label={"Include lifted and expired"} active={all} onToggle={() => setAll((v) => !v)} />
          <span className="list-controls-spacer" />
          <span className="muted-cell">{loaded ? `${rows.length} bans` : ""}</span>
        </div>
        {error && <Alert>{error}</Alert>}
        <DataTable
          columns={columns}
          rows={rows}
          rowKey={(r) => r.id}
          defaultSort={{ key: "created", dir: "desc" }}
          loading={busy && !loaded}
          empty={"No IP bans."}
        />
      </div>
    </PageFrame>
  );
}
