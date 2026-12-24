import type { ReactNode } from "react";
import { Link } from "react-router";
import { Wordmark } from "../components/Logo";

/** One pile of the picture, from the ground up: a box, one with a cyan lid, or a free place. */
type Kind = "box" | "lid" | "free";

/** The front row, as wide as the widest window needs; what does not fit runs out of the picture. */
const FRONT: Kind[][] = [
  ["box", "box", "box"],
  ["box", "box"],
  ["box", "box", "box", "lid"],
  ["box", "free"],
  ["box", "box", "box"],
  ["box"],
  ["box", "lid"],
  ["box", "box", "box"],
  ["box", "box"],
  ["box", "box", "box", "box"],
  ["box"],
  ["box", "box", "lid"],
  ["box", "box"],
  ["box", "box", "box"],
];
/** How many boxes high the piles behind it are. */
const BACK = [5, 4, 6, 6, 3, 5, 4, 4, 6, 5, 3, 4, 6, 5];

const LOOK: Record<Kind, string> = {
  box: "yard-box",
  lid: "yard-box border-t-[4px] border-shell-accent",
  free: "rounded-[2px] border-[1.5px] border-dashed border-shell-control",
};
const BOX = "h-4 w-12 lg:h-8 lg:w-24";
/** Further away: the same blue, closer to the navy behind it. */
const FAR = "yard-box [--yard-fill:color-mix(in_srgb,var(--box)_28%,var(--shell))] opacity-70";

/** The yard of the sign-in pages. A picture only: no box stands for a real container. */
function YardPicture() {
  return (
    <div aria-hidden="true" className="relative h-20 overflow-hidden border-b-2 border-shell-control lg:h-[24rem]">
      {/* The beam the crane runs on, at the top of its cable (see below). */}
      <div className="absolute inset-x-0 bottom-[22.875rem] hidden h-1 bg-shell-control lg:block" />
      <div className="absolute bottom-0 -left-6 flex items-end gap-1.5 lg:-left-12 lg:gap-3">
        {BACK.map((n, i) => (
          <div key={i} className="flex shrink-0 flex-col-reverse gap-0.5 lg:gap-1">
            {Array.from({ length: n }, (_, j) => (
              <span key={j} className={`${BOX} ${FAR}`} />
            ))}
          </div>
        ))}
      </div>
      <div className="absolute bottom-0 left-5 flex items-end gap-1.5 lg:left-10 lg:gap-3">
        {FRONT.map((pile, i) => (
          <div key={i} className="relative flex shrink-0 flex-col-reverse gap-0.5 lg:gap-1">
            {pile.map((kind, j) => (
              <span key={j} className={`${BOX} ${LOOK[kind]}`} />
            ))}
            {/* The crane brings the box that belongs in the free place. */}
            {pile.includes("free") && (
              <span className="absolute inset-x-0 bottom-32 hidden flex-col items-center text-shell-control lg:flex">
                <span className="h-2.5 w-9 rounded-b-sm bg-shell-control" />
                <span className="h-44 w-px bg-current" />
                <svg viewBox="0 0 96 20" className="h-5 w-24" fill="none" stroke="currentColor">
                  <path d="M48 0 4 20M48 0l44 20" />
                </svg>
                <span className={`${BOX} ${LOOK.box}`} />
              </span>
            )}
          </div>
        ))}
      </div>
    </div>
  );
}

/**
 * The frame of the pages before the app: signing in, a forgotten password and
 * the first own password. The navy side has the logo and the yard, a strip at
 * the top on a small screen; the form stands beside or under it. The form
 * starts at a fixed height, so that nothing above moves when a line is added.
 */
export function LoginFrame({ children }: { children: ReactNode }) {
  return (
    <div className="grid min-h-screen grid-rows-[auto_1fr] bg-surface lg:grid-cols-[minmax(0,1.2fr)_minmax(26rem,1fr)] lg:grid-rows-1">
      <div className="flex min-w-0 flex-col justify-between bg-shell text-shell-fg">
        <div className="px-5 pt-5 pb-4 lg:px-10 lg:pt-10">
          <Wordmark on="shell" height={52} />
          <p className="font-wide mt-12 hidden max-w-[14em] text-4xl leading-tight text-balance font-semibold lg:block">
            Every container on every host, in one place.
          </p>
        </div>
        <div className="lg:pb-10">
          <YardPicture />
        </div>
      </div>
      <main className="flex justify-center px-5 py-8 sm:py-12 lg:items-start lg:px-10 lg:pt-[max(3rem,22vh)]">
        <div className="w-full max-w-sm space-y-5">{children}</div>
      </main>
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
export const loginField = "h-10 w-full max-lg:text-base";
