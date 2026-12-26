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

// ---- Header: containers piled like cargo on a quay. The quay is the real list of hosts.
// The boxes are those of the app's own project chart (components/Yard.tsx): blue runs,
// a cyan lid has an update, a dashed one is stopped.
const BOX = { w: 62, h: 28, gap: 5 };
const blue = "#2f7bf0", deep = "#015ad0", cyan = "#1ed9ff", lid = "lid";
const piles = [
  [blue, deep],
  [deep, lid, blue, deep],
  [blue, blue, deep, lid, blue],
  [deep, blue, lid],
  [blue, deep, blue, deep],
  [lid, blue],
  ["", blue].reverse(),
];
const quay = 238; // y of the top edge of the list of hosts
const box = (x, y, fill) =>
  fill
    ? `<g transform="translate(${x} ${y})"><rect width="${BOX.w}" height="${BOX.h}" rx="4" fill="${fill === lid ? deep : fill}"/>${fill === lid ? `<path d="M0 8V4a4 4 0 0 1 4-4H${BOX.w - 4}a4 4 0 0 1 4 4V8Z" fill="${cyan}"/>` : ""}${[1, 2, 3, 4, 5, 6]
        .map((i) => `<path d="M${(i * BOX.w) / 7} ${fill === lid ? 11 : 6}V${BOX.h - 6}" stroke="#09224a" stroke-opacity=".38" stroke-width="2.5"/>`)
        .join("")}</g>`
    : `<rect x="${x + 1}" y="${y + 1}" width="${BOX.w - 2}" height="${BOX.h - 2}" rx="4" fill="none" stroke="#7f9cc4" stroke-width="2" stroke-dasharray="5 5"/>`;
const cargo = piles
  .flatMap((pile, col) => pile.map((fill, row) => box(740 + col * (BOX.w + BOX.gap), quay - (row + 1) * (BOX.h + BOX.gap) + 3, fill)))
  .join("");
// The list of hosts in 32-hosts-dark, in CSS pixels of the 1440 px wide screenshot.
const list = { x: 264, y: 142, w: 1152, h: 266 };
const k = 1136 / list.w; // the header is a little narrower than the list
await draw(
  `<style>
@font-face{font-family:Inter;src:url(${url("Website/fonts/inter-latin-wght-normal.woff2")});font-weight:100 900}
#c{position:relative;width:1280px;height:${quay + Math.round(list.h * k) + 38}px;border-radius:22px;overflow:hidden;background:linear-gradient(180deg,#09224a 0%,#0e2d59 100%);font-family:Inter;color:#fff;-webkit-font-smoothing:antialiased}
.logo{position:absolute;left:68px;top:34px;width:214px}
h1{position:absolute;left:72px;top:106px;font-size:50px;line-height:58px;letter-spacing:-.032em;font-weight:700}
h1 span{color:#6bb4ff}
svg{position:absolute;inset:0}
.quay{position:absolute;left:72px;top:${quay}px;width:${list.w * k}px;height:${Math.round(list.h * k)}px;border-radius:9px;overflow:hidden;box-shadow:0 26px 60px -24px #000c}
.quay img{position:absolute;width:${1440 * k}px;left:-${list.x * k}px;top:-${list.y * k}px}</style>
<div id="c"><img class="logo" src="${url("assets/brand/boxship-logo-white.png")}">
<h1>Every Docker host.<br><span>One browser tab.</span></h1>
<svg width="1280" height="560" viewBox="0 0 1280 560">${cargo}</svg>
<div class="quay"><img src="${shot("32-hosts-dark")}"></div></div>`,
  "header",
);

// ---- Features: x, y, width and height of the part worth showing, in CSS pixels.
const cuts = [
  ["04-containers", "containers", 256, 132, 1168, 614],
  ["64-update-review", "updates", 320, 190, 800, 520],
  ["35-stack-editor", "stacks", 256, 424, 640, 447],
  ["43-host-metrics", "resources", 256, 131, 1168, 512],
];
for (const [name, file, x, y, w, h] of cuts) {
  await draw(
    `<div id="c" style="position:relative;width:${w}px;height:${h}px;overflow:hidden;border-radius:14px;border:1px solid #c7d1de"><img src="${shot(name)}" style="position:absolute;width:1440px;left:${-x}px;top:${-y}px"></div>`,
    file,
  );
}
await browser.close();
