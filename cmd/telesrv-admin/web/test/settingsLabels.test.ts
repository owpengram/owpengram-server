import { describe, expect, it } from "vitest";
import { cleanEnvDescription, envKeyLabel, fieldDescriptions } from "../src/lib/envLabels";
import { auditActionLabel, auditTargetHref, isRoutineReason } from "../src/lib/auditLabels";

describe("envKeyLabel", () => {
  it("names a key for people", () => {
    expect(envKeyLabel("TELESRV_LOGIN_HISTORY_RETENTION")).toBe("Login history retention");
    expect(envKeyLabel("TELESRV_SMTP_HOST")).toBe("SMTP host");
    expect(envKeyLabel("TELESRV_GEOIP_CACHE_TTL")).toBe("GeoIP cache TTL");
    expect(envKeyLabel("TELESRV_LOGIN_HISTORY_ENABLE")).toBe("Login history");
  });
  it("reads a Premium pair as one limit with two audiences", () => {
    expect(envKeyLabel("TELESRV_CHANNELS_LIMIT_DEFAULT")).toBe("Channels limit (without Premium)");
    expect(envKeyLabel("TELESRV_CHANNELS_LIMIT_PREMIUM")).toBe("Channels limit (Premium)");
  });
  it("uses a written name where there is one", () => {
    expect(envKeyLabel("TELESRV_FROZEN_ACCOUNT_POLICY")).toBe("What freezing an account does");
  });
});

describe("cleanEnvDescription", () => {
  it("drops rulers, method names and double dashes", () => {
    expect(cleanEnvDescription("--- Login history (docs/a-b.md) --- Kept for 90 days.")).toBe("Kept for 90 days.");
    expect(cleanEnvDescription("Sent to the apps (help.getAppConfig), so they match.")).toBe("Sent to the apps, so they match.");
    expect(cleanEnvDescription("Stories up at once (story_expiring_limit_*): STORIES_TOO_MUCH.")).toBe("Stories up at once: STORIES_TOO_MUCH.");
    expect(cleanEnvDescription("Normally 2 -- no need to change it.")).toBe("Normally 2 — no need to change it.");
  });
  it("leaves plain text alone", () => {
    expect(cleanEnvDescription("Your server's public IP address.")).toBe("Your server's public IP address.");
  });
});

describe("fieldDescriptions", () => {
  it("shows a shared comment once", () => {
    expect(fieldDescriptions([
      { key: "A_DEFAULT", description: "Folders per account." },
      { key: "A_PREMIUM", description: "Folders per account." },
      { key: "B", description: "Other." }
    ])).toEqual(["Folders per account.", "", "Other."]);
  });
});

describe("auditActionLabel", () => {
  it("names known actions", () => {
    expect(auditActionLabel("account.set_frozen").label).toBe("Freeze or unfreeze");
    expect(auditActionLabel("account.set_frozen").area).toBe("Account");
  });
  it("falls back to the last part of the name", () => {
    expect(auditActionLabel("channel.set_title").label).toBe("Set title");
  });
});

describe("audit helpers", () => {
  it("recognises the routine placeholder", () => {
    expect(isRoutineReason("Routine edit (no reason given)")).toBe(true);
    expect(isRoutineReason("Spam wave")).toBe(false);
  });
  it("links accounts and chats", () => {
    expect(auditTargetHref("user", 42)).toBe("/accounts/42");
    expect(auditTargetHref("channel", 7)).toBe("/channels/7");
    expect(auditTargetHref("user", 9, "bot.export_token")).toBe("/bots/9");
    expect(auditTargetHref("server", 0)).toBe("");
  });
});
