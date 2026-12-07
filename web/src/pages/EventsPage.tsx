import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router";
import {
  EVENT_TYPES,
  eventsPath,
  isErrorFrame,
  prependCapped,
  wsUrl,
  type EngineEvent,
  type EventType,
} from "../api/events";
import { Box, ChevronDown, Eraser, HardDrive, Network, Package, Pause, Play, Server } from "lucide-react";
import { formatExact, sentenceCase } from "../format";
import { Badge, Button, ErrorBanner, inputClass, PageHeader, panelClass, SearchField, type Tone } from "../components/ui";

/** The page keeps at most this many events (newest first). */
export const MAX_EVENTS = 1000;
const CONTAINER_RE = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/;
const GONE_ACTIONS = new Set(["destroy", "delete", "remove", "prune", "untag"]);

interface Row extends EngineEvent {
  seq: number;
}

type Status = "connecting" | "live" | "reconnecting";

/** A symbol per kind of object: the kind is a label, not a state, so it carries no status colour. */
const typeIcon: Record<string, typeof Box> = { container: Box, image: Package, network: Network, volume: HardDrive, daemon: Server };

/** In-app link to the event's object, unless the event says it is gone. */
function objectLink(hostId: string, e: EngineEvent): string | null {
  if (!e.actorId || GONE_ACTIONS.has(e.action)) return null;
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const id = encodeURIComponent(e.actorId);
  switch (e.type) {
    case "container":
      return `${base}/containers/${id}`;
    case "image":
      return /^(sha256:)?[a-f0-9]{12,64}$/.test(e.actorId) ? `${base}/images/${id}` : null;
    case "network":
      return `${base}/networks/${id}`;
    case "volume":
      return `${base}/volumes/${id}`;
    default:
      return null;
  }
}

function EventRow({ hostId, e }: { hostId: string; e: Row }) {
  const [open, setOpen] = useState(false);
  const link = objectLink(hostId, e);
  const name = e.actorName || e.actorId.replace(/^sha256:/, "").slice(0, 12) || "—";
  const attrs = Object.entries(e.attributes ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const TypeIcon = typeIcon[e.type] ?? Box;
  return (
    <li className="px-4 py-2 hover:bg-surface-2">
      <div className="grid grid-cols-[auto_auto_1fr] items-center gap-x-3 gap-y-1 text-sm sm:grid-cols-[7rem_7rem_minmax(0,2fr)_minmax(0,1fr)_6.75rem]">
        <time dateTime={e.time} title={formatExact(e.time)} className="font-mono text-code whitespace-nowrap text-muted tabular-nums">
          {new Date(e.time).toLocaleTimeString()}
        </time>
        <span className="inline-flex items-center gap-1.5 text-muted">
          <TypeIcon aria-hidden="true" className="size-4 shrink-0" />
          {sentenceCase(e.type)}
        </span>
        <span className="font-medium">{e.action}</span>
        {link ? (
          <Link to={link} className="col-span-2 min-w-0 break-all text-accent hover:underline sm:col-span-1">
            {name}
          </Link>
        ) : (
          <span className="col-span-2 min-w-0 break-all sm:col-span-1">{name}</span>
        )}
        <span className="justify-self-end">
          {attrs.length > 0 && (
            <button
              type="button"
              className="inline-flex cursor-pointer items-center gap-0.5 rounded-md px-1.5 py-0.5 text-xs text-muted hover:bg-idle-bg hover:text-fg"
              aria-expanded={open}
              onClick={() => setOpen((o) => !o)}
            >
              {open ? "Hide details" : "Details"}
              <ChevronDown aria-hidden="true" className={`size-3.5 transition-transform ${open ? "rotate-180" : ""}`} />
            </button>
          )}
        </span>
      </div>
      {open && (
        <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-4 gap-y-0.5 rounded-md border border-line bg-surface-2 px-3 py-2 font-mono text-code">
          {attrs.map(([k, v]) => (
            <div key={k} className="contents">
              <dt className="text-muted">{k}</dt>
              <dd className="min-w-0 break-all">{v}</dd>
            </div>
          ))}
        </dl>
      )}
    </li>
  );
}

/** Live engine event stream with filters. */
export function EventsPage() {
  const { hostId = "" } = useParams();
  const [types, setTypes] = useState<EventType[]>([...EVENT_TYPES]);
  const [containerText, setContainerText] = useState("");
  const [containers, setContainers] = useState<string[]>([]);
  const [containerError, setContainerError] = useState<string | null>(null);
  const [since, setSince] = useState<number | undefined>(undefined);
  const [paused, setPaused] = useState(false);
  const [events, setEvents] = useState<Row[]>([]);
  const [status, setStatus] = useState<Status>("connecting");
  const [error, setError] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const needle = search.trim().toLowerCase();
  const pausedRef = useRef(false);
  const seq = useRef(0);

  const path = eventsPath(hostId, { types, containers, since });
  // Reconnects do not replay history again.
  const livePath = eventsPath(hostId, { types, containers });

  useEffect(() => {
    pausedRef.current = paused;
  }, [paused]);

  useEffect(() => {
    if (types.length === 0) return;
    let ws: WebSocket | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;
    let stopped = false;
    const connect = (url: string) => {
      ws = new WebSocket(wsUrl(url));
      ws.onopen = () => {
        attempt = 0;
        setStatus("live");
        setError(null);
      };
      ws.onmessage = (m: MessageEvent) => {
        let data: unknown;
        try {
          data = JSON.parse(String(m.data));
        } catch {
          return;
        }
        if (isErrorFrame(data)) {
          setError(data.message);
          return;
        }
        if (pausedRef.current) return;
        const row = { ...(data as EngineEvent), seq: ++seq.current };
        setEvents((prev) => prependCapped(prev, [row], MAX_EVENTS));
      };
      ws.onclose = () => {
        if (stopped) return;
        setStatus("reconnecting");
        const delay = Math.min(30_000, 1000 * 2 ** attempt++);
        timer = setTimeout(() => connect(livePath), delay);
      };
    };
    connect(path);
    return () => {
      stopped = true;
      clearTimeout(timer);
      ws?.close();
    };
  }, [path, livePath, types.length]);

  function toggleType(t: EventType) {
    setTypes((prev) => (prev.includes(t) ? prev.filter((x) => x !== t) : EVENT_TYPES.filter((x) => x === t || prev.includes(x))));
  }

  function applyContainers() {
    const list = containerText
      .split(/[\s,]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    const bad = list.find((c) => !CONTAINER_RE.test(c));
    if (bad) {
      setContainerError(`"${bad}" is not a container name or ID.`);
      return;
    }
    if (list.length > 20) {
      setContainerError("At most 20 containers.");
      return;
    }
    setContainerError(null);
    setContainers(list);
  }

  const statusText =
    types.length === 0
      ? "No types selected"
      : status === "live"
        ? paused
          ? "Paused"
          : "Live"
        : status === "reconnecting"
          ? "Reconnecting…"
          : "Connecting…";
  const statusTone: Tone =
    types.length === 0 ? "idle" : status === "live" ? (paused ? "warn" : "ok") : status === "reconnecting" ? "warn" : "idle";

  const shown = needle
    ? events.filter((e) => [e.type, e.action, e.actorName, e.actorId].some((f) => (f ?? "").toLowerCase().includes(needle)))
    : events;

  return (
    <section className="space-y-4">
      <PageHeader
        title="Events"
        description="What the engine on this host reports, as it happens."
        actions={
          <>
            <Button onClick={() => setPaused((p) => !p)} aria-pressed={paused}>
              {paused ? <Play aria-hidden="true" /> : <Pause aria-hidden="true" />}
              {paused ? "Resume" : "Pause"}
            </Button>
            <Button onClick={() => setEvents([])} disabled={events.length === 0}>
              <Eraser aria-hidden="true" />
              Clear
            </Button>
          </>
        }
      >
        <span role="status">
          <Badge tone={statusTone}>{statusText}</Badge>
        </span>
      </PageHeader>

      <div className={`flex flex-wrap items-end gap-x-6 gap-y-3 px-4 py-3 ${panelClass}`}>
        <fieldset className="space-y-1.5">
          <legend className="text-xs font-medium text-muted">Types</legend>
          <div className="flex h-8 flex-wrap items-center gap-x-4 gap-y-1 text-sm">
            {EVENT_TYPES.map((t) => (
              <label key={t} className="flex items-center gap-1.5">
                <input type="checkbox" className="accent-[var(--accent)]" checked={types.includes(t)} onChange={() => toggleType(t)} />
                {sentenceCase(t)}
              </label>
            ))}
          </div>
        </fieldset>
        <form
          className="space-y-1.5"
          onSubmit={(e) => {
            e.preventDefault();
            applyContainers();
          }}
        >
          <label htmlFor="events-containers" className="block text-xs font-medium text-muted">
            Containers (names or IDs)
          </label>
          <div className="flex gap-2">
            <input
              id="events-containers"
              className={`${inputClass} w-56 max-w-full`}
              placeholder="web, db"
              value={containerText}
              aria-invalid={!!containerError}
              onChange={(e) => setContainerText(e.target.value)}
            />
            <Button type="submit">Apply</Button>
          </div>
          {containerError && <p className="text-xs text-bad">{containerError}</p>}
        </form>
        <label className="flex h-8 items-center gap-1.5 text-sm">
          <input
            type="checkbox"
            className="accent-[var(--accent)]"
            checked={since !== undefined}
            onChange={(e) => setSince(e.target.checked ? Math.floor(Date.now() / 1000) - 3600 : undefined)}
          />
          Include the last hour
        </label>
      </div>

      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}

      <SearchField label="Search events" placeholder="Search action or object…" value={search} onChange={setSearch} />

      <div className={`overflow-hidden ${panelClass}`}>
        <div
          aria-hidden="true"
          className="hidden border-b border-line bg-surface-2 px-4 py-2 text-xs font-semibold text-muted sm:grid sm:grid-cols-[7rem_7rem_minmax(0,2fr)_minmax(0,1fr)_6.75rem] sm:gap-x-3"
        >
          <span>Time</span>
          <span>Type</span>
          <span>Action</span>
          <span>Object</span>
        </div>
        {events.length === 0 ? (
          <p className="py-10 text-center text-sm text-muted">No events yet. Start, stop or create something on this host.</p>
        ) : shown.length === 0 ? (
          <p className="py-10 text-center text-sm text-muted">No event shown matches the search.</p>
        ) : (
          <ol aria-label="Events" className="divide-y divide-line">
            {shown.map((e) => (
              <EventRow key={e.seq} hostId={hostId} e={e} />
            ))}
          </ol>
        )}
      </div>
      {events.length > 0 && (
        <p className="text-xs text-muted tabular-nums">
          {needle ? `${shown.length} of ` : ""}
          {events.length} event{events.length === 1 ? "" : "s"} shown (newest first, at most {MAX_EVENTS}).
        </p>
      )}
    </section>
  );
}
