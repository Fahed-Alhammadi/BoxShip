import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "../test-utils";
import { Yard, boxState, pileUp, type YardBox } from "./Yard";

const box = (id: string, project: string, state: YardBox["state"] = "running", self = false): YardBox => ({
  id,
  name: id,
  project,
  state,
  self,
});

describe("boxState", () => {
  it("shows the worst news first", () => {
    expect(boxState({ state: "exited", status: "Exited (0) 3 days ago" }, true)).toBe("stopped");
    expect(boxState({ state: "running", status: "Up 2 hours (unhealthy)" }, true)).toBe("unhealthy");
    expect(boxState({ state: "paused", status: "Up 2 hours (Paused)" }, false)).toBe("paused");
    expect(boxState({ state: "running", status: "Up 2 hours" }, true)).toBe("update");
    expect(boxState({ state: "running", status: "Up 2 hours" }, false)).toBe("running");
  });
});

describe("pileUp", () => {
  it("piles by project and lets a container without one stand alone", () => {
    const piles = pileUp([box("web", "shop"), box("db", ""), box("cache", "shop")]);
    expect(piles.map(([name, pile]) => [name, pile.map((b) => b.id)])).toEqual([
      ["shop", ["web", "cache"]],
      ["db", ["db"]],
    ]);
  });
});

describe("Yard", () => {
  it("links every box to its container and says its state", () => {
    renderWithProviders(<Yard hostId="local" boxes={[box("web", "shop", "update"), box("job", "", "stopped")]} />);
    expect(screen.getByRole("link", { name: "Box web: update ready" })).toHaveAttribute("href", "/hosts/local/containers/web");
    expect(screen.getByRole("link", { name: "Box job: stopped" })).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Containers by project" })).toBeInTheDocument();
  });

  it("is one picture with a summary when mini, and nothing without containers", () => {
    const { unmount } = renderWithProviders(<Yard mini hostId="local" boxes={[box("web", "shop"), box("db", "shop")]} />);
    expect(screen.getByRole("img", { name: "2 containers in 1 pile" })).toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    unmount();
    const { container } = renderWithProviders(<Yard hostId="local" boxes={[]} />);
    expect(container).toBeEmptyDOMElement();
  });
});
