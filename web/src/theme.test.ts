import { act, renderHook } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { useThemeChoice } from "./theme";

afterEach(() => {
  localStorage.clear();
  document.head.innerHTML = "";
});

it("gives the browser's bar the colour of the theme picked in the app, whatever the device uses", () => {
  document.head.innerHTML = `
    <style>:root { --surface: white; } [data-theme="dark"] { --surface: navy; }</style>
    <meta name="theme-color" content="x" media="(prefers-color-scheme: light)">
    <meta name="theme-color" content="y" media="(prefers-color-scheme: dark)">`;
  const colors = () => [...document.querySelectorAll('meta[name="theme-color"]')].map((m) => m.getAttribute("content"));
  const { result } = renderHook(() => useThemeChoice());
  act(() => result.current[1]("dark"));
  expect(colors()).toEqual(["navy", "navy"]);
  act(() => result.current[1]("light"));
  expect(colors()).toEqual(["white", "white"]);
});
