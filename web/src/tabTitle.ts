// The browser tab's title: the page first, then the host, then the app's
// name ("Containers · atlas · BoxShip"), so tabs, history and bookmarks say
// where they lead. The branding owns the app's name; the page in view owns
// the rest.
import { useEffect } from "react";
import { APP_NAME } from "./config";

let app = APP_NAME;
let page = "";

function render(): void {
  document.title = page ? `${page} · ${app}` : app;
}

/** The app's name in the tab title (the built-in name or the branding's). */
export function setTabApp(name: string): void {
  app = name || APP_NAME;
  render();
}

/** Shows `title` in front of the app's name while the calling page is in view. */
export function useTabTitle(title: string): void {
  useEffect(() => {
    page = title;
    render();
    return () => {
      page = "";
      render();
    };
  }, [title]);
}

const HOST_PAGES: Record<string, string> = {
  "": "Overview",
  metrics: "Metrics",
  events: "Events",
  containers: "Containers",
  stacks: "Stacks",
  templates: "App templates",
  images: "Images",
  networks: "Networks",
  volumes: "Volumes",
  updates: "Updates",
  settings: "Host settings",
};

const SETTINGS_PAGES: Record<string, string> = {
  "": "Settings",
  account: "Account",
  server: "Server",
  email: "Email",
  branding: "Branding",
  users: "Users and teams",
  teams: "Users and teams",
  registries: "Registries",
  updates: "BoxShip updates",
  about: "About",
};

/**
 * The title of the signed-in page at `pathname`: the section and, on a
 * host's pages, the host's name ("Images · atlas"). `hostName` is the name
 * of the host in the path once the hosts list has loaded.
 */
export function tabTitleFor(pathname: string, hostName?: string): string {
  const [area, first = "", second = ""] = pathname.split("/").filter(Boolean);
  if (area === "hosts" && first) {
    return [HOST_PAGES[second] ?? "", hostName ?? ""].filter(Boolean).join(" · ");
  }
  if (area === "settings") {
    if (first === "account" && second === "password") return "Change password";
    if (first === "account" && second === "two-factor") return "Two-factor authentication";
    return SETTINGS_PAGES[first] ?? "Settings";
  }
  return "Hosts";
}
