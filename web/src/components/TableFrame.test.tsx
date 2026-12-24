import { render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { TableFrame } from "./TableFrame";

/** jsdom has no layout: these are the widths of the box and of the table in it. */
function layout(box: number, table: number) {
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(box);
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(table);
}
afterEach(() => vi.restoreAllMocks());

function frame() {
  render(
    <TableFrame className="frame" stackBelow={800} wideFrom={1100}>
      {(mode) => (
        <table>
          <tbody>
            <tr>
              <td>{mode}</td>
            </tr>
          </tbody>
        </table>
      )}
    </TableFrame>,
  );
  return document.querySelector<HTMLElement>(".frame")!;
}

it.each([
  [390, 390, "stacked"],
  [1000, 1000, "tight"],
  [1200, 1200, "wide"],
])("is %i px wide: %s", (box, table, mode) => {
  layout(box, table);
  const el = frame();
  expect(screen.getByText(mode)).toBeInTheDocument();
  expect(el.hasAttribute("data-stacked")).toBe(mode === "stacked");
  expect(el).toHaveAttribute("data-fit");
  expect(el).not.toHaveClass("overflow-x-auto");
});

it("scrolls inside its own box when the table is wider", () => {
  layout(1000, 1300);
  const el = frame();
  expect(el).toHaveClass("overflow-x-auto");
  expect(el).not.toHaveAttribute("data-fit");
});

it("leaves everything in where nothing can be measured", () => {
  frame();
  expect(screen.getByText("wide")).toBeInTheDocument();
});
