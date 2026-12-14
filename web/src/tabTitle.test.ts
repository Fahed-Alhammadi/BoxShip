import { describe, expect, it } from "vitest";
import { renderHook } from "@testing-library/react";
import { tabTitleFor, useTabTitle } from "./tabTitle";

describe("tab title", () => {
  it("names the page and, on a host's pages, the host", () => {
    expect(tabTitleFor("/")).toBe("Hosts");
    expect(tabTitleFor("/hosts/local", "atlas")).toBe("Overview · atlas");
    expect(tabTitleFor("/hosts/local/containers/abc/edit", "atlas")).toBe("Containers · atlas");
    expect(tabTitleFor("/hosts/local/templates", undefined)).toBe("App templates");
    expect(tabTitleFor("/hosts/local/settings", "atlas")).toBe("Host settings · atlas");
    expect(tabTitleFor("/settings")).toBe("Settings");
    expect(tabTitleFor("/settings/users/3")).toBe("Users and teams");
    expect(tabTitleFor("/settings/account/password")).toBe("Change password");
    expect(tabTitleFor("/settings/updates")).toBe("BoxShip updates");
    expect(tabTitleFor("/settings/about/license")).toBe("Software license");
    expect(tabTitleFor("/settings/about/licenses")).toBe("Third-party licenses");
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
