import { Ban as BanIcon } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { APIError, api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { DataTable, FilterChip, type Column } from "../components/DataTable";
import { Loader2 } from "../components/icons";
import { RelativeTime, plural } from "../components/kit";
import { RefreshButton } from "../components/Menu";
import { Modal, ModalHead } from "../components/Modal";
import { Alert, Badge, PageFrame } from "../components/ui";
import { formatDate } from "../lib/format";
import { showToast } from "../lib/toast";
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
// sign-ins. Adding one takes a reason in the form itself (it is stored as the
// ban's reason) and one confirmation; lifting one is a routine edit.
export function IPBansPage() {
  const [all, setAll] = useState(false);
  const [rows, setRows] = useState<EvasionIPBan[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [unavailable, setUnavailable] = useState(false);
  const [network, setNetwork] = useState("");
  const [expires, setExpires] = useState(() => dateInputValue(30));
  const [reason, setReason] = useState("");
  const [confirming, setConfirming] = useState(false);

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
      render: (r) => <RelativeTime value={r.created_at} />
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
        <ActionButton
          label={"Lift"}
          compact
          tier="routine"
          successMessage={`Ban on ${r.network} lifted`}
          path="/api/actions/evasion-ip-ban-lift"
          payload={() => ({ id: r.id })}
          onDone={() => void load()}
        />
      ) : null
    }
  ];

  return (
    <PageFrame
      title={"IP bans"}
      actions={<RefreshButton onClick={() => void load()} busy={busy} />}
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
            <label className="form-field evasion-reason-field">
              <span>{"Reason"}</span>
              <input
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                placeholder={"e.g. sign-up spam from this range"}
                maxLength={1000}
              />
            </label>
          </div>
          <div className="evasion-presets">
            {expiryPresets.map((preset) => (
              <button key={preset.days} type="button" className="btn compact-btn" onClick={() => setExpires(dateInputValue(preset.days))}>{preset.label}</button>
            ))}
            <span className="list-controls-spacer" />
            <button
              className="btn danger icon-text"
              type="button"
              disabled={!networkValid || !expiresValid || !reason.trim()}
              onClick={() => setConfirming(true)}
            >
              <BanIcon width={15} height={15} /> {"Add IP ban"}
            </button>
          </div>
          <p className="evasion-hint">
            {network && !networkValid ? "That does not look like an IP address or CIDR range. " : ""}
            {!expiresValid ? "The expiry must be in the future. " : ""}
            {"A ban refuses sign-ups and sign-ins from that address; sessions already signed in keep working. At most a /16 for IPv4 or a /32 for IPv6. The reason is stored with the ban and in the audit log."}
          </p>
        </section>

        <div className="list-controls">
          <FilterChip label={"Include lifted and expired"} active={all} onToggle={() => setAll((v) => !v)} />
          <span className="list-controls-spacer" />
          <span className="muted-cell">{loaded ? plural(rows.length, "ban") : ""}</span>
        </div>
        {error && <Alert>{error}</Alert>}
        <DataTable
          columns={columns}
          rows={rows}
          rowKey={(r) => r.id}
          defaultSort={{ key: "created", dir: "desc" }}
          loading={busy && !loaded}
          empty={all ? "No IP bans yet." : "No active IP bans. Add one above to refuse sign-ups and sign-ins from an address or range."}
        />
      </div>
      {confirming && (
        <AddBanDialog
          network={network.trim()}
          expiresAt={expiresAt}
          reason={reason.trim()}
          onClose={() => setConfirming(false)}
          onDone={() => {
            setNetwork("");
            setReason("");
            void load();
          }}
        />
      )}
    </PageFrame>
  );
}

function AddBanDialog({
  network,
  expiresAt,
  reason,
  onClose,
  onDone
}: {
  network: string;
  expiresAt: Date;
  reason: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function run() {
    setBusy(true);
    setError("");
    try {
      const result = await api.action("/api/actions/evasion-ip-ban", {
        network,
        expires_at: expiresAt.toISOString(),
        reason,
        confirm: true
      });
      if (result.error) {
        setError(result.message || result.error);
        return;
      }
      showToast(`${network} is banned`);
      onDone();
      onClose();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal label={"Add IP ban"} onClose={onClose} dismissible={!busy} className="command-modal confirm-modal">
      <ModalHead title={"Add IP ban"} onClose={onClose} disabled={busy} />
      <div className="command-body">
        <dl className="result-facts">
          <div>
            <dt>{"IP or range"}</dt>
            <dd className="mono">{network}</dd>
          </div>
          <div>
            <dt>{"Until"}</dt>
            <dd>{formatDate(expiresAt.toISOString())}</dd>
          </div>
          <div>
            <dt>{"Reason"}</dt>
            <dd>{reason}</dd>
          </div>
        </dl>
        <p className="confirm-consequence">
          {"Nobody can sign up or sign in from this address until then. People already signed in from it keep working. You can lift the ban at any time."}
        </p>
        {error && <Alert>{error}</Alert>}
      </div>
      <div className="modal-actions">
        <button className="btn" type="button" onClick={onClose} disabled={busy} data-autofocus>
          {"Cancel"}
        </button>
        <button className="btn danger icon-text" type="button" onClick={() => void run()} disabled={busy}>
          {busy && <Loader2 size={15} className="spin" />}
          {"Add IP ban"}
        </button>
      </div>
    </Modal>
  );
}
