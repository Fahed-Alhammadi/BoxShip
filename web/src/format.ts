const UNITS = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];

/** Bytes in binary units: 0 B, 512 B, 1.5 KiB, 12 MiB, 1.2 GiB. */
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n < 0) return "—";
  let i = 0;
  let v = n;
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  const digits = i === 0 || v >= 10 ? 0 : 1;
  return `${v.toFixed(digits)} ${UNITS[i]}`;
}

function parse(iso: string | undefined): Date | null {
  if (!iso || iso.startsWith("0001-")) return null;
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? null : d;
}

/** A date as the local day and time without seconds ("Dec 3, 2026, 3:38 PM"), or "—" for missing/zero dates. */
export function formatDate(iso: string | undefined): string {
  return parse(iso)?.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) ?? "—";
}

/** The local day alone ("Dec 3, 2026"), or "—". */
export function formatDay(iso: string | undefined): string {
  return parse(iso)?.toLocaleDateString(undefined, { dateStyle: "medium" }) ?? "—";
}

/** The date to the second, for tooltips and logs, or "" when there is none. */
export function formatExact(iso: string | undefined): string {
  return parse(iso)?.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "medium" }) ?? "";
}

/** An engine word shown as a label: "running" → "Running". */
export function sentenceCase(s: string): string {
  return s ? s.charAt(0).toUpperCase() + s.slice(1) : s;
}

/** The first 12 hex characters of an ID, without "sha256:". */
export function shortId(id: string): string {
  return id.replace(/^sha256:/, "").slice(0, 12);
}

/** The local time of day without seconds ("3:38 PM"). */
export function formatClock(ms: number): string {
  return new Date(ms).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
}

/** A volume's name in a list: whole, but an anonymous volume's 64 hex digits are cut like an ID. */
export function shortName(name: string): string {
  return /^(sha256:)?[0-9a-f]{64}$/.test(name) ? shortId(name) : name;
}
