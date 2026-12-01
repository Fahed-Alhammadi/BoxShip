import { describe, expect, it } from "vitest";
import { accentCss, accentVars, contrast, foregroundOn, isHexColor, lowContrastThemes, mix } from "./accent";

describe("accent maths", () => {
  it("computes WCAG contrast", () => {
    expect(contrast("#ffffff", "#000000")).toBeCloseTo(21, 5);
    expect(contrast("#ffffff", "#ffffff")).toBeCloseTo(1, 5);
    expect(contrast("#015ad0", "#ffffff")).toBeCloseTo(6.22, 1);
  });

  it("mixes toward white", () => {
    expect(mix("#000000", "#ffffff", 0.5)).toBe("#808080");
    expect(mix("#015ad0", "#ffffff", 0)).toBe("#015ad0");
    expect(mix("#015ad0", "#ffffff", 1)).toBe("#ffffff");
  });

  it.each([
    // [accent, light fg, dark accent, dark fg]
    ["#015ad0", "#ffffff", "#679ce3", "#0b1220"],
    ["#0f766e", "#ffffff", "#6fada8", "#0b1220"],
    ["#facc15", "#0b1220", "#fce073", "#0b1220"],
    ["#000000", "#ffffff", "#666666", "#ffffff"],
    ["#FFFFFF", "#0b1220", "#ffffff", "#0b1220"],
  ])("derives the variables for %s", (hex, lightFg, darkAccent, darkFg) => {
    const v = accentVars(hex);
    expect(v.light).toEqual({ accent: hex.toLowerCase(), fg: lightFg });
    expect(v.dark).toEqual({ accent: darkAccent, fg: darkFg });
  });

  it("picks white text only at 4.5:1", () => {
    expect(foregroundOn("#015ad0")).toBe("#ffffff");
    expect(foregroundOn("#3ba1fd")).toBe("#0b1220");
  });

  it.each([
    ["#015ad0", []],
    ["#facc15", ["light"]],
    ["#ffffff", ["light"]],
    ["#000000", ["dark"]],
    ["", []],
    ["red", []],
  ])("warns about low contrast for %s", (hex, themes) => {
    expect(lowContrastThemes(hex)).toEqual(themes);
  });

  it("builds a stylesheet only from a valid colour", () => {
    expect(isHexColor("#a1B2c3")).toBe(true);
    for (const bad of ["", "#fff", "#12345g", "#123456;}body{display:none", "blue", "#1234567"]) {
      expect(isHexColor(bad)).toBe(false);
      expect(accentCss(bad)).toBe("");
    }
    const css = accentCss("#0F766E");
    expect(css).toContain(':root:not([data-theme="dark"]){--accent:#0f766e;--accent-fg:#ffffff}');
    expect(css).toContain(':root[data-theme="dark"]{--accent:#6fada8;--accent-fg:#0b1220}');
  });
});
