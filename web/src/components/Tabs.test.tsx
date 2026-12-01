import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useLocation } from "react-router";
import { TabPanel, Tabs, useTabParam } from "./Tabs";
import { renderWithProviders } from "../test-utils";

const ids = ["info", "logs", "inspect"] as const;

function Demo() {
  const [tab, setTab] = useTabParam(ids);
  const loc = useLocation();
  return (
    <>
      <Tabs
        label="Container"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "info", label: "Info" },
          { id: "logs", label: "Logs" },
          { id: "inspect", label: "Inspect" },
        ]}
      />
      <TabPanel active={tab}>panel {tab}</TabPanel>
      <p data-testid="search">{loc.search}</p>
    </>
  );
}

describe("Tabs", () => {
  it("reads the tab from ?tab= and falls back to the first", () => {
    renderWithProviders(<Demo />, "/x?tab=logs&path=a");
    expect(screen.getByRole("tab", { name: "Logs" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel")).toHaveTextContent("panel logs");
  });

  it("unknown tab values show the first tab", () => {
    renderWithProviders(<Demo />, "/x?tab=nope");
    expect(screen.getByRole("tab", { name: "Info" })).toHaveAttribute("aria-selected", "true");
  });

  it("clicking and arrow keys change the URL, keeping other params", async () => {
    renderWithProviders(<Demo />, "/x?path=a");
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "Inspect" }));
    expect(screen.getByTestId("search")).toHaveTextContent("?path=a&tab=inspect");
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "Info" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tab", { name: "Info" })).toHaveFocus();
    expect(screen.getByTestId("search")).toHaveTextContent("?path=a");
  });
});
