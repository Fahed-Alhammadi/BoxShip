import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";
import { serviceState, StackCards, stackText } from "./StackCards";

afterEach(() => vi.unstubAllGlobals());

const box = (id: string, over: object = {}) => ({ id, name: id, image: "x", imageId: "", created: "", state: "running", status: "Up 1 hour", composeProject: "", ports: null, labels: null, ...over });

function show(containers: object[]) {
  mockFetch((url) => {
    if (url.includes("/containers?")) return jsonResponse(200, containers);
    if (url.endsWith("/stacks")) return jsonResponse(200, { stacks: [], external: [], runner: { enabled: true } });
    return jsonResponse(404, { error: "no" });
  });
  renderWithProviders(<StackCards hostId="local" />, "/hosts/local");
}

describe("StackCards", () => {
  it("names at most ten containers on a card, the ones in trouble first, and links to the rest", async () => {
    show([...Array.from({ length: 30 }, (_, i) => box(`job-${i}`, { state: "exited", status: "Exited (0)" })), box("sick", { status: "Up 1 hour (unhealthy)" })]);
    const list = within(await screen.findByRole("list", { name: "Containers of Without a stack" }));
    expect(list.getByRole("link", { name: "sick, unhealthy" })).toBeInTheDocument();
    expect(list.getAllByRole("link")).toHaveLength(11);
    expect(list.getByRole("link", { name: "21 more" })).toHaveAttribute("href", "/hosts/local/containers?stack=-");
  });

  it("says how a stack does", () => {
    expect(serviceState({ state: "running", status: "Up (health: starting)" })).toBe("waiting");
    expect(serviceState({ state: "exited", status: "Exited (1)" })).toBe("stopped");
    expect(stackText([])).toEqual({ text: "No containers", bad: false });
    expect(stackText([box("a"), box("b", { state: "exited" })])).toEqual({ text: "1 of 2 running", bad: false });
    expect(stackText([box("a", { status: "Up (unhealthy)" })])).toEqual({ text: "1 unhealthy, 1 running", bad: true });
  });
});
