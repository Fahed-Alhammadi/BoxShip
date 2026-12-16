import type { Host } from "../../api/types";

/**
 * The address published ports of a host are opened at: the one set in Host
 * settings, or for the host BoxShip itself runs on, the name this page was
 * opened with (the same machine). "" when there is none.
 */
export function hostLinkAddress(host: Pick<Host, "kind" | "address"> | undefined): string {
  if (!host) return "";
  if (host.address) return host.address;
  return host.kind === "local" ? window.location.hostname : "";
}

const HTTPS_PORTS = new Set([443, 8443, 9443]);

/**
 * The web address of a published TCP port, or null when a link makes no
 * sense: no address, not TCP, or bound to the host's loopback only.
 */
export function portUrl(address: string, publicPort: number, bindIp = "", type = "tcp"): string | null {
  if (!address || !publicPort || type !== "tcp") return null;
  if (bindIp === "::1" || bindIp.startsWith("127.")) return null;
  const scheme = HTTPS_PORTS.has(publicPort) ? "https" : "http";
  // window.location.hostname gives an IPv6 literal with its brackets ("[2001:db8::1]"); take them off first.
  const bare = address.startsWith("[") && address.endsWith("]") ? address.slice(1, -1) : address;
  if (!bare) return null;
  const host = bare.includes(":") ? `[${bare}]` : bare;
  const standard = (scheme === "http" && publicPort === 80) || (scheme === "https" && publicPort === 443);
  return `${scheme}://${host}${standard ? "" : `:${publicPort}`}/`;
}
