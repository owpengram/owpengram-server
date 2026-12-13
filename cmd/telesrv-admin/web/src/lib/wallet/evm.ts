// Ethereum legacy (EIP-155) transactions for the admin wallet's sweep,
// byte-compatible with internal/app/cryptopay/evm (the server checks what
// the browser signs) and cmd/cryptopay-sweep (the offline signer).

import { secp256k1 } from "@noble/curves/secp256k1.js";
import { keccak_256 } from "@noble/hashes/sha3.js";
import { bytesToHex, concatBytes, hexToBytes, utf8ToBytes } from "@noble/hashes/utils.js";

export const NATIVE_TRANSFER_GAS = 21000n;
export const MAX_SWEEP_GAS = 500000n;

export function strip0x(hex: string): string {
  return hex.startsWith("0x") || hex.startsWith("0X") ? hex.slice(2) : hex;
}

export function hexBytes(hex: string): Uint8Array {
  const h = strip0x(hex.trim());
  if (h.length % 2 !== 0 || !/^[0-9a-fA-F]*$/.test(h)) throw new Error(`not hex: ${hex.slice(0, 12)}`);
  return hexToBytes(h);
}

export function toHex(bytes: Uint8Array): string {
  return "0x" + bytesToHex(bytes);
}

// EIP-55 mixed-case checksum of a 20-byte address.
export function checksumAddress(address: string): string {
  const lower = strip0x(address.trim()).toLowerCase();
  if (!/^[0-9a-f]{40}$/.test(lower)) throw new Error("not a 0x address");
  const hash = bytesToHex(keccak_256(utf8ToBytes(lower)));
  let out = "0x";
  for (let i = 0; i < 40; i++) {
    out += parseInt(hash[i], 16) >= 8 ? lower[i].toUpperCase() : lower[i];
  }
  return out;
}

export function isAddress(address: string): boolean {
  return /^0x[0-9a-fA-F]{40}$/.test(address.trim());
}

// isChecksumValid is true for all-lower/all-upper addresses (no checksum)
// and for correctly mixed-case ones.
export function isChecksumValid(address: string): boolean {
  const a = address.trim();
  if (!isAddress(a)) return false;
  const body = a.slice(2);
  if (body === body.toLowerCase() || body === body.toUpperCase()) return true;
  return checksumAddress(a) === a;
}

export function addressBytes(address: string): Uint8Array {
  if (!isAddress(address)) throw new Error("not a 0x address");
  return hexToBytes(strip0x(address.trim()).toLowerCase());
}

export function sameAddress(a: string, b: string): boolean {
  return strip0x(a.trim()).toLowerCase() === strip0x(b.trim()).toLowerCase();
}

export function publicKeyToAddress(publicKey: Uint8Array): string {
  const uncompressed = secp256k1.Point.fromBytes(publicKey).toBytes(false);
  return checksumAddress(bytesToHex(keccak_256(uncompressed.subarray(1)).subarray(12)));
}

// --- RLP -------------------------------------------------------------------

type RLPItem = Uint8Array | RLPItem[];

function encodeLength(len: number, offset: number): Uint8Array {
  if (len < 56) return Uint8Array.of(offset + len);
  const bytes = bigToBytes(BigInt(len));
  return concatBytes(Uint8Array.of(offset + 55 + bytes.length), bytes);
}

export function rlpEncode(item: RLPItem): Uint8Array {
  if (item instanceof Uint8Array) {
    if (item.length === 1 && item[0] < 0x80) return item;
    return concatBytes(encodeLength(item.length, 0x80), item);
  }
  const body = concatBytes(...item.map(rlpEncode));
  return concatBytes(encodeLength(body.length, 0xc0), body);
}

// bigToBytes is the minimal big-endian encoding (0 -> empty).
export function bigToBytes(n: bigint): Uint8Array {
  if (n < 0n) throw new Error("negative");
  if (n === 0n) return new Uint8Array(0);
  let hex = n.toString(16);
  if (hex.length % 2) hex = "0" + hex;
  return hexToBytes(hex);
}

function trimZeros(b: Uint8Array): Uint8Array {
  let i = 0;
  while (i < b.length && b[i] === 0) i++;
  return b.subarray(i);
}

// --- transactions ----------------------------------------------------------

export interface LegacyTx {
  nonce: bigint;
  gasPrice: bigint;
  gas: bigint;
  to: Uint8Array; // 20 bytes
  value: bigint;
  data: Uint8Array;
}

function baseFields(tx: LegacyTx): RLPItem[] {
  return [bigToBytes(tx.nonce), bigToBytes(tx.gasPrice), bigToBytes(tx.gas), tx.to, bigToBytes(tx.value), tx.data];
}

// signingHash is keccak256(rlp([nonce, gasPrice, gas, to, value, data, chainId, 0, 0])).
export function signingHash(tx: LegacyTx, chainId: bigint): Uint8Array {
  return keccak_256(rlpEncode([...baseFields(tx), bigToBytes(chainId), new Uint8Array(0), new Uint8Array(0)]));
}

export interface SignedTx {
  raw: string;
  hash: string;
  signingHash: string;
}

// signTx signs with RFC 6979 deterministic nonces and low-S (the same
// signature Go's decred SignCompact produces).
export function signTx(tx: LegacyTx, privateKey: Uint8Array, chainId: bigint): SignedTx {
  const hash = signingHash(tx, chainId);
  const sig = secp256k1.sign(hash, privateKey, { prehash: false, lowS: true, format: "recovered", extraEntropy: false });
  const recovery = BigInt(sig[0]);
  const r = trimZeros(sig.subarray(1, 33));
  const s = trimZeros(sig.subarray(33, 65));
  const v = chainId * 2n + 35n + recovery;
  const raw = rlpEncode([...baseFields(tx), bigToBytes(v), r, s]);
  return { raw: toHex(raw), hash: toHex(keccak_256(raw)), signingHash: toHex(hash) };
}

const transferSelector = "a9059cbb";

// erc20TransferData is transfer(to, amount) call data.
export function erc20TransferData(to: string, amount: bigint): Uint8Array {
  const addr = strip0x(to).toLowerCase().padStart(64, "0");
  const amt = amount.toString(16).padStart(64, "0");
  if (amt.length > 64) throw new Error("amount too large");
  return hexToBytes(transferSelector + addr + amt);
}

// --- the sweep plan ---------------------------------------------------------

export interface PlanTx {
  index: number;
  from: string;
  kind: "token" | "native";
  symbol: string;
  contract?: string;
  decimals: number;
  nonce: number;
  gas_price: string;
  gas: number;
  to: string;
  value: string;
  data: string;
  amount_raw: string;
  amount: string;
  fee_raw: string;
}

export interface PlanToken {
  symbol: string;
  contract?: string;
  decimals: number;
}

// buildPlannedTx rebuilds one transaction of the server's plan from the
// destination the OPERATOR typed and the amounts, and refuses it unless the
// server's to/value/data are exactly that: a native transfer to the
// destination, or transfer(destination, amount) on a token contract of the
// plan. A tampered plan cannot redirect coins through this function.
export function buildPlannedTx(p: PlanTx, destination: string, tokens: PlanToken[]): LegacyTx {
  const dest = addressBytes(destination);
  const amount = BigInt(p.amount_raw);
  const gas = BigInt(p.gas);
  const gasPrice = BigInt(p.gas_price);
  if (amount <= 0n) throw new Error(`transaction from #${p.index}: nothing to send`);
  if (gas <= 0n || gas > MAX_SWEEP_GAS || gasPrice <= 0n) throw new Error(`transaction from #${p.index}: gas out of range`);
  let tx: LegacyTx;
  if (p.kind === "native") {
    if (gas !== NATIVE_TRANSFER_GAS) throw new Error(`transaction from #${p.index}: a plain transfer uses 21000 gas`);
    tx = { nonce: BigInt(p.nonce), gasPrice, gas, to: dest, value: amount, data: new Uint8Array(0) };
  } else if (p.kind === "token") {
    const token = tokens.find((t) => t.contract && p.contract && sameAddress(t.contract, p.contract));
    if (!token) throw new Error(`transaction from #${p.index}: unknown token contract`);
    tx = { nonce: BigInt(p.nonce), gasPrice, gas, to: addressBytes(token.contract!), value: 0n, data: erc20TransferData(destination, amount) };
  } else {
    throw new Error(`transaction from #${p.index}: unknown kind`);
  }
  if (!sameAddress(toHex(tx.to), p.to) || BigInt(p.value) !== tx.value || strip0x(p.data).toLowerCase() !== bytesToHex(tx.data)) {
    throw new Error(`transaction from #${p.index} does not match the destination you entered: refusing to sign`);
  }
  return tx;
}
