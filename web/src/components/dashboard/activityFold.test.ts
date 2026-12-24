import { expect, it } from "vitest";
import type { EngineEvent } from "../../api/events";
import { foldEvents } from "./activityFold";

const T = Date.parse("2026-12-24T02:40:00Z");
/** Events as the page keeps them: newest first. `[second, type, action, name, attributes]`. */
function list(...rows: [number, string, string, string, Record<string, string>?][]) {
  return rows
    .map(([s, type, action, name, attributes], i): EngineEvent & { seq: number } => ({
      seq: i + 1,
      time: new Date(T + s * 1000).toISOString(),
      type,
      action,
      actorId: type === "container" ? `id-${name}` : name,
      actorName: type === "volume" ? "" : name,
      attributes: attributes ?? null,
    }))
    .reverse();
}
const said = (...rows: Parameters<typeof list>) => foldEvents(list(...rows), 12).map((l) => `${l.name} ${l.text}`);

it("makes one line of a restart, without the networks and volumes it leaves and takes", () => {
  const web = { container: "id-web" };
  const rows: Parameters<typeof list> = [
    [0, "container", "kill", "web", { signal: "15" }],
    [1, "volume", "unmount", "data", web],
    [1, "network", "disconnect", "front", web],
    [1, "network", "disconnect", "back", web],
    [1, "container", "die", "web", { exitCode: "143" }],
    [1, "container", "stop", "web"],
    [2, "network", "connect", "front", web],
    [2, "volume", "mount", "data", web],
    [2, "container", "start", "web"],
    [2, "container", "restart", "web"],
  ];
  expect(said(...rows)).toEqual(["web restarted"]);
  expect(foldEvents(list(...rows), 12)[0].time).toBe(new Date(T + 2000).toISOString());
});

it("says how a container ended", () => {
  expect(said([0, "container", "kill", "a", { signal: "15" }], [9, "container", "die", "a", { exitCode: "0" }], [9, "container", "stop", "a"])).toEqual(["a stopped"]);
  expect(said([0, "container", "die", "a", { exitCode: "1" }])).toEqual(["a ended with an error (1)"]);
  expect(said([0, "container", "die", "a", { exitCode: "0" }])).toEqual(["a ended"]);
  expect(said([0, "container", "kill", "a", { signal: "9" }], [0, "container", "die", "a", { exitCode: "137" }])).toEqual(["a killed"]);
  expect(said([0, "container", "oom", "a"], [0, "container", "die", "a", { exitCode: "137" }], [1, "container", "start", "a"])).toEqual([
    "a ran out of memory, started again after it ended (137)",
  ]);
  expect(said([0, "container", "die", "a", { exitCode: "0" }], [0, "container", "destroy", "a"])).toEqual(["a removed"]);
  expect(said([0, "container", "kill", "a", { signal: "1" }])).toEqual(["a got signal 1"]);
});

it("keeps what is far apart, or of another container, apart", () => {
  expect(said([0, "container", "stop", "a"], [1, "container", "start", "b"], [60, "container", "start", "a"])).toEqual(["a started", "b started", "a stopped"]);
});

it("keeps an attachment that no start or stop explains, and names volumes in full", () => {
  expect(said([0, "network", "connect", "front", { container: "id-web" }], [1, "volume", "create", "monitoring_grafana"], [2, "volume", "destroy", "f".repeat(64)])).toEqual([
    `${"f".repeat(12)} removed`,
    "monitoring_grafana created",
    "front container connected",
  ]);
});

it("keeps the line's id while more events join it, and shows at most the asked number", () => {
  const first = foldEvents(list([0, "container", "kill", "a", { signal: "15" }]), 12);
  const later = foldEvents(list([0, "container", "kill", "a", { signal: "15" }], [3, "container", "die", "a"], [3, "container", "stop", "a"]), 12);
  expect([first[0].text, later[0].text]).toEqual(["asked to stop", "stopped"]);
  expect(later[0].id).toBe(first[0].id);
  expect(foldEvents(list([0, "image", "pull", "x"], [1, "image", "pull", "y"], [2, "image", "tag", "z"]), 2).map((l) => l.name)).toEqual(["z", "y"]);
});
