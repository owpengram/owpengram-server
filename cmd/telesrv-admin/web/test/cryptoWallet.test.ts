import { describe, expect, it } from "vitest";
import { isEvmAddress, recoveryWords, settingsPayload, short } from "../src/lib/cryptoWallet";

describe("crypto wallet page helpers", () => {
  it("sends only the changed settings with the version the page showed", () => {
    const body = settingsPayload(4, {
      packages: { mode: "set", value: " 100:1.99,500:8.99 " },
      rates: { mode: "keep", value: "ETH:9" },
      rpc_url: { mode: "env", value: "https://ignored" },
      auto_sweep_to: { mode: "set", value: "" }
    });
    expect(body).toEqual({
      expected_version: 4,
      packages: { mode: "set", value: "100:1.99,500:8.99" },
      rpc_url: { mode: "env", value: "" },
      auto_sweep_to: { mode: "set", value: "" }
    });
  });

  it("never carries key material: no xpub, seed or private key field", () => {
    const body = settingsPayload(0, { chains: { mode: "set", value: "sepolia" } });
    expect(Object.keys(body).sort()).toEqual(["chains", "expected_version"]);
  });

  it("checks the destination shape", () => {
    expect(isEvmAddress("0x000000000000000000000000000000000000dEaD")).toBe(true);
    expect(isEvmAddress(" 0x000000000000000000000000000000000000dead ")).toBe(true);
    expect(isEvmAddress("0x123")).toBe(false);
    expect(isEvmAddress("000000000000000000000000000000000000dEaD00")).toBe(false);
    expect(isEvmAddress("0xZZ0000000000000000000000000000000000dEaD")).toBe(false);
  });

  it("splits a recovery phrase into words and shortens long values", () => {
    expect(recoveryWords("  abandon  ability\nable ")).toEqual(["abandon", "ability", "able"]);
    expect(short("0x000000000000000000000000000000000000dEaD")).toBe("0x00000000…00dEaD");
    expect(short("short")).toBe("short");
  });
});
