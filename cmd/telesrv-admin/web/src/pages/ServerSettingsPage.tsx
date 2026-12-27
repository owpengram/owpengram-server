import {
  ArrowsRotateRight,
  Database,
  Envelope,
  FaceRobot,
  Gear,
  Globe,
  Handset,
  HardDrive,
  MagicWand,
  Magnifier,
  MapPin,
  Person,
  PersonGear,
  Server,
  Sliders,
  Smartphone,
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
import {
  BUILT_IN_PARTS,
  DEFAULT_SECTION,
  OTHER_SECTION,
  SETTINGS_SECTIONS,
  groupSlug,
  isBuiltInPart,
  partDomId,
  resolvePlace,
  sectionById,
  sectionOfPart,
  type BuiltInPart,
  type SettingsPlace,
  type SettingsSection
} from "../lib/settingsSections";
import { EnvDraftContext, PageSave, draftChanges, draftValue, useEnvDraft, useSaveSource, type EnvDraft } from "../components/settingsSave";
import type { Navigate } from "../routing";
import type { DashboardResponse, EnvGroup, ServerIdentity, ServerStatus, ServiceStatus, SignInOverview } from "../types";
import { withBase } from "../lib/base";

// Server Settings: identity, login messages, every .env group and the live
// status/restart/update controls. See cmd/telesrv-admin/serversettings.go for
// the backend.
//
// Laid out like a settings app: seven sections on the left
// (lib/settingsSections.ts), one section on the right as a page of
// sub-headings -- the built-in parts (status, identity, sign-in method, login
// messages) and the .env groups. A page has one save bar (components/
// settingsSave.tsx) that saves every form on it; .env edits go out in one
// call with only the keys that changed. The open section and sub-heading are
// in the URL (?section=...#part), so a reload or a shared link lands on them
// and an old ?section=<former section> is moved to its new place; ?key=
// opens the search on one setting (the "Fix" link of an invalid setting).

// What a restart or an update means for people using the server, said in the
// confirmation before either runs.
export const RESTART_CONSEQUENCE =
  "Clients disconnect for about 10–30 seconds while the server restarts, then reconnect by themselves. This console reloads when the server is back.";
const UPDATE_CONSEQUENCE =
  "The server downloads and installs the update, then restarts: clients disconnect for about 10–30 seconds (longer if database migrations run) and reconnect by themselves.";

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
  "updates": [{ label: "Status", href: "/server-settings#status" }]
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

function readPlace(): SettingsPlace {
  let hash = window.location.hash;
  try {
    hash = decodeURIComponent(hash);
  } catch {
    // A malformed escape: use the hash as written.
  }
  return resolvePlace(new URLSearchParams(window.location.search).get("section"), hash);
}

// writePlace puts the open section and sub-heading in the address bar
// (replaceState, like the tabs elsewhere), which also rewrites an old link
// (?section=calls) to its new place (?section=calls-and-features#calls).
function writePlace(place: SettingsPlace) {
  const url = new URL(window.location.href);
  if (place.section === DEFAULT_SECTION) url.searchParams.delete("section");
  else url.searchParams.set("section", place.section);
  url.hash = place.anchor ? `#${place.anchor}` : "";
  const next = url.pathname + url.search + url.hash;
  if (next !== window.location.pathname + window.location.search + window.location.hash) {
    window.history.replaceState(window.history.state, "", next);
  }
}

const SECTION_ICONS: Record<string, ReactNode> = {
  general: <Sliders />,
  "sign-in": <Person />,
  "calls-and-features": <Handset />,
  "ai-and-speech": <MagicWand />,
  "premium-and-payments": <Star />,
  "storage-and-data": <HardDrive />,
  "admin-and-integrations": <PersonGear />,
  other: <Gear />
};

// Words a search matches for the sub-headings the page draws itself (they
// have no .env fields to match on).
const BUILT_IN_SEARCH: Record<BuiltInPart, string> = {
  status: "status services processes restart update upgrade version cpu memory disk health",
  identity: "identity server name description icon avatar",
  signin: "sign-in sign in signin login method phone email smtp code sign-up signup register",
  messages: "login messages welcome notification template login code"
};

// The section a .env group is drawn on. The phone, email and SMTP groups sit
// under Sign-in method's Advanced part.
function sectionOfGroup(group: EnvGroup): string {
  return isSignInGroup(group) ? "sign-in" : sectionOfPart(groupSlug(group.title));
}

function partLabel(part: string, bySlug: Map<string, EnvGroup>): string {
  if (isBuiltInPart(part)) return BUILT_IN_PARTS[part];
  const group = bySlug.get(part);
  return group ? groupName(group.title) : part;
}

export function ServerSettingsPage({ focusKey = "", navigate, routeKey }: { focusKey?: string; navigate?: Navigate; routeKey?: unknown }) {
  // General first: its Status is what the overview's "Update now" links to.
  const [place, setPlace] = useState<SettingsPlace>(readPlace);
  // Bumped to scroll again to the same place (the same sub-heading clicked twice).
  const [scrollTick, setScrollTick] = useState(0);
  const [groups, setGroups] = useState<EnvGroup[]>([]);
  const [envError, setEnvError] = useState("");
  // "Fix" on the invalid-setting banner opens this page with ?key=: the
  // search then shows exactly that field, marked with its problem.
  const [search, setSearch] = useState(focusKey);
  const { refresh: refreshIssues } = useConfigIssues();

  // A link followed while the page is open (a "Fix", the sidebar's
  // Settings), and Back/Forward. A link without ?key= leaves the search.
  useEffect(() => {
    setPlace(readPlace());
    setScrollTick((n) => n + 1);
    setSearch(new URLSearchParams(window.location.search).get("key") ?? "");
  }, [routeKey]);
  useEffect(() => {
    const onPop = () => { setPlace(readPlace()); setScrollTick((n) => n + 1); };
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);
  useEffect(() => { writePlace(place); }, [place]);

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

  // --- The page's .env draft: every .env field on the page edits it, and the
  // one save bar sends the keys that differ in one update-server-env call.
  const initialEnv = useMemo(() => Object.fromEntries(groups.flatMap((g) => g.fields.map((f) => [f.key, f.value]))), [groups]);
  const [edits, setEdits] = useState<Record<string, string>>({});
  useEffect(() => setEdits({}), [initialEnv]);
  const changes = useMemo(() => draftChanges({ edits, initial: initialEnv }), [edits, initialEnv]);
  const changedCount = Object.keys(changes).length;

  // The save-time check, run as the operator types: a value the server would
  // refuse is pointed out at its field and Save stays off until it is fixed.
  const [check, setCheck] = useState<{ key?: string; error?: string } | null>(null);
  const changesJSON = JSON.stringify(changes);
  useEffect(() => {
    if (changedCount === 0) {
      setCheck(null);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(() => {
      api.validateServerEnv(changes)
        .then((result) => { if (!cancelled) setCheck(result.ok ? null : { key: result.key, error: result.error }); })
        .catch(() => { if (!cancelled) setCheck(null); });
    }, 400);
    return () => { cancelled = true; window.clearTimeout(timer); };
    // changesJSON stands for changes: a new object every render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [changesJSON, changedCount]);

  const draft = useMemo<EnvDraft>(() => ({
    edits,
    initial: initialEnv,
    check,
    set: (key, value) => setEdits((prev) => ({ ...prev, [key]: value })),
    unset: (key) => setEdits((prev) => {
      if (!(key in prev)) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    })
  }), [edits, initialEnv, check]);

  const bySlug = useMemo(() => new Map(groups.map((g) => [groupSlug(g.title), g])), [groups]);
  const otherParts = useMemo(
    () => groups.filter((g) => !isSignInGroup(g) && sectionOfPart(groupSlug(g.title)) === OTHER_SECTION.id).map((g) => groupSlug(g.title)),
    [groups]
  );
  const sections: SettingsSection[] = otherParts.length > 0 ? [...SETTINGS_SECTIONS, { ...OTHER_SECTION, parts: otherParts }] : SETTINGS_SECTIONS;
  // A part is listed once its .env group has loaded (built-in parts always).
  const partsOf = (section: SettingsSection) => section.parts.filter((part) => isBuiltInPart(part) || bySlug.has(part));
  const countOf = (section: SettingsSection) =>
    groups.filter((g) => sectionOfGroup(g) === section.id).reduce((sum, g) => sum + g.fields.length, 0);
  // .env edits stay pending when another section is opened; the sections
  // that hold them are marked, so the save bar's count is never a mystery.
  const unsavedSections = useMemo(() => {
    const out = new Set<string>();
    for (const g of groups) {
      if (g.fields.some((f) => f.key in changes)) out.add(sectionOfGroup(g));
    }
    return out;
  }, [groups, changes]);

  // An address naming a .env group this list does not place (the phone,
  // email and SMTP groups, or an unknown id) is moved to where it is drawn.
  useEffect(() => {
    if (place.section !== OTHER_SECTION.id || !place.anchor || groups.length === 0) return;
    const group = bySlug.get(place.anchor);
    if (group && sectionOfGroup(group) !== OTHER_SECTION.id) setPlace({ section: sectionOfGroup(group), anchor: place.anchor });
  }, [place, groups, bySlug]);

  const needle = search.trim().toLowerCase();
  // A search looks through every .env field (name, key, description) and the
  // sub-headings, and shows the matches together, each under the section it
  // lives in.
  const matches = useMemo(() => {
    if (!needle) return [];
    return groups
      .map((group) => {
        // Placed by the whole group: the sign-in groups are told apart by keys
        // the search may filter out.
        const sectionId = sectionOfGroup(group);
        const section = sectionById(sectionId);
        const inTitle = groupName(group.title).toLowerCase().includes(needle) || (section?.label.toLowerCase().includes(needle) ?? false);
        return {
          ...group,
          sectionId,
          fields: inTitle ? group.fields : group.fields.filter(
            (f) =>
              f.key.toLowerCase().includes(needle) ||
              envKeyLabel(f.key).toLowerCase().includes(needle) ||
              f.description.toLowerCase().includes(needle)
          )
        };
      })
      .filter((group) => group.fields.length > 0);
  }, [groups, needle]);
  const builtInMatches = needle
    ? (Object.keys(BUILT_IN_PARTS) as BuiltInPart[]).filter((part) => `${BUILT_IN_PARTS[part]} ${BUILT_IN_SEARCH[part]}`.toLowerCase().includes(needle))
    : [];

  // Scroll to the sub-heading in the address once it is on the page (a .env
  // group appears only after the groups load). One inside a closed
  // <details> (the sign-in Advanced part) opens it first. The parts above it
  // load on their own (Status, Identity) and push it down, so the scroll is
  // repeated a few times while they settle -- until the operator scrolls.
  const loaded = groups.length > 0;
  useEffect(() => {
    if (needle) return;
    if (!place.anchor) {
      if (scrollTick > 0) window.scrollTo({ top: 0 });
      return;
    }
    const go = () => {
      const el = document.getElementById(partDomId(place.anchor));
      if (!el) return;
      const details = el.closest("details");
      if (details && !details.open) details.open = true;
      el.scrollIntoView({ block: "start" });
    };
    go();
    let moved = false;
    const stop = () => { moved = true; };
    const events = ["wheel", "touchstart", "keydown", "mousedown"] as const;
    events.forEach((name) => window.addEventListener(name, stop, { passive: true }));
    const timers = [250, 700, 1500].map((ms) => window.setTimeout(() => { if (!moved) go(); }, ms));
    return () => {
      timers.forEach((id) => window.clearTimeout(id));
      events.forEach((name) => window.removeEventListener(name, stop));
    };
  }, [place, scrollTick, loaded, needle]);

  const leaveSearch = () => {
    setSearch("");
    dropKeyParam();
  };
  const openSection = (section: string) => {
    leaveSearch();
    setPlace({ section, anchor: "" });
    setScrollTick((n) => n + 1);
  };
  const openPart = (section: string, anchor: string) => {
    leaveSearch();
    setPlace({ section, anchor });
    setScrollTick((n) => n + 1);
  };

  const active = sectionById(place.section);
  const activeParts = active ? partsOf(active.id === OTHER_SECTION.id ? { ...active, parts: otherParts } : active) : [];
  // The fields drawn right now; a refused key not among them is named above the save bar.
  const shownGroups = needle ? matches : groups.filter((g) => activeParts.includes(groupSlug(g.title)) || (isSignInGroup(g) && activeParts.includes("signin")));
  const refusedElsewhere = Boolean(check?.error) && !shownGroups.some((g) => g.fields.some((f) => f.key === check?.key));

  const renderPart = (part: string) => {
    if (part === "status") {
      return (
        <SettingsPart key={part} id={part} title={BUILT_IN_PARTS.status}>
          <ServicesTab />
        </SettingsPart>
      );
    }
    if (part === "identity") {
      return (
        <SettingsPart key={part} id={part} title={BUILT_IN_PARTS.identity} text={"The name, description and icon the apps show for this server."}>
          <IdentitySection />
        </SettingsPart>
      );
    }
    if (part === "signin") {
      return (
        <SettingsPart key={part} id={part} title={BUILT_IN_PARTS.signin} text={"How people create an account and sign in on this server. The apps follow this setting."}>
          {loaded ? <SignInMethodSection groups={groups} navigate={navigate} /> : !envError && <LoadingSurface label={"Loading settings..."} />}
        </SettingsPart>
      );
    }
    if (part === "messages") {
      return (
        <SettingsPart key={part} id={part} title={BUILT_IN_PARTS.messages}>
          <LoginNotificationsSection />
        </SettingsPart>
      );
    }
    const group = bySlug.get(part);
    if (!group) return null;
    return (
      <SettingsPart
        key={part}
        id={part}
        title={groupName(group.title)}
        text={cleanEnvDescription(group.description) || undefined}
        links={<ManagedLinks slug={part} navigate={navigate} />}
      >
        {isStorageGroup(group) ? <StorageSettings group={group} onSaved={loadEnv} /> : <EnvGroupPanel group={group} />}
      </SettingsPart>
    );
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
          {sections.map((section) => {
            const isActive = !needle && place.section === section.id;
            const count = countOf(section);
            return (
              <div key={section.id} className="settings-nav-group">
                <SettingsNavItem
                  icon={SECTION_ICONS[section.id] ?? <Gear />}
                  label={section.label}
                  count={count > 0 ? count : undefined}
                  unsaved={unsavedSections.has(section.id)}
                  active={isActive}
                  onClick={() => openSection(section.id)}
                />
                {isActive && (
                  <ul className="settings-nav-sub" aria-label={`${section.label}: sub-headings`}>
                    {partsOf(section).map((part) => (
                      <li key={part}>
                        <button
                          type="button"
                          className={`settings-nav-subitem ${place.anchor === part ? "current" : ""}`.trim()}
                          aria-current={place.anchor === part ? "location" : undefined}
                          onClick={() => openPart(section.id, part)}
                        >
                          {partLabel(part, bySlug)}
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            );
          })}
        </nav>

        <div className="settings-content">
          {envError && <Alert>{envError}</Alert>}
          <EnvDraftContext.Provider value={draft}>
            <PageSave
              key={needle ? "search" : place.section}
              onSaved={loadEnv}
              footer={
                <>
                  {refusedElsewhere && <Alert>{check?.error}</Alert>}
                  {(needle ? matches.length > 0 : shownGroups.length > 0) && changedCount === 0 && (
                    <p className="settings-save-note">{"Settings are saved to the server's .env file and apply on the next restart."}</p>
                  )}
                </>
              }
            >
              <EnvDraftSaver changes={changes} check={check} onDiscard={() => setEdits({})} />
              {needle ? (
                builtInMatches.length === 0 && matches.length === 0 ? (
                  loaded || envError
                    ? <p className="about-text empty-centered">{`Nothing in the settings matches "${search.trim()}".`}</p>
                    : <LoadingSurface label={"Loading settings..."} />
                ) : (
                  <>
                    {builtInMatches.map((part) => {
                      const section = sectionById(sectionOfPart(part));
                      return (
                        <div key={part} className="settings-search-hit">
                          <span className="settings-search-hit-text">
                            <span className="settings-part-crumb">{section?.label}</span>
                            {" "}
                            <strong>{BUILT_IN_PARTS[part]}</strong>
                          </span>
                          <button type="button" className="btn compact" onClick={() => openPart(sectionOfPart(part), part)}>{"Open"}</button>
                        </div>
                      );
                    })}
                    {matches.map((group) => {
                      const slug = groupSlug(group.title);
                      const sectionId = group.sectionId;
                      return (
                        <SettingsPart
                          key={group.title}
                          title={groupName(group.title)}
                          crumb={sectionById(sectionId)?.label ?? OTHER_SECTION.label}
                          text={cleanEnvDescription(group.description) || undefined}
                          links={<ManagedLinks slug={slug} navigate={navigate} />}
                          onOpen={() => openPart(sectionId, slug)}
                        >
                          <EnvGroupPanel group={group} />
                        </SettingsPart>
                      );
                    })}
                  </>
                )
              ) : !active || (active.id === OTHER_SECTION.id && otherParts.length === 0) ? (
                loaded || envError
                  ? <p className="about-text empty-centered">{"This section does not exist. Pick one from the list."}</p>
                  : <LoadingSurface label={"Loading settings..."} />
              ) : (
                <>
                  {activeParts.map(renderPart)}
                  {!loaded && !envError && activeParts.every(isBuiltInPart) && active.parts.some((p) => !isBuiltInPart(p)) && (
                    <LoadingSurface label={"Loading settings..."} />
                  )}
                </>
              )}
            </PageSave>
          </EnvDraftContext.Provider>
        </div>
      </div>
    </PageFrame>
  );
}

// EnvDraftSaver hands the page's .env draft to the page's save bar.
function EnvDraftSaver({ changes, check, onDiscard }: { changes: Record<string, string>; check: { key?: string; error?: string } | null; onDiscard: () => void }) {
  const { save } = useRoutineSave();
  useSaveSource("env", {
    count: Object.keys(changes).length,
    disabled: Boolean(check?.error),
    restart: true,
    save: () => save("/api/actions/update-server-env", { values: changes }, "Saved. Restart the server to apply it."),
    discard: onDiscard
  });
  return null;
}

// SettingsPart is one sub-heading of a section page: the heading, what it is
// about, links to the pages that manage the same thing, then its controls.
// In search results it names its section and offers to open it there.
function SettingsPart({ id, title, text, crumb, links, onOpen, children }: {
  id?: string;
  title: string;
  text?: string;
  crumb?: string;
  links?: ReactNode;
  onOpen?: () => void;
  children: ReactNode;
}) {
  return (
    <section className="settings-part" id={id ? partDomId(id) : undefined} aria-labelledby={id ? `${partDomId(id)}-title` : undefined}>
      <header className="settings-part-head">
        <div className="settings-part-titles">
          {crumb && <span className="settings-part-crumb">{crumb}</span>}
          <h2 id={id ? `${partDomId(id)}-title` : undefined}>{title}</h2>
        </div>
        {onOpen && <button type="button" className="btn compact" onClick={onOpen}>{"Show in section"}</button>}
      </header>
      {text && <p className="settings-part-text">{text}</p>}
      {links}
      {children}
    </section>
  );
}

function ManagedLinks({ slug, navigate }: { slug: string; navigate?: Navigate }) {
  const pages = GROUP_PAGES[slug] ?? [];
  if (pages.length === 0) return null;
  return (
    <p className="settings-managed">
      {pages.map((page, index) => (
        <span key={page.href}>
          {index > 0 && " · "}
          <PageLink href={page.href} navigate={navigate}>{`Managed in ${page.label} →`}</PageLink>
        </span>
      ))}
    </p>
  );
}

function SettingsNavItem({ icon, label, count, unsaved, active, onClick }: { icon?: React.ReactNode; label: string; count?: number; unsaved?: boolean; active: boolean; onClick: () => void }) {
  return (
    <button type="button" className={`settings-nav-item ${active ? "active" : ""}`.trim()} onClick={onClick} aria-current={active ? "page" : undefined}>
      {icon && <span className="settings-nav-icon">{icon}</span>}
      <span className="settings-nav-text">
        {label}
        {unsaved && <span className="settings-nav-unsaved" title={"Unsaved changes"}><span className="visually-hidden">{" (unsaved changes)"}</span></span>}
      </span>
      {count !== undefined && <span className="settings-nav-count" aria-label={plural(count, "setting")}>{count}</span>}
    </button>
  );
}

const isBoolValue = (v: string) => v === "true" || v === "false";

// EnvGroupPanel draws one .env group's fields. It edits the page's .env draft
// (EnvDraftContext); the page's save bar sends only the keys that changed, so
// saving never rewrites a key nobody touched.
function EnvGroupPanel({ group }: { group: EnvGroup }) {
  const draft = useEnvDraft();
  const descriptions = useMemo(() => fieldDescriptions(group.fields), [group]);
  const { issues } = useConfigIssues();
  if (!draft) return null;
  const check = draft.check;

  return (
    <div className="section-block settings-panel">
      <div className="settings-fields">
        {group.fields.map((field, index) => {
          const value = draftValue(draft, field.key);
          const effective = value || field.default_value;
          const toggle = isBoolValue(effective) && (isBoolValue(field.default_value) || isBoolValue(value));
          const dirty = value !== (draft.initial[field.key] ?? "");
          const label = envKeyLabel(field.key);
          const description = descriptions[index];
          const setValue = (next: string) => {
            if (next === (draft.initial[field.key] ?? "")) draft.unset(field.key);
            else draft.set(field.key, next);
          };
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
                      onChange={(event) => setValue(event.target.checked ? "true" : "false")}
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
                    onChange={(event) => draft.set(field.key, event.target.value)}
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
    </div>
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
// action as every other section; the raw groups stay under Advanced. It
// saves through the page's save bar; the page reloads the groups after.
function SignInMethodSection({ groups }: { groups: EnvGroup[]; navigate?: Navigate }) {
  const values = useMemo(() => envValues(groups), [groups]);
  const initial = useMemo(() => formFromEnv(values), [values]);
  const [form, setForm] = useState(initial);
  useEffect(() => setForm(initial), [initial]);
  const [overview, setOverview] = useState<SignInOverview | null>(null);
  const [acknowledged, setAcknowledged] = useState(false);
  const [savedPending, setSavedPending] = useState(false);
  const restartWatcher = useAdminRestartWatcher();
  const { save } = useRoutineSave();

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

  async function onSave(): Promise<boolean> {
    const ok = await save("/api/actions/update-server-env", { values: changes }, "Sign-in method saved");
    if (ok) {
      setSavedPending(true);
      loadOverview();
    }
    return ok;
  }
  useSaveSource("signin", {
    count: changedCount,
    disabled: problems.length > 0 || (impact.ack && !acknowledged),
    restart: true,
    save: onSave,
    discard: () => setForm(initial)
  });

  return (
    <div className="signin-settings">
      <section className="section-block settings-panel">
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
          ) : null
        )}
      </section>

      <details className="signin-advanced">
        <summary>
          <span className="signin-advanced-title">{"Advanced"}</span>
          <span className="signin-advanced-hint">{"Every phone, email and SMTP setting, one by one"}</span>
          <ChevronDown size={16} className="signin-advanced-chevron" />
        </summary>
        <div className="signin-advanced-body">
          {advancedGroups.map((group) => {
            const slug = groupSlug(group.title);
            return (
              <SettingsPart key={group.title} id={slug} title={groupName(group.title)} text={cleanEnvDescription(group.description) || undefined}>
                <EnvGroupPanel group={group} />
              </SettingsPart>
            );
          })}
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

  const changedFields = identity === null ? 0 : Number(name !== identity.name) + Number(description !== identity.description);

  async function onSave(): Promise<boolean> {
    const ok = await save("/api/actions/set-server-identity", { name, description });
    if (ok) void load();
    return ok;
  }
  const onPage = useSaveSource("identity", {
    count: changedFields,
    disabled: !name.trim(),
    save: onSave,
    discard: () => { if (identity) { setName(identity.name); setDescription(identity.description); } }
  });

  return (
    <section className="section-block">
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
          {!onPage && (
            <SaveBar
              dirty={changedFields > 0}
              busy={busy}
              onSave={() => void onSave()}
              onDiscard={() => { setName(identity.name); setDescription(identity.description); }}
              saveLabel={"Save identity"}
              disabled={!name.trim()}
            />
          )}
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

  async function onSave(): Promise<boolean> {
    let ok = true;
    if (welcomeDirty) {
      ok = await save("/api/actions/set-welcome-message-templates", { phone_template: phoneTemplate, email_template: emailTemplate });
    }
    if (ok && codeDirty) {
      ok = await save("/api/actions/set-login-code-message-template", { template: codeTemplate });
    }
    if (ok) void load();
    return ok;
  }

  function discard() {
    if (!identity) return;
    setPhoneTemplate(identity.welcome_message_phone_template ?? "");
    setEmailTemplate(identity.welcome_message_email_template ?? "");
    setCodeTemplate(identity.login_code_message_template ?? "");
  }
  const changedTemplates = identity === null ? 0
    : Number(phoneTemplate !== (identity.welcome_message_phone_template ?? ""))
      + Number(emailTemplate !== (identity.welcome_message_email_template ?? ""))
      + Number(codeDirty);
  const onPage = useSaveSource("messages", {
    count: changedTemplates,
    disabled: codeTemplateInvalid,
    save: onSave,
    discard
  });

  return (
    <section className="section-block">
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
          {!onPage && (
            <SaveBar
              dirty={welcomeDirty || codeDirty}
              busy={busy}
              onSave={() => void onSave()}
              onDiscard={discard}
              saveLabel={"Save templates"}
              disabled={codeTemplateInvalid}
            />
          )}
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
