import type { AccountRow } from "../types";

// accountStatus is an account's moderation state in one word, as the Status
// column shows it. Premium and Verified are not moderation states; they sit
// next to the name instead. Frozen wins over a label because it is what
// stops the account from working.
export function accountStatus(row: Pick<AccountRow, "Frozen" | "Scam" | "Fake"> & { Deleted?: boolean }): "Deleted" | "Frozen" | "Scam" | "Fake" | "Active" {
  if (row.Deleted) return "Deleted";
  if (row.Frozen) return "Frozen";
  if (row.Scam) return "Scam";
  if (row.Fake) return "Fake";
  return "Active";
}

// accountConfirmText is what an operator types to confirm an irreversible
// action on an account: its @username when it has one, else its name, else
// its numeric ID.
export function accountConfirmText(row: { ID: number; Username?: string; FirstName?: string; LastName?: string }): string {
  const username = (row.Username ?? "").trim().replace(/^@/, "");
  if (username) return `@${username}`;
  const name = `${row.FirstName ?? ""} ${row.LastName ?? ""}`.trim();
  return name || String(row.ID);
}
