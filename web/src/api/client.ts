import { noteReachable } from "./live";

export class ApiError extends Error {
  readonly status: number;
  /** JSON path of the invalid input for 400 field errors ("ports[1].hostPort"). */
  readonly field?: string;
  /** What kind of refusal it is, for the ones the page acts on ("changed-meanwhile"). */
  readonly code?: string;
  constructor(status: number, message: string, field?: string, code?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.field = field;
    this.code = code;
  }
}

/** Someone else saved the same values since the form read them: nothing was saved, and the form has to read them again. */
export function changedMeanwhile(e: unknown): boolean {
  return e instanceof ApiError && e.code === "changed-meanwhile";
}

let csrfToken = "";
let unauthorizedHandler: (() => void) | null = null;
let staleSessionHandler: (() => Promise<boolean>) | null = null;
let changeHandler: ((method: string, path: string) => void) | null = null;

export function setCsrfToken(token: string): void {
  csrfToken = token;
}

/** The session's CSRF token, e.g. for the console's first WebSocket frame. */
export function getCsrfToken(): string {
  return csrfToken;
}

/** Registers the callback run when any request gets a 401. */
export function onUnauthorized(handler: (() => void) | null): void {
  unauthorizedHandler = handler;
}

/**
 * Registers what to do when the server says this tab's CSRF token belongs to
 * an older session (the user signed in again in another tab): read the
 * session again, and answer whether it is still the same user.
 */
export function onStaleSession(handler: (() => Promise<boolean>) | null): void {
  staleSessionHandler = handler;
}

/**
 * Registers the callback run after every successful request that may have
 * changed something (any method but GET, unless it is marked readOnly), so
 * lists and counts on screen can refresh without a reload.
 */
export function onChange(handler: ((method: string, path: string) => void) | null): void {
  changeHandler = handler;
}

/** Tells the change callback that a request changed something (streams do it when they end). */
export function reportChange(method: string, path: string): void {
  changeHandler?.(method, path);
}

export interface SendOptions {
  /** Raw body (FormData, Blob, File, string…) sent as is. */
  body?: BodyInit;
  /** Extra headers, e.g. Content-Type for a raw body. */
  headers?: Record<string, string>;
  signal?: AbortSignal;
  /** The request changes nothing although it is not a GET (a check, a preview, a test). */
  readOnly?: boolean;
  /** The answer is a progress stream: its reader calls reportChange when it ends. */
  streamed?: boolean;
}

/** An answer from a proxy in front of a server that is not there, not from BoxShip (which answers in JSON). */
function fromProxy(res: Response): boolean {
  return (
    (res.status === 502 || res.status === 503 || res.status === 504) &&
    !(res.headers.get("Content-Type") ?? "").includes("json")
  );
}

/** Whether a 403 is about the CSRF token. A server from before it sent a code says so only in words. */
async function isStaleToken(res: Response): Promise<boolean> {
  try {
    const data = (await res.clone().json()) as { error?: unknown; code?: unknown };
    return typeof data.code === "string" ? data.code.includes("csrf") : data.error === "invalid csrf token";
  } catch {
    return false;
  }
}

async function fetchOnce(method: string, path: string, opts: SendOptions): Promise<Response> {
  const headers: Record<string, string> = { "X-Requested-With": "boxship", ...opts.headers };
  if (method !== "GET") headers["X-CSRF-Token"] = csrfToken;
  const init: RequestInit = { method, headers, credentials: "same-origin" };
  if (opts.body !== undefined) init.body = opts.body;
  if (opts.signal) init.signal = opts.signal;
  try {
    const res = await fetch("/api" + path, init);
    noteReachable(!fromProxy(res));
    return res;
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") throw e;
    noteReachable(false);
    throw new ApiError(0, "cannot reach the server");
  }
}

/**
 * One request with the app's headers, whatever the answer: for callers that
 * read more of a refusal than its message. Everything all requests share
 * happens here: a session that ended, a token from an older session, and
 * the report that something changed. Throws only when no answer came.
 */
export async function request(method: string, path: string, opts: SendOptions = {}): Promise<Response> {
  let res = await fetchOnce(method, path, opts);
  if (res.status === 403 && method !== "GET" && staleSessionHandler && (await isStaleToken(res))) {
    // The server refused before doing anything, so asking again is safe.
    if (!(await staleSessionHandler()))
      throw new ApiError(403, "Another user is signed in in this browser now. Check the page, then try again.");
    res = await fetchOnce(method, path, opts);
  }
  if (res.ok && method !== "GET" && !opts.readOnly && !opts.streamed) reportChange(method, path);
  if (res.status === 401) unauthorizedHandler?.();
  return res;
}

/**
 * Low-level request with the app's headers (X-Requested-With, CSRF on
 * non-GET). Resolves with the Response when it is 2xx; otherwise throws
 * ApiError with the server's {"error","field","code"}. Use it for streams and
 * uploads; plain JSON calls go through `api`.
 */
export async function send(method: string, path: string, opts: SendOptions = {}): Promise<Response> {
  const res = await request(method, path, opts);
  if (res.ok) return res;

  let message = `request failed (${res.status})`;
  let field: string | undefined;
  let code: string | undefined;
  try {
    const data = (await res.json()) as { error?: unknown; field?: unknown; code?: unknown };
    if (typeof data.error === "string" && data.error) message = data.error;
    if (typeof data.field === "string" && data.field) field = data.field;
    if (typeof data.code === "string" && data.code) code = data.code;
  } catch {
    // non-JSON error body: keep the generic message
  }
  throw new ApiError(res.status, message, field, code);
}

async function json<T>(method: string, path: string, body?: unknown, flags?: Pick<SendOptions, "readOnly">): Promise<T> {
  const opts: SendOptions =
    body === undefined ? {} : { body: JSON.stringify(body), headers: { "Content-Type": "application/json" } };
  const res = await send(method, path, { ...opts, ...flags });
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

export const api = {
  get: <T>(path: string) => json<T>("GET", path),
  post: <T>(path: string, body?: unknown, flags?: Pick<SendOptions, "readOnly">) => json<T>("POST", path, body, flags),
  put: <T>(path: string, body?: unknown) => json<T>("PUT", path, body),
  patch: <T>(path: string, body?: unknown) => json<T>("PATCH", path, body),
  del: <T = void>(path: string) => json<T>("DELETE", path),
  text: async (path: string) => (await send("GET", path)).text(),
};
