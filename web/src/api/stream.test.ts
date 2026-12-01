import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, setCsrfToken } from "./client";
import { StreamError, streamNDJSON } from "./stream";
import type { ProgressLine } from "./types";

afterEach(() => vi.unstubAllGlobals());

/** A 200 response whose body arrives in the given chunks. */
function chunked(chunks: string[], status = 200): Response {
  const enc = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      for (const ch of chunks) c.enqueue(enc.encode(ch));
      c.close();
    },
  });
  return new Response(body, { status, headers: { "Content-Type": "application/x-ndjson" } });
}

function stub(res: Response) {
  const fn = vi.fn(() => Promise.resolve(res));
  vi.stubGlobal("fetch", fn);
  return fn;
}

describe("streamNDJSON", () => {
  it("splits lines across chunks and returns the done line", async () => {
    const fetchFn = stub(
      chunked(['{"id":"a","status":"Downl', 'oading","current":1,"total":2}\n{"stream":"Step 1\\n"}', '\n{"done":true,"imageId":"sha256:x"}\n']),
    );
    setCsrfToken("tok");
    const lines: ProgressLine[] = [];

    const done = await streamNDJSON("/hosts/local/images/pull", { body: "{}" }, (l) => lines.push(l));

    expect(lines).toEqual([
      { id: "a", status: "Downloading", current: 1, total: 2 },
      { stream: "Step 1\n" },
      { done: true, imageId: "sha256:x" },
    ]);
    expect(done.imageId).toBe("sha256:x");
    const init = fetchFn.mock.calls[0] as unknown as [string, RequestInit];
    expect(init[0]).toBe("/api/hosts/local/images/pull");
    expect(init[1].method).toBe("POST");
    expect((init[1].headers as Record<string, string>)["X-CSRF-Token"]).toBe("tok");
  });

  it("handles a final line without a newline", async () => {
    stub(chunked(['{"status":"x"}\n{"done":true}']));
    await expect(streamNDJSON("/p", {}, () => {})).resolves.toEqual({ done: true });
  });

  it("throws the terminal error line after passing it on", async () => {
    stub(chunked(['{"status":"Pulling"}\n{"error":"manifest unknown"}\n']));
    const seen: ProgressLine[] = [];
    const err = await streamNDJSON("/p", {}, (l) => seen.push(l)).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(StreamError);
    expect((err as Error).message).toBe("manifest unknown");
    expect(seen).toHaveLength(2);
  });

  it("throws when the stream ends without a terminal line", async () => {
    stub(chunked(['{"status":"Pulling"}\n']));
    await expect(streamNDJSON("/p", {}, () => {})).rejects.toBeInstanceOf(StreamError);
  });

  it("throws ApiError for a non-200 answer before streaming", async () => {
    stub(new Response(JSON.stringify({ error: "invalid image reference" }), { status: 400 }));
    const err = await streamNDJSON("/p", {}, () => {}).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).status).toBe(400);
    expect((err as ApiError).message).toBe("invalid image reference");
  });
});
