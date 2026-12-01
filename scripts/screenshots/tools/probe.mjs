// GET every read endpoint for each host and print failures.
import { login } from "./api.mjs";
const c = await login();
const fails = [];
async function g(p) { const r = await c.get(p, { raw: true }); const t = await r.text(); if (!r.ok) fails.push(`${r.status} ${p} ${t.slice(0, 200)}`); try { return JSON.parse(t); } catch { return t; } }
const hosts = await g("/hosts");
console.log("hosts:", JSON.stringify(hosts).slice(0, 600));
for (const h of (hosts.hosts ?? hosts)) {
  if (h.status !== "online") continue;
  const id = h.id;
  for (const p of ["overview", "containers?all=1", "images", "networks", "volumes", "disk-usage", "gpus", "metrics", "metrics/containers", "stacks", "updates", "updates/jobs"]) await g(`/hosts/${id}/${p}`);
  const cs = await g(`/hosts/${id}/containers?all=1`);
  const list = cs.containers ?? cs;
  console.log(id, "containers", list.length);
  for (const x of list.slice(0, 40)) { await g(`/hosts/${id}/containers/${x.id}`); if (x.state === "running") await g(`/hosts/${id}/containers/${x.id}/top`); await g(`/hosts/${id}/containers/${x.id}/spec`); }
  const im = await g(`/hosts/${id}/images`); for (const x of (im.images ?? im).slice(0, 30)) { await g(`/hosts/${id}/images/${encodeURIComponent(x.id)}`); await g(`/hosts/${id}/images/${encodeURIComponent(x.id)}/history`); }
  const nw = await g(`/hosts/${id}/networks`); for (const x of (nw.networks ?? nw)) await g(`/hosts/${id}/networks/${x.id}`);
  const vl = await g(`/hosts/${id}/volumes`); for (const x of (vl.volumes ?? vl)) await g(`/hosts/${id}/volumes/${encodeURIComponent(x.name)}`);
}
for (const p of ["/updates/summary", "/metrics/summary", "/registries", "/templates", "/users", "/teams", "/settings/server", "/system/update"]) await g(p);
console.log(fails.length ? fails.join("\n") : "no failures");
