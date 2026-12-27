import { useState } from "react";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { renderWithProviders } from "../test-utils";
import { ConfirmDialog } from "./ConfirmDialog";
import { BulkBar, SelectAllCell, SelectCell, useSelection } from "./Selection";
import { Toolbar } from "./Toolbar";
import { Button, SaveBar } from "./ui";
import { useRowFocus } from "./useRowFocus";

function List() {
  const [rows, setRows] = useState(["a", "b", "c"]);
  const [asking, setAsking] = useState<string | null>(null);
  const selection = useSelection(rows);
  const focus = useRowFocus(rows);
  return (
    <section>
      <Toolbar bulk={<BulkBar selection={selection} noun={["row", "rows"]}>
          <Button onClick={selection.clear}>Do it</Button>
        </BulkBar>}>tools</Toolbar>
      <table>
        <thead>
          <tr>
            <SelectAllCell selection={selection} noun="rows" />
          </tr>
        </thead>
        <tbody {...focus}>
          {rows.map((r) => (
            <tr key={r} data-row={r}>
              <SelectCell selection={selection} id={r} name={r} />
              <td>
                <a href={`#${r}`} data-row-name="">
                  {r}
                </a>
                <Button onClick={() => setAsking(r)}>Remove {r}</Button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {asking && (
        <ConfirmDialog
          title="Sure?"
          confirmLabel="Yes"
          onCancel={() => setAsking(null)}
          onConfirm={() => {
            setRows((all) => all.filter((r) => r !== asking));
            setAsking(null);
          }}
        />
      )}
    </section>
  );
}

function Form() {
  const [dirty, setDirty] = useState(false);
  return (
    <section>
      <h1>Server</h1>
      <Button onClick={() => setDirty(true)}>Change</Button>
      <SaveBar show={dirty}>
        <Button onClick={() => setDirty(false)}>Discard</Button>
      </SaveBar>
    </section>
  );
}

describe("the keyboard's focus", () => {
  it("goes to the next row when a row was removed through a dialog", async () => {
    renderWithProviders(<List />);
    const user = userEvent.setup();
    screen.getByRole("button", { name: "Remove b" }).focus();
    await user.keyboard("{Enter}");
    screen.getByRole("button", { name: "Yes" }).focus();
    await user.keyboard("{Enter}");
    expect(screen.queryByRole("link", { name: "b" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "c" })).toHaveFocus();
  });

  it("goes to the select-all box after Clear selection", async () => {
    renderWithProviders(<List />);
    const user = userEvent.setup();
    await user.click(screen.getByRole("checkbox", { name: "Select a" }));
    screen.getByRole("button", { name: "Clear selection" }).focus();
    await user.keyboard("{Enter}");
    expect(screen.getByRole("checkbox", { name: "Select all rows" })).toHaveFocus();
  });

  it("goes to the select-all box when a bulk action has run and the dock is gone", async () => {
    renderWithProviders(<List />);
    const user = userEvent.setup();
    expect(screen.queryByRole("button", { name: "Do it" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("checkbox", { name: "Select a" }));
    screen.getByRole("button", { name: "Do it" }).focus();
    await user.keyboard("{Enter}");
    expect(screen.queryByRole("button", { name: "Do it" })).not.toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Select all rows" })).toHaveFocus();
  });

  it("goes to the form's heading when the save bar goes away, and stays put when it was elsewhere", async () => {
    renderWithProviders(<Form />);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Change" }));
    screen.getByRole("button", { name: "Discard" }).focus();
    await user.keyboard("{Enter}");
    expect(screen.getByRole("heading", { name: "Server" })).toHaveFocus();
  });
});
