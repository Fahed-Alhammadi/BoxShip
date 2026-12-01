import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { ComposeEditor, type EditorDiagnostic } from "./ComposeEditor";

function Harness({ initial, diagnostics, onValue }: { initial: string; diagnostics?: EditorDiagnostic[]; onValue?: (v: string) => void }) {
  const [v, setV] = useState(initial);
  return (
    <ComposeEditor
      value={v}
      onChange={(next) => {
        setV(next);
        onValue?.(next);
      }}
      language="yaml"
      label="compose.yaml"
      diagnostics={diagnostics}
    />
  );
}

describe("ComposeEditor", () => {
  it("shows a textarea until CodeMirror has loaded, where Tab inserts two spaces", () => {
    const onValue = vi.fn();
    render(<Harness initial="services:" onValue={onValue} />);
    const area = screen.getByRole("textbox", { name: "compose.yaml" });
    expect(area.tagName).toBe("TEXTAREA");
    (area as HTMLTextAreaElement).setSelectionRange(9, 9);
    fireEvent.keyDown(area, { key: "Tab" });
    expect(onValue).toHaveBeenLastCalledWith("services:  ");
    fireEvent.change(area, { target: { value: "services: {}" } });
    expect(onValue).toHaveBeenLastCalledWith("services: {}");
  });

  it("loads CodeMirror with the text, line numbers and the server's markers", async () => {
    const diagnostics: EditorDiagnostic[] = [
      { line: 2, column: 3, message: "unknown key", severity: "error" },
      { line: 99, column: 0, message: "past the end", severity: "warning" },
    ];
    const { container } = render(<Harness initial={"services:\n  web:\n    image: nginx\n"} diagnostics={diagnostics} />);
    await waitFor(() => expect(container.querySelector(".cm-editor")).not.toBeNull());
    expect(screen.queryByRole("textbox", { name: "compose.yaml" })?.tagName).not.toBe("TEXTAREA");
    expect(container.querySelector(".cm-content")?.textContent).toContain("image: nginx");
    expect(container.querySelector(".cm-content")).toHaveAttribute("aria-label", "compose.yaml");
    expect(container.querySelector(".cm-lineNumbers")).not.toBeNull();
    await waitFor(() => expect(container.querySelectorAll(".cm-lintRange-error").length).toBe(1));
    expect(container.querySelectorAll(".cm-lintRange-warning").length + container.querySelectorAll(".cm-lintPoint-warning").length).toBe(1);
  });
});
