import { describe, expect, it } from "vitest";
import { loginErrorText } from "../src/pages/loginError";

class FakeAPIError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

describe("loginErrorText", () => {
  it("turns the server's 401 into one plain sentence", () => {
    expect(loginErrorText(new FakeAPIError(401, "invalid credential"))).toBe("Wrong username or password.");
  });
  it("keeps other failures' own text", () => {
    expect(loginErrorText(new FakeAPIError(403, "origin is not allowed"))).toBe("origin is not allowed");
    expect(loginErrorText(new Error("Failed to fetch"))).toBe("Failed to fetch");
  });
});
