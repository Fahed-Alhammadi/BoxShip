import { useCallback, useEffect, useRef, useState } from "react";
import type { ProgressLine } from "../api/types";
import { formatBytes } from "../format";
import { Check, Copy } from "lucide-react";
import { Button, ErrorBanner, Notice } from "./ui";

export interface LayerProgress {
  id: string;
  status: string;
  current?: number;
  total?: number;
}

export interface ProgressState {
  /** Per-layer (or per-id) progress, in order of first appearance. */
  layers: LayerProgress[];
  /** Build output and status lines without an id. */
  log: string;
  error?: string;
  done?: ProgressLine;
}

/** Most log text kept; older output is dropped from the front. */
const MAX_LOG = 200_000;

export const emptyProgress: ProgressState = { layers: [], log: "" };

/** Folds one NDJSON line into the state (pure, for useReducer or tests). */
export function reduceProgress(s: ProgressState, line: ProgressLine): ProgressState {
  if (line.error) return { ...s, error: line.error };
  if (line.done) return { ...s, done: line };
  let log = s.log;
  let layers = s.layers;
  if (line.stream) log += line.stream;
  if (line.id && line.status) {
    const next: LayerProgress = { id: line.id, status: line.status, current: line.current, total: line.total };
    const i = layers.findIndex((l) => l.id === line.id);
    layers = i < 0 ? [...layers, next] : layers.map((l, j) => (j === i ? next : l));
  } else if (line.status) {
    log += line.status + "\n";
  }
  if (log.length > MAX_LOG) log = log.slice(log.length - MAX_LOG);
  return log === s.log && layers === s.layers ? s : { ...s, log, layers };
}

/** State plus push/reset for a progress stream: pass push as streamNDJSON's onLine. */
export function useProgress(): [ProgressState, (line: ProgressLine) => void, () => void] {
  const [state, setState] = useState<ProgressState>(emptyProgress);
  const push = useCallback((line: ProgressLine) => setState((s) => reduceProgress(s, line)), []);
  const reset = useCallback(() => setState(emptyProgress), []);
  return [state, push, reset];
}

function LayerRow({ layer }: { layer: LayerProgress }) {
  const known = layer.total !== undefined && layer.total > 0 && layer.current !== undefined;
  const pct = known ? Math.min(100, Math.round((layer.current! / layer.total!) * 100)) : undefined;
  return (
    <li className="grid grid-cols-[7rem_1fr] items-center gap-x-3 gap-y-1 text-xs sm:grid-cols-[7rem_10rem_1fr]">
      <span className="truncate font-mono text-muted">{layer.id}</span>
      <span className="truncate">{layer.status}</span>
      {known ? (
        <span className="col-span-2 flex items-center gap-2 sm:col-span-1">
          <span
            role="progressbar"
            aria-label={`Layer ${layer.id}`}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={pct}
            className="h-1.5 flex-1 overflow-hidden rounded-full bg-idle-bg"
          >
            <span className="block h-full rounded-full bg-primary" style={{ width: `${pct}%` }} />
          </span>
          <span className="w-28 text-right text-muted tabular-nums">
            {formatBytes(layer.current!)} / {formatBytes(layer.total!)}
          </span>
        </span>
      ) : (
        <span className="hidden sm:block" />
      )}
    </li>
  );
}

/**
 * Progress of a pull, build or import: one bar per layer, the text output
 * (auto-scrolling, copyable), then the error or the result.
 */
export function ProgressLog({ state, doneText }: { state: ProgressState; doneText?: string }) {
  const logRef = useRef<HTMLPreElement>(null);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    const el = logRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [state.log]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(state.log);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      // clipboard unavailable (plain HTTP on some browsers): nothing to do
    }
  }

  return (
    <div className="space-y-3">
      {state.layers.length > 0 && (
        <ul aria-label="Layers" className="space-y-1.5">
          {state.layers.map((l) => (
            <LayerRow key={l.id} layer={l} />
          ))}
        </ul>
      )}
      {state.log && (
        <div className="space-y-1">
          <div className="flex justify-end">
            <Button onClick={copy}>
              {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
              {copied ? "Copied" : "Copy output"}
            </Button>
          </div>
          <pre
            ref={logRef}
            aria-label="Output"
            tabIndex={0}
            className="max-h-80 overflow-auto rounded-md border border-line bg-bg p-3 font-mono text-xs leading-5 whitespace-pre-wrap [overflow-wrap:anywhere] focus-visible:-outline-offset-2"
          >
            {state.log}
          </pre>
        </div>
      )}
      {state.error && <ErrorBanner>{state.error}</ErrorBanner>}
      {state.done && (
        <Notice>
          {doneText ?? "Done."}
          {state.done.tags && state.done.tags.length > 0 && <> Tagged {state.done.tags.join(", ")}.</>}
        </Notice>
      )}
    </div>
  );
}
