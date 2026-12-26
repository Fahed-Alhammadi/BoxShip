import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { Activity, Box, HardDrive, Network, Package, Server, type LucideProps } from "lucide-react";
import type { ComponentType } from "react";
import { retryDelay } from "../../api/backoff";
import { eventsPath, isErrorFrame, NoiseFilter, prependCapped, RecentEvents, wsUrl, type EngineEvent } from "../../api/events";
import { useHostUpdateJobs } from "../../api/updates";
import { formatDate, formatExact, sentenceCase } from "../../format";
import { useHostAway } from "../hostAway";
import { useChangedRows } from "../liveRows";
import { Badge, Card } from "../ui";
import { jobLook, jobTitle } from "../updates/shared";
import { UpdateJobDialog } from "../updates/UpdateJobDialog";
import { foldEvents, type ActivityLine } from "./activityFold";
import { jobWorkloads, latestWorkloadJob } from "./latestJob";

const MAX_SHOWN = 12;
/** Events kept to make the lines from: one restart alone is about ten. */
const MAX_KEPT = 300;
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
    let attempt = 0;
    let opened = false;
    let lastAt = 0; // the newest event, in Unix seconds
    const seen = new RecentEvents();
    const noise = new NoiseFilter();
    const connect = () => {
      // From the last event on, so that nothing in a gap is missed.
      const since = Math.max(lastAt, Math.floor(Date.now() / 1000) - SINCE_HOURS * 3600);
      ws = new WebSocket(wsUrl(eventsPath(hostId, { types: [], containers: [], since })));
      ws.onopen = () => {
        // The first one starts the list afresh, or a host that came back would show everything twice.
        const fresh = !opened;
        opened = true;
        setState((s) => ({ status: "live", message: "", events: fresh ? [] : s.events }));
      };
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
        const event = data as EngineEvent;
        attempt = 0;
        const at = Math.floor(Date.parse(event.time) / 1000);
        if (at > lastAt) lastAt = at;
        if (!seen.add(event)) return; // sent again after a reconnect
        if (noise.isNoise(event)) return;
        const row = { ...event, seq: ++seq };
        setState((s) => ({ ...s, events: prependCapped(s.events, [row], MAX_KEPT) }));
      };
      ws.onclose = () => {
        if (stopped) return;
        setState((s) => (s.status === "failed" ? s : { ...s, status: "connecting" }));
        timer = setTimeout(connect, retryDelay(attempt++));
      };
    };
    connect();
    return () => {
      stopped = true;
      clearTimeout(timer);
      ws?.close();
    };
  }, [hostId, enabled]);

  return state;
}

/** The newest update or rollback on this host, pinned above the events: what it touched and how it ended. */
function LastUpdate({ hostId }: { hostId: string }) {
  const jobs = useHostUpdateJobs(hostId);
  const [open, setOpen] = useState<string | null>(null);
  const job = latestWorkloadJob(jobs.data);
  const dialog = open && <UpdateJobDialog jobId={open} onClose={() => setOpen(null)} />;
  if (!job) return dialog || (!jobs.isPending && !jobs.error ? <p className="border-b border-line px-4 py-2 text-xs text-muted">No updates by BoxShip on this host yet.</p> : null);
  const look = jobLook(job.status);
  const names = jobWorkloads(job);
  return (
    <div className="border-b border-line px-4 py-2.5 text-sm">
      <div className="flex items-baseline justify-between gap-3 text-xs text-muted">
        <span>{job.kind.startsWith("rollback") ? "Last update job, a rollback" : "Last update"}</span>
        <EventTime iso={job.endedAt || job.startedAt} />
      </div>
      <div className="mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="min-w-0 flex-1 font-medium [overflow-wrap:anywhere]">{names.length > 0 ? names.join(", ") : jobTitle(job)}</span>
        <Badge tone={look.tone} icon={look.icon}>
          {look.label}
        </Badge>
        <button type="button" onClick={() => setOpen(job.id)} className="cursor-pointer text-accent hover:underline">
          View job
        </button>
      </div>
      {dialog}
    </div>
  );
}

/** "14:32" for today, else the short date and time; to the second in the tooltip. */
function EventTime({ iso }: { iso: string }) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return null;
  const today = d.toDateString() === new Date().toDateString();
  return (
    <time dateTime={iso} title={formatExact(iso)} className="figures shrink-0 text-xs whitespace-nowrap text-muted">
      {today ? d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" }) : formatDate(iso)}
    </time>
  );
}

/** Events that were there when the page opened are not news: they arrive within this time. */
const SETTLE_MS = 1_500;
const lineSign = (l: ActivityLine) => l.text;

/** Host overview: the last update, then what happened lately in plain words, newest first. The Activity page has every event. */
export function RecentActivity({ hostId, online }: { hostId: string; online: boolean }) {
  const { status, events, message } = useRecentEvents(hostId, online);
  const page = `/hosts/${encodeURIComponent(hostId)}/events`;
  const away = useHostAway();
  const [settled, setSettled] = useState(false);
  useEffect(() => {
    if (status !== "live") return;
    const t = setTimeout(() => setSettled(true), SETTLE_MS);
    return () => clearTimeout(t);
  }, [status]);
  const rows = useMemo(() => foldEvents(events, MAX_SHOWN), [events]);
  const fresh = useChangedRows(settled ? rows : undefined, lineSign);

  let empty = "";
  if (away !== "") empty = away === "new" ? "Shows up once the agent connects." : "Shows up once the host is back.";
  else if (!online) empty = "Connecting to the event stream…";
  else if (status === "failed") empty = `Events are not available: ${message}`;
  else if (rows.length === 0) empty = status === "live" ? `Nothing happened in the last ${SINCE_HOURS} hours.` : "Connecting to the event stream…";

  return (
    <Card
      as="h3"
      flush
      icon={Activity}
      title="Activity"
      actions={
        <Link to={page} className="text-sm text-accent hover:underline">
          All activity
        </Link>
      }
    >
      <LastUpdate hostId={hostId} />
      {rows.length === 0 ? (
        <p className="px-4 py-3 text-sm text-muted">{empty}</p>
      ) : (
        <ul className="py-1.5">
          {rows.map((e) => {
            const Icon = icons[e.type] ?? Server;
            return (
              <li key={e.id} data-live={fresh.has(e.id) || undefined} className="flex min-h-8 items-center gap-2.5 px-4 text-sm">
                <Icon aria-hidden="true" className="size-4 shrink-0 text-muted" strokeWidth={1.5} />
                <span className="flex min-w-0 flex-1 gap-1.5" title={`${e.name} ${e.text}`}>
                  <span className="sr-only">{sentenceCase(e.type)} </span>
                  <span className="min-w-10 truncate font-medium">{e.name}</span>{" "}
                  <span className="max-w-[60%] shrink-0 truncate text-muted">{e.text}</span>
                </span>
                <EventTime iso={e.time} />
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}
