// The browser tab's title: the page first, then the host, then the app's
// name ("Containers · atlas · BoxShip"), so tabs, history and bookmarks say
// where they lead.
import { useEffect } from "react";
import { APP_NAME } from "./config";

let page = "";

function render(): void {
  document.title = page ? `${page} · ${APP_NAME}` : APP_NAME;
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
  "": "Dashboard",
  metrics: "Resources",
  gpus: "GPUs",
  events: "Activity",
  ports: "Ports",
  containers: "Containers",
  stacks: "Stacks",
  templates: "Templates",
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
  users: "Users & teams",
  teams: "Users & teams",
  registries: "Registries",
  updates: "Maintenance",
  about: "About",
};

/** Pages under About (/settings/about/<name>). */
const ABOUT_PAGES: Record<string, string> = {
  license: "Software license",
  licenses: "Third-party licenses",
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
    if (first === "about" && ABOUT_PAGES[second]) return ABOUT_PAGES[second];
    return SETTINGS_PAGES[first] ?? "Settings";
  }
  return "Hosts";
}

/** One step of the trail in the top bar; the last one is the page in view. */
export interface Crumb {
  label: string;
  to: string;
}

/** Where the signed-in page at `pathname` sits: Hosts, the host, its area. */
export function crumbsFor(pathname: string, hostName?: string): Crumb[] {
  const [area, first = "", second = ""] = pathname.split("/").filter(Boolean);
  if (area === "hosts" && first) {
    const base = `/hosts/${first}`;
    const out: Crumb[] = [
      { label: "Hosts", to: "/" },
      { label: hostName ?? decodeURIComponent(first), to: base },
    ];
    const page = HOST_PAGES[second];
    if (page) out.push({ label: page, to: second ? `${base}/${second}` : base });
    return out;
  }
  if (area === "settings") {
    const out: Crumb[] = [{ label: "Settings", to: "/settings" }];
    const page = SETTINGS_PAGES[first];
    if (first && page) out.push({ label: page, to: first === "teams" ? "/settings/users" : `/settings/${first}` });
    const sub = first === "about" ? ABOUT_PAGES[second] : undefined;
    if (sub) out.push({ label: sub, to: `/settings/about/${second}` });
    return out;
  }
  return [{ label: "Hosts", to: "/" }];
}
