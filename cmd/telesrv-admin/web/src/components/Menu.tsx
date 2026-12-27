import { ArrowsRotateRight, Ellipsis } from "@gravity-ui/icons";
import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

export type MenuItem = {
  label: string;
  icon?: ReactNode;
  onSelect: () => void;
  danger?: boolean;
  disabled?: boolean;
};

// MenuButton is the "…" overflow menu: secondary page actions, per-card
// actions. The list is fixed-positioned in a portal so a scrolling or clipped
// container never cuts it off. Arrow keys move, Escape closes and returns
// focus to the button.
export function MenuButton({
  label = "More actions",
  items,
  icon,
  className = "icon-btn",
  text
}: {
  label?: string;
  items: MenuItem[];
  icon?: ReactNode;
  className?: string;
  // Visible text next to the icon; without it the button is icon-only.
  text?: string;
}) {
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<{ top: number; left: number; right: number } | null>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const id = useId();

  useLayoutEffect(() => {
    if (!open || !buttonRef.current) return;
    const rect = buttonRef.current.getBoundingClientRect();
    setPos({ top: rect.bottom + 6, left: rect.left, right: window.innerWidth - rect.right });
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const first = listRef.current?.querySelector<HTMLButtonElement>("button:not(:disabled)");
    first?.focus();
    function onDown(event: MouseEvent) {
      const t = event.target as Node;
      if (listRef.current?.contains(t) || buttonRef.current?.contains(t)) return;
      setOpen(false);
    }
    function onKey(event: KeyboardEvent) {
      if (event.key === "Escape") {
        event.stopPropagation();
        setOpen(false);
        buttonRef.current?.focus();
      }
    }
    function onScroll() {
      setOpen(false);
    }
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey, true);
    window.addEventListener("resize", onScroll);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey, true);
      window.removeEventListener("resize", onScroll);
    };
  }, [open]);

  function onListKey(event: React.KeyboardEvent) {
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
    event.preventDefault();
    const buttons = Array.from(listRef.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []);
    const at = buttons.indexOf(document.activeElement as HTMLButtonElement);
    const next = event.key === "ArrowDown" ? (at + 1) % buttons.length : (at - 1 + buttons.length) % buttons.length;
    buttons[next]?.focus();
  }

  // Open towards the side with room: right-aligned when the button sits in
  // the right half of the window.
  const alignRight = pos ? pos.left > window.innerWidth / 2 : false;

  return (
    <>
      <button
        ref={buttonRef}
        type="button"
        className={`${className} ${text ? "icon-text" : ""}`.trim()}
        aria-label={text ? undefined : label}
        title={text ? undefined : label}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpen((v) => !v)}
      >
        {icon ?? <Ellipsis />}
        {text}
      </button>
      {open && pos &&
        createPortal(
          <div
            ref={listRef}
            id={id}
            role="menu"
            className="menu-list"
            style={alignRight ? { top: pos.top, right: pos.right } : { top: pos.top, left: pos.left }}
            onKeyDown={onListKey}
          >
            {items.map((item) => (
              <button
                key={item.label}
                type="button"
                role="menuitem"
                className={`menu-item ${item.danger ? "danger" : ""}`.trim()}
                disabled={item.disabled}
                onClick={() => {
                  setOpen(false);
                  item.onSelect();
                }}
              >
                {item.icon}
                <span>{item.label}</span>
              </button>
            ))}
          </div>,
          document.body
        )}
    </>
  );
}

// RefreshButton is the one refresh control in page headers: an icon button
// with a tooltip that spins while loading.
export function RefreshButton({ onClick, busy = false, label = "Refresh" }: { onClick: () => void; busy?: boolean; label?: string }) {
  return (
    <button className="icon-btn" type="button" aria-label={label} title={label} onClick={onClick} disabled={busy} aria-busy={busy || undefined}>
      <ArrowsRotateRight className={busy ? "spin" : undefined} />
    </button>
  );
}
