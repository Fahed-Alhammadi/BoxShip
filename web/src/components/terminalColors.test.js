// A script, not TypeScript: it reads the files themselves (`?raw` gives an empty style sheet in tests).
import { readFileSync } from "node:fs";
import { expect, it } from "vitest";

const css = readFileSync("src/index.css", "utf8");
const terminal = readFileSync("src/components/Terminal.tsx", "utf8");

// xterm cannot draw a see-through background: it turns black, with dark text on it.
it("gives the console opaque colours in both themes", () => {
  for (const name of ["--term", "--term-mark"]) {
    const values = [...css.matchAll(new RegExp(`^ {2}${name}: (.+);$`, "gm"))].map((m) => m[1]);
    expect(values).toHaveLength(2);
    for (const v of values) expect(v).toMatch(/^#[0-9a-f]{6}$/);
  }
  expect([...terminal.matchAll(/background: v\("(--[a-z-]+)"/g)].map((m) => m[1])).toEqual(["--term"]);
});
