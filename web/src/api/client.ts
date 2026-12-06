export class ApiError extends Error {
  readonly status: number;
  /** JSON path of the invalid input for 400 field errors ("ports[1].hostPort"). */
  readonly field?: string;
  constructor(status: number, message: string, field?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.field = field;
  }
}

let csrfToken = "";
let unauthorizedHandler: (() => void) | null = null;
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
 * Registers the callback run after every successful request that may have
 * changed something (any method but GET), so lists and counts on screen
 * can refresh without a reload.
 */
export function onChange(handler: ((method: string, path: string) => void) | null): void {
  changeHandler = handler;
}

export interface SendOptions {
  /** Raw body (FormData, Blob, File, string…) sent as is. */
  body?: BodyInit;
  /** Extra headers, e.g. Content-Type for a raw body. */
  headers?: Record<string, string>;
  signal?: AbortSignal;
}

/**
 * Low-level request with the app's headers (X-Requested-With, CSRF on
 * non-GET). Resolves with the Response when it is 2xx; otherwise throws
 * ApiError with the server's {"error","field"}. Use it for streams and
 * uploads; plain JSON calls go through `api`.
 */
export async function send(method: string, path: string, opts: SendOptions = {}): Promise<Response> {
  const headers: Record<string, string> = { "X-Requested-With": "boxship", ...opts.headers };
  if (method !== "GET") headers["X-CSRF-Token"] = csrfToken;
  const init: RequestInit = { method, headers, credentials: "same-origin" };
  if (opts.body !== undefined) init.body = opts.body;
  if (opts.signal) init.signal = opts.signal;

  let res: Response;
  try {
    res = await fetch("/api" + path, init);
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") throw e;
    throw new ApiError(0, "cannot reach the server");
  }
  if (res.ok) {
    if (method !== "GET") changeHandler?.(method, path);
    return res;
  }

  let message = `request failed (${res.status})`;
  let field: string | undefined;
  try {
    const data = (await res.json()) as { error?: unknown; field?: unknown };
    if (typeof data.error === "string" && data.error) message = data.error;
    if (typeof data.field === "string" && data.field) field = data.field;
  } catch {
    // non-JSON error body: keep the generic message
  }
  if (res.status === 401) unauthorizedHandler?.();
  throw new ApiError(res.status, message, field);
}

async function json<T>(method: string, path: string, body?: unknown): Promise<T> {
  const opts: SendOptions =
    body === undefined ? {} : { body: JSON.stringify(body), headers: { "Content-Type": "application/json" } };
  const res = await send(method, path, opts);
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

export const api = {
  get: <T>(path: string) => json<T>("GET", path),
  post: <T>(path: string, body?: unknown) => json<T>("POST", path, body),
  put: <T>(path: string, body?: unknown) => json<T>("PUT", path, body),
  patch: <T>(path: string, body?: unknown) => json<T>("PATCH", path, body),
  del: <T = void>(path: string) => json<T>("DELETE", path),
  text: async (path: string) => (await send("GET", path)).text(),
};
