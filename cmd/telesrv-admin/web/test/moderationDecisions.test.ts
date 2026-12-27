import { describe, expect, it } from "vitest";
import {
  DECISION_GROUPS,
  DECISION_OPTIONS,
  countLabel,
  decisionButtonLabel,
  decisionIsSevere,
  decisionKindLabel
} from "../src/pages/moderationDecisions";

describe("moderation decisions", () => {
  it("puts every decision in one of the four groups, in order of severity", () => {
    const order = DECISION_OPTIONS.map((o) => DECISION_GROUPS.indexOf(o.group));
    expect(order.every((g) => g >= 0)).toBe(true);
    expect([...order].sort((a, b) => a - b)).toEqual(order);
    expect(DECISION_GROUPS).toEqual(["Dismiss", "Label", "Restrict", "Remove"]);
  });

  it("gives every decision a one-line consequence", () => {
    for (const o of DECISION_OPTIONS) {
      expect(o.consequence.length).toBeGreaterThan(10);
      expect(o.consequence).not.toContain("\n");
    }
  });

  it("only restrict and remove use the danger tone", () => {
    expect(decisionIsSevere("no_violation")).toBe(false);
    expect(decisionIsSevere("scam")).toBe(false);
    expect(decisionIsSevere("freeze")).toBe(true);
    expect(decisionIsSevere("delete_account")).toBe(true);
  });

  it("names the chosen action on the button", () => {
    expect(decisionButtonLabel("delete_account", false)).toBe("Delete account");
    expect(decisionButtonLabel("freeze", true)).toBe("Retry: freeze account");
  });

  it("marks deletions as irreversible and nothing else", () => {
    const irreversible = DECISION_OPTIONS.filter((o) => o.irreversible).map((o) => o.preset);
    expect(irreversible).toEqual(["delete_messages", "delete_account"]);
  });

  it("writes counts in the singular and plural", () => {
    expect(countLabel(1, "report")).toBe("1 report");
    expect(countLabel(3, "reporter")).toBe("3 reporters");
    expect(countLabel(1200, "report")).toBe("1,200 reports");
  });

  it("words decision kinds for people", () => {
    expect(decisionKindLabel("no_violation")).toBe("Dismissed: no violation");
    expect(decisionKindLabel("unknown_kind")).toBe("unknown_kind");
  });
});
