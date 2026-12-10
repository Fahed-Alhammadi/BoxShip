import { useEffect, useState } from "react";
import { Link } from "react-router";
import { Box, HardDrive, Network, Package, Server, type LucideProps } from "lucide-react";
import type { ComponentType } from "react";
import { eventsPath, isErrorFrame, prependCapped, wsUrl, type EngineEvent } from "../../api/events";
import { sentenceCase } from "../../format";
import { When } from "../ui";

const MAX_SHOWN = 8;
/** How far back the list starts. The server keeps at most 24 h. */
const SINCE_HOURS = 6;

const icons: Record<string, ComponentType<LucideProps>> = {
  container: Box,
  image: Package,
  network: Network,
  volume: HardDrive,
  daemon: Server,
};

type State = { status: "connecting" | "live" | "failed"; events: (EngineEvent & { seq: number })[]; message: string };

/** The newest engine events of the host, read from its event stream while the page is open. */
function useRecentEvents(hostId: string, enabled: boolean): State {
  const [state, setState] = useState<State>({ status: "connecting", events: [], message: "" });

  useEffect(() => {
    if (!enabled || hostId === "" || typeof WebSocket === "undefined") return;
    let stopped = false;
    let seq = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let ws: WebSocket | null = null;
    const connect = (since?: number) => {
      ws = new WebSocket(wsUrl(eventsPath(hostId, { types: [], containers: [], since })));
      ws.onopen = () => setState((s) => ({ ...s, status: "live", message: "" }));
      ws.onmessage = (m: MessageEvent) => {
        let data: unknown;
        try {
          data = JSON.parse(String(m.data));
        } catch {
          return;
        }
        if (isErrorFrame(data)) {
          setState((s) => ({ ...s, status: "failed", message: data.message }));
          return;
        }
        // Health checks run an exec every few seconds; they would bury everything else.
        if ((data as EngineEvent).action?.startsWith("exec_")) return;
        const row = { ...(data as EngineEvent), seq: ++seq };
        setState((s) => ({ ...s, events: prependCapped(s.events, [row], MAX_SHOWN) }));
      };
      ws.onclose = () => {
        if (stopped) return;
        setState((s) => (s.status === "failed" ? s : { ...s, status: "connecting" }));
        // Only new events after a reconnect: the list already has the past.
        timer = setTimeout(() => connect(), 15_000);
      };
    };
    connect(Date.now() / 1000 - SINCE_HOURS * 3600);
    return () => {
      stopped = true;
      clearTimeout(timer);
      ws?.close();
    };
  }, [hostId, enabled]);

  return state;
}

/** Host overview: what the engine did lately, newest first, with a link to Events. */
export function RecentActivity({ hostId, online }: { hostId: string; online: boolean }) {
  const { status, events, message } = useRecentEvents(hostId, online);
  const page = `/hosts/${encodeURIComponent(hostId)}/events`;

  let empty = "";
  if (!online) empty = "The host is not connected, so its events cannot be read.";
  else if (status === "failed") empty = `Events are not available: ${message}`;
  else if (events.length === 0) empty = status === "live" ? `Nothing happened in the last ${SINCE_HOURS} hours.` : "Connecting to the event stream…";

  return (
    <section aria-labelledby="dash-activity" className="min-w-0 rounded-lg border border-line bg-surface">
      <div className="flex min-h-14 items-center justify-between gap-3 border-b border-line px-5 py-3">
        <h2 id="dash-activity" className="text-base font-semibold">
          Recent activity
        </h2>
        <Link to={page} className="shrink-0 text-sm font-medium text-accent hover:underline">
          View all
        </Link>
      </div>
      {events.length === 0 ? (
        <p className="px-5 py-6 text-sm text-muted">{empty}</p>
      ) : (
        <ul className="divide-y divide-line">
          {events.map((e) => {
            const Icon = icons[e.type] ?? Server;
            return (
              <li key={e.seq} className="flex items-center gap-3 px-5 py-3 text-sm">
                <Icon aria-hidden="true" className="size-4 shrink-0 text-muted" strokeWidth={1.75} />
                <span className="min-w-0 flex-1 truncate">
                  <span className="font-medium">{e.actorName || e.actorId.slice(0, 12)}</span>{" "}
                  <span className="text-muted">
                    {sentenceCase(e.type)} {e.action}
                  </span>
                </span>
                <span className="figures shrink-0 text-xs text-muted">
                  <When iso={e.time} />
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
