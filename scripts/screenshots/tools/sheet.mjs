// Playwright from a global install; PLAYWRIGHT=<path to its index.mjs> to use another.
const { chromium } = await import(process.env.PLAYWRIGHT ?? "/opt/homebrew/lib/node_modules/playwright/index.mjs");
import { readdirSync, writeFileSync } from "node:fs";
const [dir, out, filter] = process.argv.slice(2);
const files = readdirSync(dir).filter((f) => f.endsWith(".png") && (!filter || filter.split(",").includes(f.slice(0, 2)))).sort();
const html = `<body style="margin:0;background:#888;display:grid;grid-template-columns:repeat(3,640px);gap:6px;font:14px sans-serif">${files.map((f) => `<figure style="margin:0;background:#fff"><div>${f}</div><img src="${f}" style="width:640px;display:block"></figure>`).join("")}</body>`;
const b = await chromium.launch(process.env.PW_CHANNEL ? { channel: process.env.PW_CHANNEL } : {}); const p = await b.newPage({ viewport: { width: 1932, height: 600 } });
writeFileSync(`${dir}/_sheet.html`, html); await p.goto(`file://${dir}/_sheet.html`); await p.waitForTimeout(800);
await p.screenshot({ path: out, fullPage: true }); await b.close();
