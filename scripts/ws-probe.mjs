#!/usr/bin/env node
// WebSocket probe for the smoke tests: drives BoxShip's console,
// stats, events and live metrics sockets the way the browser does (session cookie and a
// matching Origin), with Node's built-in WebSocket (Node 22 or later).
//
// Usage: node scripts/ws-probe.mjs MODE URL [options]
//   exec    --send TEXT --expect TEXT   auth frame with the CSRF token, send TEXT as
//                                       stdin, wait until the output contains EXPECT,
//                                       then close the socket without ending the shell
//   noauth                              send nothing; the server must close the socket
//                                       with 1008 (policy violation)
//   stats                               wait for one stats sample
//   events  --type T --action A --name N [--ready FILE]
//                                       wait for an event; writes FILE once connected
//   live    [--frames N] [--source S]   wait for N host metrics samples (default 2), each
//                                       from source S when given; the last one must have
//                                       CPU, memory and (source "host") network rates
// Options: --timeout SECONDS (default 30)
// Environment: BOXSHIP_COOKIE (the boxship_session cookie value), BOXSHIP_CSRF (exec only).
// Exit status 0 on success; otherwise a message on stderr and status 1.
import { writeFileSync } from "node:fs";

const [mode, url, ...rest] = process.argv.slice(2);
const opts = {};
for (let i = 0; i < rest.length; i += 2) {
  if (!rest[i].startsWith("--") || rest[i + 1] === undefined) die(`bad option ${rest[i]}`);
  opts[rest[i].slice(2)] = rest[i + 1];
}
if (!["exec", "noauth", "stats", "events", "live"].includes(mode) || !url) {
  die("usage: ws-probe.mjs exec|noauth|stats|events|live URL [--option value]…");
}
const cookie = process.env.BOXSHIP_COOKIE;
if (!cookie) die("BOXSHIP_COOKIE is not set");

function die(msg) {
  console.error(`ws-probe: ${msg}`);
  process.exit(1);
}

const timeoutSec = Number(opts.timeout ?? 30);
const timer = setTimeout(() => die(`${mode}: timed out after ${timeoutSec}s${extra()}`), timeoutSec * 1000);
let output = ""; // exec: everything the console printed
let frames = 0; // live: samples received

function extra() {
  return output ? `; console output so far: ${JSON.stringify(output.slice(-500))}` : "";
}

function done(msg) {
  clearTimeout(timer);
  if (msg) console.log(msg);
  ws.onclose = null;
  ws.close(1000);
  // Give the close frame a moment to leave, then exit.
  setTimeout(() => process.exit(0), 300);
}

const origin = url.replace(/^ws(s?):\/\//, "http$1://").replace(/^(https?:\/\/[^/]+).*$/, "$1");
const ws = new WebSocket(url, { headers: { Cookie: `boxship_session=${cookie}`, Origin: origin } });
ws.binaryType = "arraybuffer";
const decoder = new TextDecoder();

ws.onerror = () => {
  // The browser API hides the HTTP status of a refused handshake; onclose follows.
};

ws.onclose = (e) => {
  if (mode === "noauth" && e.code === 1008) {
    clearTimeout(timer);
    console.log(`closed with 1008 (${e.reason || "no reason"})`);
    process.exit(0);
  }
  die(`${mode}: socket closed (code ${e.code}${e.reason ? `, ${e.reason}` : ""})${extra()}`);
};

ws.onopen = () => {
  if (mode === "exec") {
    if (!process.env.BOXSHIP_CSRF) die("BOXSHIP_CSRF is not set");
    if (opts.send === undefined || opts.expect === undefined) die("exec needs --send and --expect");
    ws.send(JSON.stringify({ type: "auth", csrf: process.env.BOXSHIP_CSRF }));
    ws.send(JSON.stringify({ type: "resize", cols: 120, rows: 30 }));
    // Binary frames are stdin.
    ws.send(new TextEncoder().encode(opts.send));
  }
  if (mode === "events" && opts.ready) writeFileSync(opts.ready, "ready\n");
};

ws.onmessage = (e) => {
  if (typeof e.data !== "string") {
    // Binary: console output.
    output += decoder.decode(new Uint8Array(e.data), { stream: true });
    if (mode === "exec" && output.includes(opts.expect)) done(`console printed ${JSON.stringify(opts.expect)}`);
    return;
  }
  let m;
  try {
    m = JSON.parse(e.data);
  } catch {
    die(`${mode}: not JSON: ${e.data.slice(0, 200)}`);
  }
  if (m.type === "error" && typeof m.message === "string") die(`${mode}: server error: ${m.message}${extra()}`);
  switch (mode) {
    case "exec":
      if (m.type === "exit") die(`exec: the process exited (code ${m.code}) before printing the expected text${extra()}`);
      break;
    case "noauth":
      die(`noauth: unexpected frame ${e.data.slice(0, 200)}`);
      break;
    case "stats":
      if (m.type === "end") die("stats: the stream ended (container stopped?)");
      if (typeof m.memUsage === "number" && m.memLimit > 0 && typeof m.cpuPercent === "number") {
        done(`stats sample: memUsage=${m.memUsage} memLimit=${m.memLimit} pids=${m.pids}`);
      }
      break;
    case "live": {
      if (m.type !== "sample") die(`live: unexpected frame ${e.data.slice(0, 200)}`);
      if (opts.source !== undefined && m.source !== opts.source) {
        die(`live: source ${JSON.stringify(m.source)}, want ${JSON.stringify(opts.source)} (notes: ${JSON.stringify(m.notes ?? [])})`);
      }
      frames++;
      if (frames < Number(opts.frames ?? 2)) break;
      const num = (v) => typeof v === "number" && Number.isFinite(v);
      const net = m.source !== "host" || (num(m.netRx) && num(m.netTx));
      if (!num(m.cpu) || !num(m.memUsed) || !(m.memTotal > 0) || !net) {
        die(`live: sample ${frames} has no rates: ${e.data.slice(0, 300)}`);
      }
      done(`live: ${frames} samples, source ${m.source}, cpu=${m.cpu.toFixed(1)}% netRx=${m.netRx ?? "n/a"} B/s`);
      break;
    }
    case "events": {
      const name = m.actorName || m.attributes?.name || "";
      if (m.type === opts.type && m.action === opts.action && name === opts.name) {
        done(`event: ${m.type} ${m.action} ${name}`);
      }
      break;
    }
  }
};
