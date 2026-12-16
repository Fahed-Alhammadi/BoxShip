import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { PortsPage } from "./PortsPage";
import { internalPorts, publishedBindings } from "./bindings";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const base = { image: "img", status: "Up", created: "2026-01-01T00:00:00Z", composeProject: "", labels: null, state: "running" };
const containers = [
  {
    ...base,
    id: "h1",
    name: "homepage",
    ports: [
      { ip: "0.0.0.0", private: 3000, public: 8080, type: "tcp" },
      { ip: "::", private: 3000, public: 8080, type: "tcp" },
    ],
  },
  { ...base, id: "g1", name: "grafana", ports: [{ ip: "127.0.0.1", private: 3000, public: 3001, type: "tcp" }] },
  {
    ...base,
    id: "p1",
    name: "proxy",
    ports: [
      { ip: "0.0.0.0", private: 443, public: 443, type: "tcp" },
      { ip: "0.0.0.0", private: 443, public: 443, type: "udp" },
    ],
  },
  { ...base, id: "d1", name: "postgres", ports: [{ ip: "", private: 5432, public: 0, type: "tcp" }] },
];

describe("publishedBindings", () => {
  it("merges the IPv4 and IPv6 lines of one binding and keeps tcp and udp apart", () => {
    const rows = publishedBindings(containers);
    expect(rows.map((b) => `${b.container.name} ${b.hostPort}/${b.proto}`)).toEqual([
      "proxy 443/tcp",
      "proxy 443/udp",
      "grafana 3001/tcp",
      "homepage 8080/tcp",
    ]);
    expect(rows.find((b) => b.container.name === "homepage")?.addresses).toEqual(["0.0.0.0", "::"]);
    expect(rows.find((b) => b.container.name === "grafana")?.loopback).toBe(true);
    expect(rows.find((b) => b.container.name === "homepage")?.loopback).toBe(false);
  });

  it("lists exposed ports that are not published as internal only", () => {
    expect(internalPorts(containers).map((p) => `${p.container.name} ${p.containerPort}/${p.proto}`)).toEqual(["postgres 5432/tcp"]);
  });
});

describe("PortsPage", () => {
  it("shows every binding with its address, ports, protocol and container, and internal ports apart", async () => {
    mockFetch((url) => (url.startsWith("/api/hosts/local/containers") ? jsonResponse(200, containers) : jsonResponse(404, { error: "not found" })));
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/ports" element={<PortsPage />} />
      </Routes>,
      "/hosts/local/ports",
    );
    const published = await screen.findByRole("region", { name: "Published on this host" });
    const grafana = await within(published).findByRole("link", { name: "grafana" });
    expect(grafana).toHaveAttribute("href", "/hosts/local/containers/g1");
    const row = grafana.closest("tr")!;
    expect(within(row).getByText("127.0.0.1")).toBeInTheDocument();
    expect(within(row).getByText("Loopback only")).toBeInTheDocument();
    expect(within(published).getByText("0.0.0.0, [::]")).toBeInTheDocument();
    expect(within(published).getAllByRole("link", { name: "proxy" })).toHaveLength(2);
    expect(within(published).getByText("udp")).toBeInTheDocument();

    const internal = screen.getByRole("region", { name: "Internal only" });
    expect(within(internal).getByRole("link", { name: "postgres" })).toBeInTheDocument();
    expect(within(published).queryByRole("link", { name: "postgres" })).not.toBeInTheDocument();

    await userEvent.type(screen.getByRole("searchbox", { name: "Search ports" }), "graf");
    expect(within(published).queryByRole("link", { name: "proxy" })).not.toBeInTheDocument();
    expect(within(published).getByRole("link", { name: "grafana" })).toBeInTheDocument();
  });
});
