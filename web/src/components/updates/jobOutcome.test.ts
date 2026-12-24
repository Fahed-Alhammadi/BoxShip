import { describe, expect, it } from "vitest";
import { b4Job } from "./updatesFixtures";
import { itemChanges, jobVerdict, outcomeText } from "./jobOutcome";

const items = (...st: ("done" | "failed" | "rolled-back" | "skipped" | "pending")[]) =>
  st.map((status, i) => ({ kind: "container" as const, target: `c${i}`, status }));

describe("job outcome", () => {
  it("reports a failure even when the last item was restored", () => {
    const job = b4Job({ kind: "host-all", status: "rolled-back", items: items("failed", "rolled-back") });
    expect(jobVerdict(job)).toBe("failed");
    expect(outcomeText(job)).toBe("1 failed · 1 restored");
  });

  it("reports a failure when the restore came first", () => {
    const job = b4Job({ kind: "host-all", status: "failed", items: items("rolled-back", "failed") });
    expect(jobVerdict(job)).toBe("failed");
    expect(outcomeText(job)).toBe("1 failed · 1 restored");
  });

  it("counts a partial success", () => {
    const job = b4Job({ kind: "host-all", status: "failed", items: items("done", "rolled-back", "skipped") });
    expect(jobVerdict(job)).toBe("restored");
    expect(outcomeText(job)).toBe("1 updated · 1 restored · 1 skipped");
  });

  it("treats a single job as one item", () => {
    expect(outcomeText(b4Job({ status: "done" }))).toBe("1 updated");
    expect(outcomeText(b4Job({ kind: "rollback-container", status: "done" }))).toBe("Rolled back");
    expect(jobVerdict(b4Job({ status: "rolled-back" }))).toBe("restored");
    expect(jobVerdict(b4Job({ status: "running" }))).toBe("running");
  });

  it("counts open items of an interrupted job as interrupted", () => {
    const job = b4Job({ kind: "host-all", status: "interrupted", items: items("done", "pending") });
    expect(outcomeText(job)).toBe("1 updated · 1 interrupted");
    expect(jobVerdict(job)).toBe("interrupted");
  });

  it("reads before and after images, and nothing from older jobs", () => {
    expect(itemChanges({ kind: "container", target: "web", status: "done", previousImage: "sha256:" + "1".repeat(64), newImage: "sha256:" + "2".repeat(64) })).toEqual([
      { from: "111111111111", to: "222222222222" },
    ]);
    expect(
      itemChanges({ kind: "stack", target: "m", status: "done", services: [{ service: "grafana", previousImage: "sha256:aaa", newImage: "sha256:bbb" }] }),
    ).toEqual([{ service: "grafana", from: "aaa", to: "bbb" }]);
    expect(itemChanges({ kind: "container", target: "web", status: "done" })).toEqual([]);
  });
});
