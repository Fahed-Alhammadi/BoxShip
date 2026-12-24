import { afterEach, describe, expect, it, vi } from "vitest";
import { jsonResponse, mockFetch } from "../test-utils";
import { b4Target, B4_ID_DB, B4_ID_WEB } from "../components/updates/updatesFixtures";
import {
  checkHostUpdates,
  displayRef,
  indexTargets,
  isFinalJob,
  isOutdated,
  normalizeHostUpdates,
  normalizePlan,
  normalizeSummary,
  PlanChangedError,
  parseRetryAfter,
  RateLimitedError,
  unignoreUpdate,
  updateAllOnHost,
  updateStack,
} from "./updates";

afterEach(() => vi.unstubAllGlobals());

describe("update API helpers", () => {
  it("indexes targets by container, image and stack", () => {
    const a = b4Target();
    const b = b4Target({
      imageRef: "docker.io/library/postgres:17",
      imageId: "sha256:" + "f".repeat(64),
      containers: [
        { id: B4_ID_DB, name: "blog-db-1", stack: "blog", service: "db", managed: true, protected: false, state: "running" },
        { id: "9".repeat(64), name: "blog-db-2", stack: "blog", service: "db", managed: true, protected: false, state: "running" },
      ],
    });
    const idx = indexTargets([a, b]);
    expect(idx.byContainer.get(B4_ID_WEB)).toBe(a);
    expect(idx.byContainer.get(B4_ID_DB)).toBe(b);
    expect(idx.byImage.get(a.imageId)).toEqual([a]);
    expect(idx.byStack.get("blog")).toEqual([b]);
  });

  it("normalises odd answers so pages never crash", () => {
    expect(normalizeSummary([]).hosts).toEqual([]);
    expect(normalizeSummary({ hosts: [{ hostId: "x", available: 2 }], boxShip: { current: "1.0.0", available: { version: "1.1.0" } } }))
      .toMatchObject({ hosts: [{ hostId: "x", available: 2, errors: 0, running: false }], boxShip: { available: { version: "1.1.0" } } });
    const h = normalizeHostUpdates([], "local");
    expect(h.targets).toEqual([]);
    expect(h.summary.hostId).toBe("local");
    expect(normalizeHostUpdates({ targets: [{ status: "current" }] }, "local").targets[0].containers).toEqual([]);
  });

  it("knows outdated targets and final jobs", () => {
    expect(isOutdated(b4Target({ status: "pulled" }))).toBe(true);
    expect(isOutdated(b4Target({ status: "ignored" }))).toBe(false);
    expect(isOutdated(undefined)).toBe(false);
    expect(isFinalJob("rolled-back")).toBe(true);
    expect(isFinalJob("handed-over")).toBe(false);
    expect(isFinalJob("running")).toBe(false);
  });

  it("reads Retry-After as seconds or a date, bounded", () => {
    expect(parseRetryAfter("42")).toBe(42);
    expect(parseRetryAfter(null)).toBe(60);
    expect(parseRetryAfter("soon")).toBe(60);
    expect(parseRetryAfter("0")).toBe(1);
    expect(parseRetryAfter("999999")).toBe(86_400);
    const now = Date.parse("2026-12-01T10:00:00Z");
    expect(parseRetryAfter("Tue, 01 Dec 2026 10:00:30 GMT", now)).toBe(30);
  });

  it("shortens Docker Hub references", () => {
    expect(displayRef("docker.io/library/nginx:1.27")).toBe("nginx:1.27");
    expect(displayRef("docker.io/grafana/grafana:11")).toBe("grafana/grafana:11");
    expect(displayRef("ghcr.io/o/a:latest")).toBe("ghcr.io/o/a:latest");
  });
});

describe("update API calls", () => {
  it("turns a 429 Check now into RateLimitedError with Retry-After", async () => {
    const fetch = mockFetch(
      () => new Response(JSON.stringify({ error: "checked recently" }), { status: 429, headers: { "Retry-After": "37" } }),
    );
    const err = await checkHostUpdates("local").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(RateLimitedError);
    expect((err as RateLimitedError).retryAfter).toBe(37);
    expect((err as RateLimitedError).message).toBe("checked recently");
    const [url, init] = fetch.mock.calls[0];
    expect(url).toBe("/api/hosts/local/updates/check");
    expect(init?.method).toBe("POST");
    expect((init?.headers as Record<string, string>)["X-Requested-With"]).toBe("boxship");
  });

  it("reports other Check now errors as ApiError", async () => {
    mockFetch(() => jsonResponse(409, { error: "host offline" }));
    await expect(checkHostUpdates("local")).rejects.toMatchObject({ status: 409, message: "host offline" });
  });

  it("sends the ignore body with DELETE and a stack's services", async () => {
    const fetch = mockFetch(() => jsonResponse(202, { jobId: "0123456789abcdef" }));
    await unignoreUpdate("local", { imageRef: "docker.io/library/nginx:1.27", digest: "sha256:2" });
    expect(fetch.mock.calls[0][1]?.method).toBe("DELETE");
    expect(JSON.parse(String(fetch.mock.calls[0][1]?.body))).toEqual({ imageRef: "docker.io/library/nginx:1.27", digest: "sha256:2" });
    await expect(updateStack("local", "blog", { db: "sha256:2" })).resolves.toEqual({ jobId: "0123456789abcdef" });
    expect(fetch.mock.calls[1][0]).toBe("/api/hosts/local/stacks/blog/update");
    expect(JSON.parse(String(fetch.mock.calls[1][1]?.body))).toEqual({ services: { db: "sha256:2" } });
  });
});

describe("reviewed update plan", () => {
  it("normalises the plan and drops items it cannot run", () => {
    expect(
      normalizePlan({
        items: [
          { kind: "stack", target: "monitoring", digest: "sha256:a,sha256:b", services: [{ service: "grafana", container: "g", image: "grafana", digest: "sha256:a" }] },
          { kind: "server", target: "x" },
          { kind: "container", target: "" },
        ],
        incomplete: true,
        unreadable: ["db", 3],
        limit: 500,
      }),
    ).toEqual({
      items: [
        { kind: "stack", target: "monitoring", digest: "sha256:a,sha256:b", services: [{ service: "grafana", container: "g", image: "grafana", digest: "sha256:a" }] },
      ],
      incomplete: true,
      unreadable: ["db"],
      limit: 500,
    });
    expect(normalizePlan(null)).toEqual({ items: [], incomplete: false, unreadable: [], limit: 0 });
  });

  it("posts the reviewed items and reports a changed plan", async () => {
    const fetch = mockFetch(() => jsonResponse(202, { jobId: "abc" }));
    const items = [{ kind: "container" as const, target: "web", digest: "sha256:2" }];
    await expect(updateAllOnHost("local", items)).resolves.toEqual({ jobId: "abc" });
    const [url, init] = fetch.mock.calls[0];
    expect(url).toBe("/api/hosts/local/updates/all");
    expect(JSON.parse(String(init?.body))).toEqual({ items });

    mockFetch(() => jsonResponse(409, { error: "the updates changed", code: "plan-changed" }));
    await expect(updateAllOnHost("local", items)).rejects.toBeInstanceOf(PlanChangedError);
    mockFetch(() => jsonResponse(409, { error: "another update runs" }));
    await expect(updateAllOnHost("local", items)).rejects.not.toBeInstanceOf(PlanChangedError);
  });
});
