import { useState } from "react";
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { KeyValueEditor, fromRecord, toRecord, type KeyValue } from "./KeyValueEditor";
import { ListEditor } from "./ListEditor";

function KV({ initial, onValue }: { initial: KeyValue[]; onValue: (v: KeyValue[]) => void }) {
  const [v, setV] = useState(initial);
  return (
    <KeyValueEditor
      label="Labels"
      value={v}
      errors={{ 1: "bad key" }}
      onChange={(n) => {
        setV(n);
        onValue(n);
      }}
    />
  );
}

function List({ onValue }: { onValue: (v: string[]) => void }) {
  const [v, setV] = useState<string[]>(["/bin/sh"]);
  return (
    <ListEditor
      label="Command"
      value={v}
      onChange={(n) => {
        setV(n);
        onValue(n);
      }}
    />
  );
}

describe("KeyValueEditor", () => {
  it("adds, edits and removes rows and shows row errors", async () => {
    let last: KeyValue[] = [];
    render(<KV initial={[{ key: "a", value: "1" }, { key: "b=", value: "2" }]} onValue={(v) => (last = v)} />);
    const user = userEvent.setup();
    expect(screen.getByText("bad key")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Add" }));
    await user.type(screen.getByRole("textbox", { name: "Labels key 3" }), "c");
    await user.type(screen.getByRole("textbox", { name: "Labels value 3" }), "x y");
    await user.click(screen.getByRole("button", { name: "Remove Labels row 1" }));

    expect(last).toEqual([
      { key: "b=", value: "2" },
      { key: "c", value: "x y" },
    ]);
  });

  it("converts to and from records", () => {
    expect(fromRecord({ b: "2", a: "1" })).toEqual([
      { key: "a", value: "1" },
      { key: "b", value: "2" },
    ]);
    expect(fromRecord(null)).toEqual([]);
    expect(toRecord([{ key: " a ", value: "1" }, { key: "", value: "x" }, { key: "a", value: "2" }])).toEqual({ a: "2" });
  });
});

describe("ListEditor", () => {
  it("keeps each item as typed (no splitting on spaces)", async () => {
    let last: string[] = [];
    render(<List onValue={(v) => (last = v)} />);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Add" }));
    await user.type(screen.getByRole("textbox", { name: "Command item 2" }), "echo a b");
    expect(last).toEqual(["/bin/sh", "echo a b"]);
    await user.click(screen.getByRole("button", { name: "Remove Command item 1" }));
    expect(last).toEqual(["echo a b"]);
  });
});
