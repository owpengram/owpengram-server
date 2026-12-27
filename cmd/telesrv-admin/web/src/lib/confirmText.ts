function normalizeTyped(value: string): string {
  return value.trim().replace(/^@/, "").replace(/[\s,]/g, "").toLowerCase();
}

// confirmTextMatches is the type-to-confirm check of the destructive and mass
// dialogs: case does not matter, a leading @ is optional and digit grouping
// ("1,250" / "1 250") is ignored. An empty entry never matches.
export function confirmTextMatches(typed: string, expected: string): boolean {
  const got = normalizeTyped(typed);
  return got !== "" && got === normalizeTyped(expected);
}
