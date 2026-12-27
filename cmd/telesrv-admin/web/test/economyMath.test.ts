import { describe, expect, it } from "vitest";
import { checkNewPlan, grantAllTotal, perMonthPrice } from "../src/pages/economyMath";

describe("grantAllTotal", () => {
  it("multiplies reach by the amount", () => {
    expect(grantAllTotal(1204, 50)).toBe(60200);
  });
  it("is 0 until both numbers are known", () => {
    expect(grantAllTotal(0, 50)).toBe(0);
    expect(grantAllTotal(10, 0)).toBe(0);
    expect(grantAllTotal(NaN, 5)).toBe(0);
  });
});

describe("perMonthPrice", () => {
  it("spreads the price over the months", () => {
    expect(perMonthPrice(3, 795)).toBe(265);
    expect(perMonthPrice(0, 795)).toBe(0);
  });
});

describe("checkNewPlan", () => {
  const plans = [{ Months: 1, DurationDays: 30 }, { Months: 3, DurationDays: 90 }];
  it("flags a duplicate month count and duration", () => {
    expect(checkNewPlan(plans, "3", "90", "700")).toEqual({ monthsTaken: true, daysTaken: true, complete: true });
  });
  it("accepts a new plan", () => {
    expect(checkNewPlan(plans, "6", "180", "1400")).toEqual({ monthsTaken: false, daysTaken: false, complete: true });
  });
  it("is incomplete while a field is empty or not a whole positive number", () => {
    expect(checkNewPlan(plans, "", "180", "1400").complete).toBe(false);
    expect(checkNewPlan(plans, "6", "0", "1400").complete).toBe(false);
    expect(checkNewPlan(plans, "6", "180", "1.5").complete).toBe(false);
  });
});
