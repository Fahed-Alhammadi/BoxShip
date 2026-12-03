// Seed the rig with the screenshot cast.
//   node seed.mjs            everything (hosts, agent, users, teams, grants,
//                            stacks, registries, 24 h metrics history,
//                            update checks, short metrics intervals)
//   node seed.mjs reset-settings   Server settings back to defaults
//   node seed.mjs branding         custom name, accent, banner, logo, favicon (48, 49)
//   node seed.mjs reset-branding   default brand again
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { deflateSync } from "node:zlib";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { login, BASE } from "./tools/api.mjs";

const RIG = dirname(fileURLToPath(import.meta.url));
// Run state lives outside the repo (same default as the shell scripts).
const WORK = process.env.WORK ?? join((process.env.TMPDIR ?? "/tmp").replace(/\/$/, ""), "boxship-screenshots");
const RUN = join(WORK, "run");
const DB = join(RUN, "server", "boxship.db");
const USER_PW = "Seed-Password-2026"; // every seeded user (sam: plus 2FA, see README)
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const log = (...a) => console.log("•", ...a);

const cmd = process.argv[2] ?? "all";
const c = await login();

if (cmd === "reset-settings") {
  const s = await c.get("/settings/server");
  await c.put("/settings/server", s.defaults);
  log("server settings reset to defaults");
  process.exit(0);
}
if (cmd === "branding") {
  await brandingOn();
  process.exit(0);
}
if (cmd === "reset-branding") {
  await c.put("/branding", { appName: "", loginBanner: "", accentColor: "" });
  await c.del("/branding/logo", undefined, { ok: false });
  await c.del("/branding/favicon", undefined, { ok: false });
  log("branding reset");
  process.exit(0);
}
if (cmd !== "all") throw new Error("unknown command " + cmd);

// ---------------------------------------------------------------- hosts
await c.patch("/hosts/local", { name: "atlas" });
log("local host renamed to atlas");
const hostsNow = await c.get("/hosts");
let nas = hostsNow.find((h) => h.name === "media-nas");
if (!nas) {
  const add = await c.post("/hosts", { name: "media-nas" });
  nas = add.host;
  execFileSync(join(RIG, "start-agent.sh"), [add.joinToken], { stdio: "inherit" });
}
if (!hostsNow.find((h) => h.name === "edge-vps")) await c.post("/hosts", { name: "edge-vps" });
const edge = (await c.get("/hosts")).find((h) => h.name === "edge-vps");
// Addresses the published ports open at (documentation names only).
await c.put("/hosts/local/address", { address: "atlas.home.arpa" });
await c.put(`/hosts/${nas.id}/address`, { address: "192.0.2.20" });
for (let i = 0; i < 100; i++) {
  const h = (await c.get("/hosts")).find((x) => x.id === nas.id);
  if (h.status === "online") break;
  if (i === 99) throw new Error("agent did not come online: see run/logs/agent.log");
  await sleep(200);
}
log("media-nas online through its agent; edge-vps pending");

// ---------------------------------------------------------------- settings
const settings = await c.get("/settings/server");
await c.put("/settings/server", { ...settings.values, updatesHubThroughEngine: true, metricsIntervalSeconds: 15, metricsDiskMinutes: 1 });
log("settings: Hub checks through the engine (no real Docker Hub), metrics every 15 s, disk every minute");

// ---------------------------------------------------------------- registries
const regs = await c.get("/registries");
const addReg = async (r) => { if (!regs.find((x) => x.name === r.name)) await c.post("/registries", r); };
await addReg({ name: "Docker Hub", kind: "dockerhub", address: "", username: "homelab", password: "dckr_pat_" + randomBytes(12).toString("hex"), shared: true });
await addReg({ name: "GitHub", kind: "ghcr", address: "", username: "homelab-ci", password: "ghp_" + randomBytes(16).toString("hex"), shared: false });
await addReg({ name: "Home registry", kind: "v2", address: "registry.home.example:5000", username: "builder", password: randomBytes(12).toString("hex"), shared: true });
log("registries: Docker Hub, GitHub, Home registry");

// ---------------------------------------------------------------- users and teams
const users = await c.get("/users");
async function user(username, isAdmin, changePassword) {
  let u = users.find((x) => x.username === username);
  if (!u) u = await c.post("/users", { username, password: USER_PW + "-init", isAdmin });
  if (changePassword && u.mustChangePassword !== false) {
    const uc = await login(username, USER_PW + "-init");
    await uc.post("/account/password", { current: USER_PW + "-init", new: USER_PW });
  }
  return u;
}
const guest = await user("guest", false, false); // stays "Password change pending"
const jonas = await user("jonas", false, true);
const lina = await user("lina", false, true);
const omar = await user("omar", false, true);
const sam = await user("sam", true, true);
// sam: two-factor on.
const samC = await login("sam", USER_PW);
if (!samC.session.user?.twoFactorEnabled) {
  const setup = await samC.post("/account/two-factor/setup", { password: USER_PW });
  await samC.post("/account/two-factor/enable", { code: totp(setup.secret) });
  log("sam: two-factor enabled (secret " + setup.secret + ")");
}
const teams = await c.get("/teams");
async function team(name, members, hostIds) {
  let t = teams.find((x) => x.name === name) ?? (await c.post("/teams", { name }));
  t = await c.get(`/teams/${t.id}`);
  await c.put(`/teams/${t.id}/members`, { userIds: members.map((m) => m.id), version: t.membersVersion ?? t.version ?? "" }, { ok: false }).then(async (r) => {
    if (r && r.error) throw new Error("team members: " + JSON.stringify(r));
  });
  t = await c.get(`/teams/${t.id}`);
  const res = await c.put(`/teams/${t.id}/hosts`, { hostIds, version: t.hostsVersion ?? "" }, { ok: false });
  if (res && res.error) throw new Error("team hosts: " + JSON.stringify(res));
  return t;
}
await team("Family", [guest, lina, omar], ["local"]);
await team("Media crew", [jonas, omar], [nas.id]);
async function grant(u, hostIds) {
  const cur = await c.get(`/users/${u.id}`);
  await c.put(`/users/${u.id}/hosts`, { hostIds, version: cur.hostsVersion });
}
await grant(jonas, [nas.id]);
await grant(lina, ["local"]);
log("users guest, jonas, lina, omar, sam (admin, 2FA); teams Family, Media crew; grants");

// Names and email addresses (example.com), then the mail server. The relay name does not
// resolve, so nothing is ever sent; notification emails stay off for the same reason.
const profile = (u, firstName, lastName) =>
  c.patch(`/users/${u.id}`, { firstName, lastName, email: `${u.username}@example.com` });
await profile(jonas, "Jonas", "Berg");
await profile(lina, "Lina", "Haddad");
await profile(omar, "Omar", "Saleh");
await profile(sam, "Sam", "Okafor");
await c.patch("/account/profile", { firstName: "Mira", lastName: "Haddad", email: "admin@example.com", password: process.env.ADMIN_PASSWORD ?? "Harbor-Light-2026" });
const mail = await c.get("/settings/email");
delete mail.hasPassword;
await c.put("/settings/email", {
  ...mail, enabled: true, host: "mail.home.arpa", port: 587, security: "starttls", username: "boxship",
  password: randomBytes(12).toString("hex"), fromAddress: "boxship@example.com", fromName: "BoxShip",
  publicUrl: "https://boxship.example.com", notifyUpdateFailed: false, notifyUpdateSucceeded: false, notifyHostOffline: false,
  welcomeEmail: false, forgotPassword: true,
});
log("profiles (names, example.com addresses); email: relay mail.home.arpa, forgot password on, notifications off");

// ---------------------------------------------------------------- stacks (atlas)
const GITEA = `services:
  server:
    image: gitea/gitea:1.22
    restart: unless-stopped
    environment:
      USER_UID: "1000"
      USER_GID: "1000"
      GITEA__database__DB_TYPE: postgres
      GITEA__database__HOST: db:5432
      GITEA__database__NAME: gitea
      GITEA__database__USER: gitea
      GITEA__database__PASSWD: \${DB_PASSWORD}
    ports:
      - "3002:3000"
      - "2222:22"
    volumes:
      - data:/data
    depends_on:
      - db

  db:
    image: postgres:16-alpine
    restart: unless-stopped
    environment:
      POSTGRES_DB: gitea
      POSTGRES_USER: gitea
      POSTGRES_PASSWORD: \${DB_PASSWORD}
    volumes:
      - db:/var/lib/postgresql/data

  runner:
    image: gitea/act_runner:0.2.11
    container_name: gitea-runner
    restart: unless-stopped
    privileged: true
    environment:
      GITEA_INSTANCE_URL: http://server:3000
      GITEA_RUNNER_REGISTRATION_TOKEN: \${RUNNER_TOKEN}
      GITEA_RUNNER_NAME: atlas-runner
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
    depends_on:
      - server

volumes:
  data:
  db:
`;
const WIKI = `services:
  wiki:
    image: ghcr.io/requarks/wiki:2.5
    restart: unless-stopped
    environment:
      DB_TYPE: sqlite
      DB_FILEPATH: /wiki/data/wiki.sqlite
    ports:
      - "3003:3000"
    volumes:
      - ./data:/wiki/data
`;
const PAPERLESS = `services:
  webserver:
    image: ghcr.io/paperless-ngx/paperless-ngx:2.13
    restart: unless-stopped
    environment:
      PAPERLESS_URL: https://paperless.home.example
      PAPERLESS_TIME_ZONE: Europe/Berlin
      PAPERLESS_OCR_LANGUAGE: deu+eng
    ports:
      - "8010:8000"
    volumes:
      - ./data:/usr/src/paperless/data
      - ./media:/usr/src/paperless/media
      - /mnt/tank/scans:/usr/src/paperless/consume
`;
const stackList = await c.get("/hosts/local/stacks");
const haveStack = (n) => (stackList.stacks ?? stackList).some?.((s) => s.name === n);
async function stack(name, compose, env, deploy) {
  if (!haveStack(name)) await c.post("/hosts/local/stacks", { name, compose, env });
  if (deploy) {
    const r = await c.post(`/hosts/local/stacks/${name}/deploy`, { pull: false }, { raw: true });
    const text = await r.text();
    if (!r.ok || !/"ok":true|"error":""|done/i.test(text)) log(`deploy ${name}: ${r.status} ${text.slice(-300)}`);
  }
}
await stack("gitea", GITEA, "DB_PASSWORD=" + randomBytes(9).toString("hex") + "\nRUNNER_TOKEN=" + randomBytes(16).toString("hex") + "\n", true);
await stack("wiki", WIKI, "", true);
await stack("paperless", PAPERLESS, "PAPERLESS_SECRET_KEY=" + randomBytes(16).toString("hex") + "\n", false);
// wiki: a saved change that is not deployed yet.
const wiki = await c.get("/hosts/local/stacks/wiki");
await c.put("/hosts/local/stacks/wiki", { compose: WIKI.replace("      DB_FILEPATH: /wiki/data/wiki.sqlite\n", "      DB_FILEPATH: /wiki/data/wiki.sqlite\n      LOG_LEVEL: info\n"), env: "", updatedAt: wiki.updatedAt ?? wiki.stack?.updatedAt });
log("stacks gitea, wiki (deployed; wiki has changes not deployed), paperless (not deployed)");

// ---------------------------------------------------------------- metrics history (24 h)
await sleep(1500); // let the collector create its series rows first
const listC = async (id) => { const r = await c.get(`/hosts/${id}/containers?all=1`); return r.containers ?? r; };
seedHistory(nas.id, { local: await listC("local"), [nas.id]: await listC(nas.id) });
log("24 h of host and container history written into run/server/boxship.db");

// ---------------------------------------------------------------- update checks
for (const id of ["local", nas.id]) await c.post(`/hosts/${id}/updates/check`, {}, { ok: false });
for (let i = 0; i < 50; i++) {
  const sum = await c.get("/updates/summary");
  if (JSON.stringify(sum).includes('"updates"') || i === 49) break;
  await sleep(300);
}
await c.post("/system/update/check", {}, { ok: false });
for (let i = 0; i < 60; i++) {
  const st = await c.get("/system/update");
  if (st.available?.downloaded) { log(`BoxShip ${st.available.version} offered and downloaded`); break; }
  if (i === 59) log("self-update: no downloaded offer yet: " + JSON.stringify(st).slice(0, 300));
  await sleep(500);
}
const sum = await c.get("/updates/summary");
log("updates summary: " + JSON.stringify(sum).slice(0, 300));
console.log(`\nseeded. Open ${BASE} and sign in as admin. Users: guest/jonas/lina/omar/sam, password ${USER_PW} (guest: ${USER_PW}-init, must change).`);

// ================================================================ helpers

function base32(s) {
  const a = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const ch of s.replace(/=+$/, "").toUpperCase()) bits += a.indexOf(ch).toString(2).padStart(5, "0");
  const out = [];
  for (let i = 0; i + 8 <= bits.length; i += 8) out.push(parseInt(bits.slice(i, i + 8), 2));
  return Buffer.from(out);
}
function totp(secret, t = Date.now()) {
  const ctr = Buffer.alloc(8);
  ctr.writeBigUInt64BE(BigInt(Math.floor(t / 1000 / 30)));
  const h = createHmac("sha1", base32(secret)).update(ctr).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}

function sql(q) {
  return execFileSync("sqlite3", ["-cmd", ".timeout 10000", DB], { input: q, encoding: "utf8", maxBuffer: 64 << 20 });
}

// seedHistory writes 24 h of one-minute samples (the collector adds the live tail).
function seedHistory(nasID, lists) {
  // One-minute samples, 15 s (the seeded interval) for the last 3 h so the
  // 1 h charts have no gaps.
  const now = Math.floor(Date.now() / 1000 / 15) * 15;
  const from = now - 24 * 3600 + 60;
  const step = (ts) => (now - ts <= 3 * 3600 ? 15 : 60);
  const GiB = 2 ** 30, MiB = 2 ** 20;
  const hostsCfg = {
    local: { cpu: 12.5, mem: 14 * GiB, memTotal: 33355018240, swap: 1229 * MiB, swapTotal: 4 * GiB, rx: 3.5 * MiB, tx: 1.2 * MiB, disk: 756e9, diskTotal: 1979120929996, running: 17, load: 1.05 },
    [nasID]: { cpu: 21.5, mem: 8800 * MiB, memTotal: 16662589440, swap: 310 * MiB, swapTotal: 2 * GiB, rx: 1.6 * MiB, tx: 556 * 1024, disk: 5.23e12, diskTotal: 7.801e12, running: 10, load: 0.86 },
  };
  let q = "BEGIN;\n";
  for (const [hid, h] of Object.entries(hostsCfg)) {
    for (let ts = from; ts <= now; ts += step(ts)) {
      const hr = ((ts / 3600) % 24 + 24) % 24;
      const spike = ts % 5400 < 300 ? 18 : 0; // a backup/cron spike every 90 min
      const day = Math.sin(((hr - 9) / 24) * 2 * Math.PI);
      const cpu = Math.max(1, h.cpu * (1 + 0.15 * Math.sin(ts / 700)) + spike + 2 * Math.random());
      const net = (x) => Math.max(1000, x * (0.5 + 0.6 * Math.max(0, day) + 0.3 * Math.max(0, Math.sin(ts / 2700))) * (0.9 + 0.2 * Math.random()));
      const mem = h.mem * (1 + 0.04 * Math.sin(ts / 9000));
      q += `INSERT OR IGNORE INTO metric_host VALUES('${hid}',${ts},${cpu.toFixed(2)},${(h.load * cpu / h.cpu).toFixed(2)},${Math.round(mem)},${h.memTotal},${h.swap},${h.swapTotal},${net(h.rx).toFixed(0)},${net(h.tx).toFixed(0)},${Math.round(h.disk - (now - ts) * 1500)},${h.diskTotal},${h.running});\n`;
    }
  }
  q += "COMMIT;\n";
  sql(q);
  // Container series: one per container name the collector knows (or creates now).
  for (const [hid] of Object.entries(hostsCfg)) {
    const ctrs = lists[hid];
    let cq = "BEGIN;\n";
    for (const x of ctrs) {
      if (x.state !== "running") continue;
      cq += `INSERT OR IGNORE INTO metric_containers(host_id,name,container_id,last_seen) VALUES('${hid}','${x.name}','${x.id}',${now});\n`;
    }
    cq += "COMMIT;\n";
    sql(cq);
    const ids = Object.fromEntries(sql(`SELECT name, id FROM metric_containers WHERE host_id='${hid}';`).trim().split("\n").filter(Boolean).map((l) => l.split("|")).map(([n, i]) => [n, +i]));
    let sq = "BEGIN;\n";
    for (const x of ctrs) {
      const sid = ids[x.name];
      if (!sid || x.state !== "running") continue;
      const seed = [...x.name].reduce((a, ch) => a + ch.charCodeAt(0), 0);
      const base = loadOf(x.name);
      for (let ts = from; ts <= now; ts += step(ts)) {
        const wob = 1 + 0.4 * Math.sin(ts / 1300 + seed) + 0.2 * Math.sin(ts / 170 + seed);
        const burst = (ts + seed * 97) % 3600 < 180 ? 3 : 1;
        sq += `INSERT OR IGNORE INTO metric_container_samples VALUES(${sid},${ts},${(base.cpu * wob * burst).toFixed(3)},${Math.round(base.mem * (1 + 0.05 * Math.sin(ts / 5000 + seed)))},${hostsCfg[hid].memTotal},${(base.rx * wob).toFixed(0)},${(base.tx * wob).toFixed(0)},${(base.br * wob).toFixed(0)},${(base.bw * wob * burst).toFixed(0)});\n`;
      }
    }
    sq += "COMMIT;\n";
    sql(sq);
  }
}

function loadOf(name) {
  const MiB = 2 ** 20;
  const t = {
    boxship: [1.4, 58, 42e3, 180e3, 3e3, 22e3], "nginx-proxy": [0.8, 21, 1.9 * MiB, 2.3 * MiB, 0, 4e3], nextcloud: [2.6, 412, 610e3, 1.1 * MiB, 90e3, 150e3],
    "nextcloud-db": [0.9, 96, 80e3, 210e3, 12e3, 120e3], "nextcloud-redis": [0.3, 9, 30e3, 28e3, 0, 1e3], grafana: [0.7, 118, 35e3, 60e3, 0, 8e3],
    prometheus: [3.1, 640, 160e3, 22e3, 20e3, 380e3], "node-exporter": [0.4, 14, 6e3, 40e3, 0, 0], vaultwarden: [0.1, 31, 4e3, 9e3, 0, 1e3],
    homepage: [0.2, 88, 5e3, 12e3, 0, 0], "home-assistant": [1.8, 486, 70e3, 45e3, 2e3, 40e3], pihole: [0.5, 74, 90e3, 110e3, 0, 6e3],
    ollama: [4.2, 5800, 40e3, 210e3, 400e3, 0], "open-webui": [0.6, 690, 210e3, 60e3, 0, 5e3], jellyfin: [6.5, 1200, 90e3, 1.4 * MiB, 2.2 * MiB, 30e3],
    qbittorrent: [3.2, 410, 1.3 * MiB, 420e3, 0, 1.3 * MiB], "immich-server": [2.0, 720, 60e3, 30e3, 300e3, 90e3],
  }[name] ?? [0.6, 120, 15e3, 9e3, 2e3, 6e3];
  return { cpu: t[0], mem: t[1] * MiB, rx: t[2], tx: t[3], br: t[4], bw: t[5] };
}

// ---------------------------------------------------------------- branding

async function brandingOn() {
  await c.put("/branding", { appName: "Harbor Ops", loginBanner: "Authorised staff only. Sign-ins are logged.", accentColor: "#0f766e" });
  for (const [kind, size] of [["logo", 256], ["favicon", 64]]) {
    const r = await fetch(`${BASE}/api/branding/${kind}`, { method: "PUT", headers: { "Content-Type": "image/png", "X-Requested-With": "boxship", "X-CSRF-Token": c.csrf, Cookie: c.cookie }, body: logoPNG(size) });
    if (!r.ok) throw new Error(`branding ${kind}: ${r.status} ${await r.text()}`);
  }
  log("branding: Harbor Ops, teal accent, banner, logo and favicon");
}

// logoPNG draws a teal rounded tile with a white anchor-like ring (no external files).
function logoPNG(n) {
  const px = Buffer.alloc(n * (n * 4 + 1));
  const r = n * 0.22, cx = n / 2, cy = n / 2;
  for (let y = 0; y < n; y++) {
    px[y * (n * 4 + 1)] = 0;
    for (let x = 0; x < n; x++) {
      const i = y * (n * 4 + 1) + 1 + x * 4;
      const dx = Math.max(r - x, 0, x - (n - 1 - r)), dy = Math.max(r - y, 0, y - (n - 1 - r));
      const inTile = dx * dx + dy * dy <= r * r;
      const d = Math.hypot(x - cx, y - cy);
      const ring = d > n * 0.2 && d < n * 0.29;
      const bar = Math.abs(x - cx) < n * 0.045 && y > n * 0.2 && y < n * 0.8;
      const cross = Math.abs(y - n * 0.33) < n * 0.04 && Math.abs(x - cx) < n * 0.16;
      const t = y / n;
      const [R, G, B] = ring || bar || cross ? [255, 255, 255] : [Math.round(13 + 10 * t), Math.round(148 - 40 * t), Math.round(136 - 30 * t)];
      px[i] = R; px[i + 1] = G; px[i + 2] = B; px[i + 3] = inTile ? 255 : 0;
    }
  }
  const chunk = (type, data) => {
    const len = Buffer.alloc(4); len.writeUInt32BE(data.length);
    const td = Buffer.concat([Buffer.from(type), data]);
    const crc = Buffer.alloc(4); crc.writeUInt32BE(crc32(td) >>> 0);
    return Buffer.concat([len, td, crc]);
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(n, 0); ihdr.writeUInt32BE(n, 4); ihdr[8] = 8; ihdr[9] = 6;
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", ihdr), chunk("IDAT", deflateSync(px)), chunk("IEND", Buffer.alloc(0))]);
}
function crc32(buf) {
  let c = ~0;
  for (const b of buf) { c ^= b; for (let k = 0; k < 8; k++) c = (c >>> 1) ^ (0xedb88320 & -(c & 1)); }
  return ~c;
}
