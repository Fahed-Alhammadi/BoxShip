import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, api, onStaleSession, onUnauthorized, send, setCsrfToken } from "./client";
import { currentLive, resetLive } from "./live";

const fetchMock = vi.fn();

function reply(status: number, body?: unknown): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), { status });
}

function headersOf(call: number): Record<string, string> {
  return (fetchMock.mock.calls[call][1] as RequestInit).headers as Record<string, string>;
}

beforeEach(() => {
  fetchMock.mockReset();
  vi.stubGlobal("fetch", fetchMock);
  setCsrfToken("tok-123");
  onUnauthorized(null);
});

afterEach(() => vi.unstubAllGlobals());

describe("api client", () => {
  it("sends CSRF header on POST but not GET", async () => {
    fetchMock.mockResolvedValueOnce(reply(200, { ok: 1 })).mockResolvedValueOnce(reply(204));

    await api.get("/hosts");
    await api.post("/hosts/local/containers/abc/start");

    expect(fetchMock.mock.calls[0][0]).toBe("/api/hosts");
    expect(headersOf(0)["X-CSRF-Token"]).toBeUndefined();
    expect(headersOf(0)["X-Requested-With"]).toBe("boxship");
    expect(headersOf(1)["X-CSRF-Token"]).toBe("tok-123");
    expect(headersOf(1)["X-Requested-With"]).toBe("boxship");
    expect((fetchMock.mock.calls[1][1] as RequestInit).credentials).toBe("same-origin");
  });

  it("throws ApiError with server message", async () => {
    fetchMock.mockResolvedValueOnce(reply(404, { error: "container not found" }));

    const err = await api.post("/x").catch((e: unknown) => e);

    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).status).toBe(404);
    expect((err as ApiError).message).toBe("container not found");
  });

  it("calls onUnauthorized on 401", async () => {
    const handler = vi.fn();
    onUnauthorized(handler);
    fetchMock.mockResolvedValueOnce(reply(401, { error: "not signed in" }));

    await expect(api.get("/hosts")).rejects.toMatchObject({ status: 401 });

    expect(handler).toHaveBeenCalledTimes(1);
  });

  it("sends JSON bodies and returns undefined for 204", async () => {
    fetchMock.mockResolvedValueOnce(reply(204));

    const out = await api.del("/hosts/local/containers/abc?force=1");

    expect(out).toBeUndefined();
    expect((fetchMock.mock.calls[0][1] as RequestInit).method).toBe("DELETE");
    expect(headersOf(0)["X-CSRF-Token"]).toBe("tok-123");
  });

  it("keeps the field of a 400 field error", async () => {
    fetchMock.mockResolvedValueOnce(reply(400, { error: "must be between 1 and 720", field: "sessionTtlHours" }));

    const err = (await api.put("/settings/server", { a: 1 }).catch((e: unknown) => e)) as ApiError;

    expect(err.status).toBe(400);
    expect(err.field).toBe("sessionTtlHours");
    expect((fetchMock.mock.calls[0][1] as RequestInit).body).toBe('{"a":1}');
    expect(headersOf(0)["Content-Type"]).toBe("application/json");
  });

  it("sends raw bodies with their own content type", async () => {
    fetchMock.mockResolvedValueOnce(reply(200, {}));
    const blob = new Blob(["tar"]);

    await send("POST", "/hosts/local/images/import", { body: blob, headers: { "Content-Type": "application/x-tar" } });

    expect((fetchMock.mock.calls[0][1] as RequestInit).body).toBe(blob);
    expect(headersOf(0)["Content-Type"]).toBe("application/x-tar");
    expect(headersOf(0)["X-CSRF-Token"]).toBe("tok-123");
  });

  describe("with a token from an older session", () => {
    const refused = () => reply(403, { error: "invalid csrf token", code: "csrf_token_invalid" });
    afterEach(() => onStaleSession(null));

    it("reads the session again and repeats the request for the same user", async () => {
      onStaleSession(async () => {
        setCsrfToken("tok-new");
        return true;
      });
      fetchMock.mockResolvedValueOnce(refused()).mockResolvedValueOnce(reply(204));
      await api.post("/hosts/local/containers/abc/stop");
      expect(fetchMock).toHaveBeenCalledTimes(2);
      expect(headersOf(1)["X-CSRF-Token"]).toBe("tok-new");
    });

    it("does not repeat it for another user", async () => {
      onStaleSession(async () => false);
      fetchMock.mockResolvedValueOnce(refused());
      await expect(api.post("/x")).rejects.toMatchObject({ status: 403, message: expect.stringContaining("Another user") });
      expect(fetchMock).toHaveBeenCalledTimes(1);
    });

    it("leaves every other 403 alone", async () => {
      const again = vi.fn(async () => true);
      onStaleSession(again);
      fetchMock.mockResolvedValueOnce(reply(403, { error: "password change required", code: "password_change_required" }));
      await expect(api.post("/x")).rejects.toMatchObject({ message: "password change required" });
      expect(again).not.toHaveBeenCalled();
    });
  });

  it("notes whether BoxShip itself answered", async () => {
    resetLive();
    fetchMock.mockRejectedValueOnce(new TypeError("network"));
    await expect(api.get("/hosts")).rejects.toMatchObject({ status: 0 });
    expect(currentLive().state).toBe("offline");
    fetchMock.mockResolvedValueOnce(reply(200, []));
    await api.get("/hosts");
    expect(currentLive().state).toBe("reconnecting");
    // A proxy's page in front of a stopped server, against BoxShip's own word on an engine that is away.
    fetchMock.mockResolvedValueOnce(new Response("<html>", { status: 502, headers: { "Content-Type": "text/html" } }));
    await expect(api.get("/hosts")).rejects.toMatchObject({ status: 502 });
    expect(currentLive().state).toBe("offline");
    fetchMock.mockResolvedValueOnce(new Response('{"error":"engine unreachable"}', { status: 503, headers: { "Content-Type": "application/json" } }));
    await expect(api.get("/hosts/a/containers")).rejects.toMatchObject({ status: 503 });
    expect(currentLive().state).toBe("reconnecting");
  });
});
