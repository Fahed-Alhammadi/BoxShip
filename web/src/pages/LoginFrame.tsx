import type { ComponentType, ReactNode } from "react";
import { Link } from "react-router";
import { Box, HardDrive, Layers, Network, Package, RefreshCw, type LucideProps } from "lucide-react";
import { Wordmark } from "../components/Logo";
import { Squircle } from "../components/Squircle";

/** What one finds inside, as the same symbols the menu has. */
const PARTS: { icon: ComponentType<LucideProps>; label: string }[] = [
  { icon: Box, label: "Containers" },
  { icon: Layers, label: "Stacks" },
  { icon: RefreshCw, label: "Updates" },
  { icon: Package, label: "Images" },
  { icon: Network, label: "Networks" },
  { icon: HardDrive, label: "Volumes" },
];

/**
 * The frame of the pages without a session: sign in, reset the password, set
 * the first own password. One sheet of glass in the middle of the page: the
 * logo and what BoxShip is for on the left (only the logo on a small screen),
 * the form on the right. The form starts at a fixed height, so that nothing
 * above moves when a line is added.
 */
export function LoginFrame({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-screen items-center justify-center p-3 sm:p-8">
      <div className="grid w-full max-w-md overflow-hidden rounded-[1.875rem] border border-line-strong bg-surface shadow-pop lg:max-w-5xl lg:grid-cols-[1.1fr_1fr]">
        <div className="flex min-w-0 flex-col justify-between gap-10 bg-accent-soft px-6 pt-7 pb-6 sm:px-8 lg:min-h-[37rem] lg:p-10">
          <Wordmark height={48} />
          <div className="hidden space-y-8 lg:block">
            <p className="font-wide max-w-[13em] text-4xl leading-tight font-bold text-balance">Every container on every host, in one place.</p>
            <ul aria-hidden="true" className="grid grid-cols-3 gap-2.5">
              {PARTS.map((p) => (
                <li key={p.label} className="flex flex-col gap-2.5 rounded-inner p-3 text-sm font-medium glass">
                  <Squircle icon={p.icon} size="sm" />
                  {p.label}
                </li>
              ))}
            </ul>
          </div>
        </div>
        <main className="flex justify-center px-6 pt-7 pb-9 sm:px-8 lg:items-start lg:px-10 lg:pt-28">
          <div className="w-full max-w-sm space-y-5">{children}</div>
        </main>
      </div>
    </div>
  );
}

/** Top of the form on these pages: what it is for (the h1) and a line under it. */
export function LoginTitle({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="space-y-1">
      <h1 className="font-wide text-2xl font-semibold">{title}</h1>
      {children && <div className="text-sm text-muted">{children}</div>}
    </div>
  );
}

/** The way back to the sign-in page, under the form. */
export function BackToSignIn() {
  return (
    <p className="text-sm">
      <Link to="/login" className="-my-2.5 inline-flex min-h-10 items-center text-accent hover:underline">
        Back to sign in
      </Link>
    </p>
  );
}

/** Buttons of these pages: as wide as the form and 40 px high at every width. */
export const loginButton = "h-10 w-full";
/** Fields of these pages. */
export const loginField = "h-10 w-full";
