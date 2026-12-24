import { useEffect } from "react";
import { Link } from "react-router";
import { CircleAlert, CircleCheck, X } from "lucide-react";
import { clearToasts, dismissToast, useToasts } from "../toast";

/**
 * The one place for messages about finished work (see toast.ts). Read aloud
 * as they arrive. At the bottom in the middle of the page (`className` leaves
 * out the menu), away from the names and the buttons of a list's rows.
 */
export function ToastArea({ className = "" }: { className?: string }) {
  const toasts = useToasts();
  // Nothing said to one user may greet the next one.
  useEffect(() => clearToasts, []);
  return (
    <div
      aria-live="polite"
      className={`pointer-events-none fixed inset-x-0 bottom-0 z-40 flex flex-col items-center gap-2 px-4 pb-4 ${className}`}
    >
      {toasts.map((t) => {
        if (t.quiet)
          return (
            <p key={t.id} className="sr-only">
              {t.text}
            </p>
          );
        const Icon = t.tone === "ok" ? CircleCheck : CircleAlert;
        return (
          <div
            key={t.id}
            className="pointer-events-auto flex w-full max-w-96 items-start gap-2.5 rounded-lg border border-line-strong bg-surface px-4 py-3 text-sm text-fg shadow-pop"
          >
            <Icon aria-hidden="true" className={`mt-0.5 size-4 shrink-0 ${t.tone === "ok" ? "text-ok" : "text-bad"}`} />
            <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
              {t.text}
              {t.link && (
                <>
                  {" "}
                  <Link to={t.link.to} onClick={() => dismissToast(t.id)} className="font-medium text-accent hover:underline">
                    {t.link.label}
                  </Link>
                </>
              )}
            </span>
            <button
              type="button"
              onClick={() => dismissToast(t.id)}
              aria-label="Close message"
              title="Close message"
              className="-my-0.5 -mr-1 inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted hover:bg-idle-bg hover:text-fg"
            >
              <X aria-hidden="true" className="size-4" />
            </button>
          </div>
        );
      })}
    </div>
  );
}
