import { describe, expect, it } from "vitest";
import { confirmTextMatches } from "../src/lib/confirmText";
import { channelKind, formatDateValue, formatNumber, formatShortDay } from "../src/lib/format";
import type { ChannelRow } from "../src/types";

describe("fixed English dates", () => {
  it("writes day, short month, year and 24-hour time whatever the browser locale", () => {
    expect(formatDateValue(new Date(2026, 11, 26, 23, 53))).toBe("26 Dec 2026, 23:53");
    expect(formatDateValue(new Date(2026, 5, 9, 7, 5))).toBe("9 Jun 2026, 07:05");
    expect(formatDateValue(new Date(2026, 5, 9, 7, 5), false)).toBe("9 Jun 2026");
  });

  it("leaves the year out of a short day only in the current year", () => {
    const now = new Date();
    expect(formatShortDay(new Date(now.getFullYear(), 0, 19))).toBe("19 Jan");
    expect(formatShortDay(new Date(now.getFullYear() - 1, 0, 19))).toBe(`19 Jan ${now.getFullYear() - 1}`);
  });

  it("returns nothing for an invalid date", () => {
    expect(formatDateValue(new Date("nope"))).toBe("");
  });
});

describe("numbers", () => {
  it("groups with commas", () => {
    expect(formatNumber(1234567)).toBe("1,234,567");
  });
});

describe("channelKind", () => {
  const base = { Broadcast: false, Megagroup: false, Forum: false } as ChannelRow;
  it("calls a supergroup a group", () => {
    expect(channelKind({ ...base, Megagroup: true })).toBe("Group");
    expect(channelKind({ ...base, Megagroup: true, Forum: true })).toBe("Group (forum)");
    expect(channelKind({ ...base, Broadcast: true })).toBe("Channel");
  });
});

describe("type-to-confirm", () => {
  it("ignores case, a leading @ and digit grouping", () => {
    expect(confirmTextMatches("@Alice", "@alice")).toBe(true);
    expect(confirmTextMatches("alice", "@alice")).toBe(true);
    expect(confirmTextMatches("1250", "1,250")).toBe(true);
    expect(confirmTextMatches("1 250", "1,250")).toBe(true);
  });

  it("rejects anything else, and an empty entry", () => {
    expect(confirmTextMatches("alic", "@alice")).toBe(false);
    expect(confirmTextMatches("", "")).toBe(false);
    expect(confirmTextMatches("1251", "1,250")).toBe(false);
  });
});
