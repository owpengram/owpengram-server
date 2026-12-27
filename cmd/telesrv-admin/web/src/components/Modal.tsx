import { useEffect, useLayoutEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { X } from "./icons";

// Modal is the one dialog primitive in the console. It renders a native
// <dialog> opened with showModal(), which gives what every dialog here needs
// for free and correctly: the rest of the page becomes inert (a real focus
// trap, also for screen readers), Escape closes, and the dialog sits in the
// top layer above every stacking context.
//
// On top of that it:
//   - moves focus to the element marked data-autofocus (else the first field,
//     else the first button) when it opens;
//   - gives focus back to whatever had it before (usually the trigger) when it
//     closes;
//   - routes Escape through onClose, so the owner decides what closing means
//     (a busy upload can refuse by passing dismissible={false}).
//
// The dialog element is the dimmed full-screen layer; the visible card is the
// <section className="modal ..."> inside it, so the existing modal styles keep
// working unchanged.
export function Modal({
  label,
  onClose,
  className = "",
  dismissible = true,
  closeOnBackdrop = false,
  children
}: {
  // Accessible name of the dialog; usually the same words as its heading.
  label: string;
  onClose: () => void;
  // Classes for the card, e.g. "command-modal narrow".
  className?: string;
  // false while something must not be interrupted (an upload in flight).
  dismissible?: boolean;
  closeOnBackdrop?: boolean;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  const dismissibleRef = useRef(dismissible);
  dismissibleRef.current = dismissible;

  useLayoutEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    const previous = document.activeElement as HTMLElement | null;
    if (!dialog.open) {
      try {
        dialog.showModal();
      } catch {
        // Already open (React StrictMode re-runs effects) or detached.
      }
    }
    const target =
      dialog.querySelector<HTMLElement>("[data-autofocus]") ??
      dialog.querySelector<HTMLElement>(
        ".modal input:not([type=hidden]):not(:disabled), .modal textarea:not(:disabled), .modal select:not(:disabled)"
      ) ??
      dialog.querySelector<HTMLElement>(".modal-actions button:not(:disabled), .modal button:not(:disabled)");
    target?.focus({ preventScroll: true });
    return () => {
      if (dialog.open) dialog.close();
      // Give focus back to the trigger, if it is still on the page.
      if (previous && previous.isConnected && typeof previous.focus === "function") {
        previous.focus({ preventScroll: true });
      }
    };
  }, []);

  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    // Escape fires "cancel"; the browser would close the dialog on its own and
    // leave React's state saying it is open, so the close goes through onClose.
    function onCancel(event: Event) {
      event.preventDefault();
      if (dismissibleRef.current) onCloseRef.current();
    }
    dialog.addEventListener("cancel", onCancel);
    return () => dialog.removeEventListener("cancel", onCancel);
  }, []);

  return createPortal(
    <dialog
      ref={ref}
      className="modal-host"
      aria-label={label}
      onMouseDown={(event) => {
        // Only a press that starts on the dimmed layer itself counts as a
        // backdrop click; a text selection dragged out of a field does not.
        if (closeOnBackdrop && dismissible && event.target === ref.current) onClose();
      }}
    >
      <section className={`modal ${className}`.trim()}>{children}</section>
    </dialog>,
    document.body
  );
}

// ModalHead is the title row with the close button every dialog has.
export function ModalHead({ title, onClose, sub, disabled = false }: { title: ReactNode; onClose: () => void; sub?: ReactNode; disabled?: boolean }) {
  return (
    <div className="modal-head">
      <div>
        <h2>{title}</h2>
        {sub && <p className="modal-sub">{sub}</p>}
      </div>
      <button className="icon-btn" type="button" onClick={onClose} aria-label={"Close"} disabled={disabled}>
        <X size={15} />
      </button>
    </div>
  );
}
