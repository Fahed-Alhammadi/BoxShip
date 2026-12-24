import { useEffect, useId, useRef, useState } from "react";
import { Logo } from "../Logo";
import { Button } from "../ui";

const POLL_MS = 2_000;

/** sessionStorage key: the self-update job whose result the page shows after the reload. */
export const SELF_UPDATE_JOB_KEY = "dp.selfUpdateJob";

/** Seams for tests (reloading a jsdom page is not possible). */
export const restartEnv = {
  reload: () => window.location.reload(),
  now: () => Date.now(),
};

/** Remembers the job across the reload; storage may be off (private mode). */
function rememberJob(jobId: string) {
  try {
    sessionStorage.setItem(SELF_UPDATE_JOB_KEY, jobId);
  } catch {
    // the page then shows the result through the last job instead
  }
}

type Health = { ok: true; version: string } | { ok: false };

async function health(signal: AbortSignal): Promise<Health> {
  try {
    const res = await fetch("/api/health", { cache: "no-store", signal });
    if (!res.ok) return { ok: false };
    const d = (await res.json()) as { version?: unknown };
    return { ok: true, version: typeof d.version === "string" ? d.version : "" };
  } catch {
    return { ok: false };
  }
}

/** The job's status, or "" while the server does not answer. */
async function jobStatus(jobId: string, signal: AbortSignal): Promise<string> {
  try {
    const res = await fetch(`/api/updates/jobs/${encodeURIComponent(jobId)}`, {
      headers: { "X-Requested-With": "boxship" },
      credentials: "same-origin",
      signal,
    });
    if (!res.ok) return "";
    const d = (await res.json()) as { status?: unknown };
    return typeof d.status === "string" ? d.status : "";
  } catch {
    return "";
  }
}

const FINAL = new Set(["done", "failed", "rolled-back", "interrupted"]);

/**
 * Full-screen "Updating BoxShip…" after Update server: polls
 * /api/health every 2 s for up to timeoutSeconds, then reloads and shows the
 * job's result; on timeout, the manual commands.
 *
 * It reloads once the server answered again after a gap (or with another
 * version), or once the job ended without a restart (it failed before the
 * switch). The job ID is kept in sessionStorage so the reloaded page shows
 * its result.
 */
export function RestartOverlay({ jobId, timeoutSeconds }: { jobId: string; timeoutSeconds: number }) {
  const titleId = useId();
  const descId = useId();
  const [phase, setPhase] = useState<"waiting" | "down" | "back" | "timeout">("waiting");
  const [attempt, setAttempt] = useState(0);
  const panelRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    panelRef.current?.focus();
  }, [phase]);

  useEffect(() => {
    const ctl = new AbortController();
    const deadline = restartEnv.now() + Math.max(30, timeoutSeconds) * 1000;
    let firstVersion: string | null = null;
    let wentDown = false;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const finish = () => {
      setPhase("back");
      rememberJob(jobId);
      restartEnv.reload();
    };

    const tick = async () => {
      const h = await health(ctl.signal);
      if (ctl.signal.aborted) return;
      if (!h.ok) {
        if (!wentDown) setPhase("down");
        wentDown = true;
      } else {
        if (firstVersion === null) firstVersion = h.version;
        if (wentDown || (h.version && h.version !== firstVersion)) return finish();
        const st = await jobStatus(jobId, ctl.signal);
        if (ctl.signal.aborted) return;
        if (FINAL.has(st)) return finish();
      }
      if (restartEnv.now() >= deadline) {
        setPhase("timeout");
        return;
      }
      timer = setTimeout(tick, POLL_MS);
    };
    timer = setTimeout(tick, POLL_MS);
    return () => {
      ctl.abort();
      clearTimeout(timer);
    };
  }, [jobId, timeoutSeconds, attempt]);

  const minutes = Math.max(1, Math.round(timeoutSeconds / 60));

  return (
    <div className="fixed inset-0 z-[60] m-0 flex items-center justify-center bg-bg/95 p-4 backdrop-blur-sm">
      <div
        ref={panelRef}
        tabIndex={-1}
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={descId}
        className="w-full max-w-md space-y-4 rounded-xl border border-line bg-surface p-6 text-center shadow-xl outline-none"
      >
        <div className="flex justify-center">
          <Logo size={48} />
        </div>
        {phase !== "timeout" ? (
          <>
            <h2 id={titleId} className="text-lg font-semibold">
              Updating BoxShip…
            </h2>
            <div aria-hidden="true" className="mx-auto h-1.5 w-40 overflow-hidden rounded-full bg-idle-bg">
              <div className="h-full w-1/3 animate-pulse rounded-full bg-primary" />
            </div>
            <p id={descId} role="status" className="text-sm text-muted">
              {phase === "waiting" && "Preparing the new version. BoxShip restarts in a moment; you stay signed in."}
              {phase === "down" && "BoxShip is restarting. This page reconnects by itself."}
              {phase === "back" && "BoxShip is back. Loading…"}
            </p>
            <p className="text-xs text-muted">
              If the new version does not start, the current one is restored automatically.
            </p>
          </>
        ) : (
          <>
            <h2 id={titleId} className="text-lg font-semibold">
              BoxShip has not come back yet
            </h2>
            <div id={descId} className="space-y-2 text-left text-sm text-muted">
              <p>
                It did not answer within {minutes} {minutes === 1 ? "minute" : "minutes"}. The update may still be running or
                rolling back. On the server, check it with:
              </p>
              <pre className="overflow-x-auto rounded-md border border-line bg-bg p-2 font-mono text-code text-fg">
                docker ps -a --filter name=boxship{"\n"}docker logs boxship
              </pre>
              <p>To update by hand instead, in the folder of docker-compose.yaml:</p>
              <pre className="overflow-x-auto rounded-md border border-line bg-bg p-2 font-mono text-code text-fg">
                docker compose pull && docker compose up -d
              </pre>
            </div>
            <div className="flex justify-center gap-2">
              <Button
                onClick={() => {
                  setPhase("waiting");
                  setAttempt((n) => n + 1);
                }}
              >
                Keep waiting
              </Button>
              <Button
                variant="primary"
                onClick={() => {
                  rememberJob(jobId);
                  restartEnv.reload();
                }}
              >
                Reload
              </Button>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
