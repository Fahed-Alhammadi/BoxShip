import { describe, expect, it } from "vitest";
import { renderHook } from "@testing-library/react";
import { crumbsFor, tabTitleFor, useTabTitle } from "./tabTitle";

describe("tab title", () => {
  it("names the page and, on a host's pages, the host", () => {
    expect(tabTitleFor("/")).toBe("Hosts");
    expect(tabTitleFor("/hosts/local", "atlas")).toBe("Dashboard · atlas");
    expect(tabTitleFor("/hosts/local/containers/abc/edit", "atlas")).toBe("Containers · atlas");
    expect(tabTitleFor("/hosts/local/templates", undefined)).toBe("Templates");
    expect(tabTitleFor("/hosts/local/settings", "atlas")).toBe("Host settings · atlas");
    expect(tabTitleFor("/settings")).toBe("Settings");
    expect(tabTitleFor("/settings/users/3")).toBe("Users & teams");
    expect(tabTitleFor("/settings/account/password")).toBe("Change password");
    expect(tabTitleFor("/settings/updates")).toBe("Maintenance");
    expect(tabTitleFor("/hosts/local/metrics", "atlas")).toBe("Resources · atlas");
    expect(tabTitleFor("/hosts/local/events", "atlas")).toBe("Activity · atlas");
    expect(tabTitleFor("/hosts/local/ports", "atlas")).toBe("Ports · atlas");
    expect(tabTitleFor("/settings/about/license")).toBe("Software license");
    expect(tabTitleFor("/settings/about/licenses")).toBe("Third-party licenses");
  });

  it("leads from Hosts through the host to the page, Dashboard included", () => {
    expect(crumbsFor("/hosts/local", "atlas")).toEqual([
      { label: "Hosts", to: "/" },
      { label: "atlas", to: "/hosts/local" },
      { label: "Dashboard", to: "/hosts/local" },
    ]);
    expect(crumbsFor("/hosts/local/containers/abc", "atlas").map((c) => c.label)).toEqual(["Hosts", "atlas", "Containers"]);
    // Teams have no list of their own: they share the one with the users.
    expect(crumbsFor("/settings/teams/3").at(-1)).toEqual({ label: "Users & teams", to: "/settings/users" });
    expect(crumbsFor("/settings/updates").map((c) => c.label)).toEqual(["Settings", "Maintenance"]);
  });

  it("puts the page in front of the app's name and takes it away again", () => {
    const { rerender, unmount } = renderHook(({ t }) => useTabTitle(t), { initialProps: { t: "Images · atlas" } });
    expect(document.title).toBe("Images · atlas · BoxShip");
    rerender({ t: "Volumes · atlas" });
    expect(document.title).toBe("Volumes · atlas · BoxShip");
    unmount();
    expect(document.title).toBe("BoxShip");
  });
});
