import { screen, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { renderWithProviders } from "../test-utils";
import { withAuth } from "./metrics/fixtures";
import { SettingsFrame } from "./SettingsFrame";

const menu = () => within(screen.getByRole("navigation", { name: "Settings pages" }));
const show = (route: string, admin: boolean) => renderWithProviders(withAuth(<SettingsFrame>page</SettingsFrame>, admin), route);

it("marks the page in view, also for a team, which belongs to Users & teams", () => {
  show("/settings/teams/3", true);
  expect(menu().getByRole("link", { name: "Users & teams" })).toHaveAttribute("aria-current", "page");
  expect(menu().getByRole("link", { name: "Server" })).not.toHaveAttribute("aria-current");
});

it("hides the admin pages from users", () => {
  show("/settings/account", false);
  expect(menu().getAllByRole("link").map((a) => a.textContent)).toEqual(["Account", "Registries", "About"]);
});

it("lists the groups of the Server page under it, only while it is open", () => {
  const { unmount } = show("/settings/server", true);
  expect(menu().getByRole("link", { name: "Metrics" })).toHaveAttribute("href", "#group-metrics");
  unmount();
  show("/settings/email", true);
  expect(menu().queryByRole("link", { name: "Metrics" })).not.toBeInTheDocument();
});

it("has no menu beside the list of all settings", () => {
  show("/settings", true);
  expect(screen.queryByRole("navigation", { name: "Settings pages" })).not.toBeInTheDocument();
  expect(screen.getByText("page")).toBeInTheDocument();
});
