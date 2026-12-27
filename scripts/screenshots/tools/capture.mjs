// Retake screenshots/web/*.png from the running rig.
// node tools/capture.mjs <outdir> <phase> [only=NN,NN]
//   main     : everything except the phases below
//   settings : 19, 54 (run after `node seed.mjs reset-settings`)
//   job      : 52 and, part-way through the same job, 59 (uses up grafana's update)
// Playwright from a global install; PLAYWRIGHT=<path to its index.mjs> to use another,
// PW_CHANNEL=chrome for the installed Chrome.
const { chromium } = await import(process.env.PLAYWRIGHT ?? "/opt/homebrew/lib/node_modules/playwright/index.mjs");
import { mkdirSync } from "node:fs";
import { login, BASE } from "./api.mjs";

const [out, phase = "main", onlyArg] = process.argv.slice(2);
const only = onlyArg?.startsWith("only=") ? new Set(onlyArg.slice(5).split(",")) : null;
mkdirSync(out, { recursive: true });

const admin = await login();
const hosts = await admin.get("/hosts");
const nas = hosts.find((h) => h.name === "media-nas")?.id;
const list = await admin.get("/hosts/local/containers?all=1");
const cid = (n) => (list.containers ?? list).find((x) => x.name === n)?.id;
const imgs = await admin.get("/hosts/local/images");
const imageId = (ref) => (imgs.images ?? imgs).find((i) => (i.repoTags ?? []).includes(ref))?.id;
const nets = await admin.get("/hosts/local/networks");
const netId = (n) => (nets.networks ?? nets).find((x) => x.name === n)?.id;
const tpl = await admin.get("/templates");
const tplId = (re) => (tpl.templates ?? tpl).find((t) => re.test(t.title))?.id;
const regs = await admin.get("/registries");
const regId = (re) => (regs.registries ?? regs).find((r) => re.test(r.name))?.id;

// PW_CHANNEL=chrome uses the installed Chrome (fresh profile) when Playwright's own browser is not installed.
const browser = await chromium.launch(process.env.PW_CHANNEL ? { channel: process.env.PW_CHANNEL } : {});
async function page({ dark = false, anon = false, phone = false } = {}) {
  const ctx = await browser.newContext({ viewport: phone ? { width: 390, height: 844 } : { width: 1440, height: 900 }, isMobile: phone, hasTouch: phone, deviceScaleFactor: 2, colorScheme: dark ? "dark" : "light" });
  // The app opens dark unless a theme was chosen on this device.
  await ctx.addInitScript((t) => localStorage.setItem("boxship-theme", t), dark ? "dark" : "light");
  if (!anon) {
    const n = admin.cookie.split("=")[0];
    await ctx.addCookies([{ name: n, value: admin.cookie.slice(n.length + 1), url: BASE }]);
  }
  const p = await ctx.newPage();
  p.on("pageerror", (e) => console.log("  pageerror", e.message));
  return p;
}
const go = async (p, path, wait = 2000) => {
  // The app keeps a live event stream open, so the network never goes idle: stop waiting after 6 s.
  await p.goto(BASE + path, { waitUntil: "networkidle", timeout: 6000 }).catch(() => {});
  await p.waitForTimeout(wait);
};
/** Scroll the element into view near the top of the window. */
const scrollTo = async (p, locator, offset = 90) => {
  const box = await locator.first().boundingBox();
  if (box) await p.evaluate(([y, o]) => window.scrollBy(0, y - o), [box.y, offset]);
  await p.waitForTimeout(500);
};

// The three warnings of the runner service stand in the panel beside the file.
const stackEditor = async (p) => {
  await go(p, "/hosts/local/stacks/gitea", 3000);
  await p.waitForTimeout(800);
};

const shots = {
  main: [
    ["01-sign-in", { anon: true }, async (p) => go(p, "/login")],
    ["02-hosts", {}, async (p) => go(p, "/", 3000)],
    ["32-hosts-dark", { dark: true }, async (p) => go(p, "/", 3000)],
    ["03-host-overview", {}, async (p) => go(p, "/hosts/local", 3000)],
    ["46-gpu-card", {}, async (p) => { await go(p, "/hosts/local/metrics", 3000); await scrollTo(p, p.getByRole("heading", { name: /^GPU/ }), 100); }],
    ["60-gpus", {}, async (p) => {
      await go(p, "/hosts/local/gpus", 3000);
      await p.getByText(/°C/).first().waitFor({ timeout: 20000 }).catch(() => console.log("60-gpus", "FAILED: no GPU readings"));
      // The charts need a few readings (one every 10 s).
      await p.getByText("watts").first().waitFor({ timeout: 40000 }).catch(() => console.log("60-gpus", "FAILED: no GPU charts"));
      await p.waitForTimeout(32000);
    }],
    ["61-database-backups", {}, async (p) => {
      await go(p, "/settings/updates");
      await p.getByText(/^backup-\d/).first().waitFor({ timeout: 10000 }).catch(() => console.log("61-database-backups", "FAILED: no backups listed"));
      await scrollTo(p, p.getByText("Agents", { exact: true }), 90);
    }],
    ["62-update-without-backup", {}, async (p) => {
      await go(p, "/settings/updates");
      await p.getByRole("button", { name: "Update server" }).click();
      await p.getByRole("checkbox", { name: "Back up the database first" }).isVisible();
      await p.waitForTimeout(400);
      await p.getByText("Back up the database first", { exact: true }).click();
      await p.waitForTimeout(400);
    }],
    ["04-containers", {}, async (p) => go(p, "/hosts/local/containers")],
    ["21-containers-dark", { dark: true }, async (p) => go(p, "/hosts/local/containers")],
    ["05-container-info", {}, async (p) => go(p, `/hosts/local/containers/${cid("nextcloud")}`)],
    ["06-live-logs", {}, async (p) => go(p, `/hosts/local/containers/${cid("nginx-proxy")}?tab=logs`, 4000)],
    ["07-console", {}, async (p) => {
      await go(p, `/hosts/local/containers/${cid("nextcloud")}?tab=console`);
      await p.getByRole("button", { name: "Connect", exact: true }).click().catch(() => {});
      await p.waitForTimeout(1500);
      await p.locator(".xterm").click().catch(() => {});
      for (const cmd of ["whoami", "ls -l", "df -h"]) { await p.keyboard.type(cmd); await p.keyboard.press("Enter"); await p.waitForTimeout(500); }
      await p.waitForTimeout(800);
    }],
    ["08-stats", {}, async (p) => go(p, `/hosts/local/containers/${cid("nextcloud")}?tab=stats`, 12000)],
    ["22-container-stats-dark", { dark: true }, async (p) => go(p, `/hosts/local/containers/${cid("nextcloud")}?tab=stats`, 12000)],
    ["45-container-history", {}, async (p) => {
      await go(p, `/hosts/local/containers/${cid("prometheus")}?tab=stats`, 4000);
      const h = p.getByRole("heading", { name: /History/ });
      await scrollTo(p, h, 100);
      await p.getByRole("radio", { name: "24 h" }).last().click().catch(() => {});
      await p.waitForTimeout(2000);
    }],
    ["09-container-create", {}, async (p) => {
      await go(p, `/hosts/local/templates/${tplId(/Uptime Kuma/)}`);
      await p.getByRole("button", { name: "Deploy as container" }).click();
      await p.waitForTimeout(2500);
    }],
    ["47-container-gpu", {}, async (p) => {
      await go(p, `/hosts/local/containers/${cid("ollama")}/edit`, 2500);
      const gpu = p.getByRole("button", { name: /^GPU/ });
      if ((await gpu.getAttribute("aria-expanded")) !== "true") await gpu.click();
      await p.waitForTimeout(500);
      await p.getByText("Specific GPUs", { exact: true }).click().catch(() => {});
      await p.waitForTimeout(500);
      await p.getByRole("checkbox", { name: /RTX 3060|GPU 0/ }).first().check().catch(() => {});
      await scrollTo(p, gpu, 90);
    }],
    ["55-containers-selected", {}, async (p) => {
      await go(p, "/hosts/local/containers");
      for (const n of ["grafana", "prometheus", "node-exporter"]) await p.getByRole("checkbox", { name: `Select ${n}`, exact: true }).check();
      await p.waitForTimeout(500);
    }],
    ["66-container-sheet", {}, async (p) => go(p, "/hosts/local/containers?inspect=nginx-proxy&view=logs", 4000)],
    ["67-search", { dark: true }, async (p) => {
      await go(p, "/hosts/local");
      await p.getByRole("button", { name: /^Search containers/ }).click();
      await p.keyboard.type("nas");
      await p.getByRole("option", { name: /jellyfin/ }).waitFor({ timeout: 10000 }).catch(() => console.log("67-search", "FAILED: no containers found"));
      await p.waitForTimeout(500);
    }],
    ["68-phone", { phone: true }, async (p) => go(p, "/hosts/local", 3000)],
    ["10-images", {}, async (p) => go(p, "/hosts/local/images")],
    ["11-image-detail", {}, async (p) => go(p, `/hosts/local/images/${encodeURIComponent(imageId("grafana/grafana:11.3.0"))}`)],
    ["12-image-build", {}, async (p) => {
      await go(p, "/hosts/local/images/build");
      await p.getByPlaceholder("myapp:1.0").first().fill("homelab/backup-tools:1.4");
      const df = p.locator("textarea").first();
      await df.fill('FROM alpine:3.20\nRUN apk add --no-cache ca-certificates tzdata curl restic\nCOPY backup.sh /usr/local/bin/backup.sh\nENTRYPOINT ["/usr/local/bin/backup.sh"]\n');
      await p.getByRole("button", { name: "Build", exact: true }).click();
      await p.getByText(/Successfully tagged/).first().waitFor({ timeout: 20000 }).catch(() => {});
      await p.waitForTimeout(1500);
      await scrollTo(p, p.getByRole("heading", { name: "Build output" }), 420);
    }],
    ["13-networks", {}, async (p) => go(p, "/hosts/local/networks")],
    ["14-network-detail", {}, async (p) => go(p, `/hosts/local/networks/${netId("proxy")}`)],
    ["15-volumes", {}, async (p) => go(p, "/hosts/local/volumes")],
    ["16-volume-detail", {}, async (p) => go(p, "/hosts/local/volumes/cloud_nextcloud")],
    ["17-events", {}, async (p) => {
      await go(p, "/hosts/local/events");
      await p.getByText("Include the last hour").click(); // the box itself is drawn by its label
      await p.waitForTimeout(3000);
    }],
    ["18-settings", {}, async (p) => go(p, "/settings")],
    ["20-about", {}, async (p) => go(p, "/settings/about")],
    ["24-host-settings", {}, async (p) => go(p, `/hosts/${nas}/settings`)],
    ["25-users", {}, async (p) => go(p, "/settings/users")],
    ["26-user-detail", {}, async (p) => { await go(p, "/settings/users"); await p.getByRole("link", { name: /Lina Haddad/ }).first().click(); await p.waitForTimeout(2000); }],
    ["27-team-detail", {}, async (p) => {
      await go(p, "/settings/users");
      await p.getByRole("tab", { name: "Teams" }).click();
      await p.waitForTimeout(800);
      await p.getByRole("link", { name: "Family", exact: true }).click();
      await p.waitForTimeout(2000);
    }],
    ["28-account", {}, async (p) => go(p, "/settings/account")],
    ["56-account-passkeys", {}, async (p) => { await go(p, "/settings/account"); await scrollTo(p, p.getByText("Passkeys", { exact: true }), 420); }],
    ["57-settings-email", {}, async (p) => go(p, "/settings/email")],
    ["58-forgot-password", { anon: true }, async (p) => {
      await go(p, "/login");
      await p.getByRole("link", { name: /Forgot/ }).click();
      await p.waitForTimeout(1500);
    }],
    ["29-two-factor-setup", {}, async (p) => {
      await go(p, "/settings/account/two-factor");
      await p.getByRole("button", { name: "Set up" }).click();
      await p.getByLabel("Password").fill("Harbor-Light-2026");
      await p.getByLabel("Password").press("Enter");
      await p.waitForTimeout(2500);
    }],
    ["30-sign-in-code", { anon: true }, async (p) => {
      await go(p, "/login");
      await p.getByLabel("Username").fill("sam");
      await p.getByLabel("Password").fill("Seed-Password-2026");
      await p.getByLabel("Password").press("Enter");
      await p.waitForTimeout(2000);
    }],
    ["31-change-password", { anon: true }, async (p) => {
      await go(p, "/login");
      await p.getByLabel("Username").fill("guest");
      await p.getByLabel("Password").fill("Seed-Password-2026-init");
      await p.getByLabel("Password").press("Enter");
      await p.waitForTimeout(2500);
    }],
    ["33-remote-host-overview", {}, async (p) => go(p, `/hosts/${nas}`, 3000)],
    ["34-stacks", {}, async (p) => go(p, "/hosts/local/stacks")],
    ["35-stack-editor", {}, stackEditor],
    ["42-stack-editor-dark", { dark: true }, stackEditor],
    ["37-adopt-preview", {}, async (p) => go(p, "/hosts/local/stacks/external/monitoring/adopt", 3000)],
    ["38-templates", {}, async (p) => go(p, "/hosts/local/templates")],
    ["39-template-detail", {}, async (p) => go(p, `/hosts/local/templates/${tplId(/Gitea with PostgreSQL/)}`, 4000)],
    ["40-registries", {}, async (p) => go(p, "/settings/registries")],
    ["41-registry-detail", {}, async (p) => {
      await go(p, `/settings/registries/${regId(/Docker Hub/)}`);
      const test = p.getByRole("button", { name: "Test", exact: true });
      await scrollTo(p, test, 300);
      await test.click();
      await p.waitForTimeout(2500);
    }],
    ["43-host-metrics", {}, async (p) => { await go(p, "/hosts/local/metrics", 3000); await p.getByRole("radio", { name: "24 h" }).first().click().catch(() => {}); await p.waitForTimeout(2500); }],
    ["44-host-metrics-dark", { dark: true }, async (p) => { await go(p, "/hosts/local/metrics", 3000); await p.getByRole("radio", { name: "24 h" }).first().click().catch(() => {}); await p.waitForTimeout(2500); }],
    ["50-host-updates", {}, async (p) => go(p, "/hosts/local/updates")],
    ["64-update-review", {}, async (p) => {
      // The review of one row: exactly what the server plans to restart.
      await go(p, "/hosts/local/updates");
      await p.getByRole("button", { name: "Review homepage" }).click();
      await p.getByRole("dialog").getByText(/homepage/).first().waitFor({ timeout: 15000 }).catch(() => console.log("64-update-review", "FAILED: no plan"));
      await p.waitForTimeout(800);
    }],
    ["65-ports", {}, async (p) => go(p, "/hosts/local/ports")],
    ["63-update-check-result", {}, async (p) => {
      // Check now, then the notice that says what the check found and that nothing was updated.
      await go(p, "/hosts/local/updates");
      for (let i = 0; i < 3; i++) {
        await p.getByRole("button", { name: "Check now" }).click();
        await p.waitForTimeout(1500);
        const wait = (await p.getByText(/Try again in \d+ s/).first().textContent().catch(() => null))?.match(/(\d+) s/);
        if (!wait) break;
        await p.getByRole("button", { name: "Dismiss" }).first().click().catch(() => {});
        await p.waitForTimeout((Number(wait[1]) + 2) * 1000);
      }
      await p.getByText(/^Check finished/).waitFor({ timeout: 30000 }).catch(() => console.log("63-update-check-result", "FAILED: no check result"));
      await p.waitForTimeout(1000);
    }],
    ["51-container-update", {}, async (p) => go(p, `/hosts/local/containers/${cid("grafana")}`)],
    ["53-boxship-updates", {}, async (p) => go(p, "/settings/updates")],
    // State changing, last in this phase:
    ["36-stack-deploy", {}, async (p) => {
      await go(p, "/hosts/local/stacks/wiki", 2500);
      const b = p.getByRole("button", { name: "Pull and redeploy", exact: true });
      await b.click();
      await p.getByText(/^Done/).first().waitFor({ timeout: 20000 }).catch(() => {});
      await p.waitForTimeout(2000);
    }],
    ["23-add-host", {}, async (p) => {
      await go(p, "/");
      await p.getByRole("button", { name: "Add host" }).click();
      await p.getByPlaceholder("nas").fill("backup-pi");
      await p.getByPlaceholder("nas").press("Enter");
      await p.waitForTimeout(2500);
    }],
  ],
  settings: [
    ["19-settings-server", {}, async (p) => go(p, "/settings/server")],
    ["54-settings-server-updates", {}, async (p) => { await go(p, "/settings/server"); await scrollTo(p, p.getByRole("group", { name: /Image updates/ }), 90); }],
  ],
  job: [
    ["52-update-job", {}, async (p) => {
      await go(p, `/hosts/local/containers/${cid("grafana")}`);
      await p.getByRole("button", { name: /^Update/ }).first().click();
      await p.waitForTimeout(800);
      const dlg = p.getByRole("dialog");
      await dlg.getByRole("button", { name: /^Update/ }).last().click().catch(() => {});
      // 59: the same job part-way through its download.
      await p.waitForFunction(() => Number(document.querySelector('[role="progressbar"]')?.getAttribute("aria-valuenow")) >= 12, null, { timeout: 20000 })
        .then(() => p.screenshot({ path: `${out}/59-update-progress.png` }))
        .catch(() => console.log("59-update-progress", "FAILED: the download progress was not seen"));
      await p.getByText(/Updated|done|Done/).first().waitFor({ timeout: 60000 }).catch(() => {});
      await p.waitForTimeout(2000);
    }],
  ],
};

for (const [name, opts, run] of shots[phase]) {
  if (only && !only.has(name.slice(0, 2))) continue;
  const p = await page(opts);
  const problems = [];
  p.on("response", (r) => { if (r.url().includes("/api/") && r.status() >= 400) problems.push(`${r.status()} ${new URL(r.url()).pathname}`); });
  try {
    await run(p);
    await p.screenshot({ path: `${out}/${name}.png` });
    const alerts = await p.locator('[role="alert"]').allInnerTexts().catch(() => []);
    console.log(name, alerts.length ? "ALERTS: " + alerts.join(" | ").slice(0, 200) : "ok", problems.length ? "API: " + [...new Set(problems)].join(", ") : "");
  } catch (e) {
    console.log(name, "FAILED", e.message.split("\n")[0]);
  }
  await p.context().close();
}
await browser.close();
