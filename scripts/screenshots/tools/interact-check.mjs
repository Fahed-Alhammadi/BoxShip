// Interactive checks: console, Gitea template detail, sam's sign-in code step, dark containers.
// Playwright from a global install; PLAYWRIGHT=<path to its index.mjs> to use another.
const { chromium } = await import(process.env.PLAYWRIGHT ?? "/opt/homebrew/lib/node_modules/playwright/index.mjs");
import { login, BASE } from "./api.mjs";
const out = process.argv[2] ?? "check";
const c = await login();
const cs = await c.get("/hosts/local/containers?all=1");
const nc = (cs.containers ?? cs).find((x) => x.name === "nextcloud").id;
const browser = await chromium.launch(process.env.PW_CHANNEL ? { channel: process.env.PW_CHANNEL } : {});
const mk = async (scheme = "light", auth = true) => {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, colorScheme: scheme });
  if (auth) { const n = c.cookie.split("=")[0]; await ctx.addCookies([{ name: n, value: c.cookie.slice(n.length + 1), url: BASE }]); }
  const p = await ctx.newPage(); p.on("pageerror", (e) => console.log("pageerror", e.message)); return p;
};
let p = await mk();
await p.goto(`${BASE}/hosts/local/containers/${nc}?tab=console`, { waitUntil: "networkidle" });
const btn = p.getByRole("button", { name: "Connect", exact: true });
if (await btn.count()) await btn.click().catch(() => {});
await p.waitForTimeout(1500);
await p.locator(".xterm").click().catch(() => {});
for (const cmd of ["whoami", "ls -l", "df -h", "ps aux"]) { await p.keyboard.type(cmd); await p.keyboard.press("Enter"); await p.waitForTimeout(400); }
await p.waitForTimeout(800);
await p.screenshot({ path: `${out}/console.png` });
const tpl = await c.get("/templates");
const gt = (tpl.templates ?? tpl).find((t) => /Gitea with PostgreSQL/.test(t.title));
await p.goto(`${BASE}/hosts/local/templates/${gt?.id}`, { waitUntil: "networkidle" }); await p.waitForTimeout(2500);
await p.screenshot({ path: `${out}/template-gitea.png` });
const q = await mk("light", false);
await q.goto(`${BASE}/login`, { waitUntil: "networkidle" });
await q.fill('input[autocomplete="username"], input[name="username"]', "sam");
await q.fill('input[type="password"]', "Seed-Password-2026");
await q.keyboard.press("Enter"); await q.waitForTimeout(1500);
await q.screenshot({ path: `${out}/signin-code.png` });
const d = await mk("dark");
await d.goto(`${BASE}/hosts/local/containers`, { waitUntil: "networkidle" }); await d.waitForTimeout(1500);
await d.screenshot({ path: `${out}/containers-dark.png` });
await browser.close();
console.log("template id", gt?.id);
