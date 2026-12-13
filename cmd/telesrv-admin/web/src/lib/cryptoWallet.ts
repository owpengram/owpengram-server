// Pure helpers of the crypto wallet page (pages/CryptoWallet.tsx).

export function short(value: string, head = 10, tail = 6): string {
  return value.length > head + tail + 1 ? `${value.slice(0, head)}…${value.slice(-tail)}` : value;
}

// isEvmAddress is the shape check only; the server checks the EIP-55
// checksum (the dry run shows its answer).
export function isEvmAddress(value: string): boolean {
  return /^0x[0-9a-fA-F]{40}$/.test(value.trim());
}

// "default" clears the panel's value: the built-in default applies.
export type FieldMode = "keep" | "set" | "default";
export type FieldState = { mode: FieldMode; value: string };

// settingsPayload is the cryptopay-settings action body: only the fields
// being changed, plus the settings version the page showed (optimistic
// locking).
export function settingsPayload(version: number, fields: Record<string, FieldState>): Record<string, unknown> {
  const out: Record<string, unknown> = { expected_version: version };
  for (const [name, f] of Object.entries(fields)) {
    if (f.mode === "keep") continue;
    out[name] = { mode: f.mode, value: f.mode === "set" ? f.value.trim() : "" };
  }
  return out;
}

// recoveryWords splits a recovery phrase for display.
export function recoveryWords(phrase: string): string[] {
  return phrase.trim().split(/\s+/).filter(Boolean);
}
