import { describe, expect, it } from "vitest";
import { isSelfContainer, type Host } from "./types";

const base: Host = {
  id: "local", name: "local", kind: "local", status: "online", error: "",
  engine: { version: "27.0", os: "linux", arch: "amd64" },
};
const self = "a".repeat(64);
const agent = "b".repeat(64);

describe("isSelfContainer", () => {
  it("matches the self container", () => {
    expect(isSelfContainer({ ...base, selfContainerId: self }, self)).toBe(true);
    expect(isSelfContainer({ ...base, selfContainerId: self }, agent)).toBe(false);
  });

  it("matches every protected container (same engine as another host)", () => {
    const host = { ...base, selfContainerId: self, protectedContainerIds: [self, agent] };
    expect(isSelfContainer(host, agent)).toBe(true);
    expect(isSelfContainer(host, self)).toBe(true);
    expect(isSelfContainer(host, "c".repeat(64))).toBe(false);
  });

  it("is false without a host or ids", () => {
    expect(isSelfContainer(undefined, self)).toBe(false);
    expect(isSelfContainer(base, self)).toBe(false);
    expect(isSelfContainer({ ...base, protectedContainerIds: [] }, "")).toBe(false);
  });
});
