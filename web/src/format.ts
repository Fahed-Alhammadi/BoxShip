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

/** A date as local date and time, or "—" for missing/zero dates. */
export function formatDate(iso: string | undefined): string {
  if (!iso || iso.startsWith("0001-")) return "—";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "—" : d.toLocaleString();
}

/** The first 12 hex characters of an ID, without "sha256:". */
export function shortId(id: string): string {
  return id.replace(/^sha256:/, "").slice(0, 12);
}
