import { afterEach, describe, expect, it } from "vitest";
import { renderHook } from "@testing-library/react";
import { setTabApp, tabTitleFor, useTabTitle } from "./tabTitle";

afterEach(() => setTabApp("BoxShip"));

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
  });

  it("puts the page in front of the app's name and takes it away again", () => {
    const { rerender, unmount } = renderHook(({ t }) => useTabTitle(t), { initialProps: { t: "Images · atlas" } });
    expect(document.title).toBe("Images · atlas · BoxShip");
    setTabApp("Harbor Ops");
    expect(document.title).toBe("Images · atlas · Harbor Ops");
    rerender({ t: "Volumes · atlas" });
    expect(document.title).toBe("Volumes · atlas · Harbor Ops");
    unmount();
    expect(document.title).toBe("Harbor Ops");
  });
});
