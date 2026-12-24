import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { fireEvent, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "../test-utils";
import { ConfirmDialog } from "./ConfirmDialog";
import { MenuButton, MenuLink, RowMenu } from "./RowMenu";

const isOpen = (name: string) => screen.getByLabelText(name).closest("details")!.open;

function Two({ onOpenChange }: { onOpenChange?: (o: boolean) => void }) {
  const [asking, setAsking] = useState(false);
  return (
    <>
      <RowMenu label="Menu A" onOpenChange={onOpenChange}>
        <MenuLink to="/a">Edit A</MenuLink>
        <MenuButton onClick={() => setAsking(true)}>Remove A</MenuButton>
      </RowMenu>
      <RowMenu label="Menu B">
        <MenuButton onClick={() => {}}>Rename B</MenuButton>
      </RowMenu>
      <p>elsewhere</p>
      {asking && (
        <ConfirmDialog title="Remove A?" confirmLabel="Yes" onConfirm={() => {}} onCancel={() => setAsking(false)}>
          sure
        </ConfirmDialog>
      )}
    </>
  );
}

describe("RowMenu", () => {
  it("closes on Escape with the focus back on its button, and on a click elsewhere", async () => {
    renderWithProviders(<Two />);
    const user = userEvent.setup();
    await user.click(screen.getByLabelText("Menu A"));
    expect(isOpen("Menu A")).toBe(true);
    await user.keyboard("{Escape}");
    expect(isOpen("Menu A")).toBe(false);
    expect(screen.getByLabelText("Menu A")).toHaveFocus();
    await user.click(screen.getByLabelText("Menu A"));
    await user.click(screen.getByText("elsewhere"));
    expect(isOpen("Menu A")).toBe(false);
  });

  it("closes when the focus moves on to something outside, and says whose menu it is", async () => {
    renderWithProviders(
      <>
        <RowMenu label="More actions for web" name="web">
          <MenuButton onClick={() => {}}>Rename</MenuButton>
        </RowMenu>
        <button type="button">After</button>
      </>,
    );
    const user = userEvent.setup();
    await user.click(screen.getByLabelText("More actions for web"));
    expect(screen.getByText("web")).toBeInTheDocument();
    await user.tab();
    expect(isOpen("More actions for web")).toBe(true);
    await user.tab();
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus();
    expect(isOpen("More actions for web")).toBe(false);
  });

  it("closes when its row scrolls out of the window", async () => {
    renderWithProviders(<Two />);
    const trigger = screen.getByLabelText("Menu A");
    await userEvent.click(trigger);
    vi.spyOn(trigger, "getBoundingClientRect").mockReturnValue(new DOMRect(10, 100, 32, 32));
    fireEvent.scroll(window);
    expect(isOpen("Menu A")).toBe(true);
    vi.spyOn(trigger, "getBoundingClientRect").mockReturnValue(new DOMRect(10, -200, 32, 32));
    fireEvent.scroll(window);
    expect(isOpen("Menu A")).toBe(false);
  });

  it("has one menu open at a time", async () => {
    renderWithProviders(<Two />);
    const user = userEvent.setup();
    await user.click(screen.getByLabelText("Menu A"));
    await user.click(screen.getByLabelText("Menu B"));
    expect(isOpen("Menu A")).toBe(false);
    expect(isOpen("Menu B")).toBe(true);
  });

  it("moves through its items with the arrow keys", async () => {
    renderWithProviders(<Two />);
    const user = userEvent.setup();
    await user.click(screen.getByLabelText("Menu A"));
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("link", { name: "Edit A" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("button", { name: "Remove A" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("link", { name: "Edit A" })).toHaveFocus();
  });

  it("gets the focus back after a dialog opened from it", async () => {
    renderWithProviders(<Two />);
    const user = userEvent.setup();
    await user.click(screen.getByLabelText("Menu A"));
    await user.click(screen.getByRole("button", { name: "Remove A" }));
    expect(isOpen("Menu A")).toBe(false);
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.getByLabelText("Menu A")).toHaveFocus();
  });

  it("opens upward near the bottom of the window", async () => {
    renderWithProviders(<Two />);
    const trigger = screen.getByLabelText("Menu A");
    const panel = trigger.closest("details")!.querySelector("div")!;
    const rect = (r: Partial<DOMRect>) => ({ x: 0, y: 0, top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0, toJSON: () => ({}), ...r }) as DOMRect;
    vi.spyOn(trigger, "getBoundingClientRect").mockReturnValue(rect({ top: window.innerHeight - 40, bottom: window.innerHeight - 12, right: 500 }));
    vi.spyOn(panel, "getBoundingClientRect").mockReturnValue(rect({ height: 200, width: 160 }));
    await userEvent.click(trigger);
    expect(parseFloat(panel.style.top) + 200).toBeLessThan(window.innerHeight - 40);
    expect(panel.style.left).toBe("340px");
  });

  it("tells the list while it is open, also when its row goes away", async () => {
    const onOpenChange = vi.fn();
    const { unmount } = renderWithProviders(<Two onOpenChange={onOpenChange} />);
    await userEvent.click(screen.getByLabelText("Menu A"));
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
    unmount();
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
  });
});

it("stays whole in the window when neither side of its button has room for it", async () => {
  vi.stubGlobal("innerHeight", 844);
  // The first row of a list on a phone: 501 px of menu, 471 px of room below.
  const rect = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    return this.tagName === "SUMMARY" ? new DOMRect(320, 329, 40, 40) : new DOMRect(0, 0, 176, 501);
  });
  try {
    renderWithProviders(<Two />);
    await userEvent.setup().click(screen.getByLabelText("Menu A"));
    const panel = screen.getByLabelText("Menu A").nextElementSibling as HTMLElement;
    expect(panel.style.top).toBe(`${844 - 501 - 8}px`);
  } finally {
    rect.mockRestore();
    vi.unstubAllGlobals();
  }
});
