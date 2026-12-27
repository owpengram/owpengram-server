// loginErrorText is what the sign-in form says when a login fails. The server
// answers every bad username/password with one 401 (so the form cannot be
// used to find out which operators exist); that becomes one plain sentence.
// Anything else -- the server down, a proxy page, a blocked origin -- keeps
// its own text, because it is not the operator's typing that is wrong.
// Duck-typed on APIError's status so it stays importable without the DOM.
export function loginErrorText(err: unknown): string {
  if (err && typeof err === "object" && (err as { status?: unknown }).status === 401) return "Wrong username or password.";
  return err instanceof Error ? err.message : String(err);
}
