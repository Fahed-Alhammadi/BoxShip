// Change something from outside BoxShip, as the docker command line on the
// host would: straight to the fake engine's socket.
//   node tools/outside.mjs [--host atlas|media-nas] <command> …
//     ps                      the host's containers
//     stop|start|restart|kill|pause|unpause <name>
//     rename <name> <new name>
//     rm <name>               like docker rm -f
//     run <name> [image]      create and start (default nginx:1.27-alpine); pulls a missing image
//     pull <image>            rmi <image>
//     network|volume create|rm <name>
// Without --host the container is looked for on both hosts; new things go to atlas.
import { request } from "node:http";
import { join } from "node:path";

const WORK = process.env.WORK ?? join((process.env.TMPDIR ?? "/tmp").replace(/\/$/, ""), "boxship-screenshots");
const SOCKETS = { atlas: "l.sock", "media-nas": "n.sock" };

/** One engine API request; returns the parsed answer or throws the engine's message. */
export function engine(host, method, path, body) {
  const socketPath = join(WORK, "run", SOCKETS[host]);
  return new Promise((resolve, reject) => {
    const req = request({ socketPath, method, path, headers: body ? { "Content-Type": "application/json" } : {} }, (res) => {
      let text = "";
      res.setEncoding("utf8");
      res.on("data", (d) => (text += d));
      res.on("end", () => {
        let data = null;
        try { data = JSON.parse(text); } catch { /* empty or a stream of lines */ }
        if (res.statusCode >= 400) reject(new Error(data?.message ?? `${res.statusCode} ${text}`));
        else resolve(data);
      });
    });
    req.on("error", (e) => reject(new Error(`no engine at ${socketPath} (${e.code ?? e.message}): is the rig up, and WORK the same?`)));
    req.end(body ? JSON.stringify(body) : undefined);
  });
}

async function main(args) {
  let only;
  if (args[0] === "--host") {
    only = args[1];
    if (!SOCKETS[only]) throw new Error(`unknown host ${only}: atlas or media-nas`);
    args = args.slice(2);
  }
  const [cmd, name, extra] = args;
  const target = only ?? "atlas";
  const enc = encodeURIComponent;
  const need = (v, what) => { if (!v) throw new Error(`${cmd}: ${what} is missing`); return v; };
  // The host that has the container.
  const find = async () => {
    need(name, "the container's name");
    for (const h of only ? [only] : Object.keys(SOCKETS)) {
      const c = (await engine(h, "GET", "/containers/json?all=1")).find((x) => x.Names.includes("/" + name));
      if (c) return { host: h, id: c.Id };
    }
    throw new Error(`no container ${name} on ${only ?? "either host"}`);
  };
  const pull = async (ref) => {
    const colon = ref.lastIndexOf(":") > ref.lastIndexOf("/") ? ref.lastIndexOf(":") : -1;
    const [repo, tag] = colon < 0 ? [ref, "latest"] : [ref.slice(0, colon), ref.slice(colon + 1)];
    await engine(target, "POST", `/images/create?fromImage=${enc(repo)}&tag=${enc(tag)}`);
  };
  switch (cmd) {
    case "ps":
      for (const c of await engine(target, "GET", "/containers/json?all=1")) console.log(c.Id.slice(0, 12), c.Names[0].slice(1).padEnd(22), c.Status.padEnd(28), c.Image);
      return;
    case "stop": case "start": case "restart": case "kill": case "pause": case "unpause": {
      const c = await find();
      await engine(c.host, "POST", `/containers/${c.id}/${cmd}`);
      return console.log(`${cmd} ${name} on ${c.host}: done`);
    }
    case "rename": {
      const c = await find();
      await engine(c.host, "POST", `/containers/${c.id}/rename?name=${enc(need(extra, "the new name"))}`);
      return console.log(`${name} on ${c.host} is now ${extra}`);
    }
    case "rm": {
      const c = await find();
      await engine(c.host, "DELETE", `/containers/${c.id}?force=1`);
      return console.log(`rm ${name} on ${c.host}: done`);
    }
    case "run": {
      const image = extra ?? "nginx:1.27-alpine";
      need(name, "the container's name");
      const has = await engine(target, "GET", `/images/${image}/json`).catch((e) => { if (/No such image/.test(e.message)) return null; throw e; });
      if (!has) await pull(image);
      const c = await engine(target, "POST", `/containers/create?name=${enc(name)}`, { Image: image, HostConfig: {} });
      await engine(target, "POST", `/containers/${c.Id}/start`);
      return console.log(`run ${name} (${image}) on ${target}: done`);
    }
    case "pull":
      await pull(need(name, "the image"));
      return console.log(`pull ${name} on ${target}: done`);
    case "rmi":
      await engine(target, "DELETE", `/images/${need(name, "the image")}`);
      return console.log(`rmi ${name} on ${target}: done`);
    case "network": case "volume": {
      need(extra, `the ${cmd}'s name`);
      if (name === "create") await engine(target, "POST", `/${cmd}s/create`, { Name: extra });
      else if (name === "rm") await engine(target, "DELETE", `/${cmd}s/${enc(extra)}`);
      else throw new Error(`${cmd}: create or rm`);
      return console.log(`${cmd} ${name} ${extra} on ${target}: done`);
    }
    default:
      throw new Error("commands: ps, stop, start, restart, kill, pause, unpause, rename, rm, run, pull, rmi, network, volume (see the top of this file)");
  }
}

if (import.meta.main ?? process.argv[1]?.endsWith("outside.mjs")) {
  main(process.argv.slice(2)).catch((e) => { console.error(e.message); process.exit(1); });
}
