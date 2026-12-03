import { describe, expect, it } from "vitest";
import { formatBytes, formatDate, formatDay, formatExact, sentenceCase, shortId } from "./format";

describe("format", () => {
  it("formats bytes in binary units", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1536)).toBe("1.5 KiB");
    expect(formatBytes(12 * 1024 * 1024)).toBe("12 MiB");
    expect(formatBytes(8 * 1024 ** 3)).toBe("8.0 GiB");
    expect(formatBytes(-1)).toBe("—");
  });

  it("shortens IDs and hides zero dates", () => {
    expect(shortId("sha256:0123456789abcdef")).toBe("0123456789ab");
    expect(formatDate("0001-01-01T00:00:00Z")).toBe("—");
    expect(formatDate(undefined)).toBe("—");
  });

  it("shows dates without seconds, and to the second only when asked", () => {
    const iso = "2026-12-03T15:38:26Z";
    const d = new Date(iso);
    expect(formatDate(iso)).toBe(d.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }));
    expect(formatDate(iso)).not.toMatch(/:26/);
    expect(formatDay(iso)).toBe(d.toLocaleDateString(undefined, { dateStyle: "medium" }));
    expect(formatExact(iso)).toMatch(/:26/);
    expect(formatDay("not a date")).toBe("—");
    expect(formatExact(undefined)).toBe("");
  });

  it("writes engine words as labels", () => {
    expect(sentenceCase("running")).toBe("Running");
    expect(sentenceCase("")).toBe("");
  });
});
