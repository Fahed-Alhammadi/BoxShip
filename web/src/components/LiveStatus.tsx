import { useEffect, useRef, useState } from "react";
import { CircleAlert, RefreshCw } from "lucide-react";
import { lastHeard, useLive, type LiveSnapshot } from "../api/live";
import { formatClock } from "../format";
import { toast } from "../toast";
import { pageEnv } from "./ErrorBoundary";
import { Button } from "./ui";

/** How the live state reads and looks, in the top bar. */
export function liveLook({ state, connecting }: LiveSnapshot): { label: string; detail: string; dot: string } {
  if (state === "live") return { label: "Live", detail: "Changes show by themselves", dot: "bg-dot-ok" };
  if (state === "offline") return { label: "Offline", detail: "The BoxShip server cannot be reached", dot: "bg-dot-bad" };
  return connecting
    ? { label: "Connecting…", detail: "Opening the live connection", dot: "bg-dot-idle" }
    : { label: "Reconnecting…", detail: "The live connection is cut; lists refresh every few seconds until it is back", dot: "bg-dot-warn" };
}

/** The dot and word in the top bar: do changes reach this page? */
export function LiveIndicator() {
  const live = useLive();
  const look = liveLook(live);
  // On a phone there is a host dot beside it: this one shows, with its word, only when something is wrong.
  const quiet = live.state === "live" || live.connecting;
  return (
    <span title={look.detail} data-testid="live-indicator" className={`inline-flex h-7 shrink-0 items-center gap-2 rounded-full border border-line px-3 text-xs font-semibold ${live.state === "live" ? "bg-ok-bg text-ok" : live.state === "offline" ? "bg-bad-bg text-bad" : live.connecting ? "bg-idle-bg text-muted" : "bg-warn-bg text-warn"} ${quiet ? "max-sm:sr-only" : ""}`}>
      <span aria-hidden="true" className={`size-2 shrink-0 rounded-full ${look.dot}`} />
      <span>{look.label}</span>
    </span>
  );
}

/** A short break (a restart of the network, a proxy) needs no banner. */
export const OFFLINE_NOTICE_MS = 5_000;
/** The server answers but the stream stays shut (a proxy may block it): by then the polls have refreshed the page. */
export const RECONNECT_NOTICE_MS = 10_000;

const bar = "sticky top-(--bar) z-[15] mx-3 mt-2 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border bg-solid px-4 py-2 text-sm shadow-card sm:mx-6";

/** Says when the server cannot be reached, and when it is back. */
function OfflineNotice() {
  const { state } = useLive();
  // When the server last answered, while the notice shows.
  const [since, setSince] = useState<number | null>(null);
  const shown = since !== null;
  const wasShown = useRef(false);
  useEffect(() => {
    if (state === "offline") {
      const t = setTimeout(() => {
        wasShown.current = true;
        setSince(lastHeard());
      }, OFFLINE_NOTICE_MS);
      return () => clearTimeout(t);
    }
    if (!wasShown.current) return;
    if (state === "live") {
      wasShown.current = false;
      toast("Back online. This page is up to date again.");
      return;
    }
    const t = setTimeout(() => {
      wasShown.current = false;
      setSince(null);
    }, RECONNECT_NOTICE_MS);
    return () => clearTimeout(t);
  }, [state]);
  // Still up for a moment while reconnecting: the data is old until the stream is back or the polls ran.
  if (shown && state === "live") setSince(null);
  if (!shown) return null;
  return (
    <div role="alert" className={`${bar} border-bad/40 text-bad`}>
      <CircleAlert aria-hidden="true" className="size-4 shrink-0" />
      <span className="min-w-0 flex-1">
        {state === "offline"
          ? `The BoxShip server cannot be reached. This page shows the last known state${since ? `, from ${formatClock(since)}` : ""}; trying again.`
          : "The BoxShip server answers again. Reconnecting…"}
      </span>
    </div>
  );
}

/** Says that the server runs another version than the one this tab was opened with. Only the user reloads. */
function NewVersionNotice() {
  const { newVersion } = useLive();
  const [later, setLater] = useState<string | null>(null);
  if (!newVersion || later === newVersion) return null;
  return (
    <div role="status" className={`${bar} border-accent/40 text-fg`}>
      <RefreshCw aria-hidden="true" className="size-4 shrink-0 text-accent" />
      <span className="min-w-0 flex-1">
        BoxShip was updated to {newVersion}. Reload to use the new version; save open work first.
      </span>
      <Button variant="primary" onClick={() => pageEnv.reload()}>
        Reload
      </Button>
      <Button variant="ghost" onClick={() => setLater(newVersion)}>
        Later
      </Button>
    </div>
  );
}

/** The notices about the connection and the version, under the top bar. */
export function LiveNotices() {
  return (
    <>
      <OfflineNotice />
      <NewVersionNotice />
    </>
  );
}
