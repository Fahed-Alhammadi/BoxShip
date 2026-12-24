import { useEffect, useLayoutEffect, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "../api/client";
import { containerPath } from "../api/containers";
import { Card, SkeletonLines } from "./ui";
import { splitLines } from "./logBuffer";

const LINES = 20;
const REFRESH_MS = 5_000;

/** The last lines a container wrote, for its overview; `onOpen` leads to the Logs tab with everything. */
export function RecentLogs({ hostId, id, running, onOpen }: { hostId: string; id: string; running: boolean; onOpen: () => void }) {
  const q = useQuery({
    queryKey: ["container-log-tail", hostId, id],
    queryFn: () => api.text(`${containerPath(hostId, id)}/logs?tail=${LINES}&timestamps=0`),
    // Not live like the Logs tab, but close: a stopped container writes nothing.
    refetchInterval: running ? REFRESH_MS : false,
    refetchIntervalInBackground: false,
  });
  // A container that stops says why in its last lines: read them once more.
  const { refetch } = q;
  const ran = useRef(running);
  useEffect(() => {
    if (ran.current && !running) void refetch();
    ran.current = running;
  }, [running, refetch]);
  const { lines, rest } = splitLines("", q.data ?? "");
  if (rest) lines.push(rest);
  const text = lines.slice(-LINES).join("\n");

  // The newest line is at the bottom: stay there, unless the user scrolled up.
  const pane = useRef<HTMLPreElement>(null);
  const stuck = useRef(true);
  useLayoutEffect(() => {
    if (pane.current && stuck.current) pane.current.scrollTop = pane.current.scrollHeight;
  }, [text]);

  return (
    <Card
      title="Recent logs"
      flush
      actions={
        <button type="button" onClick={onOpen} className="cursor-pointer text-sm text-accent hover:underline">
          All logs
        </button>
      }
    >
      {q.isPending ? (
        <SkeletonLines rows={6} />
      ) : q.data === undefined ? (
        <p className="px-4 py-3 text-sm text-muted">The logs could not be read: {q.error?.message}</p>
      ) : text === "" ? (
        <p className="px-4 py-3 text-sm text-muted">This container has not written any logs.</p>
      ) : (
        <pre
          ref={pane}
          tabIndex={0}
          role="region"
          aria-label={`Last ${LINES} log lines`}
          onScroll={(e) => {
            const el = e.currentTarget;
            stuck.current = el.scrollHeight - el.scrollTop - el.clientHeight < 8;
          }}
          className="max-h-96 overflow-y-auto rounded-b-lg bg-bg px-4 py-3 font-mono text-xs leading-5 whitespace-pre-wrap [overflow-wrap:anywhere] focus-visible:-outline-offset-2"
        >
          {text}
        </pre>
      )}
    </Card>
  );
}
