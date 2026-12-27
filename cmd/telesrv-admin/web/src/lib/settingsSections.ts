// The Settings page's sections. Seven pages instead of the old 27 entries:
// each page stacks the former sections as sub-headings, and every sub-heading
// keeps its old id as its anchor, so an old link (?section=calls) still lands
// on the same settings (?section=calls-and-features#calls).

// groupSlug is a .env group's id in the URL ("Storage & Media" ->
// "storage-and-media"); it is also the group's anchor on its page.
export function groupSlug(title: string): string {
  return title.toLowerCase().replace(/&/g, " and ").replace(/\([^)]*\)/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
}

// The sub-headings drawn by the page itself rather than from a .env group.
export type BuiltInPart = "status" | "identity" | "signin" | "messages";

export const BUILT_IN_PARTS: Record<BuiltInPart, string> = {
  status: "Status",
  identity: "Identity",
  signin: "Sign-in method",
  messages: "Login messages"
};

export type SettingsSection = {
  id: string;
  label: string;
  // Anchors in page order: built-in parts and .env group slugs.
  parts: string[];
};

export const SETTINGS_SECTIONS: SettingsSection[] = [
  {
    id: "general",
    label: "General",
    parts: ["status", "identity", "server-and-network", "public-links-and-branding", "public-web-listener", "updates"]
  },
  {
    id: "sign-in",
    label: "Sign-in and accounts",
    parts: ["signin", "messages", "telegram-login", "passkey-login", "accounts-and-security", "moderation-verification-and-rating"]
  },
  {
    id: "calls-and-features",
    label: "Calls and features",
    parts: ["calls", "live-streaming", "maps", "client-features"]
  },
  {
    id: "ai-and-speech",
    label: "AI and speech",
    parts: ["ai-features", "voice-transcription", "on-device-speech-models"]
  },
  {
    id: "premium-and-payments",
    label: "Premium and payments",
    parts: ["premium-limits", "premium-and-stars", "monetization", "crypto-payments"]
  },
  {
    id: "storage-and-data",
    label: "Storage and data",
    parts: ["storage-and-media", "database", "geoip"]
  },
  {
    id: "admin-and-integrations",
    label: "Admin and integrations",
    parts: ["admin-panel", "bot-api-gateway"]
  }
];

// A .env group no section names (one added to .env.example later) is still
// shown: on this extra page, listed only when such a group exists.
export const OTHER_SECTION: SettingsSection = { id: "other", label: "Other settings", parts: [] };

export const DEFAULT_SECTION = "general";

const sectionIds = new Set([...SETTINGS_SECTIONS.map((s) => s.id), OTHER_SECTION.id]);
const partOwner = new Map<string, string>();
for (const section of SETTINGS_SECTIONS) {
  for (const part of section.parts) partOwner.set(part, section.id);
}

export function isBuiltInPart(part: string): part is BuiltInPart {
  return Object.prototype.hasOwnProperty.call(BUILT_IN_PARTS, part);
}

/** The section a part (built-in id or .env group slug) is drawn on. */
export function sectionOfPart(part: string): string {
  return partOwner.get(part) ?? OTHER_SECTION.id;
}

export function sectionById(id: string): SettingsSection | undefined {
  return SETTINGS_SECTIONS.find((s) => s.id === id) ?? (id === OTHER_SECTION.id ? OTHER_SECTION : undefined);
}

export type SettingsPlace = { section: string; anchor: string };

// resolvePlace reads ?section= and the #hash. A current section id is kept;
// an old one (a former section, now a sub-heading) becomes its new section
// with the old id as the anchor. An id nobody knows goes to "other", where
// the page says the section does not exist unless it is a new .env group.
export function resolvePlace(rawSection: string | null, rawHash: string): SettingsPlace {
  const raw = (rawSection ?? "").trim();
  const hash = rawHash.replace(/^#/, "").trim();
  if (raw && sectionIds.has(raw)) return { section: raw, anchor: hash };
  if (raw) return { section: sectionOfPart(raw), anchor: raw };
  if (hash && partOwner.has(hash)) return { section: sectionOfPart(hash), anchor: hash };
  return { section: DEFAULT_SECTION, anchor: hash };
}

/** The address of a place, as a path for navigate(). */
export function placeHref(place: SettingsPlace): string {
  const query = place.section === DEFAULT_SECTION ? "" : `?section=${encodeURIComponent(place.section)}`;
  return `/server-settings${query}${place.anchor ? `#${encodeURIComponent(place.anchor)}` : ""}`;
}

/** The DOM id of a part's sub-heading block. */
export function partDomId(part: string): string {
  return `settings-part-${part}`;
}
