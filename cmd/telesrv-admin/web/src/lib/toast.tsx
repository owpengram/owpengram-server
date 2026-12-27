import { useEffect, useState } from "react";
import { CheckCircle2, CircleAlert, X } from "../components/icons";

// A small notice in the corner after a routine edit was saved: routine edits
// no longer open a dialog, so this is where the operator sees that the save
// went through (or why it did not). One live region, polite for success and
// assertive for errors.

type Toast = { id: number; text: string; tone: "good" | "danger" };

let nextID = 1;
let toasts: Toast[] = [];
const listeners = new Set<(list: Toast[]) => void>();

function emit() {
  for (const listener of listeners) listener(toasts);
}

export function showToast(text: string, tone: Toast["tone"] = "good") {
  const toast = { id: nextID++, text, tone };
  toasts = [...toasts.slice(-3), toast];
  emit();
  window.setTimeout(() => dismissToast(toast.id), tone === "danger" ? 9000 : 4000);
}

export function dismissToast(id: number) {
  toasts = toasts.filter((t) => t.id !== id);
  emit();
}

export function ToastHost() {
  const [list, setList] = useState<Toast[]>(toasts);
  useEffect(() => {
    listeners.add(setList);
    return () => {
      listeners.delete(setList);
    };
  }, []);
  return (
    <div className="toast-host">
      <div aria-live="polite" className="toast-stack">
        {list.filter((t) => t.tone === "good").map((t) => <ToastItem key={t.id} toast={t} />)}
      </div>
      <div aria-live="assertive" className="toast-stack">
        {list.filter((t) => t.tone === "danger").map((t) => <ToastItem key={t.id} toast={t} />)}
      </div>
    </div>
  );
}

function ToastItem({ toast }: { toast: Toast }) {
  return (
    <div className={`toast ${toast.tone}`} role={toast.tone === "danger" ? "alert" : "status"}>
      {toast.tone === "danger" ? <CircleAlert size={16} /> : <CheckCircle2 size={16} />}
      <span>{toast.text}</span>
      <button className="toast-close" type="button" aria-label={"Dismiss"} onClick={() => dismissToast(toast.id)}>
        <X size={13} />
      </button>
    </div>
  );
}
