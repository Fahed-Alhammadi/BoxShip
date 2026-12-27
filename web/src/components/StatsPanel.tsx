import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { retryDelay, WS_ACCESS_ENDED } from "../api/backoff";
import { apiWebSocketUrl, statsPath, type StatsSample } from "../api/containers";
import { formatBytes } from "../format";
import { Sparkline } from "./Sparkline";
import { Activity } from "lucide-react";
import { Figure, StatStrip } from "./StatStrip";
import { Badge, Button, EmptyState, panelClass } from "./ui";

/** Samples kept per chart (the engine sends about one per second). */
export const STATS_WINDOW = 60;

export interface Rates {
  netRx: number;
  netTx: number;
  blockRead: number;
  blockWrite: number;
}

/**
 * Bytes per second between two samples. Counters that went backwards
 * (container restarted) count as 0; samples without a time gap give null.
 */
export function rates(prev: StatsSample, cur: StatsSample): Rates | null {
  const dt = (Date.parse(cur.time) - Date.parse(prev.time)) / 1000;
  if (!(dt > 0)) return null;
  const r = (a: number, b: number) => Math.max(0, (b - a) / dt);
  return {
    netRx: r(prev.netRx, cur.netRx),
    netTx: r(prev.netTx, cur.netTx),
    blockRead: r(prev.blockRead, cur.blockRead),
    blockWrite: r(prev.blockWrite, cur.blockWrite),
  };
}

interface History {
  last?: StatsSample;
  cpu: number[];
  mem: number[];
  net: number[];
  block: number[];
  rate?: Rates;
}

const EMPTY: History = { cpu: [], mem: [], net: [], block: [] };

function push(list: number[], v: number): number[] {
  const out = list.length >= STATS_WINDOW ? list.slice(1) : list.slice();
  out.push(v);
  return out;
}

/** Adds one sample to the history (pure). */
export function addSample(h: History, s: StatsSample): History {
  const rate = h.last ? rates(h.last, s) : null;
  return {
    last: s,
    cpu: push(h.cpu, s.cpuPercent),
    mem: push(h.mem, s.memUsage),
    net: rate ? push(h.net, rate.netRx + rate.netTx) : h.net,
    block: rate ? push(h.block, rate.blockRead + rate.blockWrite) : h.block,
    rate: rate ?? h.rate,
  };
}

function subscribeVisibility(cb: () => void) {
  document.addEventListener("visibilitychange", cb);
  return () => document.removeEventListener("visibilitychange", cb);
}

function usePageVisible(): boolean {
  return useSyncExternalStore(subscribeVisibility, () => document.visibilityState !== "hidden");
}

type Status = "connecting" | "live" | "ended" | "error" | "closed";

interface Props {
  hostId: string;
  containerId: string;
  running: boolean;
}

/** Stats tab: CPU, memory, network and block I/O in one strip, each with its last minute. Paused while the page is hidden. */
export function StatsPanel({ hostId, containerId, running }: Props) {
  const visible = usePageVisible();
  if (!running)
    return (
      <div className={panelClass}>
        <EmptyState icon={<Activity />}>Live stats are available while the container is running.</EmptyState>
      </div>
    );
  if (!visible) return <p className="text-xs text-muted">Paused while the page is hidden.</p>;
  return <LiveStats key={`${hostId}/${containerId}`} hostId={hostId} containerId={containerId} />;
}

function LiveStats({ hostId, containerId }: { hostId: string; containerId: string }) {
  const [hist, setHist] = useState<History>(EMPTY);
  const [status, setStatus] = useState<Status>("connecting");
  const [message, setMessage] = useState("");

  const reconnect = useRef<() => void>(() => {});

  useEffect(() => {
    let ws: WebSocket | null = null;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;
    const connect = () => {
      clearTimeout(retry);
      let done = false; // the server said why the stream ends
      let fresh = true;
      const socket = new WebSocket(apiWebSocketUrl(statsPath(hostId, containerId)));
      ws = socket;
      socket.onopen = () => setStatus("live");
      socket.onmessage = (ev: MessageEvent) => {
        if (typeof ev.data !== "string") return;
        let msg: StatsSample & { type?: string; message?: string };
        try {
          msg = JSON.parse(ev.data) as typeof msg;
        } catch {
          return;
        }
        if (msg.type === "end") {
          done = true;
          setStatus("ended");
        } else if (msg.type === "error") {
          done = true;
          setMessage(msg.message ?? "");
          setStatus("error");
        } else if (!msg.type) {
          attempt = 0;
          // A new connection starts a new history: rates across a gap would be wrong.
          const first = fresh;
          fresh = false;
          setHist((h) => addSample(first ? EMPTY : h, msg));
        }
      };
      socket.onclose = (ev?: CloseEvent) => {
        if (ws !== socket) return;
        if (!done) setStatus("closed");
        // Also after "The container stopped.": a restart ends the stream too.
        // Once the container is known to be stopped, this panel is gone.
        if (ev?.code !== WS_ACCESS_ENDED) retry = setTimeout(connect, retryDelay(attempt++));
      };
    };
    reconnect.current = () => {
      attempt = 0;
      const old = ws;
      ws = null;
      old?.close();
      setStatus("connecting");
      connect();
    };
    connect();
    return () => {
      clearTimeout(retry);
      const old = ws;
      ws = null;
      old?.close();
    };
  }, [hostId, containerId]);

  const s = hist.last;
  const r = hist.rate;
  const rate = (n: number | undefined) => (n === undefined ? "—" : `${formatBytes(n)}/s`);
  const line = (values: number[], label: string, max?: number) => (
    <Sparkline values={values} max={max} capacity={STATS_WINDOW} label={`${label} over the last minute`} tone="block" />
  );

  return (
    <StatStrip
      label="Live use"
      // The last sample stays, but no longer looks like now.
      stale={s !== undefined && status !== "live"}
      stats={[
        {
          label: "CPU",
          value: <Figure text={s ? `${s.cpuPercent.toFixed(1)} %` : "—"} />,
          detail: "100 % = one full CPU",
          chart: line(hist.cpu, "CPU use"),
        },
        {
          label: "Memory",
          color: "mem",
          value: <Figure text={s ? formatBytes(s.memUsage) : "—"} />,
          detail: s && (s.memLimit > 0 ? `of ${formatBytes(s.memLimit)} (${s.memPercent.toFixed(1)} %)` : "no limit"),
          chart: line(hist.mem, "Memory use", s?.memLimit || undefined),
        },
        {
          label: "Network",
          color: "net",
          value: (
            <>
              ↓ <Figure text={rate(r?.netRx)} />
            </>
          ),
          detail: `↑ ${rate(r?.netTx)}`,
          chart: line(hist.net, "Network traffic"),
        },
        {
          label: "Block I/O",
          color: "disk",
          value: (
            <>
              <span className="text-sm font-medium">Read </span>
              <Figure text={rate(r?.blockRead)} />
            </>
          ),
          detail: `Write ${rate(r?.blockWrite)}`,
          chart: line(hist.block, "Disk traffic"),
        },
      ]}
      footer={
        <>
          <span role="status">
            {status === "connecting" && "Connecting…"}
            {status === "live" &&
              (s ? (
                <>
                  <Badge tone="ok">Live</Badge> · {s.pids} processes
                </>
              ) : (
                "Waiting for the first sample…"
              ))}
            {status === "ended" && "The container stopped."}
            {status === "closed" && "Disconnected."}
            {status === "error" && `Stats failed: ${message}`}
          </span>
          {status !== "connecting" && status !== "live" && <Button onClick={() => reconnect.current()}>Reconnect</Button>}
        </>
      }
    />
  );
}
