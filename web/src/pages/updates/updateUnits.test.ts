import { describe, expect, it } from "vitest";
import { b4Target } from "../../components/updates/updatesFixtures";
import { changeText, checkResultText, workloadsOf } from "./updateUnits";

const grafana = b4Target({
  imageRef: "docker.io/grafana/grafana:12",
  imageId: "sha256:" + "a1".repeat(32),
  containers: [{ id: "1".repeat(64), name: "monitoring-grafana-1", stack: "monitoring", service: "grafana", managed: true, protected: false, state: "running", auto: true }],
});
const prometheus = b4Target({
  imageRef: "docker.io/prom/prometheus:3",
  imageId: "sha256:" + "a2".repeat(32),
  containers: [{ id: "2".repeat(64), name: "monitoring-prometheus-1", stack: "monitoring", service: "prometheus", managed: true, protected: false, state: "running", auto: true }],
});
const shared = b4Target({
  containers: [
    { id: "3".repeat(64), name: "web-a", managed: false, protected: false, state: "running" },
    { id: "4".repeat(64), name: "web-b", managed: false, protected: false, state: "running" },
  ],
});

describe("workloadsOf", () => {
  it("makes one row of a stack with two changed images", () => {
    const w = workloadsOf([grafana, prometheus]);
    expect(w).toHaveLength(1);
    expect(w[0].key).toBe("s:monitoring");
    expect(w[0].services.map((s) => s.service)).toEqual(["grafana", "prometheus"]);
    expect(changeText(w[0])).toBe("2 services changed");
  });

  it("makes two rows of two containers that share one image", () => {
    const w = workloadsOf([shared]);
    expect(w.map((x) => x.key)).toEqual([`c:${"3".repeat(64)}`, `c:${"4".repeat(64)}`]);
    expect(changeText(w[0])).toBe("New image available");
  });
});

describe("checkResultText", () => {
  it("counts an automatic stack once and its services apart", () => {
    expect(checkResultText([grafana, prometheus], "18:05")).toBe(
      "Check finished. 1 workload ready · 1 automatic · 2 services affected. Nothing was updated: review the updates when you are ready. The automatic one updates at the next scheduled check (18:05).",
    );
  });

  it("counts two containers sharing one image as two workloads", () => {
    expect(checkResultText([shared])).toBe(
      "Check finished. 2 workloads ready. Nothing was updated: review the updates when you are ready.",
    );
  });
});
