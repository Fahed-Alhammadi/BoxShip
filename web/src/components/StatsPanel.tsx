import { useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import { apiWebSocketUrl, statsPath, type StatsSample } from "../api/containers";
import { formatBytes } from "../format";
import { Sparkline } from "./Sparkline";
import { Button } from "./ui";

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

/** Stats tab: CPU, memory, network and block I/O tiles with one-minute sparklines. Paused while the page is hidden. */
export function StatsPanel({ hostId, containerId, running }: Props) {
  const visible = usePageVisible();
  const [attempt, setAttempt] = useState(0);
  if (!running) return <p className="text-sm text-muted">Live stats are available while the container is running.</p>;
  if (!visible) return <p className="text-xs text-muted">Paused while the page is hidden.</p>;
  // Remounted per connection: history starts empty, since rates across a gap would be wrong.
  return (
    <LiveStats
      key={attempt}
      hostId={hostId}
      containerId={containerId}
      onReconnect={() => setAttempt((n) => n + 1)}
    />
  );
}

function LiveStats({ hostId, containerId, onReconnect }: { hostId: string; containerId: string; onReconnect: () => void }) {
  const [hist, setHist] = useState<History>(EMPTY);
  const [status, setStatus] = useState<Status>("connecting");
  const [message, setMessage] = useState("");

  useEffect(() => {
    let done = false;
    const ws = new WebSocket(apiWebSocketUrl(statsPath(hostId, containerId)));
    ws.onopen = () => setStatus("live");
    ws.onmessage = (ev: MessageEvent) => {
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
        setHist((h) => addSample(h, msg));
      }
    };
    ws.onclose = () => {
      if (!done) setStatus("closed");
    };
    return () => {
      done = true;
      ws.close();
    };
  }, [hostId, containerId]);

  const s = hist.last;
  const r = hist.rate;
  const rate = (n: number | undefined) => (n === undefined ? "—" : `${formatBytes(n)}/s`);

  return (
    <div className="space-y-3">
      <p role="status" className="flex items-center gap-2 text-xs text-muted">
        {status === "connecting" && "Connecting…"}
        {status === "live" && (s ? `Live · ${s.pids} processes` : "Waiting for the first sample…")}
        {status === "ended" && "The container stopped."}
        {status === "closed" && "Disconnected."}
        {status === "error" && `Stats failed: ${message}`}
        {status !== "connecting" && status !== "live" && <Button onClick={onReconnect}>Reconnect</Button>}
      </p>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Tile title="CPU" value={s ? `${s.cpuPercent.toFixed(1)} %` : "—"} detail="100 % = one full CPU">
          <Sparkline values={hist.cpu} capacity={STATS_WINDOW} label="CPU use over the last minute" />
        </Tile>
        <Tile
          title="Memory"
          value={s ? formatBytes(s.memUsage) : "—"}
          detail={s ? (s.memLimit > 0 ? `of ${formatBytes(s.memLimit)} (${s.memPercent.toFixed(1)} %)` : "no limit") : ""}
        >
          <Sparkline values={hist.mem} max={s?.memLimit || undefined} capacity={STATS_WINDOW} label="Memory use over the last minute" />
        </Tile>
        <Tile title="Network" value={`↓ ${rate(r?.netRx)}`} detail={`↑ ${rate(r?.netTx)}`}>
          <Sparkline values={hist.net} capacity={STATS_WINDOW} label="Network traffic over the last minute" />
        </Tile>
        <Tile title="Block I/O" value={`Read ${rate(r?.blockRead)}`} detail={`Write ${rate(r?.blockWrite)}`}>
          <Sparkline values={hist.block} capacity={STATS_WINDOW} label="Disk traffic over the last minute" />
        </Tile>
      </div>
    </div>
  );
}

function Tile({ title, value, detail, children }: { title: string; value: string; detail: string; children: ReactNode }) {
  return (
    <section className="rounded-lg border border-line bg-surface shadow-xs p-3">
      <h3 className="text-xs font-medium text-muted">{title}</h3>
      <p className="mt-1 text-lg font-semibold tabular-nums">{value}</p>
      <p className="min-h-4 text-xs text-muted tabular-nums">{detail}</p>
      <div className="mt-2">{children}</div>
    </section>
  );
}
