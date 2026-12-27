// Makes the pictures of the README from the screenshots: the header, and the features cut
// down to what they show. retake.sh runs it after the screenshots; by hand, from anywhere:
//   node scripts/screenshots/readme.mjs [folder with the screenshots]
// Playwright from a global install; PLAYWRIGHT=<path to its index.mjs> to use another,
// PW_CHANNEL=chrome for the installed Chrome.
const { chromium } = await import(process.env.PLAYWRIGHT ?? "/opt/homebrew/lib/node_modules/playwright/index.mjs");
import { mkdirSync, statSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const root = fileURLToPath(new URL("../../", import.meta.url));
const shots = resolve(process.argv[2] ?? root + "screenshots/web");
const url = (p) => pathToFileURL(root + p).href;
const shot = (name) => pathToFileURL(`${shots}/${name}.png`).href;
mkdirSync(root + "docs/assets", { recursive: true });

const browser = await chromium.launch(process.env.PW_CHANNEL ? { channel: process.env.PW_CHANNEL } : {});
const page = await browser.newPage({ viewport: { width: 1280, height: 900 }, deviceScaleFactor: 1.5 });
await page.goto(url("Website/privacy.html")); // a local page, so that local files may be shown
async function draw(html, file) {
  await page.setContent(`<style>*{box-sizing:border-box;margin:0}body{background:transparent}</style>${html}`, { waitUntil: "load" });
  await page.evaluate(() => Promise.all([document.fonts.ready, ...[...document.images].map((i) => i.decode())]));
  const path = `${root}docs/assets/${file}.png`;
  await page.locator("#c").screenshot({ path, omitBackground: true });
  console.log(`${file}.png ${Math.round(statSync(path).size / 1000)} KB`);
}

// ---- Header: the logo and a line on the app's own field of colour, over the real list of hosts.
// The list in 32-hosts-dark, in CSS pixels of the 1440 px wide screenshot.
const list = { x: 296, y: 148, w: 1120, h: 362 };
const quay = 212; // y of the list's upper edge
const k = 1168 / list.w;
await draw(
  `<style>
@font-face{font-family:Inter;src:url(${url("Website/fonts/inter-latin-wght-normal.woff2")});font-weight:100 900}
#c{position:relative;width:1280px;height:${quay + Math.round(list.h * k) + 36}px;border-radius:26px;overflow:hidden;font-family:Inter;color:#f8fafc;-webkit-font-smoothing:antialiased;
background:radial-gradient(58% 70% at 14% 10%,rgb(14 165 233/.32),transparent 65%),radial-gradient(52% 70% at 86% 14%,rgb(99 102 241/.34),transparent 62%),radial-gradient(48% 60% at 75% 95%,rgb(20 184 166/.26),transparent 65%),#090e1c}
.logo{position:absolute;right:68px;top:62px;width:250px}
h1{position:absolute;left:68px;top:48px;font-size:52px;line-height:58px;letter-spacing:-.034em;font-weight:700}
h1 span{color:#6cb8ff}
.quay{position:absolute;left:56px;top:${quay}px;width:${list.w * k}px;height:${Math.round(list.h * k)}px;overflow:hidden;border-radius:20px 20px 0 0;mask-image:linear-gradient(#000 88%,transparent)}
.quay img{position:absolute;width:${1440 * k}px;left:-${list.x * k}px;top:-${list.y * k}px}</style>
<div id="c"><h1>Every Docker host.<br><span>One browser tab.</span></h1>
<img class="logo" src="${url("assets/brand/boxship-logo-white.png")}">
<div class="quay"><img src="${shot("32-hosts-dark")}"></div></div>`,
  "header",
);

// ---- Features: x, y, width and height of the part worth showing, in CSS pixels.
const cuts = [
  ["04-containers", "containers", 284, 76, 1144, 812],
  ["50-host-updates", "updates", 284, 76, 1144, 716],
  ["35-stack-editor", "stacks", 284, 76, 1144, 812],
  ["43-host-metrics", "resources", 284, 76, 1144, 812],
];
for (const [name, file, x, y, w, h] of cuts) {
  await draw(
    `<div id="c" style="position:relative;width:${w}px;height:${h}px;overflow:hidden;border-radius:14px;border:1px solid #c7d1de"><img src="${shot(name)}" style="position:absolute;width:1440px;left:${-x}px;top:${-y}px"></div>`,
    file,
  );
}
await browser.close();
