// BIP39 / BIP32 for the admin wallet, entirely in the browser.
//
// The seed phrase and every private key exist only in memory, only while a
// wallet dialog is open: nothing here stores, logs or sends them. Only the
// account's extended PUBLIC key leaves the browser (to configure the
// server's watch-only receiver).
//
// Derivation matches the server (internal/app/cryptopay/hdkey) and the
// offline tool (cmd/cryptopay-sweep): BIP44 m/44'/60'/<account>' account
// key, deposit address i at m/44'/60'/<account>'/0/i. The shared test
// vectors (internal/app/cryptopay/testdata/wallet-vectors.json) prove the
// two implementations agree (web/test/wallet.test.ts).

import { HDKey } from "@scure/bip32";
import { generateMnemonic, mnemonicToSeedSync, validateMnemonic } from "@scure/bip39";
import { wordlist } from "@scure/bip39/wordlists/english.js";
import { sha256 } from "@noble/hashes/sha2.js";
import { bytesToHex, concatBytes } from "@noble/hashes/utils.js";
import { publicKeyToAddress } from "./evm";

export const HARDENED = 0x80000000;

// A new 24-word phrase (256 bits of entropy from crypto.getRandomValues).
export function newMnemonic(): string {
  return generateMnemonic(wordlist, 256);
}

// normalizeMnemonic folds case and whitespace, so a phrase typed with
// capitals, line breaks or double spaces still matches.
export function normalizeMnemonic(input: string): string {
  return input.normalize("NFKD").trim().toLowerCase().split(/\s+/).filter(Boolean).join(" ");
}

export function isValidMnemonic(input: string): boolean {
  const words = normalizeMnemonic(input);
  return validateMnemonic(words, wordlist);
}

// mnemonicProblem explains why a phrase is refused (unknown words first).
export function mnemonicProblem(input: string): string {
  const words = normalizeMnemonic(input).split(" ").filter(Boolean);
  if (words.length === 0) return "Enter the seed phrase.";
  const unknown = words.filter((w) => !wordlist.includes(w));
  if (unknown.length > 0) return `${unknown.length} word(s) are not in the BIP39 English word list.`;
  if (![12, 15, 18, 21, 24].includes(words.length)) return `A seed phrase has 12, 15, 18, 21 or 24 words, not ${words.length}.`;
  if (!validateMnemonic(words.join(" "), wordlist)) return "The checksum does not match: a word is wrong or out of order.";
  return "";
}

export function isWord(word: string): boolean {
  return wordlist.includes(word.trim().toLowerCase());
}

// keyIdOf is the server's name for a key: "evm:" + the first 16 bytes of
// sha256(chain code || compressed public key) of the external chain node
// m/44'/60'/a'/0 (hdkey.ExtendedPublicKey.ID).
export function keyIdOf(external: HDKey): string {
  if (!external.publicKey) throw new Error("no public key");
  return "evm:" + bytesToHex(sha256(concatBytes(external.chainCode as Uint8Array, external.publicKey)).slice(0, 16));
}

export interface PublicWallet {
  account: number;
  accountXPub: string;
  externalXPub: string;
  keyId: string;
  addresses: string[];
}

// An unlocked wallet: the account's private node, kept only for the
// duration of one signing step. Call wipe() when done.
export class UnlockedWallet {
  readonly account: number;
  readonly accountXPub: string;
  readonly keyId: string;
  private external: HDKey | null;
  private accountNode: HDKey | null;

  constructor(accountNode: HDKey, external: HDKey, account: number) {
    this.account = account;
    this.accountNode = accountNode;
    this.external = external;
    this.accountXPub = accountNode.publicExtendedKey;
    this.keyId = keyIdOf(external);
  }

  address(index: number): string {
    const child = this.node().deriveChild(index);
    try {
      return publicKeyToAddress(child.publicKey!);
    } finally {
      child.wipePrivateData();
    }
  }

  // withPrivateKey hands the deposit key of index to fn and wipes it after.
  withPrivateKey<T>(index: number, fn: (privateKey: Uint8Array, address: string) => T): T {
    const child = this.node().deriveChild(index);
    try {
      if (!child.privateKey) throw new Error("no private key");
      return fn(child.privateKey, publicKeyToAddress(child.publicKey!));
    } finally {
      child.wipePrivateData();
    }
  }

  publicWallet(count: number): PublicWallet {
    const addresses: string[] = [];
    for (let i = 0; i < count; i++) addresses.push(this.address(i));
    return { account: this.account, accountXPub: this.accountXPub, externalXPub: this.node().publicExtendedKey, keyId: this.keyId, addresses };
  }

  wipe() {
    this.external?.wipePrivateData();
    this.accountNode?.wipePrivateData();
    this.external = null;
    this.accountNode = null;
  }

  private node(): HDKey {
    if (!this.external) throw new Error("the wallet is locked");
    return this.external;
  }
}

// seedFromMnemonic is the BIP39 seed (PBKDF2-HMAC-SHA512, 2048 rounds).
export function seedFromMnemonic(mnemonic: string, passphrase = ""): Uint8Array {
  const words = normalizeMnemonic(mnemonic);
  const problem = mnemonicProblem(words);
  if (problem) throw new Error(problem);
  return mnemonicToSeedSync(words, passphrase);
}

// unlock derives the account m/44'/60'/<account>' from a phrase. The seed
// and master key are wiped before returning.
export function unlock(mnemonic: string, passphrase: string, account: number): UnlockedWallet {
  if (!Number.isInteger(account) || account < 0 || account >= HARDENED) throw new Error("bad account number");
  const seed = seedFromMnemonic(mnemonic, passphrase);
  const master = HDKey.fromMasterSeed(seed);
  seed.fill(0);
  try {
    const accountNode = master.derive(`m/44'/60'/${account}'`);
    const external = accountNode.deriveChild(0);
    return new UnlockedWallet(accountNode, external, account);
  } finally {
    master.wipePrivateData();
  }
}

// fromXPub is the public side of an account (depth 3) or external chain
// (depth 4) key -- what the server derives addresses from.
export function fromXPub(xpub: string, count = 1): PublicWallet {
  const key = HDKey.fromExtendedKey(xpub.trim());
  let external = key;
  let account = -1;
  if (key.depth === 3) {
    external = key.deriveChild(0);
    account = key.index >= HARDENED ? key.index - HARDENED : -1;
  } else if (key.depth !== 4) {
    throw new Error("the xpub must be an account (depth 3) or external chain (depth 4) key");
  }
  const addresses: string[] = [];
  for (let i = 0; i < count; i++) addresses.push(publicKeyToAddress(external.deriveChild(i).publicKey!));
  return { account, accountXPub: key.depth === 3 ? key.publicExtendedKey : "", externalXPub: external.publicExtendedKey, keyId: keyIdOf(external), addresses };
}

// pickConfirmWords chooses n distinct word positions (1-based) to ask back.
export function pickConfirmWords(total: number, n: number): number[] {
  const picked = new Set<number>();
  const buf = new Uint32Array(1);
  while (picked.size < Math.min(n, total)) {
    crypto.getRandomValues(buf);
    picked.add((buf[0] % total) + 1);
  }
  return [...picked].sort((a, b) => a - b);
}
