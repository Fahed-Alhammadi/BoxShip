import { describe, expect, it } from "vitest";
import { hunks, lineDiff } from "./lineDiff";

const show = (a: string, b: string) => lineDiff(a, b).map((l) => ({ same: " ", add: "+", del: "-" })[l.kind] + l.text);

describe("lineDiff", () => {
  it("marks removed and added lines", () => {
    expect(show("a\nb\nc", "a\nx\nc")).toEqual([" a", "-b", "+x", " c"]);
    expect(show("a\nb", "a\nb\nb")).toEqual([" a", " b", "+b"]);
    expect(show("a\nb\nc\nd", "b\nd\ne")).toEqual(["-a", " b", "-c", " d", "+e"]);
    expect(show("same", "same")).toEqual([" same"]);
  });

  it("shows only the changes with some lines around them", () => {
    const a = Array.from({ length: 20 }, (_, i) => `l${i}`);
    const b = a.with(10, "new");
    expect(hunks(lineDiff(a.join("\n"), b.join("\n")), 1).map((l) => l?.text ?? null)).toEqual(["l9", "l10", "new", "l11"]);
    expect(hunks(lineDiff("x", "x"))).toEqual([]);
  });
});
