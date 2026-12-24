import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MARK_MS, useChangedRows, useHeldOrder } from "./liveRows";

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

type Row = { id: string; state: string };
const sign = (r: Row) => r.state;

describe("useChangedRows", () => {
  it("marks new and changed rows for a moment, and nothing on the first answer", () => {
    const a = { id: "a", state: "running" };
    const b = { id: "b", state: "running" };
    const { result, rerender } = renderHook(({ rows }: { rows: Row[] | undefined }) => useChangedRows(rows, sign), {
      initialProps: { rows: undefined as Row[] | undefined },
    });
    rerender({ rows: [a, b] });
    expect(result.current.size).toBe(0);
    rerender({ rows: [a, { ...b, state: "exited" }, { id: "c", state: "running" }] });
    expect([...result.current]).toEqual(["b", "c"]);
    act(() => void vi.advanceTimersByTime(MARK_MS));
    expect(result.current.size).toBe(0);
  });
});

describe("useHeldOrder", () => {
  const all = () => true;
  const held = (first: string[]) =>
    renderHook((p: { ids: string[]; hold: boolean; view?: string; exists?: (id: string) => boolean }) => useHeldOrder(p.ids, p.exists ?? all, p.hold, p.view ?? "v"), {
      initialProps: { ids: first, hold: false } as { ids: string[]; hold: boolean; view?: string; exists?: (id: string) => boolean },
    });

  it("keeps rows in place while held and applies the new order afterwards", () => {
    const { result, rerender } = held(["a", "b", "c"]);
    rerender({ ids: ["c", "a", "n"], hold: true });
    expect(result.current).toEqual(["a", "b", "c", "n"]);
    rerender({ ids: ["c", "a", "n"], hold: false });
    expect(result.current).toEqual(["c", "a", "n"]);
  });

  it("drops rows that are gone, and follows the user's own filter at once", () => {
    const { result, rerender } = held(["a", "b", "c"]);
    rerender({ ids: ["c", "a"], hold: true, exists: (id) => id !== "b" });
    expect(result.current).toEqual(["a", "c"]);
    rerender({ ids: ["c"], hold: true, view: "other" });
    expect(result.current).toEqual(["c"]);
  });
});
