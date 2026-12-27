import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import {
  BUILT_IN_PARTS,
  SETTINGS_SECTIONS,
  groupSlug,
  placeHref,
  resolvePlace,
  sectionOfPart
} from "../src/lib/settingsSections";

// The .env groups as the server reads them: "## Title -- description" lines
// (internal/procctl groupHeaderRe), a header's wrapped lines excluded.
function envExampleTitles(): string[] {
  const text = readFileSync(new URL("../../../../.env.example", import.meta.url), "utf8");
  const titles: string[] = [];
  let inHeader = false;
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    const header = /^##\s*(.+?)\s*--\s*(.+)$/.exec(line);
    if (header && !inHeader) {
      titles.push(header[1].trim());
      inHeader = true;
      continue;
    }
    inHeader = inHeader && line.startsWith("##");
  }
  return titles;
}

// Drawn under Sign-in method's Advanced part, not as sub-headings of their own.
const SIGN_IN_GROUPS = ["Phone Login Codes", "Email Login & Signup", "SMTP (Outgoing Email)"];

describe("settings sections", () => {
  it("place every .env group of .env.example on a section", () => {
    const titles = envExampleTitles();
    expect(titles.length).toBeGreaterThan(20);
    const unplaced = titles
      .filter((title) => !SIGN_IN_GROUPS.includes(title))
      .filter((title) => sectionOfPart(groupSlug(title)) === "other");
    expect(unplaced).toEqual([]);
  });

  it("name every part once", () => {
    const parts = SETTINGS_SECTIONS.flatMap((s) => s.parts);
    expect(new Set(parts).size).toBe(parts.length);
    for (const part of Object.keys(BUILT_IN_PARTS)) expect(parts).toContain(part);
  });

  it("keep section ids apart from the old section ids they replace", () => {
    const parts = new Set(SETTINGS_SECTIONS.flatMap((s) => s.parts));
    for (const section of SETTINGS_SECTIONS) expect(parts.has(section.id)).toBe(false);
  });

  it("slug group titles the way old links did", () => {
    expect(groupSlug("Storage & Media")).toBe("storage-and-media");
    expect(groupSlug("Telegram Login (OpenID Connect)")).toBe("telegram-login");
    expect(groupSlug("Moderation, Verification & Rating")).toBe("moderation-verification-and-rating");
  });
});

describe("resolvePlace", () => {
  it("opens General by default", () => {
    expect(resolvePlace(null, "")).toEqual({ section: "general", anchor: "" });
  });

  it("keeps a current section and its sub-heading", () => {
    expect(resolvePlace("calls-and-features", "#maps")).toEqual({ section: "calls-and-features", anchor: "maps" });
  });

  it("moves an old section to its new section and anchor", () => {
    expect(resolvePlace("calls", "")).toEqual({ section: "calls-and-features", anchor: "calls" });
    expect(resolvePlace("signin", "")).toEqual({ section: "sign-in", anchor: "signin" });
    expect(resolvePlace("status", "")).toEqual({ section: "general", anchor: "status" });
    expect(resolvePlace("storage-and-media", "")).toEqual({ section: "storage-and-data", anchor: "storage-and-media" });
    expect(resolvePlace("crypto-payments", "#ignored")).toEqual({ section: "premium-and-payments", anchor: "crypto-payments" });
  });

  it("finds a sub-heading named only by the hash", () => {
    expect(resolvePlace(null, "#status")).toEqual({ section: "general", anchor: "status" });
    expect(resolvePlace(null, "#geoip")).toEqual({ section: "storage-and-data", anchor: "geoip" });
  });

  it("sends an unknown id to the extra page, which may hold a new .env group", () => {
    expect(resolvePlace("brand-new-group", "")).toEqual({ section: "other", anchor: "brand-new-group" });
  });
});

describe("placeHref", () => {
  it("leaves General out of the query", () => {
    expect(placeHref({ section: "general", anchor: "status" })).toBe("/server-settings#status");
    expect(placeHref({ section: "sign-in", anchor: "signin" })).toBe("/server-settings?section=sign-in#signin");
    expect(placeHref({ section: "ai-and-speech", anchor: "" })).toBe("/server-settings?section=ai-and-speech");
  });
});
