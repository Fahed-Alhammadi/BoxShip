// Check the live stream (GET /api/updates/events) of the running rig:
//   node tools/live-check.mjs            changes from outside on both hosts: how fast is the engine message?
//   node tools/live-check.mjs idle 120   nothing happens for 120 s: what does the stream carry?
import { login, BASE } from "./api.mjs";
import { engine } from "./outside.mjs";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const c = await login();
const nas = (await c.get("/hosts")).find((h) => h.name === "media-nas").id;
const name = { local: "atlas", [nas]: "media-nas" };

// ---------------------------------------------------------------- the stream
const messages = []; // { at, ...message }
const ctl = new AbortController();
const resp = await fetch(`${BASE}/api/updates/events`, { headers: { Cookie: c.cookie, Accept: "text/event-stream" }, signal: ctl.signal });
if (!resp.ok) throw new Error(`stream: ${resp.status} ${await resp.text()}`);
(async () => {
  let buf = "";
  for await (const chunk of resp.body.pipeThrough(new TextDecoderStream())) {
    buf += chunk;
    let i;
    while ((i = buf.indexOf("\n\n")) >= 0) {
      const line = buf.slice(0, i); buf = buf.slice(i + 2);
      if (line.startsWith("data: ")) messages.push({ at: Date.now(), ...JSON.parse(line.slice(6)) });
    }
  }
  console.log("the server closed the stream");
})().catch((e) => { if (e.name !== "AbortError") throw e; });
await sleep(4000); // the engines' first "anything may have changed" messages
const hello = messages.find((m) => m.type === "hello");
console.log("hello:", JSON.stringify(hello), "| hosts:", messages.filter((m) => m.type === "host").map((m) => `${name[m.hostId] ?? m.hostId} ${m.status} watching=${m.watching}`).join(", "));

let failed = !hello;
if (process.argv[2] === "idle") {
  const secs = +(process.argv[3] ?? 120);
  const from = messages.length;
  await sleep(secs * 1000);
  const count = {};
  for (const m of messages.slice(from)) count[m.type] = (count[m.type] ?? 0) + 1;
  console.log(`idle for ${secs} s:`, JSON.stringify(count));
  for (const m of messages.slice(from)) if (m.type !== "ping") console.log("  ", new Date(m.at).toISOString().slice(11, 23), JSON.stringify({ ...m, at: undefined }));
  failed ||= (count.engine ?? 0) > secs / 10;
} else {
  for (const [host, hostId, ctr] of [["atlas", "local", "grafana"], ["media-nas", nas, "sonarr"]]) {
    const { Id } = await engine(host, "GET", `/containers/${ctr}/json`);
    for (const action of ["stop", "start"]) {
      const from = messages.length;
      const t0 = Date.now();
      await engine(host, "POST", `/containers/${Id}/${action}`);
      const done = Date.now();
      let hit;
      for (let i = 0; i < 100 && !hit; i++) {
        hit = messages.slice(from).find((m) => m.type === "engine" && m.hostId === hostId && m.kinds.includes("container") && (!m.ids || m.ids.includes(Id)));
        if (!hit) await sleep(50);
      }
      const state = (await c.get(`/hosts/${hostId}/containers?all=1`));
      const now = (state.containers ?? state).find((x) => x.id === Id)?.state;
      const ok = hit && hit.at - t0 <= 2000;
      failed ||= !ok;
      console.log(`${host} ${action} ${ctr}: ${hit ? `message ${hit.at - t0} ms after the command, ${hit.at - done} ms after it returned` : "NO MESSAGE in 5 s"}; BoxShip now says ${now}${ok ? "" : "  FAILED"}`);
      await sleep(2500);
    }
  }
}
ctl.abort();
process.exit(failed ? 1 : 0);
