import { describe, expect, it } from "vitest";
import { ratingName } from "../src/pages/accountRatingName";

describe("ratingName", () => {
  it("shows the full name, not just the first name", () => {
    expect(ratingName({ FirstName: "Ada", LastName: "Lovelace", Username: "ada", UserID: "7" })).toBe("Ada Lovelace");
  });

  it("falls back to the username, then the id", () => {
    expect(ratingName({ FirstName: "", LastName: "", Username: "ada", UserID: "7" })).toBe("@ada");
    expect(ratingName({ FirstName: "", Username: "", UserID: "7" })).toBe("User 7");
  });

  it("does not leave a stray space when one half is missing", () => {
    expect(ratingName({ FirstName: "", LastName: "Lovelace", Username: "", UserID: "7" })).toBe("Lovelace");
  });
});
