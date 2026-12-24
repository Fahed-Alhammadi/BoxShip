import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "./client";
import { startLiveRefresh } from "./liveRefresh";
import { runStackOp, stackApi } from "./stacks";
import { testRegistry } from "./registries";
import { sendTestEmail } from "./email";

describe("startLiveRefresh", () => {
  let qc: QueryClient;
  let stops: (() => void)[] = [];
  let answer: (url: string) => Response | Promise<Response>;

  function use(...key: unknown[]) {
    const fn = vi.fn(async () => 1);
    stops.push(new QueryObserver(qc, { queryKey: key, queryFn: fn, staleTime: Infinity }).subscribe(() => {}));
    return fn;
  }

  beforeEach(() => {
    vi.useFakeTimers();
    answer = () => new Response(null, { status: 204 });
    vi.stubGlobal("fetch", vi.fn(async (url: string) => answer(url)));
    qc = new QueryClient();
    stops = [startLiveRefresh(qc)];
  });
  afterEach(() => {
    stops.forEach((s) => s());
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("refreshes the host's lists and counts once after a burst of changes, and no other host's", async () => {
    const here = [use("images", "local"), use("overview", "local"), use("updates", "host", "local"), use("hosts")];
    const elsewhere = use("images", "nas");
    const files = use("volume-files", "local", "data", "");
    await vi.advanceTimersByTimeAsync(0);
    await api.post("/hosts/local/images/prune");
    await api.del("/hosts/local/images/abc");
    await vi.advanceTimersByTimeAsync(500);
    for (const f of here) expect(f).toHaveBeenCalledTimes(2);
    expect(elsewhere).toHaveBeenCalledTimes(1);
    expect(files).toHaveBeenCalledTimes(1);
  });

  it("ignores reads, account changes and requests that change nothing", async () => {
    const all = [use("stacks", "local"), use("hosts"), use("registries"), use("settings", "email")];
    await vi.advanceTimersByTimeAsync(0);
    answer = () => new Response("{}", { status: 200 });
    await api.get("/hosts/local/images");
    await api.post("/auth/logout");
    await api.put("/account/profile", {});
    await stackApi.validate("local", { name: "web", compose: "services: {}", env: "" });
    await stackApi.adoptPreview("local", "legacy");
    await testRegistry({ id: 1 } as Parameters<typeof testRegistry>[0]);
    await sendTestEmail("a@example.com");
    await vi.advanceTimersByTimeAsync(1_000);
    for (const f of all) expect(f).toHaveBeenCalledTimes(1);
  });

  it("refreshes after a stack operation has ended, not when its output starts", async () => {
    const containers = use("containers", "local");
    await vi.advanceTimersByTimeAsync(0);
    let out!: ReadableStreamDefaultController<Uint8Array>;
    answer = () => new Response(new ReadableStream<Uint8Array>({ start: (c) => void (out = c) }), { status: 200 });
    const op = runStackOp("local", "web", "deploy", {}, () => {});
    await vi.advanceTimersByTimeAsync(5_000);
    expect(containers).toHaveBeenCalledTimes(1);
    out.enqueue(new TextEncoder().encode('{"type":"done"}\n'));
    out.close();
    await op;
    await vi.advanceTimersByTimeAsync(500);
    expect(containers).toHaveBeenCalledTimes(2);
  });
});
