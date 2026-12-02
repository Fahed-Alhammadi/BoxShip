import { describe, expect, it } from "vitest";
import { displayName, emailError, isSelfContainer, nameError, type Host } from "./types";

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

describe("displayName", () => {
  it("is the full name when either name is set, else the username", () => {
    expect(displayName({ username: "dana", firstName: "Dana", lastName: "Reyes" })).toBe("Dana Reyes");
    expect(displayName({ username: "dana", firstName: "Dana", lastName: "" })).toBe("Dana");
    expect(displayName({ username: "dana", firstName: "", lastName: " Reyes " })).toBe("Reyes");
    expect(displayName({ username: "dana", firstName: "  ", lastName: "" })).toBe("dana");
    // A server that does not send the names yet.
    expect(displayName({ username: "dana" })).toBe("dana");
  });
});

describe("profile rules", () => {
  it("limits names to 64 characters and emails to 254", () => {
    expect(nameError("")).toBeNull();
    expect(nameError("x".repeat(64))).toBeNull();
    expect(nameError("x".repeat(65))).toMatch(/at most 64/);
    expect(emailError("")).toBeNull();
    expect(emailError("dana@example.com")).toBeNull();
    expect(emailError("dana")).toMatch(/email address/);
    expect(emailError("da na@example.com")).toMatch(/email address/);
    expect(emailError("d@" + "x".repeat(253))).toMatch(/at most 254/);
  });
});
