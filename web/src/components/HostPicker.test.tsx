import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { Host } from "../api/types";
import { HostPicker, runsBoxShip, SELF_HOST_WARNING } from "./HostPicker";

const engine = { version: "27.0", apiVersion: "1.47", os: "linux", arch: "amd64" };
const serverContainer = "c".repeat(64);
const hosts = [
  { id: "local", name: "local", kind: "local", status: "online", error: "", engine, selfContainerId: serverContainer },
  { id: "aaaaaaaaaaaa", name: "nas", kind: "agent", status: "online", error: "", engine },
  { id: "bbbbbbbbbbbb", name: "box", kind: "agent", status: "online", error: "", engine, protectedContainerIds: ["d".repeat(64), serverContainer] },
  { id: "cccccccccccc", name: "twin", kind: "agent", status: "offline", error: "", engine, sameEngineAs: ["local"] },
] as Host[];

describe("runsBoxShip", () => {
  it("flags the local host and hosts on the server's engine only", () => {
    expect(hosts.map((h) => runsBoxShip(h, hosts))).toEqual([true, false, true, true]);
  });

  it("flags local even when the server is not in a container", () => {
    const bare = [{ ...hosts[0], selfContainerId: undefined }, hosts[1]] as Host[];
    expect(runsBoxShip(bare[0], bare)).toBe(true);
    expect(runsBoxShip(bare[1], bare)).toBe(false);
  });
});

describe("HostPicker", () => {
  it("warns next to the hosts that run BoxShip", () => {
    render(<HostPicker hosts={hosts} selected={[]} onChange={() => {}} label="Hosts" />);
    expect(screen.getAllByText(SELF_HOST_WARNING)).toHaveLength(3);
    const nas = screen.getByRole("checkbox", { name: "nas" });
    expect(nas).not.toHaveAttribute("aria-describedby");
    const local = screen.getByRole("checkbox", { name: /local/ });
    expect(local).toHaveAccessibleDescription(expect.stringContaining("control over BoxShip itself"));
  });

  it("reports the selection in host order", async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<HostPicker hosts={hosts} selected={["bbbbbbbbbbbb"]} onChange={onChange} label="Hosts" />);
    expect(screen.getByRole("checkbox", { name: "box" })).toBeChecked();
    await user.click(screen.getByRole("checkbox", { name: "nas" }));
    expect(onChange).toHaveBeenLastCalledWith(["aaaaaaaaaaaa", "bbbbbbbbbbbb"]);
    await user.click(screen.getByRole("checkbox", { name: "box" }));
    expect(onChange).toHaveBeenLastCalledWith([]);
  });

  it("can be disabled and handles no hosts", () => {
    const { rerender } = render(<HostPicker hosts={hosts} selected={[]} onChange={() => {}} label="Hosts" disabled />);
    for (const box of screen.getAllByRole("checkbox")) expect(box).toBeDisabled();
    rerender(<HostPicker hosts={[]} selected={[]} onChange={() => {}} label="Hosts" />);
    expect(screen.getByText("No hosts yet.")).toBeInTheDocument();
  });
});
