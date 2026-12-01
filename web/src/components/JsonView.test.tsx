import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { JsonView } from "./JsonView";

afterEach(() => vi.unstubAllGlobals());

const value = { Id: "abc", Config: { Image: "nginx", Env: ["A=1"] }, Name: "/web" };

describe("JsonView", () => {
  it("pretty-prints and highlights search matches", async () => {
    render(<JsonView value={value} label="Inspect" />);
    const user = userEvent.setup();
    const pre = screen.getByLabelText("Inspect", { selector: "pre" });
    expect(pre.textContent).toContain('"Image": "nginx"');

    await user.type(screen.getByRole("searchbox", { name: "Search Inspect" }), "n");
    const marks = pre.querySelectorAll("mark");
    expect(marks.length).toBeGreaterThan(1);
    expect(screen.getByText(/matches/)).toBeInTheDocument();
    // The text is unchanged by highlighting.
    expect(pre.textContent).toBe(JSON.stringify(value, null, 2));
  });

  it("accepts a JSON string and renders HTML as text", () => {
    render(<JsonView value={'{"x":"<img src=x onerror=alert(1)>"}'} />);
    expect(document.querySelector("img")).toBeNull();
    expect(screen.getByText(/onerror/)).toBeInTheDocument();
  });

  it("copies the pretty JSON to the clipboard", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    render(<JsonView value={value} />);
    await userEvent.click(screen.getByRole("button", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith(JSON.stringify(value, null, 2));
    expect(await screen.findByRole("button", { name: "Copied" })).toBeInTheDocument();
  });
});
