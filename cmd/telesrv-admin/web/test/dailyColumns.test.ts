import { describe, expect, it } from "vitest";
import { DAILY_COLUMNS, defaultDailyColumns, loadDailyColumns, saveDailyColumns, toggleDailyColumn } from "../src/pages/dashboardHistory";

function memoryStore(initial: Record<string, string> = {}) {
  const data = new Map(Object.entries(initial));
  return { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => void data.set(k, v), data };
}

describe("day-by-day columns", () => {
  it("shows six figure columns by default (eight with Day and Notes)", () => {
    expect(defaultDailyColumns()).toHaveLength(6);
  });

  it("remembers a choice and drops unknown keys", () => {
    const store = memoryStore();
    saveDailyColumns(["messages", "calls"], store);
    expect(loadDailyColumns(store)).toEqual(["messages", "calls"]);
    const stale = memoryStore({ "owpengram.overview.dailyColumns": JSON.stringify(["gone", "calls"]) });
    expect(loadDailyColumns(stale)).toEqual(["calls"]);
  });

  it("falls back to the defaults on garbage", () => {
    expect(loadDailyColumns(memoryStore({ "owpengram.overview.dailyColumns": "{" }))).toEqual(defaultDailyColumns());
    expect(loadDailyColumns(null)).toEqual(defaultDailyColumns());
  });

  it("toggles in table order and keeps at least one column", () => {
    const order = DAILY_COLUMNS.map((c) => c.key);
    const added = toggleDailyColumn(["calls", "peak"], "android");
    expect(added).toEqual(order.filter((k) => ["calls", "peak", "android"].includes(k)));
    expect(toggleDailyColumn(["calls"], "calls")).toEqual(["calls"]);
  });
});
