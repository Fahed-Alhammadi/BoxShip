import { useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { api } from "../api/client";
import type { Container } from "../api/types";
import { Download, X } from "lucide-react";
import { Button, IconButton, SearchField, inputClass } from "./ui";

export const MAX_LOG_LINES = 10000;
const TAILS = [100, 500, 1000, 5000];
const FLUSH_MS = 100;
const LINE_HEIGHT = 20; // px; rows never wrap, so the height is fixed
const OVERSCAN = 20;
const DEFAULT_VIEWPORT = 600;

type Status = "connecting" | "live" | "loaded" | "disconnected" | "error";

interface Line {
  id: number; // stable, increasing: used as the React key
  text: string;
}

/** The single log buffer, mutated in place; a version counter tells React when it changed. */
interface LogBuffer {
  lines: Line[];
  nextId: number;
}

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
  const [attempt, setAttempt] = useState(0);
  const [status, setStatus] = useState<Status>("connecting");
  const [version, setVersion] = useState(0);
  const [buf] = useState<LogBuffer>(() => ({ lines: [], nextId: 0 }));

  const pattern = useMemo(() => (search ? new RegExp(escapeRegExp(search), "i") : null), [search]);
  const matches = useMemo(
    () => (pattern ? buf.lines.filter((l) => pattern.test(l.text)).length : 0),
    // `version` signals that buf.lines changed in place
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [pattern, buf, version],
  );

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") onClose?.();
  }

  function download() {
    const blob = new Blob([buf.lines.map((l) => l.text).join("\n") + "\n"], { type: "text/plain" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `${container.name}.log`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  return (
    <aside
      aria-label={`Logs for ${container.name}`}
      onKeyDown={onKeyDown}
      className={
        inline
          ? "flex h-[calc(100vh-19rem)] min-h-96 flex-col overflow-hidden rounded-lg border border-line bg-surface"
          : "fixed inset-y-0 right-0 z-40 flex w-full max-w-3xl flex-col border-l border-line bg-surface shadow-pop"
      }
    >
      {!inline && (
        <div className="flex items-center justify-between gap-2 border-b border-line px-4 py-2.5">
          <h2 className="truncate text-sm font-semibold">
            Logs: <span className="font-mono">{container.name}</span>
          </h2>
          <IconButton label="Close logs" onClick={() => onClose?.()}>
            <X aria-hidden="true" />
          </IconButton>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-line bg-surface-2 px-4 py-2 text-sm">
        <label className="flex items-center gap-1.5">
          <input type="checkbox" className="accent-[var(--accent)]" checked={follow} onChange={(e) => setFollow(e.target.checked)} />
          Follow
        </label>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" className="accent-[var(--accent)]" checked={timestamps} onChange={(e) => setTimestamps(e.target.checked)} />
          Timestamps
        </label>
        <label className="flex items-center gap-1.5">
          Tail
          <select className={inputClass} value={tail} onChange={(e) => setTail(Number(e.target.value))}>
            {TAILS.map((t) => (
              <option key={t} value={t}>
                {t}
              </option>
            ))}
          </select>
        </label>
        <SearchField label="Search logs" placeholder="Search logs…" value={search} onChange={setSearch} className="w-52" />
        {search && <span className="text-muted">{matches} matching</span>}
        <Button onClick={download} disabled={buf.lines.length === 0}>
          <Download aria-hidden="true" />
          Download .log
        </Button>
        <span role="status" className="ml-auto flex items-center gap-2 text-xs text-muted">
          {status === "connecting" && "Connecting…"}
          {status === "live" && "Live"}
          {status === "loaded" && `${buf.lines.length} lines`}
          {status === "error" && "Failed to load logs"}
          {status === "disconnected" && (
            <>
              Disconnected
              <Button onClick={() => setAttempt((n) => n + 1)}>Reconnect</Button>
            </>
          )}
        </span>
      </div>
      <LogStream
        // Changing any connection parameter remounts the stream, which clears the buffer.
        key={`${hostId}/${container.id}/${follow}/${timestamps}/${tail}/${attempt}`}
        hostId={hostId}
        containerId={container.id}
        follow={follow}
        timestamps={timestamps}
        tail={tail}
        pattern={pattern}
        buf={buf}
        version={version}
        onStatus={setStatus}
        onChange={() => setVersion((v) => v + 1)}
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
  onStatus: (s: Status) => void;
  onChange: () => void;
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

function resetBuffer(buf: LogBuffer): void {
  buf.lines.length = 0;
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** Appends text to the buffer, splitting on newlines; returns the unfinished tail. */
function appendText(buf: LogBuffer, partial: string, text: string): string {
  const parts = (partial + text).split("\n");
  const rest = parts.pop() ?? "";
  for (const p of parts) buf.lines.push({ id: buf.nextId++, text: p.endsWith("\r") ? p.slice(0, -1) : p });
  if (buf.lines.length > MAX_LOG_LINES) buf.lines.splice(0, buf.lines.length - MAX_LOG_LINES);
  return rest;
}

function LogStream(props: StreamProps) {
  const { buf, pattern, version, onStatus, onChange } = props;
  const paneRef = useRef<HTMLDivElement>(null);
  const [stuck, setStuck] = useState(true); // scrolled to the bottom: follow new lines
  const [scrollTop, setScrollTop] = useState(0);
  const [viewport, setViewport] = useState(DEFAULT_VIEWPORT);

  useEffect(() => {
    let partial = "";
    let timer: ReturnType<typeof setTimeout> | undefined;
    let closed = false;

    const finish = () => {
      if (partial) {
        appendText(buf, "", partial + "\n");
        partial = "";
      }
      clearTimeout(timer);
      timer = undefined;
      onChange();
    };
    const schedule = () => {
      timer ??= setTimeout(() => {
        timer = undefined;
        onChange();
      }, FLUSH_MS);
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
          partial = appendText(buf, "", text);
          finish();
          onStatus("loaded");
        })
        .catch(() => {
          if (!closed) onStatus("error");
        });
      return () => {
        closed = true;
        clearTimeout(timer);
      };
    }

    const ws = new WebSocket(logsWebSocketUrl(path));
    ws.onopen = () => onStatus("live");
    ws.onmessage = (ev: MessageEvent) => {
      if (typeof ev.data !== "string") return;
      partial = appendText(buf, partial, ev.data);
      schedule();
    };
    ws.onclose = () => {
      if (closed) return;
      finish();
      onStatus("disconnected");
    };
    return () => {
      closed = true;
      clearTimeout(timer);
      ws.close();
    };
    // props is read once per mount: the parent remounts this component via `key`
    // whenever a connection parameter changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useLayoutEffect(() => {
    const el = paneRef.current;
    if (!el) return;
    if (el.clientHeight) setViewport(el.clientHeight);
    if (stuck) el.scrollTop = el.scrollHeight;
  }, [version, stuck]);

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
      className="flex-1 overflow-auto bg-bg font-mono text-code"
    >
      <div className="relative min-w-full" style={{ height: total * LINE_HEIGHT, width: "max-content" }}>
        {buf.lines.slice(first, last).map((l, n) => (
          <div
            key={l.id}
            data-line=""
            className="absolute left-0 px-3 whitespace-pre"
            style={{ top: (first + n) * LINE_HEIGHT, height: LINE_HEIGHT, lineHeight: `${LINE_HEIGHT}px` }}
          >
            {highlight(l.text, pattern)}
          </div>
        ))}
      </div>
    </div>
  );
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
