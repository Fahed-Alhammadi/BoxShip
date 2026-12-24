import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { FormRow, SaveBar, TableMessage } from "./ui";

it("ties a field to its label and to its help, or to the error in its place", () => {
  const row = (error?: string) => (
    <FormRow label="Name" help="Shown in lists." error={error}>
      {(f) => <input {...f} />}
    </FormRow>
  );
  const { rerender } = render(row());
  const input = screen.getByRole("textbox", { name: "Name" });
  expect(input).toHaveAccessibleDescription("Shown in lists.");
  expect(input).not.toHaveAttribute("aria-invalid");
  rerender(row("Enter a name."));
  expect(input).toHaveAccessibleDescription("Enter a name.");
  expect(input).toBeInvalid();
});

it("shows the save bar only after a change", () => {
  const { rerender } = render(<SaveBar show={false}>Save</SaveBar>);
  expect(screen.queryByRole("region")).not.toBeInTheDocument();
  rerender(<SaveBar show>Save</SaveBar>);
  expect(screen.getByRole("region", { name: "Unsaved changes" })).toHaveTextContent("Unsaved changes");
});

it("says that a list is loading, not only by its look", () => {
  render(
    <table>
      <tbody>
        <TableMessage cols={3} loading />
      </tbody>
    </table>,
  );
  expect(screen.getByRole("status")).toHaveTextContent("Loading…");
});
