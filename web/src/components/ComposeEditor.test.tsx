import { describe, expect, it, vi } from "vitest";
import { EditorView } from "@codemirror/view";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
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

  it("never puts back an older text of its own, and takes one from outside without reporting it", async () => {
    const onChange = vi.fn();
    const editor = (value: string) => <ComposeEditor value={value} onChange={onChange} language="yaml" label="compose.yaml" />;
    const { container, rerender } = render(editor("ab"));
    await waitFor(() => expect(container.querySelector(".cm-editor")).not.toBeNull());
    const view = EditorView.findFromDOM(container.querySelector<HTMLElement>(".cm-editor")!)!;
    const type = (text: string) => act(() => view.dispatch({ changes: { from: view.state.doc.length, insert: text } }));
    type("c");
    type("d");
    // React is behind: it renders the text of the first key only now.
    rerender(editor("abc"));
    expect(view.state.doc.toString()).toBe("abcd");
    rerender(editor("abcd"));
    expect(view.state.doc.toString()).toBe("abcd");
    expect(onChange).toHaveBeenCalledTimes(2);
    rerender(editor("theirs"));
    expect(view.state.doc.toString()).toBe("theirs");
    expect(onChange).toHaveBeenCalledTimes(2);
  });
});
