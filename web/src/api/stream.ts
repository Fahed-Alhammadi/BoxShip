import { reportChange, send, type SendOptions } from "./client";
import type { ProgressLine } from "./types";

/** A terminal {"error": "..."} line, or a stream that ended early. */
export class StreamError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "StreamError";
  }
}

export interface StreamOptions extends SendOptions {
  /** HTTP method, POST by default. */
  method?: string;
}

/**
 * Reads an NDJSON progress stream (pull, build, import). Every line is
 * passed to onLine as it arrives. Resolves with the terminal {"done": true}
 * line; throws StreamError for a terminal {"error"} line or when the stream
 * ends without a terminal line, and ApiError when the request fails before
 * streaming starts (non-2xx).
 */
export async function streamNDJSON<T extends ProgressLine = ProgressLine>(
  path: string,
  opts: StreamOptions,
  onLine: (line: T) => void,
): Promise<T> {
  const method = opts.method ?? "POST";
  const res = await send(method, path, { ...opts, streamed: true });
  if (!res.body) throw new StreamError("the server sent no progress");
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffered = "";

  const handle = (raw: string): T | undefined => {
    const text = raw.trim();
    if (!text) return undefined;
    let line: T;
    try {
      line = JSON.parse(text) as T;
    } catch {
      throw new StreamError("the server sent an unreadable progress line");
    }
    onLine(line);
    if (line.error) throw new StreamError(line.error);
    return line.done ? line : undefined;
  };

  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (value) buffered += decoder.decode(value, { stream: true });
      if (done) buffered += decoder.decode();
      let nl: number;
      while ((nl = buffered.indexOf("\n")) >= 0) {
        const terminal = handle(buffered.slice(0, nl));
        buffered = buffered.slice(nl + 1);
        if (terminal) return terminal;
      }
      if (done) {
        const terminal = handle(buffered);
        if (terminal) return terminal;
        throw new StreamError("the operation ended without a result; check the server logs");
      }
    }
  } finally {
    reader.cancel().catch(() => {});
    // The change is there when the operation ends, also a failed or stopped one.
    reportChange(method, path);
  }
}
