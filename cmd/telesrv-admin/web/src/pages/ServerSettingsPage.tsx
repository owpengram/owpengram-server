import {
  ArrowsRotateRight,
  BroadcastSignal,
  CircleDollar,
  Database,
  Envelope,
  FaceRobot,
  Fingerprint,
  Gear,
  Globe,
  Handset,
  HardDrive,
  Key,
  Link as LinkIcon,
  Lock,
  MagicWand,
  Magnifier,
  MapPin,
  PaperPlane,
  Person,
  PersonGear,
  Pulse,
  Server,
  ShieldCheck,
  Sliders,
  Smartphone,
  Speedometer,
  Star,
  TriangleExclamation
} from "@gravity-ui/icons";
import { ChevronDown, CircleCheck, CircleOff, CircleX, Download, ImageOff, ImagePlus, Loader2, RefreshCw, Trash2, Upload } from "../components/icons";
import { SignInMethodForm, changeImpact, presetLabel } from "../components/SignInMethod";
import { envValues, formFromEnv, isSignInGroup, presetChanges, presetFor } from "../lib/signInPresets";
import {
  ArrowDownToLine,
  Bucket,
  CreditCard,
  Display,
  GearPlay,
  Layers,
  LogoGithub,
  LogoWebhook,
  Microphone,
  Picture,
  PlugConnection,
  Sparkles,
} from "@gravity-ui/icons";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ComponentType, ReactNode, SVGProps } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { AppLink } from "../components/AppLink";
import { Meter, Sparkline } from "../components/charts";
import { SaveBar, plural } from "../components/kit";
import { Modal, ModalHead } from "../components/Modal";
import { StorageSettings, isStorageGroup } from "../components/StorageSettings";
import { useRoutineSave } from "../components/settingsUi";
import { useServerUpdate } from "../components/pageHeader";
import { Alert, LoadingSurface, Metric, PageFrame, SectionHead } from "../components/ui";
import { issueForKey, useConfigIssues } from "../components/ConfigIssues";
import { envKeyLabel, cleanEnvDescription, fieldDescriptions } from "../lib/envLabels";
import { formatBytes } from "../lib/format";
import { useUrlParam } from "../lib/useUrlParam";
import type { Navigate } from "../routing";
import type { DashboardResponse, EnvGroup, ServerIdentity, ServerStatus, ServiceStatus, SignInOverview } from "../types";
import { withBase } from "../lib/base";

// Server Settings: identity, login messages, every .env group and the live
// status/restart/update controls. See cmd/telesrv-admin/serversettings.go for
// the backend.
//
// Laid out like a settings app: a list of sections on the left, one section
// on the right. Each .env group is its own section with its own save bar,
// which sends only the fields that changed. The open section is in the URL
// (?section=), so a reload or a shared link lands on it; ?key= opens the
// search on one setting (the "Fix" link of an invalid setting).

// What a restart or an update means for people using the server, said in the
// confirmation before either runs.
export const RESTART_CONSEQUENCE =
  "Clients disconnect for about 10–30 seconds while the server restarts, then reconnect by themselves. This console reloads when the server is back.";
const UPDATE_CONSEQUENCE =
  "The server downloads and installs the update, then restarts: clients disconnect for about 10–30 seconds (longer if database migrations run) and reconnect by themselves.";

// groupSlug is a .env group's section id in the URL ("Storage & Media" ->
// "storage-and-media").
export function groupSlug(title: string): string {
  return title.toLowerCase().replace(/&/g, " and ").replace(/\([^)]*\)/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
}

// Short, sentence-case names for the .env groups in the section list (the
// file's own titles are long and title-cased).
const GROUP_NAMES: Record<string, string> = {
  "Server & Network": "Server & network",
  "Public Links & Branding": "Links & branding",
  "Admin Panel": "Admin panel",
  "Bot API Gateway": "Bot API gateway",
  "Public Web Listener": "Public web pages",
  "Telegram Login (OpenID Connect)": "Telegram Login",
  "Passkey Login (WebAuthn)": "Passkeys",
  "Live Streaming": "Live streaming",
  "AI Features": "AI features",
  "Moderation, Verification & Rating": "Moderation & verification",
  "Accounts & Security": "Accounts & security",
  "Storage & Media": "Storage & media",
  "Client Features": "Client features",
  "Phone Login Codes": "Phone login codes",
  "Email Login & Signup": "Email login & signup",
  "SMTP (Outgoing Email)": "Outgoing email (SMTP)"
};

export function groupName(title: string): string {
  return GROUP_NAMES[title] ?? title.replace(/\s*\([^)]*\)\s*$/, "");
}

// Pages built for what a group configures. The settings stay editable here;
// the link points to where the same thing is managed with more context.
const GROUP_PAGES: Record<string, { label: string; href: string }[]> = {
  "admin-panel": [{ label: "Operators", href: "/admin-users" }],
  "moderation-verification-and-rating": [{ label: "Moderation", href: "/moderation" }, { label: "Verification", href: "/verification" }],
  "accounts-and-security": [{ label: "IP bans", href: "/ip-bans" }],
  "storage-and-media": [{ label: "Storage", href: "/storage" }],
  "premium-and-stars": [{ label: "Premium", href: "/premium" }, { label: "Stars", href: "/stars" }],
  "crypto-payments": [{ label: "Payments", href: "/payments" }],
  "updates": [{ label: "Status", href: "/server-settings?section=status" }]
};

function PageLink({ href, navigate, children }: { href: string; navigate?: Navigate; children: ReactNode }) {
  if (navigate) return <AppLink href={href} navigate={navigate}>{children}</AppLink>;
  return <a href={withBase(href)}>{children}</a>;
}

// Clears ?key= once the operator leaves the search it opened.
function dropKeyParam() {
  const url = new URL(window.location.href);
  if (!url.searchParams.has("key")) return;
  url.searchParams.delete("key");
  window.history.replaceState(window.history.state, "", url.pathname + url.search + url.hash);
}

export function ServerSettingsPage({ focusKey = "", navigate }: { focusKey?: string; navigate?: Navigate }) {
  // Status first: it is what the overview's "Update now" links to.
  const [section, setSection] = useUrlParam<string>("section", "status");
  const [groups, setGroups] = useState<EnvGroup[]>([]);
  const [envError, setEnvError] = useState("");
  // "Fix" on the invalid-setting banner opens this page with ?key=: the
  // search then shows exactly that field, marked with its problem.
  const [search, setSearch] = useState(focusKey);
  useEffect(() => { if (focusKey) setSearch(focusKey); }, [focusKey]);
  const { refresh: refreshIssues } = useConfigIssues();

  const loadEnv = useCallback(async () => {
    setEnvError("");
    // A save may have fixed (or caused) an invalid setting.
    refreshIssues();
    try {
      setGroups(await api.serverEnv());
    } catch (err) {
      setEnvError(errorMessage(err));
    }
  }, [refreshIssues]);

  useEffect(() => { void loadEnv(); }, [loadEnv]);

  const needle = search.trim().toLowerCase();
  // A search looks through every .env field (name, key, description) and
  // shows the matches together, whatever group they live in.
  const matches = useMemo(() => {
    if (!needle) return [];
    return groups
      .map((group) => ({
        ...group,
        fields: group.fields.filter(
          (f) =>
            f.key.toLowerCase().includes(needle) ||
            envKeyLabel(f.key).toLowerCase().includes(needle) ||
            f.description.toLowerCase().includes(needle) ||
            groupName(group.title).toLowerCase().includes(needle)
        )
      }))
      .filter((group) => group.fields.length > 0);
  }, [groups, needle]);

  const activeGroup = groups.find((g) => groupSlug(g.title) === section);
  // The phone, email and SMTP groups live under Sign-in method (its Advanced
  // part), not as sections of their own; a search still finds their keys.
  const navGroups = groups.filter((g) => !isSignInGroup(g));
  const open = (next: string) => {
    setSearch("");
    dropKeyParam();
    setSection(next);
  };

  return (
    <PageFrame title={"Settings"}>
      <div className="settings-layout">
        <nav className="settings-nav" aria-label={"Settings sections"}>
          <label className="searchbox settings-search">
            <Magnifier />
            <input
              value={search}
              onChange={(event) => { setSearch(event.target.value); if (!event.target.value) dropKeyParam(); }}
              placeholder={"Search settings"}
              aria-label={"Search settings"}
            />
          </label>
          <SettingsNavItem icon={<Pulse />} label={"Status"} active={!needle && section === "status"} onClick={() => open("status")} />
          <SettingsNavItem icon={<Server />} label={"Identity"} active={!needle && section === "identity"} onClick={() => open("identity")} />
          <SettingsNavItem icon={<Person />} label={"Sign-in method"} active={!needle && section === "signin"} onClick={() => open("signin")} />
          <SettingsNavItem icon={<Envelope />} label={"Login messages"} active={!needle && section === "messages"} onClick={() => open("messages")} />
          {navGroups.length > 0 && <div className="settings-nav-label">{"Configuration"}</div>}
          {navGroups.map((group) => (
            <SettingsNavItem
              key={group.title}
              icon={envGroupIcon(group.title)}
              label={groupName(group.title)}
              count={group.fields.length}
              active={!needle && section === groupSlug(group.title)}
              onClick={() => open(groupSlug(group.title))}
            />
          ))}
        </nav>

        <div className="settings-content">
          {envError && <Alert>{envError}</Alert>}
          {needle ? (
            matches.length === 0 ? (
              <p className="about-text">{`Nothing in the configuration matches "${search.trim()}".`}</p>
            ) : (
              matches.map((group) => <EnvGroupPanel key={group.title} group={group} onSaved={loadEnv} showTitle navigate={navigate} />)
            )
          ) : section === "status" ? (
            <ServicesTab />
          ) : section === "identity" ? (
            <IdentitySection />
          ) : section === "signin" ? (
            groups.length > 0 ? <SignInMethodSection groups={groups} onSaved={loadEnv} /> : !envError && <LoadingSurface label={"Loading settings..."} />
          ) : section === "messages" ? (
            <LoginNotificationsSection />
          ) : activeGroup && isStorageGroup(activeGroup) ? (
            <StorageSettings group={activeGroup} onSaved={loadEnv} />
          ) : activeGroup ? (
            <EnvGroupPanel key={activeGroup.title} group={activeGroup} onSaved={loadEnv} showTitle navigate={navigate} />
          ) : groups.length > 0 ? (
            <p className="about-text">{"This section does not exist. Pick one from the list."}</p>
          ) : (
            !envError && <LoadingSurface label={"Loading settings..."} />
          )}
        </div>
      </div>
    </PageFrame>
  );
}

function SettingsNavItem({ icon, label, count, active, onClick }: { icon?: React.ReactNode; label: string; count?: number; active: boolean; onClick: () => void }) {
  return (
    <button type="button" className={`settings-nav-item ${active ? "active" : ""}`.trim()} onClick={onClick} aria-current={active ? "page" : undefined}>
      {icon && <span className="settings-nav-icon">{icon}</span>}
      <span className="settings-nav-text">{label}</span>
      {count !== undefined && <span className="settings-nav-count" aria-label={plural(count, "setting")}>{count}</span>}
    </button>
  );
}

// An icon per .env group, matched on its title (the titles come from the
// server's .env.example sections). First match wins; unknown groups get a
// gear.
const ENV_GROUP_ICONS: [RegExp, React.ReactNode][] = [
  [/premium limits/i, <Speedometer />],
  [/monetization/i, <CircleDollar />],
  [/premium|stars/i, <Star />],
  [/crypto/i, <CreditCard />],
  [/server|network/i, <Server />],
  [/phone|sms/i, <Smartphone />],
  [/smtp|outgoing email/i, <PaperPlane />],
  [/email/i, <Envelope />],
  [/link|branding/i, <LinkIcon />],
  [/admin/i, <PersonGear />],
  [/bot/i, <FaceRobot />],
  [/database|postgres/i, <Database />],
  [/web listener|public web/i, <Display />],
  [/geoip/i, <Globe />],
  [/openid|telegram login/i, <Key />],
  [/passkey|webauthn/i, <Fingerprint />],
  [/call/i, <Handset />],
  [/stream/i, <BroadcastSignal />],
  [/map/i, <MapPin />],
  [/\bai\b/i, <MagicWand />],
  [/moderation|verification/i, <ShieldCheck />],
  [/accounts|security/i, <Lock />],
  [/storage|media/i, <HardDrive />],
  [/speech models/i, <ArrowDownToLine />],
  [/transcription/i, <Microphone />],
  [/client features/i, <Sliders />],
  [/update/i, <ArrowsRotateRight />]
];

function envGroupIcon(title: string): React.ReactNode {
  return ENV_GROUP_ICONS.find(([re]) => re.test(title))?.[1] ?? <Gear />;
}

const isBoolValue = (v: string) => v === "true" || v === "false";

// EnvGroupPanel edits one .env group. Its save bar sends only the keys whose
// value differs from what was loaded, so saving one group never rewrites
// another.
function EnvGroupPanel({ group, onSaved, showTitle, navigate }: { group: EnvGroup; onSaved: () => void; showTitle?: boolean; navigate?: Navigate }) {
  const initial = useMemo(() => Object.fromEntries(group.fields.map((f) => [f.key, f.value])), [group]);
  const [values, setValues] = useState<Record<string, string>>(initial);
  useEffect(() => setValues(initial), [initial]);
  const { busy, save } = useRoutineSave();
  const descriptions = useMemo(() => fieldDescriptions(group.fields), [group]);

  const changed = useMemo(() => {
    const out: Record<string, string> = {};
    for (const f of group.fields) {
      if ((values[f.key] ?? "") !== (initial[f.key] ?? "")) out[f.key] = values[f.key] ?? "";
    }
    return out;
  }, [values, initial, group]);
  const changedCount = Object.keys(changed).length;

  // The save-time check, run as the operator types: a value the server would
  // refuse is pointed out at its field and Save stays off until it is fixed.
  const { issues } = useConfigIssues();
  const [check, setCheck] = useState<{ key?: string; error?: string } | null>(null);
  const changedJSON = JSON.stringify(changed);
  useEffect(() => {
    if (changedCount === 0) {
      setCheck(null);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(() => {
      api.validateServerEnv(changed)
        .then((result) => { if (!cancelled) setCheck(result.ok ? null : { key: result.key, error: result.error }); })
        .catch(() => { if (!cancelled) setCheck(null); });
    }, 400);
    return () => { cancelled = true; window.clearTimeout(timer); };
    // changedJSON stands for changed: a new object every render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [changedJSON, changedCount]);
  const checkOnField = check?.key ? group.fields.some((f) => f.key === check.key) : false;
  const pages = GROUP_PAGES[groupSlug(group.title)] ?? [];

  async function onSave() {
    if (await save("/api/actions/update-server-env", { values: changed }, "Saved. Restart the server to apply it.")) onSaved();
  }

  return (
    <section className="section-block settings-panel">
      {showTitle && <SectionHead title={groupName(group.title)} text={cleanEnvDescription(group.description) || undefined} />}
      {pages.length > 0 && (
        <p className="settings-managed">
          {pages.map((page, index) => (
            <span key={page.href}>
              {index > 0 && " · "}
              <PageLink href={page.href} navigate={navigate}>{`Managed in ${page.label} →`}</PageLink>
            </span>
          ))}
        </p>
      )}
      <div className="settings-fields">
        {group.fields.map((field, index) => {
          const value = values[field.key] ?? "";
          const effective = value || field.default_value;
          const toggle = isBoolValue(effective) && (isBoolValue(field.default_value) || isBoolValue(value));
          const dirty = field.key in changed;
          const label = envKeyLabel(field.key);
          const description = descriptions[index];
          // What is wrong with this field: the live check of the edit, else
          // (while untouched) what the server reported about the saved value.
          const problem = check?.key === field.key
            ? check.error
            : !dirty ? issueForKey(issues, field.key)?.problem : undefined;
          return (
            <div key={field.key} className={`settings-field ${dirty ? "dirty" : ""} ${problem ? "invalid" : ""}`.trim()}>
              <div className="settings-field-text">
                <span className="settings-field-label">{label}</span>
                <span className="settings-field-key mono">{field.key}</span>
                {description && <span className="settings-field-desc">{description}</span>}
                {problem && <span className="settings-field-error" role="alert">{problem}</span>}
              </div>
              <div className="settings-field-control">
                {toggle ? (
                  <label className="switch">
                    <input
                      type="checkbox"
                      checked={effective === "true"}
                      onChange={(event) => setValues((prev) => ({ ...prev, [field.key]: event.target.checked ? "true" : "false" }))}
                      aria-label={label}
                    />
                    <span className="switch-track" aria-hidden="true" />
                  </label>
                ) : (
                  // These are server settings, never this operator's login:
                  // a text field followed by a password field reads to the
                  // browser and password managers as a sign-in form, and
                  // they filled in the saved console username/password
                  // (which then also showed up as unsaved changes).
                  // "new-password" is the value browsers honour for
                  // password fields; the data-* opt-outs cover 1Password,
                  // LastPass and Bitwarden.
                  <input
                    type={field.sensitive ? "password" : "text"}
                    name={`env-${field.key}`}
                    value={value}
                    placeholder={field.default_value || "not set"}
                    onChange={(event) => setValues((prev) => ({ ...prev, [field.key]: event.target.value }))}
                    aria-label={label}
                    autoComplete={field.sensitive ? "new-password" : "off"}
                    autoCorrect="off"
                    autoCapitalize="off"
                    spellCheck={false}
                    data-1p-ignore=""
                    data-lpignore="true"
                    data-bwignore="true"
                  />
                )}
              </div>
            </div>
          );
        })}
      </div>
      {check?.error && !checkOnField && <Alert>{check.error}</Alert>}
      {changedCount === 0 && <p className="settings-save-note">{"Saved to .env; changes apply on the next restart."}</p>}
      <SaveBar
        dirty={changedCount > 0}
        busy={busy}
        onSave={() => void onSave()}
        onDiscard={() => setValues(initial)}
        saveLabel={`Save ${plural(changedCount, "change")}`}
        message={`${plural(changedCount, "unsaved change")} · applies on the next restart`}
        disabled={Boolean(check?.error)}
      />
    </section>
  );
}

// RestartButton restarts the server and this console after a confirmation
// that says what clients will notice.
function RestartButton({ label = "Restart", compact, onStarted }: { label?: string; compact?: boolean; onStarted: () => void }) {
  return (
    <ActionButton
      compact={compact}
      tier="mass"
      tone="neutral"
      label={label}
      icon={<RefreshCw size={15} />}
      path="/api/actions/restart-server"
      payload={() => ({})}
      consequence={RESTART_CONSEQUENCE}
      confirmLabel={"Restart server"}
      onDone={onStarted}
    />
  );
}

// --- Sign-in method ---------------------------------------------------

// SignInMethodSection: how people sign up and sign in, as a choice of presets
// (lib/signInPresets.ts) over the phone, email and SMTP .env keys. Saving
// writes only the keys the preset changes, through the same update-server-env
// action as every other section; the raw groups stay under Advanced.
function SignInMethodSection({ groups, onSaved }: { groups: EnvGroup[]; onSaved: () => void }) {
  const values = useMemo(() => envValues(groups), [groups]);
  const initial = useMemo(() => formFromEnv(values), [values]);
  const [form, setForm] = useState(initial);
  useEffect(() => setForm(initial), [initial]);
  const [overview, setOverview] = useState<SignInOverview | null>(null);
  const [acknowledged, setAcknowledged] = useState(false);
  const [savedPending, setSavedPending] = useState(false);
  const restartWatcher = useAdminRestartWatcher();
  const { busy, save } = useRoutineSave();

  const loadOverview = useCallback(() => {
    api.signInOverview().then(setOverview).catch(() => undefined);
  }, []);
  useEffect(() => { loadOverview(); }, [loadOverview]);

  const current = initial.method;
  const changes = presetChanges(values, form);
  const changedCount = Object.keys(changes).length;
  const problems = changedCount > 0 ? presetFor(form.method).problems(form) : [];
  const impact = changeImpact(current, form, overview?.accounts);
  useEffect(() => setAcknowledged(false), [form.method]);
  const counts = overview?.accounts;
  const advancedGroups = groups.filter(isSignInGroup);

  async function onSave() {
    if (await save("/api/actions/update-server-env", { values: changes }, "Sign-in method saved")) {
      setSavedPending(true);
      onSaved();
      loadOverview();
    }
  }

  return (
    <div className="signin-settings">
      <section className="section-block settings-panel">
        <SectionHead title={"Sign-in method"} text={"How people create an account and sign in on this server. The apps follow this setting."} />
        <div className="metric-row signin-metrics">
          <Metric label={"In use"} value={presetLabel(current)} tone="good" />
          <Metric label={"Accounts"} value={counts ? counts.accounts.toLocaleString("en-US") : "…"} loading={!overview} />
          <Metric label={"Email accounts"} value={counts ? counts.email_signup.toLocaleString("en-US") : "…"} loading={!overview} />
          <Metric label={"Phone accounts"} value={counts ? (counts.phone_with_email + counts.phone_only).toLocaleString("en-US") : "…"} loading={!overview} />
        </div>
        <SignInMethodForm form={form} onChange={setForm} current={current} />

        {impact.lines.length > 0 && (
          <div className="signin-impact">
            <div className="signin-impact-head">
              <TriangleExclamation />
              <strong>{`Switching to ${presetLabel(form.method).toLowerCase()} sign-in affects existing accounts`}</strong>
            </div>
            <ul>
              {impact.lines.map((line) => <li key={line}>{line}</li>)}
            </ul>
            {impact.ack && (
              <label className="checkline">
                <input type="checkbox" checked={acknowledged} onChange={(e) => setAcknowledged(e.target.checked)} />
                {" I understand which accounts will no longer be able to sign in on a new device"}
              </label>
            )}
          </div>
        )}
        {problems.length > 0 && (
          <ul className="signin-problems">
            {problems.map((p) => <li key={p}>{p}</li>)}
          </ul>
        )}

        {changedCount === 0 && (
          savedPending ? (
            <div className="settings-restart-note">
              <span>{"Saved. Restart the server to apply it."}</span>
              <RestartButton label={"Restart now"} onStarted={() => void restartWatcher.watch()} />
            </div>
          ) : (
            <p className="settings-save-note">{"Saved to .env; changes apply on the next restart."}</p>
          )
        )}
        <SaveBar
          dirty={changedCount > 0}
          busy={busy}
          onSave={() => void onSave()}
          onDiscard={() => setForm(initial)}
          saveLabel={"Save sign-in method"}
          message={`${plural(changedCount, "setting")} to change · applies on the next restart`}
          disabled={problems.length > 0 || (impact.ack && !acknowledged)}
        />
      </section>

      <details className="signin-advanced">
        <summary>
          <span className="signin-advanced-title">{"Advanced"}</span>
          <span className="signin-advanced-hint">{"Every phone, email and SMTP setting, one by one"}</span>
          <ChevronDown size={16} className="signin-advanced-chevron" />
        </summary>
        <div className="signin-advanced-body">
          {advancedGroups.map((group) => <EnvGroupPanel key={group.title} group={group} onSaved={onSaved} showTitle />)}
        </div>
      </details>
      {restartWatcher.waiting && <RestartOverlay timedOut={false} onDismiss={restartWatcher.dismiss} logLines={restartWatcher.logLines} />}
      {restartWatcher.timedOut && <RestartOverlay timedOut={true} onDismiss={restartWatcher.dismiss} logLines={restartWatcher.logLines} />}
    </div>
  );
}

// --- Identity ---------------------------------------------------------

function IdentitySection() {
  const [identity, setIdentity] = useState<ServerIdentity | null>(null);
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [iconModalOpen, setIconModalOpen] = useState(false);
  const [iconBust, setIconBust] = useState(0);
  const [iconFailed, setIconFailed] = useState(false);
  const [error, setError] = useState("");
  const { busy, save } = useRoutineSave();

  async function load() {
    setError("");
    try {
      const info = await api.serverIdentity();
      setIdentity(info);
      setName(info.name);
      setDescription(info.description);
      setIconFailed(false);
    } catch (err) {
      setError(errorMessage(err));
    }
  }

  useEffect(() => { void load(); }, []);

  const dirty = identity !== null && (name !== identity.name || description !== identity.description);

  async function onSave() {
    if (await save("/api/actions/set-server-identity", { name, description })) void load();
  }

  return (
    <section className="section-block">
      <SectionHead title={"Server identity"} />
      {error && <Alert>{error}</Alert>}
      {!identity ? (
        <LoadingSurface label={"Loading identity..."} />
      ) : (
        <div className="card-body identity-card">
          <div className="identity-layout">
            <div className="avatar-edit-slot">
              {identity.icon_ext && !iconFailed ? (
                <img
                  className="avatar-photo-img"
                  src={api.serverIconURL() + `&b=${iconBust}`}
                  alt=""
                  style={{ width: 88, height: 88 }}
                  onError={() => setIconFailed(true)}
                />
              ) : (
                <div className="avatar-fallback server-icon-fallback" style={{ width: 88, height: 88 }}>
                  <ImageOff size={26} />
                </div>
              )}
              <button
                className="icon-btn avatar-edit-btn"
                type="button"
                aria-label={"Change server icon"}
                title={"Change server icon"}
                onClick={() => setIconModalOpen(true)}
              >
                <ImagePlus size={14} />
              </button>
            </div>
            <div className="server-identity-fields">
              <label className="form-field"><span>{"Name"}</span><input value={name} maxLength={128} onChange={(event) => setName(event.target.value)} /></label>
              <label className="form-field"><span>{"Description"}</span><textarea rows={4} value={description} maxLength={512} onChange={(event) => setDescription(event.target.value)} /></label>
            </div>
          </div>
          <SaveBar
            dirty={dirty}
            busy={busy}
            onSave={() => void onSave()}
            onDiscard={() => { setName(identity.name); setDescription(identity.description); }}
            saveLabel={"Save identity"}
            disabled={!name.trim()}
          />
        </div>
      )}
      {iconModalOpen && (
        <ServerIconModal
          hasIcon={!!identity?.icon_ext}
          onClose={() => setIconModalOpen(false)}
          onDone={() => { setIconBust((n) => n + 1); setIconFailed(false); void load(); }}
        />
      )}
    </section>
  );
}

// --- Login notifications ------------------------------------------------

// LoginNotificationsSection edits the 777000 login-notification message's
// per-method (phone/email) template and the login-code message -- a
// different concern from brand identity above even though both live in the
// same identity.json (see cmd/telesrv-admin/serversettings.go's
// handleSetWelcomeMessageTemplatesAPI doc comment). One save bar saves
// whichever of the two changed; "Reset to default" empties a template, which
// the save then stores.
function LoginNotificationsSection() {
  const [identity, setIdentity] = useState<ServerIdentity | null>(null);
  const [phoneTemplate, setPhoneTemplate] = useState("");
  const [emailTemplate, setEmailTemplate] = useState("");
  const [codeTemplate, setCodeTemplate] = useState("");
  const [error, setError] = useState("");
  const { busy, save } = useRoutineSave();

  async function load() {
    setError("");
    try {
      const info = await api.serverIdentity();
      setIdentity(info);
      setPhoneTemplate(info.welcome_message_phone_template ?? "");
      setEmailTemplate(info.welcome_message_email_template ?? "");
      setCodeTemplate(info.login_code_message_template ?? "");
    } catch (err) {
      setError(errorMessage(err));
    }
  }

  useEffect(() => { void load(); }, []);

  const phoneIsOverridden = phoneTemplate.trim() !== "";
  const emailIsOverridden = emailTemplate.trim() !== "";
  const codeIsOverridden = codeTemplate.trim() !== "";
  // Mirrors the server-side check in handleSetLoginCodeMessageTemplateAPI --
  // keep Save off instead of letting the operator submit a template that
  // would silently never deliver the actual OTP code.
  const codeOccurrences = (codeTemplate.match(/\{\{code\}\}/g) ?? []).length;
  const codeTemplateInvalid = codeIsOverridden && codeOccurrences !== 1;
  const welcomeDirty = identity !== null && (phoneTemplate !== (identity.welcome_message_phone_template ?? "") || emailTemplate !== (identity.welcome_message_email_template ?? ""));
  const codeDirty = identity !== null && codeTemplate !== (identity.login_code_message_template ?? "");

  async function onSave() {
    let ok = true;
    if (welcomeDirty) {
      ok = await save("/api/actions/set-welcome-message-templates", { phone_template: phoneTemplate, email_template: emailTemplate });
    }
    if (ok && codeDirty) {
      ok = await save("/api/actions/set-login-code-message-template", { template: codeTemplate });
    }
    if (ok) void load();
  }

  function discard() {
    if (!identity) return;
    setPhoneTemplate(identity.welcome_message_phone_template ?? "");
    setEmailTemplate(identity.welcome_message_email_template ?? "");
    setCodeTemplate(identity.login_code_message_template ?? "");
  }

  return (
    <section className="section-block">
      <SectionHead title={"Login messages"} />
      {error && <Alert>{error}</Alert>}
      {!identity ? (
        <LoadingSurface label={"Loading login notification templates..."} />
      ) : (
        <div className="card-body">
          <p className="settings-help">
            {"Sent from the official system account on every completed sign-in. Use "}
            <code>{"{{server_name}}"}</code>
            {" to insert the server's configured name. Per-login placeholders: "}
            <code>{"{{name}}"}</code>{", "}
            <code>{"{{device}}"}</code>{", "}
            <code>{"{{os}}"}</code>{", "}
            <code>{"{{app}}"}</code>{", "}
            <code>{"{{ip}}"}</code>{", "}
            <code>{"{{location}}"}</code>{" (country when GeoIP is on, else the IP), "}
            <code>{"{{time}}"}</code>{" (UTC)."}
          </p>
          <TemplateField
            label={"Phone sign-in template"}
            value={phoneTemplate}
            placeholder={identity.default_welcome_message_phone_template}
            custom={phoneIsOverridden}
            onChange={setPhoneTemplate}
          />
          <TemplateField
            label={"Email sign-in template"}
            value={emailTemplate}
            placeholder={identity.default_welcome_message_email_template}
            custom={emailIsOverridden}
            onChange={setEmailTemplate}
          />
          <p className="settings-help settings-help-divided">
            {"Sent from the official system account with every login code (SMS and email alike). Must contain "}
            <code>{"{{code}}"}</code>
            {" exactly once — that's where the actual code is inserted and bolded. "}
            <code>{"{{server_name}}"}</code>
            {" is optional and may appear any number of times."}
          </p>
          <TemplateField
            label={"Login-code message template"}
            value={codeTemplate}
            placeholder={identity.default_login_code_message_template}
            custom={codeIsOverridden}
            onChange={setCodeTemplate}
            rows={5}
            error={codeTemplateInvalid
              ? codeOccurrences === 0
                ? "Must contain {{code}} exactly once — it is currently missing."
                : `Must contain {{code}} exactly once — it currently appears ${codeOccurrences} times.`
              : undefined}
          />
          <SaveBar
            dirty={welcomeDirty || codeDirty}
            busy={busy}
            onSave={() => void onSave()}
            onDiscard={discard}
            saveLabel={"Save templates"}
            disabled={codeTemplateInvalid}
          />
        </div>
      )}
    </section>
  );
}

function TemplateField({ label, value, placeholder, custom, onChange, rows = 4, error }: {
  label: string;
  value: string;
  placeholder: string;
  custom: boolean;
  onChange: (value: string) => void;
  rows?: number;
  error?: string;
}) {
  return (
    <div className="template-field">
      <label className="form-field">
        <span>
          {label}
          {" "}
          {custom ? <span className="badge good">{"custom"}</span> : <span className="badge">{"default"}</span>}
        </span>
        <textarea rows={rows} value={value} onChange={(event) => onChange(event.target.value)} placeholder={placeholder} />
        {error && <span className="settings-field-error" role="alert">{error}</span>}
      </label>
      <div className="gift-table-actions">
        <button className="btn compact-btn" type="button" disabled={!custom} onClick={() => onChange("")}>{"Reset to default"}</button>
      </div>
    </div>
  );
}

// autoReason gives the audit log a fixed reason -- the first-run wizard's.
// Changing the icon is a routine edit, so no reason is asked for either way.
export function ServerIconModal({ hasIcon, onClose, onDone, autoReason }: { hasIcon: boolean; onClose: () => void; onDone: () => void; autoReason?: string }) {
  const [file, setFile] = useState<File | null>(null);
  const [previewURL, setPreviewURL] = useState("");
  const reason = autoReason ?? "";
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!file) {
      setPreviewURL("");
      return;
    }
    const url = URL.createObjectURL(file);
    setPreviewURL(url);
    return () => URL.revokeObjectURL(url);
  }, [file]);

  async function submitUpload() {
    if (!file) {
      setError("Choose an image file first.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const form = new FormData();
      form.set("metadata", JSON.stringify({ command_id: "", reason, confirm: true }));
      form.set("file", file, file.name);
      const result = await api.uploadServerIcon(form);
      if (result.error) {
        setError(result.message || result.error);
        return;
      }
      onDone();
      onClose();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function submitRemove() {
    setBusy(true);
    setError("");
    try {
      const result = await api.action("/api/actions/remove-server-icon", { command_id: "", reason, confirm: true });
      if (result.error) {
        setError(result.message || result.error);
        return;
      }
      onDone();
      onClose();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal label={"Change server icon"} onClose={onClose} dismissible={!busy} className="command-modal">
      <ModalHead title={"Change server icon"} onClose={onClose} disabled={busy} />
      <div className="command-body">
        <label className={`gift-file-picker ${file ? "has-file" : ""}`}>
          <input type="file" accept=".png,.jpg,.jpeg,.webp,.gif,image/png,image/jpeg,image/webp,image/gif" onChange={(event) => setFile(event.target.files?.[0] ?? null)} />
          {previewURL ? <img className="gift-file-icon" src={previewURL} alt="" style={{ objectFit: "cover" }} /> : <ImagePlus size={22} />}
          <span className="gift-file-copy"><span className="gift-field-label">{"New icon"}</span><strong>{file ? file.name : "Choose a PNG, JPEG, WebP, or GIF image"}</strong></span>
          <span className="gift-file-action">{file ? "Change file" : "Choose file"}</span>
        </label>
        {error && <Alert>{error}</Alert>}
      </div>
      <div className="modal-actions">
        <button className="btn" type="button" onClick={onClose} disabled={busy}>{"Cancel"}</button>
        {hasIcon && (
          <button className="btn icon-text" type="button" onClick={() => void submitRemove()} disabled={busy}>
            {busy ? <Loader2 className="spin" size={15} /> : <Trash2 size={15} />}
            {"Remove icon"}
          </button>
        )}
        <button className="btn primary icon-text" type="button" onClick={() => void submitUpload()} disabled={busy || !file}>
          {busy ? <Loader2 className="spin" size={15} /> : <Upload size={15} />}
          {"Upload icon"}
        </button>
      </div>
    </Modal>
  );
}

// --- .env editor -----------------------------------------------------

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

// useAdminRestartWatcher backs the "the admin panel is bouncing itself"
// flow after Restart/Update/saving the storage step: those actions stop the
// server and make the admin process exit, and owpengram-ctl starts both again,
// so from the browser's side this just means polling /api/session until a
// *different* boot_id answers -- proof a genuinely new process is up, not just
// that the old one is still slow -- and the server it started is listening
// (server_ready), then reloading the page. A timeout surfaces as a message with a manual reload button
// instead of spinning forever if something went wrong server-side.
// Known owpengram-server startup log lines, mapped to an operator-facing
// label -- the raw zap lines (phase=reactions elapsed=...) are meant for
// logs/grep, not for someone watching a restart happen. An unrecognized
// line still shows verbatim rather than being dropped, so a future log line
// nobody added a mapping for yet doesn't just vanish from the view.
const STARTUP_LOG_STEPS: { match: RegExp; label: string }[] = [
  { match: /telesrv starting/, label: "Starting server process" },
  { match: /PostgreSQL schema migrated/, label: "Applying database migrations" },
  { match: /persistence dependencies ready/, label: "Connecting to Postgres" },
  { match: /blob backend ready/, label: "Connecting to media storage" },
  { match: /media seed phase complete phase=reactions/, label: "Seeded reactions" },
  { match: /media seed phase complete phase=sticker_sets/, label: "Seeded sticker sets" },
  { match: /media seed phase complete phase=effects/, label: "Seeded message effects" },
  { match: /media seed phase complete phase=emoji_group_icons/, label: "Seeded emoji group icons" },
  { match: /system pack (installed|import complete)/, label: "Installed the built-in stickers and emoji" },
  { match: /telesrv service ready/, label: "Server is up and serving" }
];

function friendlyStartupLogLine(line: string): string {
  for (const step of STARTUP_LOG_STEPS) {
    if (step.match.test(line)) return step.label;
  }
  return line;
}

export function useAdminRestartWatcher() {
  const [waiting, setWaiting] = useState(false);
  const [timedOut, setTimedOut] = useState(false);
  const [logLines, setLogLines] = useState<string[]>([]);
  const cancelled = useRef(false);

  // 5 minutes: a new server may first have to start the embedded PostgreSQL
  // (downloaded on its very first run), apply pending migrations and, on a
  // fresh install, run the one-time media seed before it listens. A restart
  // that genuinely hangs still surfaces via RestartOverlay's dismiss/reload
  // controls, so a longer timeout only costs patience, never a stuck UI.
  const watch = useCallback(async (timeoutMs = 300000, options?: { beforeReload?: () => Promise<void> | void }) => {
    cancelled.current = false;
    setTimedOut(false);
    setWaiting(true);
    setLogLines([]);
    let baseline = "";
    try {
      baseline = (await api.session()).boot_id ?? "";
    } catch {
      // Falls through to polling anyway -- worst case it reloads on the
      // first boot_id it manages to read, which is still correct.
    }
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      if (cancelled.current) return;
      await sleep(1500);
      try {
        const session = await api.session();
        if (session.boot_id && session.boot_id !== baseline && session.server_ready !== false) {
          // beforeReload runs against the new process (this session read
          // already proved it's up) and can't fail the reload -- a reload
          // an operator is staring at a spinner for shouldn't hang on it.
          if (options?.beforeReload) {
            await Promise.resolve(options.beforeReload()).catch(() => undefined);
          }
          // A restarted server is worth landing on the dashboard for,
          // regardless of which tab was open when Restart/Update/Finish
          // setup was clicked -- same replaceState-then-reload pattern
          // LoginPage's onLogin uses for the same reason. replaceState
          // (not pushState) so this doesn't add a "the tab that was open
          // before the restart" entry to browser history either.
          window.history.replaceState(null, "", withBase("/"));
          window.location.reload();
          return;
        }
      } catch {
        // Expected mid-bounce: the old process is dying or the new one
        // hasn't opened its listener yet. Keep polling.
      }
      // Best-effort progress view of the *new* owpengram-server's own log --
      // read by the admin process still answering this poll, a separate OS
      // process from whatever is starting up. A failure here (log not
      // written yet, admin process itself mid-bounce) just leaves the last
      // known lines on screen instead of clearing them.
      try {
        const log = await api.serverStartupLog();
        if (log.lines && log.lines.length > 0) {
          setLogLines(log.lines.map(friendlyStartupLogLine));
        }
      } catch {
        // Ignored -- see above.
      }
    }
    setWaiting(false);
    setTimedOut(true);
  }, []);

  const dismiss = useCallback(() => {
    cancelled.current = true;
    setWaiting(false);
    setTimedOut(false);
  }, []);

  return { waiting, timedOut, watch, dismiss, logLines };
}

// No fixed detail line under the heading on purpose -- "restarting
// owpengram-server and the admin panel" told the operator nothing they
// didn't already know from having just clicked Restart/Update/Finish setup.
// logLines (from useAdminRestartWatcher, polled off the new process's own
// log) fills that spot instead once there's something real to say -- most
// of a restart's wall-clock time is the new owpengram-server working
// through migrations and, on a fresh install, the one-time media seed, and
// an operator staring at a plain spinner for that long has no way to tell
// "still working" from "stuck". Only the *current* step is shown by
// default -- "Connecting to Postgres", not a scrolling transcript of every
// step so far -- with the full history one click away behind "Show full
// log" for whoever actually wants it, same collapsed-by-default pattern
// the .env editor's groups use.
export function RestartOverlay({ timedOut, onDismiss, logLines }: { timedOut: boolean; onDismiss: () => void; logLines?: string[] }) {
  const [logExpanded, setLogExpanded] = useState(false);
  // A ticking clock: the last log line can stay the same for a while (a
  // slow first start), and a frozen screen reads as hung even though the
  // watcher keeps polling and moves on by itself once the server is up.
  const [startedAt] = useState(() => Date.now());
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const elapsedSeconds = Math.max(0, Math.floor((now - startedAt) / 1000));
  const elapsed = `${Math.floor(elapsedSeconds / 60)}:${String(elapsedSeconds % 60).padStart(2, "0")}`;
  const hasLog = !!logLines && logLines.length > 0;
  // Before the new process has written its first log line at all -- the
  // built-in PostgreSQL may still be starting (downloaded on its very first
  // run) -- a blank spinner with no text reads as stuck rather than "still
  // working". Say so explicitly instead of showing nothing.
  const currentStatus = hasLog ? logLines[logLines.length - 1] : (timedOut ? undefined : "Starting...");
  const log = hasLog && logExpanded && (
    <ul className="restart-overlay-log">
      {logLines.map((line, index) => <li key={index}>{line}</li>)}
    </ul>
  );
  const logToggle = hasLog && logLines.length > 1 && (
    <button
      className="env-group-toggle restart-overlay-log-toggle"
      type="button"
      aria-expanded={logExpanded}
      onClick={() => setLogExpanded((prev) => !prev)}
    >
      <span className="env-group-toggle-text">{logExpanded ? "Hide full log" : "Show full log"}</span>
      <ChevronDown size={16} className={`env-group-chevron ${logExpanded ? "open" : ""}`} />
    </button>
  );
  // Not dismissible while waiting: the page reloads by itself once the server
  // is back. After a timeout, Escape and Dismiss close it.
  return (
    <Modal label={timedOut ? "Restart is taking longer than expected" : "Restarting"} onClose={onDismiss} dismissible={timedOut} className="command-modal restart-overlay">
        {timedOut ? (
          <div className="command-body restart-overlay-body">
            <div className="restart-overlay-badge warn">
              <RefreshCw size={26} />
            </div>
            <h2 className="restart-overlay-heading">{"Still restarting..."}</h2>
            <Alert>{"The admin panel did not come back within the expected time. It may still be building or restarting — reload in a bit, or check the server logs."}</Alert>
            {currentStatus && <p className="restart-overlay-status">{currentStatus}</p>}
            {logToggle}
            {log}
            <div className="gift-table-actions restart-overlay-actions">
              <button className="btn" type="button" onClick={onDismiss}>{"Dismiss"}</button>
              <button
                className="btn primary"
                type="button"
                onClick={() => {
                  window.history.replaceState(null, "", withBase("/"));
                  window.location.reload();
                }}
              >
                {"Reload now"}
              </button>
            </div>
          </div>
        ) : (
          <div className="command-body restart-overlay-body">
            <div className="restart-overlay-badge">
              <RefreshCw size={26} className="restart-overlay-spin" />
            </div>
            <h2 className="restart-overlay-heading">{"Restarting"}</h2>
            <div className="loader-bar restart-overlay-progress" />
            {currentStatus && <p className="restart-overlay-status">{currentStatus}</p>}
            <p className="restart-overlay-status">{`Waiting for the server · ${elapsed} — this page continues by itself once it is up`}</p>
            {logToggle}
            {log}
          </div>
        )}
    </Modal>
  );
}

type LiveTone = "good" | "warn" | "danger" | "idle";

function liveDotIcon(tone: LiveTone) {
  switch (tone) {
    case "good": return <CircleCheck size={15} />;
    case "warn": return <Loader2 className="spin" size={15} />;
    case "danger": return <CircleX size={15} />;
    default: return <CircleOff size={15} />;
  }
}

// ServiceCard renders one live status tile -- a local process -- with a
// status pill (dot + label) and up to one detail line.
function ServiceCard({
  icon,
  name,
  tone,
  statusLabel,
  detail
}: {
  icon: React.ReactNode;
  name: string;
  tone: LiveTone;
  statusLabel: string;
  detail?: string;
}) {
  return (
    <div className={`service-card tone-${tone}`}>
      <div className="service-card-icon">{icon}</div>
      <div className="service-card-body">
        <div className="service-card-name">{name}</div>
        <div className="service-card-detail">{detail ?? " "}</div>
      </div>
      <div className="service-card-status">
        {liveDotIcon(tone)}
        <span>{statusLabel}</span>
      </div>
    </div>
  );
}

// Live polling cadence for the Services tab. Fast enough that a
// Restart/Update's effect on the process cards feels immediate.
const LIVE_POLL_MS = 4000;

// UpdateButton is a two-state control: "Check updates" (a plain git fetch +
// commit count, no side effects) until a check finds the branch behind its
// upstream, at which point it becomes "Update (<N>)" -- an ActionButton
// running the real git pull + rebuild + restart through the same
// reason/dry-run/confirm flow as Restart beside it. The check is not the
// gate: it only reports how far behind the branch is, and pulling somebody
// else's commits and relaunching the deployment deserves the same recorded
// reason as every other action here. Auto-checks once on mount so the button
// reflects reality without an operator having to click twice.
function UpdateButton({ onUpdateStarted, onError }: { onUpdateStarted: () => void; onError: (message: string) => void }) {
  const [behind, setBehind] = useState<number | null>(null);
  // An install made from a release archive has no commits to pull; it
  // updates to the newest published release instead.
  const [release, setRelease] = useState<string | null>(null);
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const check = useCallback(async () => {
    setBusy(true);
    setError("");
    onError("");
    setMessage("");
    try {
      const result = await api.checkServerUpdates();
      setBehind(result.commits_behind);
      setRelease(result.release_available && result.release_latest ? result.release_latest : null);
      if (result.release_available && result.release_latest) {
        setMessage(`Release ${result.release_latest} is available.`);
      } else {
        setMessage(result.commits_behind > 0
          ? `${result.commits_behind} new commit${result.commits_behind === 1 ? "" : "s"} pulled from GitHub.`
          : "Already up to date.");
      }
    } catch (err) {
      setError(errorMessage(err));
      onError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }, [onError]);

  useEffect(() => { void check(); }, [check]);

  const commits = behind ?? 0;
  const hasUpdates = commits > 0 || release !== null;

  if (hasUpdates) {
    return (
      <ActionButton
        compact
        tier="mass"
        tone="neutral"
        icon={<Download size={15} />}
        label={release ? `Update to ${release}` : `Update (${commits})`}
        path="/api/actions/update-server"
        payload={() => ({})}
        consequence={UPDATE_CONSEQUENCE}
        confirmLabel={"Update and restart"}
        onDone={onUpdateStarted}
      />
    );
  }

  return (
    <button
      className="btn compact-btn icon-text"
      type="button"
      disabled={busy}
      title={error || message || undefined}
      onClick={() => void check()}
    >
      {busy ? <Loader2 className="spin" size={15} /> : <RefreshCw size={15} />}
      {"Check updates"}
    </button>
  );
}

function ServicesTab() {
  const [status, setStatus] = useState<ServerStatus | null>(null);
  const [statusError, setStatusError] = useState("");
  // "Check updates" failures (e.g. no internet): shown, not just a tooltip.
  const [updateCheckError, setUpdateCheckError] = useState("");
  const [host, setHost] = useState<DashboardResponse | null>(null);
  const restartWatcher = useAdminRestartWatcher();
  const { update } = useServerUpdate();
  const pausedRef = useRef(false);
  pausedRef.current = restartWatcher.waiting;

  const load = useCallback(async () => {
    if (pausedRef.current) return;
    try {
      setStatus(await api.serverStatus());
      setStatusError("");
    } catch (err) {
      setStatusError(errorMessage(err));
    }
    // Host load comes with the overview's data; a failure just hides it.
    api.dashboard().then(setHost).catch(() => undefined);
  }, []);

  useEffect(() => {
    void load();
    const id = window.setInterval(() => void load(), LIVE_POLL_MS);
    return () => window.clearInterval(id);
  }, [load]);

  const loading = status === null && !statusError;
  const services = status?.services ?? [];
  const ownServices = services.filter((service) => !service.remote);
  const externalServices = services.filter((service) => service.remote);
  const downServices = services.filter((service) => !service.up).length;
  const allUp = Boolean(status?.ServerAlive && status?.AdminAlive) && downServices === 0;
  const headline = !status?.ServerAlive
    ? "The server is stopped"
    : !status?.AdminAlive
      ? "The admin panel is not running"
      : downServices > 0
        ? `${downServices} ${downServices === 1 ? "service needs" : "services need"} attention`
        : "Everything is running";
  const snap = host?.host;
  const history = host?.host_history ?? [];
  const memPct = snap?.Ready && snap.MemTotalBytes > 0 ? (snap.MemUsedBytes / snap.MemTotalBytes) * 100 : 0;
  const diskPct = snap?.Ready && snap.DiskReady && snap.DiskTotalBytes > 0 ? ((snap.DiskTotalBytes - snap.DiskFreeBytes) / snap.DiskTotalBytes) * 100 : 0;
  const releaseUpdate = update?.available ? update.latest : undefined;

  return (
    <>
      {statusError && <Alert>{statusError}</Alert>}
      {updateCheckError && <Alert>{updateCheckError}</Alert>}
      {loading ? (
        <LoadingSurface label={"Loading service status..."} />
      ) : (
        <>
          <section className={`status-hero ${allUp ? "up" : "down"}`}>
            <span className="status-hero-dot" aria-hidden="true" />
            <div className="status-hero-text">
              <strong>{headline}</strong>
              {releaseUpdate && <span>{`${releaseUpdate} is available`}</span>}
            </div>
            <div className="status-hero-actions">
              <UpdateButton onUpdateStarted={() => void restartWatcher.watch()} onError={setUpdateCheckError} />
              <RestartButton compact onStarted={() => void restartWatcher.watch()} />
            </div>
          </section>

          {status && (
            <section className="section-block settings-panel">
              <SectionHead title={"Processes and services"} />
              <div className="service-grid">
                <ServiceTile icon={Server} name={"Server"} detail={"MTProto, web client, public pages"} state={status.ServerAlive ? "running" : "stopped"} pid={status.ServerPID} />
                <ServiceTile icon={Display} name={"Admin panel"} detail={"This console"} state={status.AdminAlive ? "running" : "stopped"} pid={status.AdminPID} />
                <ServiceTile icon={GearPlay} name={"Supervisor"} detail={"owpengram-ctl, restarts the others"} state={status.CtlAlive ? "running" : "stopped"} pid={status.CtlPID} />
                {ownServices.map((service) => (
                  <ServiceTile key={service.id} icon={serviceIcon(service.id)} name={service.name} detail={service.detail} state={service.state} pid={service.pid} note={service.note} />
                ))}
              </div>
            </section>
          )}

          {externalServices.length > 0 && (
            <section className="section-block settings-panel">
              <SectionHead title={"External services"} />
              <div className="service-grid">
                {externalServices.map((service) => (
                  <ServiceTile key={service.id} icon={serviceIcon(service.id)} name={service.name} detail={service.detail} state={service.state} pid={service.pid} note={service.note} />
                ))}
              </div>
            </section>
          )}

          {snap?.Ready && (
            <div className="status-host">
              <section className="overview-card">
                <header className="overview-card-head">
                  <h2>{"CPU"}</h2>
                  <span className="overview-value">{`${snap.CPUPercent.toFixed(0)}%`}</span>
                </header>
                <Sparkline values={history.map((s) => s.cpu)} max={100} height={52} label={"CPU load, last 15 minutes"} />
              </section>
              <section className="overview-card">
                <header className="overview-card-head">
                  <h2>{"Memory"}</h2>
                  <span className="overview-value">{`${formatBytes(String(snap.MemUsedBytes))} / ${formatBytes(String(snap.MemTotalBytes))}`}</span>
                </header>
                <Sparkline values={history.map((s) => s.mem)} max={snap.MemTotalBytes || undefined} height={52} tone={memPct >= 90 ? "warn" : "brand"} label={"Memory used, last 15 minutes"} />
              </section>
              <section className="overview-card">
                <header className="overview-card-head">
                  <h2>{"Disk"}</h2>
                  <span className="overview-value">{snap.DiskReady ? `${formatBytes(String(snap.DiskFreeBytes))} free` : "—"}</span>
                </header>
                <Meter percent={diskPct} />
                <span className="overview-card-hint">{snap.DiskReady ? `${diskPct.toFixed(0)}% of ${formatBytes(String(snap.DiskTotalBytes))} used` : "No reading yet"}</span>
              </section>
            </div>
          )}
        </>
      )}
      {restartWatcher.waiting && <RestartOverlay timedOut={false} onDismiss={restartWatcher.dismiss} logLines={restartWatcher.logLines} />}
      {restartWatcher.timedOut && <RestartOverlay timedOut={true} onDismiss={restartWatcher.dismiss} logLines={restartWatcher.logLines} />}
    </>
  );
}

type TileState = ServiceStatus["state"] | "stopped";

const TILE_STATE_LABELS: Record<TileState, string> = {
  running: "Running",
  reachable: "Reachable",
  down: "Down",
  not_ready: "Not ready",
  stopped: "Stopped",
};

type TileIcon = ComponentType<SVGProps<SVGSVGElement>>;

// serviceIcon picks a glyph by the row id services.go gives each service.
function serviceIcon(id: string): TileIcon {
  if (id.startsWith("ai:")) return Sparkles;
  const icons: Record<string, TileIcon> = {
    database: Database,
    transcription: Microphone,
    "speech-models": Smartphone,
    "speech-models-source": ArrowDownToLine,
    mail: Envelope,
    "otp-webhook": LogoWebhook,
    "object-storage": Bucket,
    "bot-api": FaceRobot,
    "crypto-payments": CreditCard,
    "map-tiles": Layers,
    mapbox: Picture,
    places: MapPin,
    geoip: Globe,
    "update-service": ArrowsRotateRight,
    "release-check": LogoGithub,
  };
  return icons[id] ?? PlugConnection;
}

// ServiceTile is one square of the status grid: what it is, whether it
// works, and its pid where this machine runs it (the three processes and
// the built-in database -- services reached by URL have none).
function ServiceTile({ icon: Icon, name, detail, state, pid, note }: { icon: TileIcon; name: string; detail: string; state: TileState; pid?: number; note?: string }) {
  const up = state === "running" || state === "reachable";
  return (
    <article className={`service-tile ${up ? "up" : "down"}`}>
      <header className="service-tile-head">
        <span className="service-tile-icon" aria-hidden="true">
          <Icon width={20} height={20} />
        </span>
        <span className={`badge ${up ? "good" : "danger"}`}>{TILE_STATE_LABELS[state] ?? (up ? "Running" : "Down")}</span>
      </header>
      <div className="service-tile-text">
        <strong>{name}</strong>
        <span title={detail}>{detail}</span>
      </div>
      {(up ? Boolean(pid) : Boolean(note)) && (
        <footer className={`service-tile-foot${up ? " mono" : " problem"}`}>{up ? `pid ${pid}` : note}</footer>
      )}
    </article>
  );
}
