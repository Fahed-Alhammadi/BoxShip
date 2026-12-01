// Capture pages of the running rig: node tools/shoot.mjs <outdir> name=path[,name=path…] [dark]
// Paths may use {nas} (media-nas host id) and {c:<name>} (container id on atlas, {nc:<name>} on media-nas).
// Signs in through the API and hands the session cookie to the browser.
// Playwright from a global install; PLAYWRIGHT=<path to its index.mjs> to use another.
const { chromium } = await import(process.env.PLAYWRIGHT ?? "/opt/homebrew/lib/node_modules/playwright/index.mjs");
import { mkdirSync } from "node:fs";
import { login, BASE } from "./api.mjs";

const [out, spec, mode] = process.argv.slice(2);
mkdirSync(out, { recursive: true });
const c = await login();
const hosts = await c.get("/hosts");
const nas = hosts.find((h) => h.name === "media-nas")?.id ?? "";
const ids = {};
for (const [k, h] of [["c", "local"], ["nc", nas]]) {
  if (!h) continue;
  const r = await c.get(`/hosts/${h}/containers?all=1`);
  for (const x of r.containers ?? r) ids[`${k}:${x.name}`] = x.id;
}
const fill = (p) => p.replaceAll("{nas}", nas).replace(/\{(n?c:[^}]+)\}/g, (_, k) => ids[k] ?? k);

const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, colorScheme: mode === "dark" ? "dark" : "light" });
const [name, value] = c.cookie.split("=");
await ctx.addCookies([{ name, value: c.cookie.slice(name.length + 1), url: BASE }]);
const page = await ctx.newPage();
const problems = [];
page.on("pageerror", (e) => problems.push("pageerror " + e.message));
page.on("response", (r) => { if (r.url().includes("/api/") && r.status() >= 400) problems.push(`${r.status()} ${r.url()}`); });
for (const item of spec.split(",")) {
  const i = item.indexOf("="); const n = item.slice(0, i), p = item.slice(i + 1);
  await page.goto(BASE + fill(p), { waitUntil: "networkidle" }).catch(() => {});
  await page.waitForTimeout(2500);
  await page.screenshot({ path: `${out}/${n}.png` });
  const alerts = await page.locator('[role="alert"]').allInnerTexts().catch(() => []);
  console.log(n, alerts.length ? "ALERTS: " + alerts.join(" | ") : "ok");
}
console.log(problems.length ? "problems:\n" + [...new Set(problems)].join("\n") : "no API errors");
await browser.close();
