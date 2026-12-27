import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import type { ReactNode } from "react";
import { SaveBar, plural } from "./kit";

// One save bar per settings page. A page stacks several forms (the .env
// fields, the server identity, the login messages, the sign-in method...);
// each form registers what it has changed and how to save it, and the page
// draws a single bar that saves them all, in turn, stopping at the first
// refusal. A form rendered outside a PageSave (the Storage page's settings
// tab) gets no registry and draws its own bar, as before.

export type SaveSource = {
  // How many changes the form holds; 0 = nothing to save.
  count: number;
  // Save stays off while a changed form is invalid.
  disabled?: boolean;
  // Save stays off whatever the count (a value the form shows as an error).
  blocking?: boolean;
  // The change only takes effect after a server restart.
  restart?: boolean;
  save: () => Promise<boolean>;
  discard: () => void;
};

type Entry = Omit<SaveSource, "save" | "discard"> & {
  // Read at the moment Save is pressed, so a reload caused by an earlier
  // form's save cannot swap a later form's pending values for fresh ones.
  current: () => Pick<SaveSource, "save" | "discard">;
};

type Registry = { set: (id: string, entry: Entry | null) => void };

const SaveRegistry = createContext<Registry | null>(null);

/**
 * useSaveSource registers a form with the page's save bar. It returns true
 * when there is one; false means the caller draws its own SaveBar.
 */
export function useSaveSource(id: string, source: SaveSource): boolean {
  const registry = useContext(SaveRegistry);
  const ref = useRef(source);
  ref.current = source;
  const { count, disabled, blocking, restart } = source;
  useEffect(() => {
    registry?.set(id, { count, disabled, blocking, restart, current: () => ({ save: ref.current.save, discard: ref.current.discard }) });
  }, [registry, id, count, disabled, blocking, restart]);
  useEffect(() => () => registry?.set(id, null), [registry, id]);
  return registry !== null;
}

/** PageSave wraps one settings page and draws its only save bar, after children. */
export function PageSave({ children, onSaved, footer }: { children: ReactNode; onSaved?: () => void; footer?: ReactNode }) {
  const [entries, setEntries] = useState<Record<string, Entry>>({});
  const [busy, setBusy] = useState(false);
  const set = useCallback((id: string, entry: Entry | null) => {
    setEntries((prev) => {
      if (!entry && !(id in prev)) return prev;
      const next = { ...prev };
      if (entry) next[id] = entry;
      else delete next[id];
      return next;
    });
  }, []);
  const registry = useMemo(() => ({ set }), [set]);

  const dirty = Object.values(entries).filter((e) => e.count > 0);
  const total = dirty.reduce((sum, e) => sum + e.count, 0);
  const restart = dirty.some((e) => e.restart);
  const disabled = dirty.some((e) => e.disabled) || Object.values(entries).some((e) => e.blocking);

  async function saveAll() {
    const saves = dirty.map((e) => e.current().save);
    setBusy(true);
    let saved = false;
    try {
      for (const save of saves) {
        if (!(await save())) break;
        saved = true;
      }
    } finally {
      setBusy(false);
      if (saved) onSaved?.();
    }
  }

  return (
    <SaveRegistry.Provider value={registry}>
      {children}
      {footer}
      <SaveBar
        dirty={total > 0}
        busy={busy}
        onSave={() => void saveAll()}
        onDiscard={() => dirty.forEach((e) => e.current().discard())}
        saveLabel={`Save ${plural(total, "change")}`}
        message={`${plural(total, "unsaved change")}${restart ? " · applies on the next restart" : ""}`}
        disabled={disabled}
      />
    </SaveRegistry.Provider>
  );
}

// The page's pending .env edits, shared by every .env form on it (the plain
// field lists, the storage panel, the sign-in Advanced part and the search
// results), so one key edited in two places is one change, saved in one
// update-server-env call.
//
// edits holds what the operator typed, by key; a key whose edit equals what
// .env holds is no change (it stays in edits only so a field being retyped
// keeps showing what was typed). initial is what .env holds ("" = not set).
export type EnvDraft = {
  edits: Record<string, string>;
  initial: Record<string, string>;
  set: (key: string, value: string) => void;
  unset: (key: string) => void;
  // The server's verdict on the pending edits: the key it refuses and why.
  check: { key?: string; error?: string } | null;
};

export const EnvDraftContext = createContext<EnvDraft | null>(null);

export function useEnvDraft(): EnvDraft | null {
  return useContext(EnvDraftContext);
}

/** The value a field shows: the edit, else what .env holds. */
export function draftValue(draft: EnvDraft, key: string): string {
  return key in draft.edits ? draft.edits[key] : draft.initial[key] ?? "";
}

/** The edits that differ from .env, ready for update-server-env. */
export function draftChanges(draft: Pick<EnvDraft, "edits" | "initial">): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [key, value] of Object.entries(draft.edits)) {
    if (value !== (draft.initial[key] ?? "")) out[key] = value;
  }
  return out;
}
