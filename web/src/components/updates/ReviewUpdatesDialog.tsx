import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";
import { TriangleAlert } from "lucide-react";
import {
  displayRef,
  fetchUpdatePlan,
  PlanChangedError,
  shortDigest,
  updateAllOnHost,
  type PlanItem,
  type UpdatePlan,
} from "../../api/updates";
import { Button, ErrorBanner, Loading } from "../ui";
import { actionError } from "./shared";

const FOCUSABLE = 'button:not([disabled]), [href], [tabindex]:not([tabindex="-1"])';

/** The digest a workload's service runs now, for the "before" side. */
export type CurrentDigest = (kind: PlanItem["kind"], target: string, service: string) => string | undefined;

interface Props {
  hostId: string;
  hostName: string;
  /** Review one workload only (a row's Review); else everything the server plans. */
  only?: { kind: PlanItem["kind"]; target: string };
  /** Looks up what runs now, so each line can say "old → new". */
  current?: CurrentDigest;
  onClose: () => void;
  /** The job started: the page opens its dialog. */
  onStarted: (jobId: string) => void;
}

type Loaded = { round: number; plan?: UpdatePlan; error?: string };

const workloads = (n: number) => `${n} ${n === 1 ? "workload" : "workloads"}`;

/**
 * The review before an update: the server's own plan (GET …/updates/plan),
 * exactly the workloads and digests that will run. Confirm sends those
 * items; when the server's plan changed meanwhile (409 plan-changed) the
 * dialog says so and shows the new plan. Focus returns to the button that
 * opened it.
 */
export function ReviewUpdatesDialog({ hostId, hostName, only, current, onClose, onStarted }: Props) {
  const ref = useRef<HTMLDivElement>(null);
  const titleId = useId();
  const [round, setRound] = useState(0);
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [changed, setChanged] = useState(false);
  const [busy, setBusy] = useState(false);
  const [postError, setPostError] = useState<string | null>(null);

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    ref.current?.querySelector<HTMLElement>(FOCUSABLE)?.focus();
    return () => previous?.focus?.();
  }, []);

  useEffect(() => {
    let live = true;
    fetchUpdatePlan(hostId).then(
      (plan) => live && setLoaded({ round, plan }),
      (err: unknown) => live && setLoaded({ round, error: actionError(err) }),
    );
    return () => {
      live = false;
    };
  }, [hostId, round]);

  const loading = !loaded || loaded.round !== round;
  const plan = loading ? undefined : loaded.plan;
  const items = (plan?.items ?? []).filter((i) => !only || (i.kind === only.kind && i.target === only.target));

  async function confirm() {
    setBusy(true);
    setPostError(null);
    try {
      const res = await updateAllOnHost(
        hostId,
        items.map(({ kind, target, digest }) => ({ kind, target, digest })),
      );
      onStarted(res.jobId);
    } catch (err) {
      if (err instanceof PlanChangedError) {
        setChanged(true);
        setRound((n) => n + 1);
      } else setPostError(actionError(err));
    } finally {
      setBusy(false);
    }
  }

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key !== "Tab") return;
    const all = ref.current?.querySelectorAll<HTMLElement>(FOCUSABLE);
    if (!all || all.length === 0) return;
    const first = all[0];
    const last = all[all.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  }

  const title = only ? `Update ${only.kind === "stack" ? `stack ${only.target}` : only.target} on ${hostName}?` : `Review updates on ${hostName}`;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-backdrop p-4 backdrop-blur-[2px]" onMouseDown={onClose}>
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-busy={loading}
        onKeyDown={onKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
        className="flex max-h-[90vh] w-full max-w-xl flex-col rounded-xl border border-line bg-surface p-5 shadow-2xl"
      >
        <h2 id={titleId} className="text-base font-semibold">
          {title}
        </h2>

        <div className="mt-3 min-h-0 flex-1 space-y-3 overflow-y-auto text-sm text-muted">
          {changed && (
            <p role="alert" className="flex items-start gap-2 rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-warn">
              <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
              The updates changed since you opened this. Review them again.
            </p>
          )}
          {loading && <Loading label="Reading what would be updated…" />}
          {!loading && loaded?.error && (
            <ErrorBanner>
              Could not read the update plan: {loaded.error}
            </ErrorBanner>
          )}
          {plan?.incomplete && (
            <div role="note" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-warn">
              <p>
                Could not read {plan.unreadable.length || "some"} {plan.unreadable.length === 1 ? "container" : "containers"} on this
                host; the list may be incomplete.
              </p>
              {plan.unreadable.length > 0 && <p className="mt-0.5 font-mono text-code">{plan.unreadable.join(", ")}</p>}
            </div>
          )}
          {plan && items.length === 0 && (
            <p>{only ? "This workload has no update to install right now." : "Nothing to update on this host right now."}</p>
          )}
          {plan && items.length > 0 && (
            <>
              <p className="text-fg">
                {items.length === 1
                  ? "This workload restarts with the same configuration:"
                  : `These ${items.length} workloads restart one at a time, in this order, with the same configuration:`}
              </p>
              <ol aria-label="Workloads to update" className="space-y-2">
                {items.map((it, i) => (
                  <li key={`${it.kind}:${it.target}`} className="rounded-md border border-line px-3 py-2">
                    <p className="text-fg">
                      <span className="mr-1.5 text-muted tabular-nums">{i + 1}.</span>
                      <span className="font-medium">{it.target}</span>
                      <span className="ml-1.5 text-xs text-muted">{it.kind === "stack" ? "stack" : "container"}</span>
                    </p>
                    {it.services.length > 0 && (
                      <ul aria-label={`Changes of ${it.target}`} className="mt-1 space-y-0.5 pl-5">
                        {it.services.map((s) => {
                          const before = shortDigest(current?.(it.kind, it.target, s.service));
                          return (
                            <li key={s.service || s.container} className="text-xs [overflow-wrap:anywhere]">
                              {it.kind === "stack" && <span className="font-medium text-fg">{s.service} · </span>}
                              <span className="font-mono text-code">{displayRef(s.image)}</span>{" "}
                              <span className="font-mono text-code tabular-nums">
                                {before && before !== shortDigest(s.digest) ? (
                                  <>
                                    {before} <span aria-label="to">→</span>{" "}
                                  </>
                                ) : null}
                                <span className="text-fg">{shortDigest(s.digest)}</span>
                              </span>
                            </li>
                          );
                        })}
                      </ul>
                    )}
                  </li>
                ))}
              </ol>
              <p>
                {items.length > 1 ? "It stops at the first update that fails. " : ""}A failed update is put back to the previous
                version when it had already started.
              </p>
              <p>
                Data in volumes is never rolled back, and neither are database migrations a new version runs. BoxShip's own
                containers are not included.
              </p>
            </>
          )}
          {postError && <ErrorBanner onDismiss={() => setPostError(null)}>{postError}</ErrorBanner>}
        </div>

        <div className="mt-5 flex flex-wrap justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          {!loading && loaded?.error && <Button onClick={() => setRound((n) => n + 1)}>Try again</Button>}
          <Button variant="primary" disabled={loading || busy || items.length === 0} onClick={() => void confirm()}>
            {busy ? "Starting…" : `Update ${workloads(items.length)}`}
          </Button>
        </div>
      </div>
    </div>
  );
}
