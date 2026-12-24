import type { ReactNode } from "react";
import { CircleArrowUp, CircleCheck, TriangleAlert } from "lucide-react";

const looks = {
  /** A newer image: blue, like every update in the app. */
  new: { box: "border-accent/40 bg-accent-soft", icon: CircleArrowUp, tone: "text-accent" },
  /** Updated, and the previous version is still kept. */
  done: { box: "border-line bg-surface", icon: CircleCheck, tone: "text-ok" },
  warn: { box: "border-warn/40 bg-warn-bg text-warn", icon: TriangleAlert, tone: "text-warn" },
} as const;

/** The line above a container or stack that says something about its version, with its buttons on the right. */
export function UpdateBanner({ look, actions, children }: { look: keyof typeof looks; actions?: ReactNode; children: ReactNode }) {
  const { box, icon: Icon, tone } = looks[look];
  return (
    <div role={look === "warn" ? "alert" : "status"} className={`flex flex-wrap items-center justify-between gap-x-6 gap-y-2.5 rounded-lg border px-4 py-2.5 text-sm ${box}`}>
      <div className="flex min-w-0 flex-1 basis-60 items-start gap-2.5">
        <Icon aria-hidden="true" className={`mt-0.5 size-4 shrink-0 ${tone}`} />
        <div className="min-w-0 [overflow-wrap:anywhere]">{children}</div>
      </div>
      {actions && <div className="flex flex-wrap gap-2 max-sm:pl-6.5">{actions}</div>}
    </div>
  );
}
