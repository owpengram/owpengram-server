import { displayUsername } from "../lib/format";
import type { AccountRatingRow } from "../types";

// ratingName is the account's full name, falling back to its @username and
// then its id, so a row never reads as a bare number when a name exists.
export function ratingName(row: Pick<AccountRatingRow, "FirstName" | "LastName" | "Username" | "UserID">): string {
  const full = `${row.FirstName || ""} ${row.LastName || ""}`.trim();
  return full || displayUsername(row.Username) || `User ${row.UserID}`;
}
