import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useNavigate } from "react-router";
import { afterEach, expect, it, vi } from "vitest";
import { renderWithProviders } from "../test-utils";
import { KEEP_SCROLL, useScrollReset } from "./useScrollReset";

afterEach(() => vi.unstubAllGlobals());

function Demo() {
  useScrollReset();
  const go = useNavigate();
  return (
    <>
      <button onClick={() => go("/b")}>page</button>
      <button onClick={() => go("?tab=logs")}>tab</button>
      <button onClick={() => go("/c", { replace: true, state: KEEP_SCROLL })}>same thing</button>
      <button onClick={() => go(-1)}>back</button>
    </>
  );
}

it("starts another page at its top, but not another tab, a replaced container or a way back", async () => {
  const scrollTo = vi.fn();
  vi.stubGlobal("scrollTo", scrollTo);
  vi.stubGlobal("scrollY", 1330);
  renderWithProviders(<Demo />, "/a");
  const user = userEvent.setup();
  await user.click(screen.getByText("tab"));
  expect(scrollTo).not.toHaveBeenCalled();
  await user.click(screen.getByText("page"));
  expect(scrollTo).toHaveBeenCalledExactlyOnceWith(0, 0);
  await user.click(screen.getByText("same thing"));
  await user.click(screen.getByText("back"));
  expect(scrollTo).toHaveBeenCalledTimes(1);
});
