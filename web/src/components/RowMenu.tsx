import type { ReactNode } from "react";
import { Link } from "react-router";
import { Ellipsis } from "lucide-react";

/** Small disclosure menu for one row. */
export function RowMenu({ label, children }: { label: string; children: ReactNode }) {
  return (
    <details className="relative">
      <summary
        aria-label={label}
        title="More actions"
        className="inline-flex size-7 cursor-pointer list-none items-center justify-center rounded-md text-muted hover:bg-idle-bg hover:text-fg [&::-webkit-details-marker]:hidden"
      >
        <Ellipsis aria-hidden="true" className="size-4" />
      </summary>
      <div className="absolute right-0 z-10 mt-1 flex min-w-40 flex-col rounded-lg border border-line bg-surface py-1 shadow-lg">
        {children}
      </div>
    </details>
  );
}

const menuItem = "px-3 py-2.5 text-left lg:py-1.5 text-sm hover:bg-surface-2";

export function MenuLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link to={to} className={menuItem}>
      {children}
    </Link>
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
  return (
    <button
      type="button"
      disabled={disabled}
      className={`${menuItem} cursor-pointer disabled:cursor-not-allowed disabled:opacity-50 ${danger ? "text-bad hover:bg-bad-bg" : ""}`}
      onClick={(e) => {
        e.currentTarget.closest("details")?.removeAttribute("open");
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
