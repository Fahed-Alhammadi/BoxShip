import { describe, expect, it } from "vitest";
import { areaPath, linePath, maxOf, nearestIndex, runs, xOf, yOf, type Frame } from "./path";

const f: Frame = { from: 0, to: 100, top: 10, width: 100, height: 20 };

describe("chart path maths", () => {
  it("maps time and value into the frame, clamping values", () => {
    expect(xOf(50, f)).toBe(50);
    expect(yOf(5, f)).toBe(10);
    expect(yOf(20, f)).toBe(0);
    expect(yOf(-3, f)).toBe(20);
    expect(xOf(5, { ...f, to: 0 })).toBe(0);
  });

  it("draws one line through consecutive points", () => {
    expect(linePath([0, 10, 20], [0, 5, 10], 10, f)).toBe("M0,20 L10,10 L20,0");
  });

  it("breaks the line at nulls and at missing buckets", () => {
    expect(runs([0, 10, 20, 30], [1, null, 2, 3], 10)).toEqual([[[0, 1]], [[20, 2], [30, 3]]]);
    // 10 → 40 is three steps: a missing bucket, so two runs.
    expect(linePath([0, 10, 40, 50], [0, 0, 0, 0], 10, f)).toBe("M0,20 L10,20 M40,20 L50,20");
  });

  it("draws a single point as a dot and nothing for all-null series", () => {
    expect(linePath([30], [5], 10, f)).toBe("M30,10 L30,10");
    expect(linePath([0, 10], [null, null], 10, f)).toBe("");
    expect(linePath([], [], 10, f)).toBe("");
  });

  it("closes each run's area to the baseline and skips lone points", () => {
    expect(areaPath([0, 10, 40], [10, 10, 5], 10, f)).toBe("M0,20 L0,0 L10,0 L10,20 Z");
  });

  it("finds the nearest point", () => {
    const t = [0, 10, 20, 30];
    expect(nearestIndex(t, -5)).toBe(0);
    expect(nearestIndex(t, 14)).toBe(1);
    expect(nearestIndex(t, 16)).toBe(2);
    expect(nearestIndex(t, 99)).toBe(3);
    expect(nearestIndex([], 1)).toBe(-1);
    expect(nearestIndex([7], 1)).toBe(0);
  });

  it("finds the largest finite value", () => {
    expect(maxOf([[1, null, 3], [2, NaN]])).toBe(3);
    expect(maxOf([[null]])).toBe(0);
  });
});
