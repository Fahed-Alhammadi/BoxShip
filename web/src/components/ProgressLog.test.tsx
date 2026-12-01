import { describe, expect, it } from "vitest";
import { act, render, renderHook, screen } from "@testing-library/react";
import { ProgressLog, emptyProgress, reduceProgress, useProgress, type ProgressState } from "./ProgressLog";
import type { ProgressLine } from "../api/types";

function fold(lines: ProgressLine[]): ProgressState {
  return lines.reduce(reduceProgress, emptyProgress);
}

describe("reduceProgress", () => {
  it("groups by layer id and keeps the latest status", () => {
    const s = fold([
      { status: "Pulling from library/busybox", id: "latest" },
      { id: "a1", status: "Pulling fs layer" },
      { id: "b2", status: "Waiting" },
      { id: "a1", status: "Downloading", current: 50, total: 100 },
      { status: "Digest: sha256:x" },
      { stream: "Step 1/2 : FROM busybox\n" },
    ]);
    expect(s.layers.map((l) => [l.id, l.status])).toEqual([
      ["latest", "Pulling from library/busybox"],
      ["a1", "Downloading"],
      ["b2", "Waiting"],
    ]);
    expect(s.log).toBe("Digest: sha256:x\nStep 1/2 : FROM busybox\n");
  });

  it("records error and done", () => {
    expect(fold([{ error: "boom" }]).error).toBe("boom");
    expect(fold([{ done: true, imageId: "sha256:x" }]).done?.imageId).toBe("sha256:x");
  });
});

describe("ProgressLog", () => {
  it("renders one bar per layer with progress", () => {
    const state = fold([
      { id: "a1", status: "Downloading", current: 512, total: 1024 },
      { id: "b2", status: "Pull complete" },
    ]);
    render(<ProgressLog state={state} />);
    const bars = screen.getAllByRole("progressbar");
    expect(bars).toHaveLength(1);
    expect(bars[0]).toHaveAttribute("aria-valuenow", "50");
    expect(screen.getByText("Pull complete")).toBeInTheDocument();
    expect(screen.getByText("512 B / 1.0 KiB")).toBeInTheDocument();
  });

  it("shows output, error and the result", () => {
    const state = fold([{ stream: "built\n" }, { done: true, tags: ["app:1"] }]);
    render(<ProgressLog state={state} doneText="Image built." />);
    expect(screen.getByLabelText("Output")).toHaveTextContent("built");
    expect(screen.getByRole("status")).toHaveTextContent("Image built. Tagged app:1.");
  });

  it("useProgress pushes and resets", () => {
    const { result } = renderHook(() => useProgress());
    act(() => result.current[1]({ id: "x", status: "Waiting" }));
    expect(result.current[0].layers).toHaveLength(1);
    act(() => result.current[2]());
    expect(result.current[0]).toEqual(emptyProgress);
  });
});
