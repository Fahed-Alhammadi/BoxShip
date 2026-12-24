import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { BrowserRouter, Link, Route, Routes, useNavigate } from "react-router";
import main from "../main.tsx?raw";
import { useUnsavedGuard } from "./useUnsavedGuard";

function Editor({ dirty }: { dirty: boolean }) {
  const guard = useUnsavedGuard(dirty, "this stack");
  const navigate = useNavigate();
  return (
    <div>
      <p>editor</p>
      <Link to="/other">Other</Link>
      <Link to="/edit?tab=env">Tab</Link>
      <button
        onClick={() => {
          guard.release();
          void navigate("/other");
        }}
      >
        Remove
      </button>
      {guard.dialog}
    </div>
  );
}

function show(dirty: boolean) {
  return render(
    <BrowserRouter>
      <Routes>
        <Route path="/start" element={<Link to="/edit">Edit</Link>} />
        <Route path="/edit" element={<Editor dirty={dirty} />} />
        <Route path="/other" element={<p>other page</p>} />
      </Routes>
    </BrowserRouter>,
  );
}

beforeEach(() => window.history.replaceState(null, "", "/start"));
afterEach(() => window.history.replaceState(null, "", "/"));

describe("useUnsavedGuard", () => {
  it("hears the back button before the router does: main.tsx loads its listener first", () => {
    expect(main.trimStart().startsWith('import "./popGuard"')).toBe(true);
  });

  it("asks before a link leaves the page, and lets links on the page through", async () => {
    show(true);
    const user = userEvent.setup();
    await user.click(screen.getByRole("link", { name: "Edit" }));
    await user.click(await screen.findByRole("link", { name: "Tab" }));
    await waitFor(() => expect(window.location.search).toBe("?tab=env"));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

    await user.click(screen.getByRole("link", { name: "Other" }));
    expect(screen.getByRole("dialog", { name: "Leave without saving?" })).toHaveTextContent("this stack");
    await user.click(screen.getByRole("button", { name: "Stay" }));
    expect(screen.getByText("editor")).toBeInTheDocument();
    await user.click(screen.getByRole("link", { name: "Other" }));
    await user.click(screen.getByRole("button", { name: "Leave" }));
    expect(await screen.findByText("other page")).toBeInTheDocument();
  });

  it("asks before the back button leaves the page", async () => {
    show(true);
    const user = userEvent.setup();
    await user.click(screen.getByRole("link", { name: "Edit" }));
    await screen.findByText("editor");
    act(() => window.history.back());
    expect(await screen.findByRole("dialog", { name: "Leave without saving?" })).toBeInTheDocument();
    await waitFor(() => expect(window.location.pathname).toBe("/edit"));
    expect(screen.getByText("editor")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Leave" }));
    expect(await screen.findByRole("link", { name: "Edit" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/start");
  });

  it("asks before the tab closes, only while there is something to lose", () => {
    window.history.replaceState(null, "", "/edit");
    const closes = () => window.dispatchEvent(new Event("beforeunload", { cancelable: true }));
    const { unmount } = show(true);
    expect(closes()).toBe(false);
    unmount();
    expect(closes()).toBe(true);
    show(false);
    expect(closes()).toBe(true);
  });

  it("does not ask when the page itself moves on", async () => {
    window.history.replaceState(null, "", "/edit");
    show(true);
    await userEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(await screen.findByText("other page")).toBeInTheDocument();
  });
});
