import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import {
  EVENT_TYPES,
  eventsPath,
  isErrorFrame,
  NoiseFilter,
  RecentEvents,
  wsUrl,
  type EngineEvent,
  type EventType,
} from "../api/events";
import { retryDelay } from "../api/backoff";
import { Activity, Box, ChevronDown, Eraser, HardDrive, Network, Package, Pause, Play, Server } from "lucide-react";
import { formatExact, sentenceCase, shortName } from "../format";
import { ContainerLink } from "../components/ContainerLink";
import { useHostAway } from "../components/hostAway";
import { useChangedRows } from "../components/liveRows";
import { ListHead } from "../components/ListHead";
import { Toolbar } from "../components/Toolbar";
import {
  Badge,
  Button,
  EmptyState,
  ErrorBanner,
  FilterMenu,
  FilterToggle,
  FormRow,
  inputClass,
  PageHeader,
  panelClass,
  SearchField,
  table,
  type Tone,
} from "../components/ui";

/** The page keeps at most this many events (newest first), and as many of the hidden kind (NoiseFilter). */
export const MAX_EVENTS = 1000;
const CONTAINER_RE = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/;
const GONE_ACTIONS = new Set(["destroy", "delete", "remove", "prune", "untag"]);

interface Row extends EngineEvent {
  seq: number;
  /** A health check or a helper container: only shown with the filter on. */
  noise: boolean;
}

/**
 * Adds new rows (newest first) and drops the oldest over the limit. Health
 * checks have a limit of their own, so that they never push out what matters.
 */
export function keepNewest<T extends { noise: boolean }>(added: readonly T[], list: readonly T[], max: number): T[] {
  let noise = 0;
  let rest = 0;
  return [...added, ...list].filter((e) => (e.noise ? ++noise : ++rest) <= max);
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

const columns = "sm:grid-cols-[6.5rem_7rem_minmax(0,1.4fr)_minmax(0,1fr)_6.5rem]";

function EventRow({ hostId, e, fresh }: { hostId: string; e: Row; fresh: boolean }) {
  const [open, setOpen] = useState(false);
  const link = objectLink(hostId, e);
  const name = e.actorName || shortName(e.actorId) || "—";
  const attrs = Object.entries(e.attributes ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const TypeIcon = typeIcon[e.type] ?? Box;
  return (
    <li data-live={fresh || undefined} className="px-4 hover:bg-surface-2/60">
      {/* On a phone: name and time, under it the action and Details. */}
      <div className={`grid min-h-10 grid-cols-[1rem_minmax(0,1fr)_auto] items-center gap-x-2.5 py-1.5 text-sm sm:gap-x-3 sm:py-1 ${columns}`}>
        <time
          dateTime={e.time}
          title={formatExact(e.time)}
          className="figures text-xs whitespace-nowrap text-muted max-sm:order-3 max-sm:text-right sm:text-sm"
        >
          {new Date(e.time).toLocaleTimeString()}
        </time>
        <span className="inline-flex items-center gap-2 text-muted max-sm:order-1">
          <TypeIcon aria-hidden="true" className="size-4 shrink-0" strokeWidth={1.5} />
          <span className="max-sm:sr-only">{sentenceCase(e.type)}</span>
        </span>
        <span className="min-w-0 truncate max-sm:order-2" title={e.actorName || e.actorId || undefined}>
          {link && e.type === "container" && e.actorName ? (
            <ContainerLink hostId={hostId} id={e.actorId} name={e.actorName} className={table.name}>
              {name}
            </ContainerLink>
          ) : link ? (
            <Link to={link} className={table.name}>
              {name}
            </Link>
          ) : (
            <span className="font-medium">{name}</span>
          )}
        </span>
        <span className="min-w-0 text-muted [overflow-wrap:anywhere] max-sm:order-4 max-sm:col-start-2 max-sm:text-xs">{e.action}</span>
        <span className="justify-self-end max-sm:order-5">
          {attrs.length > 0 && (
            <button
              type="button"
              className="-mr-1.5 inline-flex min-h-10 cursor-pointer items-center gap-0.5 rounded-md px-1.5 text-xs whitespace-nowrap text-muted hover:bg-idle-bg hover:text-fg max-sm:-my-2 lg:min-h-7"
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
        <dl className="mt-1 mb-2.5 grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-0.5 rounded-md bg-bg px-3 py-2 font-mono text-xs">
          {attrs.map(([k, v]) => (
            <div key={k} className="contents">
              <dt className="text-muted">{k}</dt>
              <dd className="min-w-0 [overflow-wrap:anywhere]">{v}</dd>
            </div>
          ))}
        </dl>
      )}
    </li>
  );
}

/** What was there when the stream opened (a replay) is not news: it arrives within this time. */
const SETTLE_MS = 1_500;
const sameAlways = () => "";

/** The rows of one stream; the ones that arrive while it is read are tinted for a moment. */
function EventList({ hostId, rows, live }: { hostId: string; rows: Row[]; live: boolean }) {
  const [settled, setSettled] = useState(false);
  useEffect(() => {
    if (!live) return;
    const t = setTimeout(() => setSettled(true), SETTLE_MS);
    return () => clearTimeout(t);
  }, [live]);
  const ids = useMemo(() => rows.map((e) => ({ id: String(e.seq) })), [rows]);
  const fresh = useChangedRows(settled ? ids : undefined, sameAlways);
  if (rows.length === 0) return null;
  return (
    <>
      <div aria-hidden="true" className={`hidden h-9 items-center gap-x-3 border-b border-line px-4 text-xs font-medium text-muted sm:grid ${columns}`}>
        <span>Time</span>
        <span>Type</span>
        <span>Name</span>
        <span>Action</span>
      </div>
      <ol aria-label="Events" className="divide-y divide-line">
        {rows.map((e) => (
          <EventRow key={e.seq} hostId={hostId} e={e} fresh={fresh.has(String(e.seq))} />
        ))}
      </ol>
    </>
  );
}

/** Live engine event stream with filters. */
export function EventsPage() {
  const { hostId = "" } = useParams();
  // An agent that never connected has no events yet: nothing to connect to, and nothing that was cut.
  const away = useHostAway();
  const unseen = away === "new";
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
  // Events that arrived while paused, newest first.
  const held = useRef<Row[]>([]);
  const [heldCount, setHeldCount] = useState(0);
  // Health checks and BoxShip's own helpers, left out as on the overview.
  const [showNoise, setShowNoise] = useState(false);

  const path = eventsPath(hostId, { types, containers, since });
  // Another filter (or host) is another list: start it empty, or a replay
  // would add the same events again and unticked types would stay.
  const [shownPath, setShownPath] = useState(path);
  if (path !== shownPath) {
    setShownPath(path);
    setEvents([]);
    setHeldCount(0);
    setStatus("connecting");
    setError(null);
  }

  useEffect(() => {
    pausedRef.current = paused;
  }, [paused]);

  useEffect(() => {
    if (types.length === 0 || unseen) return;
    let ws: WebSocket | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;
    let stopped = false;
    // Where to go on after a reconnect, in Unix seconds: unset until a connection has opened.
    let resumeAt: number | undefined;
    let lastAt: number | undefined;
    const seen = new RecentEvents();
    const noise = new NoiseFilter();
    held.current = [];
    const connect = (url: string) => {
      ws = new WebSocket(wsUrl(url));
      ws.onopen = () => {
        attempt = 0;
        resumeAt ??= since ?? Math.floor(Date.now() / 1000);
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
        const event = data as EngineEvent;
        const at = Math.floor(Date.parse(event.time) / 1000);
        if (at > (lastAt ?? 0)) lastAt = at;
        if (!seen.add(event)) return; // replayed after a reconnect
        const row = { ...event, seq: ++seq.current, noise: noise.isNoise(event) };
        if (pausedRef.current) {
          held.current = keepNewest([row], held.current, MAX_EVENTS);
          setHeldCount(held.current.filter((e) => !e.noise).length);
          return;
        }
        setEvents((prev) => keepNewest([row], prev, MAX_EVENTS));
      };
      ws.onclose = () => {
        if (stopped) return;
        setStatus("reconnecting");
        // Go on from the last event, so that nothing in the gap is missed.
        const from = lastAt ?? resumeAt;
        const next = from === undefined ? path : eventsPath(hostId, { types, containers, since: from });
        timer = setTimeout(() => connect(next), retryDelay(attempt++));
      };
    };
    connect(path);
    return () => {
      stopped = true;
      clearTimeout(timer);
      ws?.close();
    };
    // path stands for the host, the types, the containers and since.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [path, unseen]);

  function togglePause() {
    if (paused) {
      const rows = held.current;
      held.current = [];
      setHeldCount(0);
      setEvents((prev) => keepNewest(rows, prev, MAX_EVENTS));
    }
    setPaused(!paused);
  }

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
      : unseen
        ? "Not connected yet"
        : status === "live"
        ? paused
          ? heldCount > 0
            ? `Paused, ${heldCount} new`
            : "Paused"
          : "Live"
        : status === "reconnecting"
          ? "Reconnecting…"
          : "Connecting…";
  const statusTone: Tone =
    types.length === 0 || unseen ? "idle" : status === "live" ? (paused ? "warn" : "ok") : status === "reconnecting" ? "warn" : "idle";

  const listed = showNoise ? events : events.filter((e) => !e.noise);
  const hidden = events.length - listed.length;
  const shown = needle
    ? listed.filter((e) => [e.type, e.action, e.actorName, e.actorId].some((f) => (f ?? "").toLowerCase().includes(needle)))
    : listed;
  const filters = (types.length < EVENT_TYPES.length ? 1 : 0) + (containers.length > 0 ? 1 : 0);
  const lastHour = (on: boolean) => setSince(on ? Math.floor(Date.now() / 1000) - 3600 : undefined);

  let empty: ReactNode = null;
  if (types.length === 0) empty = <EmptyState icon={<Activity />}>No type is chosen. Pick at least one under Filters.</EmptyState>;
  else if (unseen) empty = <EmptyState icon={<Activity />}>Shows up once the agent connects.</EmptyState>;
  else if (listed.length === 0)
    empty = (
      <EmptyState
        icon={<Activity />}
        title={status === "live" ? "Nothing happened yet" : undefined}
        action={since === undefined && <Button onClick={() => lastHour(true)}>Show the last hour</Button>}
      >
        {status === "live"
          ? "Start, stop or create something on this host and it shows here at once."
          : status === "reconnecting"
            ? away
              ? "Shows up once the host is back."
              : "The event stream is cut. It is opened again by itself."
            : "Opening the event stream…"}
      </EmptyState>
    );
  else if (shown.length === 0) empty = <EmptyState icon={<Activity />}>No event shown matches the search.</EmptyState>;

  return (
    <section className="space-y-4">
      <PageHeader
        title="Activity"
        description="What the engine on this host reports, as it happens."
      >
        {/* The top bar says "Live" already: here only what differs from it shows. */}
        <span role="status" className={statusText === "Live" ? "sr-only" : ""}>
          <Badge tone={statusTone}>{statusText}</Badge>
        </span>
      </PageHeader>

      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}

      <section aria-label="Event list" className={panelClass}>
        <ListHead
          icon={Activity}
          title="Events"
          actions={
            <>
              <Button onClick={togglePause} disabled={unseen} aria-pressed={paused}>
                {paused ? <Play aria-hidden="true" /> : <Pause aria-hidden="true" />}
                {paused ? "Resume" : "Pause"}
              </Button>
              <Button onClick={() => setEvents([])} disabled={events.length === 0}>
                <Eraser aria-hidden="true" />
                Clear
              </Button>
            </>
          }
        />
        <Toolbar>
          <SearchField label="Search events" placeholder="Search action or name…" value={search} onChange={setSearch} />
          <FilterToggle checked={since !== undefined} onChange={(e) => lastHour(e.target.checked)}>
            Include the last hour
          </FilterToggle>
          <FilterToggle className="max-sm:order-last" checked={showNoise} onChange={(e) => setShowNoise(e.target.checked)}>
            Health checks and helpers
          </FilterToggle>
          <div className="max-sm:ml-auto">
            <FilterMenu active={filters}>
              <fieldset>
                <legend className="mb-1 text-sm font-medium">Types</legend>
                <div className="grid grid-cols-2 text-sm">
                  {EVENT_TYPES.map((t) => (
                    <label key={t} className="flex min-h-10 cursor-pointer items-center gap-2 lg:min-h-8">
                      <input type="checkbox" checked={types.includes(t)} onChange={() => toggleType(t)} />
                      {sentenceCase(t)}
                    </label>
                  ))}
                </div>
              </fieldset>
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  applyContainers();
                }}
              >
                <FormRow label="Containers (names or IDs)" help="Several with a comma between them. Empty shows all." error={containerError}>
                  {(f) => (
                    <div className="flex gap-2">
                      <input
                        {...f}
                        className={`${inputClass} w-full min-w-0`}
                        placeholder="web, db"
                        value={containerText}
                        onChange={(e) => setContainerText(e.target.value)}
                      />
                      <Button type="submit">Apply</Button>
                    </div>
                  )}
                </FormRow>
              </form>
            </FilterMenu>
          </div>
        </Toolbar>
        <EventList key={path} hostId={hostId} rows={shown} live={status === "live"} />
        {empty}
      </section>
      {(listed.length > 0 || hidden > 0) && (
        <p className="figures px-1 text-xs text-muted">
          {listed.length > 0 && (
            <span>
              {needle ? `${shown.length} of ` : ""}
              {listed.length} event{listed.length === 1 ? "" : "s"} shown (newest first, at most {MAX_EVENTS}).
            </span>
          )}{" "}
          {hidden > 0 && (
            <span>
              {hidden} from health checks and BoxShip's helpers {hidden === 1 ? "is" : "are"} hidden.
            </span>
          )}
        </p>
      )}
    </section>
  );
}
