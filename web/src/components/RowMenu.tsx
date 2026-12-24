import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { Link } from "react-router";
import { Ellipsis } from "lucide-react";
import { useDismiss } from "./useDismiss";

/** Closes the menu an item sits in; the focus goes back to the menu's button. */
const CloseMenu = createContext<() => void>(() => {});

/** Space between the button and the menu, and between the menu and the window's edge. */
const GAP = 4;
const EDGE = 8;

/** Whether an element is outside the window, or under the bars that stay at its top (top bar, toolbar, table header). */
function hidden(el: HTMLElement): boolean {
  const r = el.getBoundingClientRect();
  const x = r.left + r.width / 2;
  const y = r.top + r.height / 2;
  if (y < 0 || y > window.innerHeight || x < 0 || x > window.innerWidth) return true;
  const top = document.elementFromPoint?.(x, y);
  return !!top && !el.contains(top) && top.closest("header, thead, [data-testid='toolbar']") !== null;
}

/**
 * Small menu for one row. It is placed in the window, not in the table, so
 * the table's scroll box never cuts it off, and it opens upward near the
 * bottom. Closes on Escape, a press outside, a choice, when the focus leaves
 * it and when its row scrolls out of view. `name` is the menu's first line:
 * whose menu it is. `onOpenChange` lets the list hold its order while the
 * menu is open (pass a stable function).
 */
export function RowMenu({
  label,
  name,
  onOpenChange,
  children,
}: {
  label: string;
  name?: string;
  onOpenChange?: (open: boolean) => void;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDetailsElement>(null);
  const trigger = useRef<HTMLElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  const dismiss = useCallback(() => setOpen(false), []);
  useDismiss(open, box, trigger, dismiss);
  // Items close it like this: a dialog they open then hands the focus back to a button that is still there.
  const choose = useCallback(() => {
    setOpen(false);
    trigger.current?.focus();
  }, []);

  useEffect(() => {
    if (!open) return;
    onOpenChange?.(true);
    // Also when the row goes away while its menu is open.
    return () => onOpenChange?.(false);
  }, [open, onOpenChange]);

  const place = useCallback(() => {
    if (!trigger.current || !panel.current) return;
    const t = trigger.current.getBoundingClientRect();
    const p = panel.current.getBoundingClientRect();
    const below = window.innerHeight - t.bottom - GAP - EDGE;
    const up = p.height > below && t.top > window.innerHeight - t.bottom;
    const top = up ? t.top - GAP - p.height : t.bottom + GAP;
    // Too tall for either side (a phone): over its button, but whole.
    panel.current.style.top = `${Math.max(EDGE, Math.min(top, window.innerHeight - p.height - EDGE))}px`;
    panel.current.style.left = `${Math.max(EDGE, t.right - p.width)}px`;
  }, []);
  // After every render: live data may have moved the row.
  useLayoutEffect(() => {
    if (open) place();
  });
  useEffect(() => {
    if (!open) return;
    const onScroll = (e: Event) => {
      if (e.target instanceof Node && panel.current?.contains(e.target)) return; // the menu's own list
      if (trigger.current && hidden(trigger.current)) {
        // The focus must not stay in a menu that is gone, and must not scroll the page back either.
        if (box.current?.contains(document.activeElement)) trigger.current.focus({ preventScroll: true });
        dismiss();
      } else place();
    };
    window.addEventListener("resize", place);
    window.addEventListener("scroll", onScroll, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", onScroll, true);
    };
  }, [open, place, dismiss]);

  function onKeyDown(e: KeyboardEvent) {
    const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
    if (!open || step === undefined) return;
    e.preventDefault();
    const items = [...(panel.current?.querySelectorAll<HTMLElement>("a, button:not([disabled])") ?? [])];
    if (items.length === 0) return;
    const at = items.indexOf(document.activeElement as HTMLElement);
    items[at < 0 ? (step > 0 ? 0 : items.length - 1) : (at + step + items.length) % items.length].focus();
  }

  return (
    <details ref={box} open={open} className="relative" onKeyDown={onKeyDown}>
      <summary
        ref={trigger}
        aria-label={label}
        title="More actions"
        onClick={(e) => {
          e.preventDefault();
          setOpen((o) => !o);
        }}
        className="inline-flex size-10 cursor-pointer list-none items-center justify-center rounded-md text-muted hover:bg-idle-bg hover:text-fg lg:size-8 [&::-webkit-details-marker]:hidden"
      >
        <Ellipsis aria-hidden="true" className="size-4" />
      </summary>
      <div
        ref={panel}
        className="fixed z-30 flex max-h-[calc(100vh-1rem)] min-w-44 flex-col overflow-y-auto rounded-lg border border-line-strong bg-surface py-1 shadow-pop"
      >
        {name && <p className="mb-1 max-w-64 truncate border-b border-line px-3 pt-1 pb-1.5 text-xs text-muted">{name}</p>}
        <CloseMenu.Provider value={choose}>{children}</CloseMenu.Provider>
      </div>
    </details>
  );
}

const menuItem = "flex focus-visible:-outline-offset-2 min-h-11 items-center px-3 text-left text-sm hover:bg-surface-2 lg:min-h-8";

export function MenuLink({ to, children }: { to: string; children: ReactNode }) {
  const close = useContext(CloseMenu);
  return (
    <Link to={to} className={menuItem} onClick={close}>
      {children}
    </Link>
  );
}

/** A file the browser saves (an export). */
export function MenuDownload({ href, children }: { href: string; children: ReactNode }) {
  const close = useContext(CloseMenu);
  return (
    <a href={href} download className={menuItem} onClick={close}>
      {children}
    </a>
  );
}

export function MenuButton({
  onClick,
  danger,
  disabled,
  children,
}: {
  onClick: () => void;
  danger?: boolean;
  disabled?: boolean;
  children: ReactNode;
}) {
  const close = useContext(CloseMenu);
  return (
    <button
      type="button"
      disabled={disabled}
      className={`${menuItem} cursor-pointer disabled:cursor-not-allowed disabled:opacity-50 ${danger ? "text-bad hover:bg-bad-bg" : ""}`}
      onClick={() => {
        close();
        onClick();
      }}
    >
      {children}
    </button>
  );
}

export function MenuDivider() {
  return <hr className="my-1 border-line" />;
}
