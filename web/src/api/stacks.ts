// Stacks API: queries and calls for /api/hosts/:h/stacks…, external stacks
// and Adopt (Milestone 4, area B2). Types: types.ts.

import { useQuery } from "@tanstack/react-query";
import { ApiError, api, reportChange, request, send } from "./client";
import { hostPath } from "./hosts";
import { useLivePoll } from "./live";
import type {
  AdoptPreview,
  ComposeIssue,
  ExternalStackDetail,
  ProgressLine,
  Stack,
  StackLine,
  StacksResponse,
  ValidateResult,
} from "./types";

/** Stack names: compose project names, the only path part sent to a host. */
export const STACK_NAME_RE = /^[a-z0-9][a-z0-9_-]{0,62}$/;

export function stackNameError(name: string): string | null {
  if (!name) return "Enter a name.";
  if (!STACK_NAME_RE.test(name))
    return "Use up to 63 lower-case letters, digits, '_' and '-', starting with a letter or digit.";
  return null;
}

export const stacksKey = (hostId: string) => ["stacks", hostId];
export const stackKey = (hostId: string, name: string) => ["stacks", hostId, "stack", name];
/** Outside the "stacks" family: reading a preview starts helper containers, so nothing may refresh it by itself. */
export const adoptPreviewKey = (hostId: string, project: string) => ["adopt-preview", hostId, project];
export const externalKey = (hostId: string, project: string) => ["stacks", hostId, "external", project];

const stacksPath = (hostId: string) => `${hostPath(hostId)}/stacks`;
const stackPath = (hostId: string, name: string) => `${stacksPath(hostId)}/${encodeURIComponent(name)}`;
const externalPath = (hostId: string, project: string) =>
  `${hostPath(hostId)}/external-stacks/${encodeURIComponent(project)}`;

const useStacksPoll = (hostId: string) => useLivePoll(15_000, 60_000, hostId);

export function useStacks(hostId: string, enabled = true) {
  return useQuery({
    queryKey: stacksKey(hostId),
    queryFn: () => api.get<StacksResponse>(stacksPath(hostId)),
    enabled,
    refetchInterval: useStacksPoll(hostId),
  });
}

export function useStack(hostId: string, name: string | undefined) {
  return useQuery({
    queryKey: stackKey(hostId, name ?? ""),
    queryFn: () => api.get<Stack>(stackPath(hostId, name!)),
    enabled: !!name,
    refetchInterval: useStacksPoll(hostId),
  });
}

export function useExternalStack(hostId: string, project: string) {
  return useQuery({
    queryKey: externalKey(hostId, project),
    queryFn: () => api.get<ExternalStackDetail>(externalPath(hostId, project)),
    refetchInterval: useStacksPoll(hostId),
  });
}

/** A refused save: the server's message plus the compose errors at their lines. */
export class StackSaveError extends ApiError {
  readonly issues: ComposeIssue[];
  constructor(status: number, message: string, issues: ComposeIssue[]) {
    super(status, message);
    this.name = "StackSaveError";
    this.issues = issues;
  }
}

/** A JSON save that keeps the "errors" list of a 400 answer (send() drops it). */
async function saveJSON<T>(method: string, path: string, body: unknown): Promise<T> {
  const res = await request(method, path, { body: JSON.stringify(body), headers: { "Content-Type": "application/json" } });
  if (res.ok) return (await res.json()) as T;
  let message = `request failed (${res.status})`;
  let issues: ComposeIssue[] = [];
  try {
    const data = (await res.json()) as { error?: unknown; errors?: unknown };
    if (typeof data.error === "string" && data.error) message = data.error;
    if (Array.isArray(data.errors)) issues = data.errors as ComposeIssue[];
  } catch {
    // non-JSON error body
  }
  throw new StackSaveError(res.status, message, issues);
}

export interface ExternalResult {
  failed: { kind: string; name: string; error: string }[] | null;
}

export const stackApi = {
  validate: (hostId: string, body: { name: string; compose: string; env: string }, signal?: AbortSignal) =>
    send("POST", `${stacksPath(hostId)}/validate`, {
      body: JSON.stringify(body),
      headers: { "Content-Type": "application/json" },
      signal,
      readOnly: true,
    }).then((r) => r.json() as Promise<ValidateResult>),
  create: (hostId: string, body: { name: string; compose: string; env: string; adopt?: boolean }) =>
    saveJSON<Stack>("POST", stacksPath(hostId), body),
  update: (hostId: string, name: string, body: { compose: string; env: string; updatedAt: string }) =>
    saveJSON<Stack>("PUT", stackPath(hostId, name), body),
  externalAction: (hostId: string, project: string, action: "start" | "stop") =>
    api.post<ExternalResult>(`${externalPath(hostId, project)}/${action}`),
  removeExternal: (hostId: string, project: string, volumes: boolean) =>
    api.del<ExternalResult>(`${externalPath(hostId, project)}${volumes ? "?volumes=1" : ""}`),
  adoptPreview: (hostId: string, project: string) =>
    api.post<AdoptPreview>(`${externalPath(hostId, project)}/adopt-preview`, undefined, { readOnly: true }),
};

const LOST_CONNECTION =
  "The connection ended before the result arrived. The operation may still be running on the host: check the state of the stack in a moment.";

/** A stack operation that the host reported as failed (final "error" line). */
export class StackOpError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "StackOpError";
  }
}

export type StackOp = "deploy" | "stop" | "start" | "restart" | "remove";

/** Request of one stack operation. */
function opRequest(
  hostId: string,
  name: string,
  op: StackOp,
  opts: { pull?: boolean; volumes?: boolean; force?: boolean },
): [string, string, string | undefined] {
  if (op === "remove") {
    const q = new URLSearchParams();
    if (opts.volumes) q.set("volumes", "1");
    if (opts.force) q.set("force", "1");
    const qs = q.toString();
    return ["DELETE", stackPath(hostId, name) + (qs ? `?${qs}` : ""), undefined];
  }
  if (op === "deploy") return ["POST", `${stackPath(hostId, name)}/deploy`, JSON.stringify({ pull: !!opts.pull })];
  return ["POST", `${stackPath(hostId, name)}/${op}`, undefined];
}

/**
 * Runs a stack operation and reads its NDJSON lines. Every line goes to
 * onLine; resolves with the final "done" line, throws StackOpError for a
 * final "error" line or a stream that ends without one, and ApiError when
 * the request is refused before it starts.
 */
export async function runStackOp(
  hostId: string,
  name: string,
  op: StackOp,
  opts: { pull?: boolean; volumes?: boolean; force?: boolean },
  onLine: (line: StackLine) => void,
): Promise<StackLine> {
  const [method, path, body] = opRequest(hostId, name, op, opts);
  const res = await send(method, path, {
    streamed: true,
    ...(body ? { body, headers: { "Content-Type": "application/json" } } : {}),
  });
  if (!res.body) throw new StackOpError("the server sent no output");
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffered = "";
  const handle = (raw: string): StackLine | undefined => {
    const text = raw.trim();
    if (!text) return undefined;
    let line: StackLine;
    try {
      line = JSON.parse(text) as StackLine;
    } catch {
      throw new StackOpError("the server sent an unreadable line");
    }
    onLine(line);
    if (line.type === "error") throw new StackOpError(line.message || "the operation failed");
    return line.type === "done" ? line : undefined;
  };
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (value) buffered += decoder.decode(value, { stream: true });
      if (done) buffered += decoder.decode();
      let nl: number;
      while ((nl = buffered.indexOf("\n")) >= 0) {
        const last = handle(buffered.slice(0, nl));
        buffered = buffered.slice(nl + 1);
        if (last) return last;
      }
      if (done) {
        const last = handle(buffered);
        if (last) return last;
        throw new StackOpError(
          LOST_CONNECTION,
        );
      }
    }
  } finally {
    reader.cancel().catch(() => {});
    // The change is there when the operation ends, not when its output starts.
    reportChange(method, path);
  }
}

/**
 * Wraps the onLine of runStackOp so that the page knows what is still to be
 * said when it fails: a final "error" line is in the output already, while a
 * lost connection or a refused request has shown nothing yet.
 */
export function trackStackOp(onLine: (line: StackLine) => void) {
  let sawErrorLine = false;
  return {
    onLine: (line: StackLine) => {
      if (line.type === "error") sawErrorLine = true;
      onLine(line);
    },
    failureMessage: (err: unknown): string | null => {
      if (sawErrorLine) return null;
      if (err instanceof ApiError || err instanceof StackOpError) return err.message;
      return LOST_CONNECTION; // the browser's own error for a cut stream
    },
  };
}

/** Maps a stack line to the progress log's line shape. */
export function toProgress(line: StackLine): ProgressLine {
  if (line.type === "output") return { stream: (line.text ?? "") + "\n" };
  if (line.type === "error") return { error: line.message || "the operation failed" };
  return { done: true };
}

/** The compose line to add when the stacks folder is not mounted. */
export function mountLine(dir: string): string {
  return `- ${dir}:${dir}   # stacks; must be the same path on both sides`;
}
