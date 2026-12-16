// Port bindings of a host's containers, read from the containers list
// (the engine's own port table): the published ones and the ones only other
// containers can reach.
import type { Container } from "../../api/types";

/** One published port: a host port forwarded to a container port. */
export interface Binding {
  container: Pick<Container, "id" | "name" | "state">;
  /** Host addresses it listens on ("0.0.0.0", "::", "127.0.0.1"); the engine lists IPv4 and IPv6 apart. */
  addresses: string[];
  hostPort: number;
  containerPort: number;
  /** "tcp", "udp" or "sctp". */
  proto: string;
  /** Reachable only from the host itself. */
  loopback: boolean;
}

/** A container port that is exposed but not published: other containers can reach it, the host's network cannot. */
export interface InternalPort {
  container: Pick<Container, "id" | "name" | "state">;
  containerPort: number;
  proto: string;
}

const ANY = new Set(["", "0.0.0.0", "::"]);

export function isLoopback(ip: string): boolean {
  return ip === "::1" || ip.startsWith("127.");
}

/** "0.0.0.0" stays, an IPv6 address gets brackets so a port can follow it ("[::]"). */
export function formatAddress(ip: string): string {
  const a = ip || "0.0.0.0";
  return a.includes(":") ? `[${a}]` : a;
}

/** "All interfaces", "Loopback only" or the one address, for the scope column. */
export function scopeOf(b: Binding): string {
  if (b.loopback) return "Loopback only";
  if (b.addresses.every((a) => ANY.has(a))) return "All interfaces";
  return "One address";
}

type Lists = Pick<Container, "id" | "name" | "state" | "ports">[];

/**
 * Every published binding, once per container, host port, container port and
 * protocol (443/tcp and 443/udp stay two rows); the IPv4 and IPv6 entries of
 * one binding are merged into its address list.
 */
export function publishedBindings(list: Lists): Binding[] {
  const out = new Map<string, Binding>();
  for (const c of list) {
    for (const p of c.ports ?? []) {
      if (!p.public) continue;
      const key = `${c.id}|${p.public}|${p.private}|${p.type}`;
      const ip = p.ip ?? "";
      const had = out.get(key);
      if (had) {
        if (!had.addresses.includes(ip)) had.addresses.push(ip);
        had.loopback = had.loopback && isLoopback(ip);
        continue;
      }
      out.set(key, {
        container: { id: c.id, name: c.name, state: c.state },
        addresses: [ip],
        hostPort: p.public,
        containerPort: p.private,
        proto: p.type,
        loopback: isLoopback(ip),
      });
    }
  }
  return [...out.values()].sort(
    (a, b) => a.hostPort - b.hostPort || a.proto.localeCompare(b.proto) || a.container.name.localeCompare(b.container.name),
  );
}

/** Ports a container exposes without publishing them, once each. */
export function internalPorts(list: Lists): InternalPort[] {
  const out: InternalPort[] = [];
  for (const c of list) {
    const ports = c.ports ?? [];
    const published = new Set(ports.filter((p) => p.public).map((p) => `${p.private}/${p.type}`));
    const seen = new Set<string>();
    for (const p of ports) {
      const key = `${p.private}/${p.type}`;
      if (p.public || published.has(key) || seen.has(key)) continue;
      seen.add(key);
      out.push({ container: { id: c.id, name: c.name, state: c.state }, containerPort: p.private, proto: p.type });
    }
  }
  return out.sort((a, b) => a.container.name.localeCompare(b.container.name) || a.containerPort - b.containerPort);
}

/** "0.0.0.0:8080 → 3000/tcp", or "5432/tcp · internal only". */
export function bindingText(b: Binding): string {
  return `${formatAddress(b.addresses[0])}:${b.hostPort} → ${b.containerPort}/${b.proto}`;
}
