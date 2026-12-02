import { describe, expect, it } from "vitest";
import { concerns } from "./NeedsAttention";

const c = (name: string, state: string, status: string) => ({ id: name, name, state, status });

describe("concerns", () => {
  it("lists what is broken, worst first, and leaves out what was stopped on purpose", () => {
    const got = concerns([
      c("web", "running", "Up 2 days (healthy)"),
      c("job", "exited", "Exited (0) 3 hours ago"),
      c("stopped-by-hand", "exited", "Exited (137) 1 hour ago"),
      c("crashed", "exited", "Exited (1) 5 minutes ago"),
      c("loop", "restarting", "Restarting (1) 3 seconds ago"),
      c("db", "running", "Up 2 days (unhealthy)"),
    ]);
    expect(got.map((g) => [g.name, g.what])).toEqual([
      ["db", "Unhealthy"],
      ["loop", "Restarting"],
      ["crashed", "Stopped with an error"],
    ]);
  });
});
