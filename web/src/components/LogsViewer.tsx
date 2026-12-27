import { useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode, type RefObject } from "react";
import { retryDelay, WS_ACCESS_ENDED, WS_NORMAL } from "../api/backoff";
import { api } from "../api/client";
import type { Container } from "../api/types";
import { Download, X } from "lucide-react";
import { Badge, Button, FilterToggle, IconButton, SearchField, inputClass, panelClass } from "./ui";
import { useFillHeight } from "./useFillHeight";
import { addLines, linesAfter, resetBuffer, splitLines, type LogBuffer } from "./logBuffer";

const TAILS = [100, 500, 1000, 5000];
const FLUSH_MS = 100;
/** After a reconnect: how long without new text, and at most, the lines sent again are collected. */
const CATCH_UP_QUIET_MS = 300;
const CATCH_UP_MAX_MS = 1500;
const LINE_HEIGHT = 20; // px; rows never wrap, so the height is fixed
const OVERSCAN = 20;
const DEFAULT_VIEWPORT = 600;

type Status = "connecting" | "live" | "loaded" | "ended" | "disconnected" | "error";

interface Props {
  hostId: string;
  container: Pick<Container, "id" | "name">;
  /** Closes the drawer; leave out with `inline`. */
  onClose?: () => void;
  /** Drawn in the page (a container's Logs tab) instead of as a drawer over it. */
  inline?: boolean;
}

/** Right-hand drawer showing a container's logs, streamed over a WebSocket when following. */
export function LogsViewer({ hostId, container, onClose, inline = false }: Props) {
  const [follow, setFollow] = useState(true);
  const [timestamps, setTimestamps] = useState(false);
  const [tail, setTail] = useState(500);
  const [search, setSearch] = useState("");
  const reconnectRef = useRef<() => void>(() => {});
  const [status, setStatus] = useState<Status>("connecting");
  const [version, setVersion] = useState(0);
  const [buf] = useState<LogBuffer>(() => ({ lines: [], nextId: 0, trimmed: 0 }));

  const fill = useFillHeight<HTMLElement>();

  const pattern = useMemo(() => (search ? new RegExp(escapeRegExp(search), "i") : null), [search]);
  const matches = useMemo(
    () => (pattern ? buf.lines.filter((l) => !l.note && pattern.test(l.text)).length : 0),
    // `version` signals that buf.lines changed in place
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [pattern, buf, version],
  );

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") onClose?.();
  }

  function download() {
    const blob = new Blob([buf.lines.filter((l) => !l.note).map((l) => l.text).join("\n") + "\n"], { type: "text/plain" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `${container.name}.log`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  const count = buf.lines.length;
  return (
    <aside
      ref={inline ? fill : undefined}
      aria-label={`Logs for ${container.name}`}
      onKeyDown={onKeyDown}
      className={
        inline
          ? `flex min-h-96 flex-col overflow-hidden ${panelClass}`
          : "animate-sheet fixed inset-y-0 right-0 z-40 flex w-full max-w-3xl flex-col overflow-hidden float sm:inset-y-3 sm:right-3 sm:rounded-xl"
      }
    >
      {!inline && (
        <div className="flex items-center justify-between gap-2 border-b border-line py-1.5 pr-2 pl-4">
          <h2 className="truncate text-base font-semibold">Logs: {container.name}</h2>
          <IconButton label="Close logs" onClick={() => onClose?.()}>
            <X aria-hidden="true" />
          </IconButton>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2 border-b border-line px-3 py-2 sm:px-4">
        <SearchField label="Search logs" placeholder="Search logs…" value={search} onChange={setSearch} className="w-full sm:w-auto sm:max-w-64 sm:min-w-36 sm:flex-1" />
        {search && <span className="figures text-xs text-muted max-sm:w-full">{matches} matching</span>}
        <FilterToggle checked={follow} onChange={(e) => setFollow(e.target.checked)}>
          Follow
        </FilterToggle>
        <FilterToggle checked={timestamps} onChange={(e) => setTimestamps(e.target.checked)}>
          Timestamps
        </FilterToggle>
        <label className="flex items-center gap-2 text-sm">
          Tail
          <select className={inputClass} value={tail} onChange={(e) => setTail(Number(e.target.value))}>
            {TAILS.map((t) => (
              <option key={t} value={t}>
                {t}
              </option>
            ))}
          </select>
        </label>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <span role="status" className="flex items-center gap-2 text-xs text-muted">
            {status === "connecting" && "Connecting…"}
            {status === "live" && <Badge tone="ok">Live</Badge>}
            {status === "loaded" && `${count} lines`}
            {status === "error" && <Badge tone="bad">Failed to load logs</Badge>}
            {status === "ended" && "Ended, goes on when there is more"}
            {status === "disconnected" && <Badge tone="warn">Disconnected, trying again</Badge>}
          </span>
          {(status === "ended" || status === "disconnected") && <Button onClick={() => reconnectRef.current()}>Reconnect</Button>}
          <Button onClick={download} disabled={count === 0} title="Download .log">
            <Download aria-hidden="true" />
            <span className="max-sm:sr-only">Download .log</span>
          </Button>
        </div>
      </div>
      <LogStream
        // Changing any connection parameter remounts the stream, which clears the buffer.
        key={`${hostId}/${container.id}/${follow}/${timestamps}/${tail}`}
        hostId={hostId}
        containerId={container.id}
        follow={follow}
        timestamps={timestamps}
        tail={tail}
        pattern={pattern}
        buf={buf}
        version={version}
        reconnectRef={reconnectRef}
        onStatus={setStatus}
        onChange={() => setVersion((v) => v + 1)}
        quiet={status === "live" || status === "loaded" || status === "ended"}
      />
    </aside>
  );
}

interface StreamProps {
  hostId: string;
  containerId: string;
  follow: boolean;
  timestamps: boolean;
  tail: number;
  pattern: RegExp | null;
  buf: LogBuffer;
  version: number;
  /** Set by the stream: opens it again at once. */
  reconnectRef: RefObject<() => void>;
  onStatus: (s: Status) => void;
  onChange: () => void;
  /** The logs were read: when there are none, say so. */
  quiet: boolean;
}

function logsPath(p: StreamProps): string {
  const q = new URLSearchParams({ tail: String(p.tail), timestamps: p.timestamps ? "1" : "0" });
  if (p.follow) q.set("follow", "1");
  return `/hosts/${encodeURIComponent(p.hostId)}/containers/${encodeURIComponent(p.containerId)}/logs?${q}`;
}

export function logsWebSocketUrl(path: string): string {
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${location.host}/api${path}`;
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function LogStream(props: StreamProps) {
  const { buf, pattern, version, reconnectRef, onStatus, onChange } = props;
  const paneRef = useRef<HTMLDivElement>(null);
  const [stuck, setStuck] = useState(true); // scrolled to the bottom: follow new lines
  const [scrollTop, setScrollTop] = useState(0);
  const [viewport, setViewport] = useState(DEFAULT_VIEWPORT);

  useEffect(() => {
    let partial = "";
    let flush: ReturnType<typeof setTimeout> | undefined;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let closed = false;

    const changed = () => {
      clearTimeout(flush);
      flush = undefined;
      onChange();
    };
    const schedule = () => {
      flush ??= setTimeout(changed, FLUSH_MS);
    };

    resetBuffer(buf);
    onChange();
    onStatus("connecting");
    const path = logsPath(props);

    if (!props.follow) {
      api
        .text(path)
        .then((text) => {
          if (closed) return;
          const { lines, rest } = splitLines("", text);
          addLines(buf, rest ? [...lines, rest] : lines);
          changed();
          onStatus("loaded");
        })
        .catch(() => {
          if (!closed) onStatus("error");
        });
      return () => {
        closed = true;
        clearTimeout(flush);
      };
    }

    let ws: WebSocket | null = null;
    let attempt = 0;
    let cutLine = false; // the last line in the buffer is only the start of one
    // `text` is the same line, longer or sent again: it takes the place of the cut one.
    const replaceCut = (text: string) => {
      if (cutLine && text.startsWith(buf.lines.at(-1)?.text ?? "")) buf.lines.pop();
      cutLine = false;
    };
    let quiet: ReturnType<typeof setTimeout> | undefined;
    let latest: ReturnType<typeof setTimeout> | undefined;
    const connect = () => {
      clearTimeout(retry);
      clearTimeout(quiet);
      clearTimeout(latest);
      partial = "";
      // After a reconnect the last lines arrive once more: they are collected
      // first, and only what the buffer does not have is added.
      let again: string[] | null = buf.lines.length > 0 ? [] : null;
      const catchUp = () => {
        clearTimeout(quiet);
        clearTimeout(latest);
        if (!again) return;
        const got = again;
        again = null;
        if (got.length === 0) {
          // Only an unfinished line, or nothing, was sent again. The cut line waits for the rest of its text.
          cutLine &&= partial !== "";
          return;
        }
        if (cutLine) buf.lines.pop();
        cutLine = false;
        const own = buf.lines.filter((l) => !l.note).map((l) => l.text);
        const fresh = linesAfter(own, got);
        if (fresh?.length === 0) return;
        attempt = 0;
        addLines(buf, [fresh ? "Reconnected" : "Reconnected. Some lines in between may be missing."], true);
        addLines(buf, fresh ?? got);
        changed();
      };
      const socket = new WebSocket(logsWebSocketUrl(path));
      ws = socket;
      const caughtUp = () => {
        if (closed || ws !== socket) return; // the buffer belongs to another connection now
        catchUp();
        onStatus("live");
      };
      socket.onopen = () => {
        if (!again) return onStatus("live");
        latest = setTimeout(caughtUp, CATCH_UP_MAX_MS);
        quiet = setTimeout(caughtUp, CATCH_UP_QUIET_MS);
      };
      socket.onmessage = (ev: MessageEvent) => {
        if (closed || ws !== socket || typeof ev.data !== "string") return;
        const { lines, rest } = splitLines(partial, ev.data);
        partial = rest;
        if (again) {
          again.push(...lines);
          clearTimeout(quiet);
          quiet = setTimeout(caughtUp, CATCH_UP_QUIET_MS);
          return;
        }
        if (lines.length > 0) {
          attempt = 0;
          replaceCut(lines[0]);
        }
        addLines(buf, lines);
        schedule();
      };
      socket.onclose = (ev?: CloseEvent) => {
        if (closed || ws !== socket) return;
        const ended = ev?.code === WS_NORMAL;
        if (again && !ended) {
          // Cut off while the last lines were sent again: the next try sends them once more.
          again = null;
          partial = "";
        }
        catchUp();
        if (partial) {
          replaceCut(partial);
          addLines(buf, [partial]);
          partial = "";
          cutLine = true;
        }
        changed();
        onStatus(ended ? "ended" : "disconnected");
        // A stopped container closes the stream as well: it is asked again
        // every now and then, so its logs go on when it starts.
        if (ev?.code !== WS_ACCESS_ENDED) retry = setTimeout(connect, retryDelay(attempt++));
      };
    };
    reconnectRef.current = () => {
      attempt = 0;
      const old = ws;
      ws = null;
      old?.close();
      onStatus("connecting");
      connect();
    };
    connect();
    return () => {
      closed = true;
      clearTimeout(flush);
      clearTimeout(retry);
      clearTimeout(quiet);
      clearTimeout(latest);
      ws?.close();
    };
    // props is read once per mount: the parent remounts this component via `key`
    // whenever a connection parameter changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Lines dropped from the front of the buffer up to the last render.
  const trimmed = useRef(buf.trimmed);
  useLayoutEffect(() => {
    const el = paneRef.current;
    if (!el) return;
    if (el.clientHeight) setViewport(el.clientHeight);
    const dropped = buf.trimmed - trimmed.current;
    trimmed.current = buf.trimmed;
    if (stuck) el.scrollTop = el.scrollHeight;
    else if (dropped > 0) {
      // Rows are placed by their index: move along, so the text being read stays put.
      el.scrollTop = Math.max(0, el.scrollTop - dropped * LINE_HEIGHT);
      setScrollTop(el.scrollTop);
    }
  }, [version, stuck, buf]);

  function onScroll() {
    const el = paneRef.current;
    if (!el) return;
    setScrollTop(el.scrollTop);
    setStuck(el.scrollHeight - el.scrollTop - el.clientHeight < LINE_HEIGHT * 1.5);
  }

  // Windowed rendering: only the visible rows plus overscan are in the DOM.
  const total = buf.lines.length;
  const top = stuck ? Math.max(0, total * LINE_HEIGHT - viewport) : scrollTop;
  const first = Math.max(0, Math.floor(top / LINE_HEIGHT) - OVERSCAN);
  const last = Math.min(total, Math.ceil((top + viewport) / LINE_HEIGHT) + OVERSCAN);

  return (
    <div
      ref={paneRef}
      onScroll={onScroll}
      tabIndex={0}
      role="log"
      aria-label="Log output"
      className="min-h-0 flex-1 overflow-auto bg-bg py-1.5 font-mono text-code focus-visible:-outline-offset-2"
    >
      {total === 0 && props.quiet && <p className="px-4 py-2 font-sans text-sm text-muted">No log lines.</p>}
      <div className="relative min-w-full" style={{ height: total * LINE_HEIGHT, width: "max-content" }}>
        {buf.lines.slice(first, last).map((l, n) => (
          <div
            key={l.id}
            data-line=""
            className={`absolute left-0 px-4 whitespace-pre ${l.note ? "text-muted italic" : lineTone(l.text)}`}
            style={{ top: (first + n) * LINE_HEIGHT, height: LINE_HEIGHT, lineHeight: `${LINE_HEIGHT}px` }}
          >
            {l.note ? `— ${l.text} —` : highlight(l.text, pattern)}
          </div>
        ))}
      </div>
    </div>
  );
}

/** Lines that name an error or a warning stand out. A help for the eye: the word itself says it. */
export function lineTone(line: string): string {
  if (/\b(error|fatal|panic|critical)\b/i.test(line)) return "text-bad";
  if (/\bwarn(ing)?\b/i.test(line)) return "text-warn";
  return "";
}

function highlight(line: string, pattern: RegExp | null): ReactNode {
  if (!pattern || !pattern.test(line)) return line || " ";
  const re = new RegExp(pattern.source, "gi");
  const out: ReactNode[] = [];
  let from = 0;
  for (const m of line.matchAll(re)) {
    if (m.index > from) out.push(line.slice(from, m.index));
    out.push(
      <mark key={m.index} className="rounded-sm bg-warn-bg text-warn">
        {m[0]}
      </mark>,
    );
    from = m.index + m[0].length;
  }
  out.push(line.slice(from));
  return out;
}
