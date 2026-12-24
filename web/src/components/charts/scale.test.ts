import { describe, expect, it } from "vitest";
import { formatNumber, formatPercent, formatRate, formatValue, niceStep, niceTicks, percentOf, timeTicks, placeLabels } from "./scale";

const GiB = 1024 ** 3;
const MiB = 1024 ** 2;

describe("niceStep", () => {
  it.each([
    [0.7, 1],
    [1, 1],
    [1.3, 2],
    [2.2, 2.5],
    [3, 5],
    [7, 10],
    [13, 20],
    [0.03, 0.05],
    [0, 1],
    [NaN, 1],
  ])("%s → %s", (raw, want) => expect(niceStep(raw)).toBe(want));
});

describe("niceTicks", () => {
  it.each<[string, number, Parameters<typeof niceTicks>[1], number[]]>([
    ["percent of 37", 37, "percent", [0, 10, 20, 30, 40]],
    ["numbers 0.9", 0.9, "number", [0, 0.25, 0.5, 0.75, 1]],
    ["empty percent", 0, "percent", [0, 25]],
    ["empty bytes", 0, "bytes", [0, 1]],
    ["3 GiB", 3 * GiB, "bytes", [0, GiB, 2 * GiB, 3 * GiB]],
    ["700 MiB", 700 * MiB, "bytes", [0, 200 * MiB, 400 * MiB, 600 * MiB, 800 * MiB]],
    ["1.1 GiB", 1.1 * GiB, "bytes", [0, 0.5 * GiB, GiB, 1.5 * GiB]],
    ["300 B/s", 300, "rate", [0, 100, 200, 300]],
  ])("%s", (_name, max, unit, want) => expect(niceTicks(max, unit)).toEqual(want));

  it("splits a fixed top in even parts", () => {
    expect(niceTicks(12, "percent", 4, 100)).toEqual([0, 25, 50, 75, 100]);
    expect(niceTicks(1, "bytes", 4, 8 * GiB)).toEqual([0, 2 * GiB, 4 * GiB, 6 * GiB, 8 * GiB]);
  });

  it("always reaches the maximum", () => {
    for (const max of [1, 9, 99, 101, 12345, 5 * GiB + 1]) {
      const t = niceTicks(max, "bytes");
      expect(t[t.length - 1]).toBeGreaterThanOrEqual(max);
      expect(t.length).toBeGreaterThanOrEqual(2);
      expect(t.length).toBeLessThanOrEqual(7);
    }
  });
});

describe("timeTicks", () => {
  it("picks round times at most max per range (UTC)", () => {
    const from = Date.UTC(2026, 11, 1, 10, 7) / 1000;
    expect(timeTicks(from, from + 3600, 6, 0).map((t) => new Date(t * 1000).toISOString().slice(11, 16))).toEqual([
      "10:10", "10:20", "10:30", "10:40", "10:50", "11:00",
    ]);
    expect(timeTicks(from, from + 3600, 4, 0)).toHaveLength(4);
    const day = timeTicks(from, from + 86400, 6, 0);
    expect(day.length).toBeLessThanOrEqual(6);
    expect(day.every((t) => t % 14400 === 0 || t % 21600 === 0)).toBe(true);
  });

  it("follows the local time zone", () => {
    const from = Date.UTC(2026, 11, 1, 10, 0) / 1000;
    // UTC+5:30: whole local hours are at :30 UTC.
    const t = timeTicks(from, from + 4 * 3600, 6, 5.5 * 3600);
    expect(new Date(t[0] * 1000).getUTCMinutes()).toBe(30);
  });

  it("is empty for an empty range", () => expect(timeTicks(10, 10)).toEqual([]));
});

describe("formatters", () => {
  it("formats values by unit and shows a dash for missing ones", () => {
    expect(formatPercent(4.25)).toBe("4.3 %");
    expect(formatPercent(57.4)).toBe("57 %");
    expect(formatPercent(0)).toBe("0 %");
    expect(formatPercent(null)).toBe("—");
    expect(formatRate(1536)).toBe("1.5 KiB/s");
    expect(formatRate(undefined)).toBe("—");
    expect(formatNumber(0.421)).toBe("0.42");
    expect(formatNumber(123.4)).toBe("123");
    expect(formatValue("bytes", 2 * GiB)).toBe("2.0 GiB");
    expect(formatValue("number", NaN)).toBe("—");
  });

  it("computes a clamped percentage", () => {
    expect(percentOf(2, 8)).toBe(25);
    expect(percentOf(9, 8)).toBe(100);
    expect(percentOf(1, 0)).toBeNull();
    expect(percentOf(null, 8)).toBeNull();
  });
});

describe("placeLabels", () => {
  const at = (...p: number[]) => p.map((x) => ({ at: x, text: "02:00 AM" }));
  const W = 8 * 7.2;

  it("keeps labels inside and leaves out one that would touch the one before it", () => {
    const wide = placeLabels(at(0.12, 0.53, 0.95), 286);
    expect(wide).toHaveLength(3);
    expect(wide[2].left).toBeCloseTo(286 - W);
    // The last one is pushed in from the edge, into the one before it.
    expect(placeLabels(at(0.12, 0.45, 0.78, 0.97), 286)).toHaveLength(3);
    for (const p of [at(0.12, 0.53, 0.95), at(0.02, 0.27, 0.52, 0.77, 0.99), at(0.5, 0.6)]) {
      const out = placeLabels(p, 286);
      out.slice(1).forEach((l, i) => expect(l.left - out[i].left).toBeGreaterThanOrEqual(W + 8));
    }
  });
});
