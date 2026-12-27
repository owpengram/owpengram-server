import { describe, expect, it } from "vitest";
import { accountConfirmText, accountStatus } from "../src/lib/accountStatus";

describe("accountStatus", () => {
  it("shows only the moderation state", () => {
    expect(accountStatus({ Frozen: false, Scam: false, Fake: false })).toBe("Active");
    expect(accountStatus({ Frozen: true, Scam: true, Fake: false })).toBe("Frozen");
    expect(accountStatus({ Frozen: false, Scam: true, Fake: false })).toBe("Scam");
    expect(accountStatus({ Frozen: false, Scam: false, Fake: true })).toBe("Fake");
    expect(accountStatus({ Frozen: true, Scam: false, Fake: false, Deleted: true })).toBe("Deleted");
  });
});

describe("accountConfirmText", () => {
  it("prefers the @username, then the name, then the ID", () => {
    expect(accountConfirmText({ ID: 7, Username: "alice", FirstName: "Alice" })).toBe("@alice");
    expect(accountConfirmText({ ID: 7, Username: "@bob" })).toBe("@bob");
    expect(accountConfirmText({ ID: 7, Username: "", FirstName: "Ann", LastName: "Lee" })).toBe("Ann Lee");
    expect(accountConfirmText({ ID: 7 })).toBe("7");
  });
});
