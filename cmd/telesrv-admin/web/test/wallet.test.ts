// The browser wallet against the Go implementation: the same mnemonic must
// give the same seed, xpubs, key id and addresses, and the same plan must
// give byte-identical signed transactions. The vectors are computed by Go
// (cmd/cryptopay-sweep TestWalletVectors) and committed.

import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { bytesToHex } from "@noble/hashes/utils.js";
import { fromXPub, isValidMnemonic, mnemonicProblem, newMnemonic, normalizeMnemonic, seedFromMnemonic, unlock } from "../src/lib/wallet/hd";
import { buildPlannedTx, checksumAddress, hexBytes, isChecksumValid, signTx, type PlanTx } from "../src/lib/wallet/evm";

interface VectorTx {
  index: number;
  from: string;
  kind: "token" | "native";
  symbol?: string;
  contract?: string;
  nonce: number;
  gas_price: string;
  gas: number;
  to: string;
  value: string;
  data: string;
  amount_raw: string;
  signing_hash: string;
  raw: string;
  hash: string;
}

const vectors = JSON.parse(
  readFileSync(new URL("../../../../internal/app/cryptopay/testdata/wallet-vectors.json", import.meta.url), "utf8")
) as {
  accounts: {
    mnemonic: string;
    passphrase: string;
    account: number;
    seed: string;
    account_xpub: string;
    external_xpub: string;
    key_id: string;
    addresses: string[];
  }[];
  sweep: {
    mnemonic: string;
    account: number;
    key_id: string;
    chain_id: number;
    to: string;
    tokens: { symbol: string; contract: string; decimals: number }[];
    transactions: VectorTx[];
  };
  eip155: { private_key: string; chain_id: number; tx: VectorTx };
};

function asPlanTx(v: VectorTx): PlanTx {
  return {
    index: v.index,
    from: v.from,
    kind: v.kind,
    symbol: v.symbol ?? "",
    contract: v.contract,
    decimals: 0,
    nonce: v.nonce,
    gas_price: v.gas_price,
    gas: v.gas,
    to: v.to,
    value: v.value,
    data: v.data,
    amount_raw: v.amount_raw,
    amount: "",
    fee_raw: ""
  };
}

describe("wallet vectors (Go <-> browser)", () => {
  it("has vectors", () => {
    expect(vectors.accounts.length).toBeGreaterThanOrEqual(5);
    expect(vectors.sweep.transactions.length).toBeGreaterThan(0);
  });

  for (const a of vectors.accounts) {
    it(`derives ${a.mnemonic.split(" ").slice(0, 2).join(" ")}… account ${a.account}${a.passphrase ? " with passphrase" : ""}`, () => {
      expect(bytesToHex(seedFromMnemonic(a.mnemonic, a.passphrase))).toBe(a.seed);
      const w = unlock(a.mnemonic, a.passphrase, a.account);
      try {
        const pub = w.publicWallet(a.addresses.length);
        expect(pub.accountXPub).toBe(a.account_xpub);
        expect(pub.externalXPub).toBe(a.external_xpub);
        expect(pub.keyId).toBe(a.key_id);
        expect(pub.addresses).toEqual(a.addresses);
      } finally {
        w.wipe();
      }
      // The server's view: the xpub alone gives the same key id and addresses.
      const server = fromXPub(a.account_xpub, a.addresses.length);
      expect(server.keyId).toBe(a.key_id);
      expect(server.account).toBe(a.account);
      expect(server.addresses).toEqual(a.addresses);
      expect(fromXPub(a.external_xpub, 1).keyId).toBe(a.key_id);
    });
  }

  it("signs the sweep byte-for-byte like Go", () => {
    const sw = vectors.sweep;
    const w = unlock(sw.mnemonic, "", sw.account);
    try {
      expect(w.keyId).toBe(sw.key_id);
      for (const v of sw.transactions) {
        const tx = buildPlannedTx(asPlanTx(v), sw.to, sw.tokens);
        const signed = w.withPrivateKey(v.index, (key, address) => {
          expect(address).toBe(v.from);
          return signTx(tx, key, BigInt(sw.chain_id));
        });
        expect(signed.signingHash).toBe(v.signing_hash);
        expect(signed.raw).toBe(v.raw);
        expect(signed.hash).toBe(v.hash);
      }
    } finally {
      w.wipe();
    }
  });

  it("signs the EIP-155 example", () => {
    const e = vectors.eip155;
    const v = e.tx;
    const tx = { nonce: BigInt(v.nonce), gasPrice: BigInt(v.gas_price), gas: BigInt(v.gas), to: hexBytes(v.to), value: BigInt(v.value), data: hexBytes(v.data) };
    const signed = signTx(tx, hexBytes(e.private_key), BigInt(e.chain_id));
    expect(signed.raw).toBe(v.raw);
    expect(signed.hash).toBe(v.hash);
    // The published EIP-155 example transaction.
    expect(signed.raw).toBe(
      "0xf86c098504a817c800825208943535353535353535353535353535353535353535880de0b6b3a76400008025a028ef61340bd939bc2195fe537567866003e1a15d3c71ff63e1590620aa636276a067cbe9d8997f761aecb703304b3800ccf555c9f3dc64214b297fb1966a3b6d83"
    );
  });
});

describe("plan checks", () => {
  const sw = vectors.sweep;
  const native = sw.transactions.find((t) => t.kind === "native")!;
  const token = sw.transactions.find((t) => t.kind === "token")!;

  it("refuses a plan that sends elsewhere", () => {
    const other = "0x1111111111111111111111111111111111111111";
    expect(() => buildPlannedTx(asPlanTx(native), other, sw.tokens)).toThrow(/does not match/);
    expect(() => buildPlannedTx(asPlanTx(token), other, sw.tokens)).toThrow(/does not match/);
    expect(() => buildPlannedTx({ ...asPlanTx(native), to: other }, sw.to, sw.tokens)).toThrow(/does not match/);
    expect(() => buildPlannedTx({ ...asPlanTx(token), contract: other, to: other }, sw.to, sw.tokens)).toThrow(/unknown token/);
    expect(() => buildPlannedTx({ ...asPlanTx(native), gas: 600000 }, sw.to, sw.tokens)).toThrow(/gas/);
    expect(() => buildPlannedTx({ ...asPlanTx(native), value: "1" }, sw.to, sw.tokens)).toThrow(/does not match/);
  });
});

describe("mnemonics", () => {
  it("generates valid 24-word phrases", () => {
    const m = newMnemonic();
    expect(m.split(" ")).toHaveLength(24);
    expect(isValidMnemonic(m)).toBe(true);
    expect(newMnemonic()).not.toBe(m);
  });

  it("normalizes and explains", () => {
    const m = vectors.accounts[0].mnemonic;
    expect(normalizeMnemonic(`  ${m.toUpperCase().replace(/ /g, "  \n")} `)).toBe(m);
    expect(mnemonicProblem(m)).toBe("");
    expect(mnemonicProblem(m.replace("junk", "test"))).toMatch(/checksum/);
    expect(mnemonicProblem(m.replace("junk", "xyzzy"))).toMatch(/word list/);
    expect(mnemonicProblem("test test")).toMatch(/12, 15/);
  });

  it("checks address checksums", () => {
    const a = vectors.accounts[0].addresses[0];
    expect(checksumAddress(a.toLowerCase())).toBe(a);
    expect(isChecksumValid(a)).toBe(true);
    expect(isChecksumValid(a.toLowerCase())).toBe(true);
    expect(isChecksumValid(a.replace("F", "f"))).toBe(false);
  });
});
