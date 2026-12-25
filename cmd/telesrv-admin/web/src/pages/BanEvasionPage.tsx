import { ArrowsRotateRight, Ban as BanIcon, Flag, Globe, ShieldExclamation } from "@gravity-ui/icons";
import { useEffect, useState, type ReactNode } from "react";
import { APIError, api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { DataTable, FilterChip, type Column } from "../components/DataTable";
import { LinkActionBadge, LinkReviewButtons, PeerCell, ReasonChips, ReviewBadge, ScoreBadge, SettingsStrip } from "../components/evasion";
import { Alert, Badge, PageFrame } from "../components/ui";
import { formatDate, formatRelative } from "../lib/format";
import type { Navigate } from "../routing";
import type { EvasionIPBan, EvasionLink, EvasionRestrictionView, EvasionSettings } from "../types";

type Tab = "flags" | "restricted" | "ipbans";
const TABS: Tab[] = ["flags", "restricted", "ipbans"];

function tabFrom(value: string | null | undefined): Tab {
  return TABS.includes(value as Tab) ? (value as Tab) : "flags";
}

// BanEvasionPage is the moderator's view of the linking engine: accounts it
// tied together (Flags), accounts it put in restricted mode, and the manual
// IP / subnet bans that block new sign-ups.
export function BanEvasionPage({ navigate, initialTab }: { navigate: Navigate; initialTab?: string | null }) {
  const [tab, setTabState] = useState<Tab>(() => tabFrom(initialTab));
  const [settings, setSettings] = useState<EvasionSettings | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const [refreshKey, setRefreshKey] = useState(0);

  useEffect(() => {
    api.evasionSettings()
      .then(setSettings)
      .catch((err) => {
        if (err instanceof APIError && err.status === 503) setUnavailable(true);
      });
  }, [refreshKey]);

  function setTab(next: Tab) {
    setTabState(next);
    const url = new URL(window.location.href);
    if (next === "flags") url.searchParams.delete("tab");
    else url.searchParams.set("tab", next);
    window.history.replaceState(window.history.state, "", url.pathname + url.search);
  }

  const tabs: Array<{ key: Tab; label: string; icon: ReactNode }> = [
    { key: "flags", label: "Flags", icon: <Flag /> },
    { key: "restricted", label: "Restricted", icon: <ShieldExclamation /> },
    { key: "ipbans", label: "IP bans", icon: <Globe /> }
  ];

  return (
    <PageFrame
      title={"Ban evasion"}
      actions={
        <button className="icon-btn" type="button" aria-label={"Refresh"} title={"Refresh"} onClick={() => setRefreshKey((k) => k + 1)}>
          <ArrowsRotateRight />
        </button>
      }
    >
      {unavailable && <Alert>{"The server does not run ban-evasion protection yet (no /v1/evasion API). Update owpengram-server."}</Alert>}
      {settings && <SettingsView settings={settings} />}

      <nav className="profile-tabs" aria-label={"Ban evasion sections"}>
        {tabs.map((item) => (
          <button key={item.key} type="button" className={tab === item.key ? "active" : ""} aria-pressed={tab === item.key} onClick={() => setTab(item.key)}>
            {item.icon}
            {item.label}
          </button>
        ))}
      </nav>

      {tab === "flags" && <FlagsTab navigate={navigate} refreshKey={refreshKey} />}
      {tab === "restricted" && <RestrictedTab navigate={navigate} refreshKey={refreshKey} />}
      {tab === "ipbans" && <IPBansTab refreshKey={refreshKey} />}
    </PageFrame>
  );
}

function SettingsView({ settings }: { settings: EvasionSettings }) {
  const off = (value: number) => (value > 0 ? String(value) : "off");
  const items: Array<[string, string]> = [
    ["Login history", settings.history_enabled ? `on, ${settings.retention_days > 0 ? `${settings.retention_days} days` : "no expiry"}` : "off"],
    ["Linking", settings.linking_enabled ? "on" : "off"],
    ["Flag at", off(settings.flag_score)],
    ["Restrict at", off(settings.restrict_score)],
    ["Auto-freeze at", off(settings.freeze_score)],
    ["Shared IP ignored above", settings.shared_ip_max_accounts > 0 ? `${settings.shared_ip_max_accounts} accounts` : "off"],
    ["Sign-ups per IP / day", off(settings.signup_limit_per_ip)],
    ["Sign-ups per subnet / day", off(settings.signup_limit_per_subnet)],
    ["Member adds per day", off(settings.member_add_limit_per_day)]
  ];
  const ignored = settings.ignore_networks ?? [];
  return (
    <SettingsStrip>
      {items.map(([label, value]) => (
        <span key={label} className="evasion-setting">
          <span>{label}</span>
          <strong>{value}</strong>
        </span>
      ))}
      {ignored.length > 0 && (
        <span className="evasion-setting" title={ignored.join(", ")}>
          <span>{"Ignored networks"}</span>
          <strong>{ignored.length}</strong>
        </span>
      )}
      <span className="evasion-settings-note">{"Read-only here; set in Server settings (.env)."}</span>
    </SettingsStrip>
  );
}

const linkStatuses = [
  { value: "open", label: "Open" },
  { value: "confirmed", label: "Confirmed" },
  { value: "dismissed", label: "Dismissed" },
  { value: "all", label: "All" }
];

function FlagsTab({ navigate, refreshKey }: { navigate: Navigate; refreshKey: number }) {
  const [status, setStatus] = useState("open");
  const [rows, setRows] = useState<EvasionLink[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function load() {
    setBusy(true);
    setError("");
    try {
      const params = new URLSearchParams({ status, limit: "500" });
      setRows((await api.evasionLinks(params)).links ?? []);
      setLoaded(true);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [status, refreshKey]);

  const columns: Column<EvasionLink>[] = [
    { key: "user", label: "Account", sortValue: (r) => r.user.name, render: (r) => <PeerCell peer={r.user} navigate={navigate} /> },
    { key: "linked", label: "Linked to", sortValue: (r) => r.linked.name, render: (r) => <PeerCell peer={r.linked} navigate={navigate} /> },
    { key: "score", label: "Score", firstDir: "desc", sortValue: (r) => r.score, render: (r) => <ScoreBadge score={r.score} /> },
    { key: "reasons", label: "Why", render: (r) => <ReasonChips reasons={r.reasons} /> },
    {
      key: "status",
      label: "Status",
      sortValue: (r) => r.review || "open",
      render: (r) => (
        <span className="evasion-status">
          <ReviewBadge review={r.review} />
          <LinkActionBadge action={r.action} />
          {r.reviewed_by && <span className="cell-sub">{`by ${r.reviewed_by}`}</span>}
        </span>
      )
    },
    {
      key: "seen",
      label: "Last seen",
      firstDir: "desc",
      sortValue: (r) => new Date(r.last_seen_at).getTime() || 0,
      render: (r) => <span title={formatDate(r.last_seen_at)}>{formatRelative(r.last_seen_at)}</span>
    },
    { key: "actions", label: "", render: (r) => <LinkReviewButtons link={r} onDone={() => void load()} /> }
  ];

  return (
    <div className="stacked-sections">
      <div className="list-controls">
        {linkStatuses.map((item) => (
          <FilterChip key={item.value} label={item.label} active={status === item.value} onToggle={() => setStatus(item.value)} />
        ))}
        <span className="list-controls-spacer" />
        <span className="muted-cell">{loaded ? `${rows.length} links` : ""}</span>
      </div>
      {error && <Alert>{error}</Alert>}
      <p className="about-text">
        {"Pairs of accounts the linking engine tied together. Confirm records that a pair is the same person; Dismiss marks a false match, which then never triggers an automatic restriction or freeze and no longer groups their reports. Click a name to open the account and freeze the network from there."}
      </p>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(r) => `${r.user_id}-${r.linked_user_id}`}
        defaultSort={{ key: "score", dir: "desc" }}
        loading={busy && !loaded}
        empty={"No links in this view."}
      />
    </div>
  );
}

function RestrictedTab({ navigate, refreshKey }: { navigate: Navigate; refreshKey: number }) {
  const [all, setAll] = useState(false);
  const [rows, setRows] = useState<EvasionRestrictionView[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function load() {
    setBusy(true);
    setError("");
    try {
      setRows((await api.evasionRestrictions(all)).restrictions ?? []);
      setLoaded(true);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [all, refreshKey]);

  const columns: Column<EvasionRestrictionView>[] = [
    { key: "user", label: "Account", sortValue: (r) => r.user.name, render: (r) => <PeerCell peer={r.user} navigate={navigate} /> },
    {
      key: "linked",
      label: "Linked to",
      sortValue: (r) => r.linked_user_id,
      render: (r) => r.linked_user_id && r.linked_user_id !== "0"
        ? <button className="link-btn mono" type="button" onClick={() => navigate(`/accounts/${r.linked_user_id}`)}>{`#${r.linked_user_id}`}</button>
        : <span className="muted-cell">—</span>
    },
    { key: "score", label: "Score", firstDir: "desc", sortValue: (r) => r.score, render: (r) => <ScoreBadge score={r.score} /> },
    { key: "reason", label: "Reason", sortValue: (r) => r.reason, render: (r) => r.reason || <span className="muted-cell">—</span> },
    {
      key: "since",
      label: "Since",
      firstDir: "desc",
      sortValue: (r) => new Date(r.created_at).getTime() || 0,
      render: (r) => (
        <span title={formatDate(r.created_at)}>
          {formatRelative(r.created_at)}
          {r.created_by && <span className="cell-sub">{` by ${r.created_by}`}</span>}
        </span>
      )
    },
    {
      key: "state",
      label: "State",
      sortValue: (r) => (r.cleared_at ? 1 : 0),
      render: (r) => r.cleared_at
        ? <span title={formatDate(r.cleared_at)}><Badge tone="good">{"Cleared"}</Badge>{r.cleared_by && <span className="cell-sub">{` by ${r.cleared_by}`}</span>}</span>
        : <Badge tone="warn">{"Active"}</Badge>
    },
    {
      key: "actions",
      label: "",
      render: (r) => r.cleared_at ? null : (
        <ActionButton
          label={"Clear"}
          compact
          tone="warn"
          path="/api/actions/evasion-clear-restriction"
          payload={() => ({ user_id: r.user_id })}
          onDone={() => void load()}
        />
      )
    }
  ];

  return (
    <div className="stacked-sections">
      <div className="list-controls">
        <FilterChip label={"Include cleared"} active={all} onToggle={() => setAll((v) => !v)} />
        <span className="list-controls-spacer" />
        <span className="muted-cell">{loaded ? `${rows.length} accounts` : ""}</span>
      </div>
      {error && <Alert>{error}</Alert>}
      <p className="about-text">
        {"Restricted accounts can message only their contacts, bots and system accounts, and cannot create channels, groups or bots or add members until a moderator clears them."}
      </p>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(r) => `${r.user_id}-${r.created_at}`}
        defaultSort={{ key: "since", dir: "desc" }}
        loading={busy && !loaded}
        empty={"No restricted accounts."}
      />
    </div>
  );
}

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

function IPBansTab({ refreshKey }: { refreshKey: number }) {
  const [all, setAll] = useState(false);
  const [rows, setRows] = useState<EvasionIPBan[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [network, setNetwork] = useState("");
  const [expires, setExpires] = useState(() => dateInputValue(30));

  async function load() {
    setBusy(true);
    setError("");
    try {
      setRows((await api.evasionIPBans(all)).bans ?? []);
      setLoaded(true);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [all, refreshKey]);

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
  );
}
