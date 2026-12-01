// Small API client shared by seed.mjs and the probes.
export const BASE = process.env.BOXSHIP_URL ?? "http://127.0.0.1:18080";
export async function login(username = "admin", password = process.env.ADMIN_PASSWORD ?? "Harbor-Light-2026") {
  const r = await fetch(BASE + "/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json", "X-Requested-With": "boxship" }, body: JSON.stringify({ username, password }) });
  if (!r.ok) throw new Error(`login ${username}: ${r.status} ${await r.text()}`);
  const body = await r.json();
  const cookie = r.headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
  return client(cookie, body.csrfToken, body);
}
export function client(cookie, csrf, session) {
  async function call(method, path, body, { raw = false, ok = true } = {}) {
    const headers = { "X-Requested-With": "boxship", Cookie: cookie };
    if (method !== "GET" && method !== "HEAD") headers["X-CSRF-Token"] = csrf;
    let payload;
    if (body !== undefined) { headers["Content-Type"] = "application/json"; payload = JSON.stringify(body); }
    const r = await fetch(BASE + "/api" + path, { method, headers, body: payload });
    if (raw) return r;
    const text = await r.text();
    if (ok && !r.ok) throw new Error(`${method} ${path}: ${r.status} ${text.slice(0, 400)}`);
    try { return text ? JSON.parse(text) : null; } catch { return text; }
  }
  return { cookie, csrf, session, call,
    get: (p, o) => call("GET", p, undefined, o), post: (p, b, o) => call("POST", p, b ?? {}, o),
    put: (p, b, o) => call("PUT", p, b, o), patch: (p, b, o) => call("PATCH", p, b, o), del: (p, b, o) => call("DELETE", p, b, o) };
}
