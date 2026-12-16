import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useLocation } from "react-router";
import type { UpdateJob, UpdateTarget } from "../../api/types";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";
import {
  B4AuthAs,
  b4Calls,
  b4HostUpdates,
  b4Job,
  b4Target,
  B4_ID_DB,
  B4_ID_SELF,
  B4_ID_WEB,
  B4_JOB,
  B4_REMOTE,
} from "../../components/updates/b4Fixtures";
import { HostUpdatesPage } from "./HostUpdatesPage";
import { checkResultText, updateAllPlan } from "./updateUnits";

afterEach(() => vi.unstubAllGlobals());

const host = { id: "local", name: "local", kind: "local", status: "online", error: "", engine: {} };

const web = b4Target();
const blog = b4Target({
  imageRef: "docker.io/library/postgres:17",
  imageId: "sha256:" + "f".repeat(64),
  containers: [
    { id: B4_ID_DB, name: "blog-db-1", stack: "blog", service: "db", managed: true, protected: false, state: "running" },
  ],
});
const self = b4Target({
  imageRef: "ghcr.io/fahed-alhammadi/boxship:latest",
  imageId: "sha256:" + "d".repeat(64),
  containers: [{ id: B4_ID_SELF, name: "boxship", managed: false, protected: true, state: "running" }],
});
const pinned = b4Target({
  imageRef: "docker.io/library/redis@sha256:abc",
  imageId: "sha256:" + "9".repeat(64),
  status: "not-checkable",
  reason: "pinned by digest",
  remoteDigest: undefined,
  containers: [{ id: "8".repeat(64), name: "cache", managed: false, protected: false, state: "running" }],
});
const failing = b4Target({
  imageRef: "registry.example.com/app:2",
  imageId: "sha256:" + "7".repeat(64),
  status: "error",
  reason: "sign-in needed",
  containers: [{ id: "6".repeat(64), name: "app", managed: false, protected: false, state: "running" }],
});
const ignored = b4Target({
  imageRef: "docker.io/library/alpine:3",
  imageId: "sha256:" + "5".repeat(64),
  status: "ignored",
  containers: [{ id: "4".repeat(64), name: "tool", managed: false, protected: false, state: "running" }],
});

interface Opts {
  targets?: UpdateTarget[];
  jobs?: UpdateJob[];
  hostStatus?: string;
  onPost?: (url: string, init: RequestInit) => Response | undefined;
}

function api({ targets = [web, blog, self, pinned, failing, ignored], jobs = [], hostStatus = "online", onPost }: Opts = {}) {
  return mockFetch((url, init) => {
    const method = init.method ?? "GET";
    if (method !== "GET") {
      const r = onPost?.(url, init);
      if (r) return r;
      if (url.endsWith("/ignore") || url.endsWith("/check")) return jsonResponse(202);
      return jsonResponse(202, { jobId: B4_JOB });
    }
    if (url === "/api/hosts") return jsonResponse(200, [{ ...host, status: hostStatus }]);
    if (url === "/api/hosts/local/updates") return jsonResponse(200, b4HostUpdates(targets));
    if (url === "/api/hosts/local/updates/jobs?limit=20") return jsonResponse(200, jobs);
    if (url === `/api/updates/jobs/${B4_JOB}`) return jsonResponse(200, b4Job());
    return jsonResponse(404, { error: "not found" });
  });
}

function Search() {
  return <output aria-label="search">{useLocation().search}</output>;
}

function renderPage(route = "/hosts/local/updates", admin = false) {
  return renderWithProviders(
    <B4AuthAs admin={admin}>
      <Routes>
        <Route
          path="/hosts/:hostId/updates"
          element={
            <>
              <HostUpdatesPage />
              <Search />
            </>
          }
        />
      </Routes>
    </B4AuthAs>,
    route,
  );
}

// The image rows: without the column header and the group headers ("Update ready", …).
const rows = () =>
  within(screen.getByRole("table"))
    .getAllByRole("row")
    .filter((r) => r.hasAttribute("data-image-row"));

describe("HostUpdatesPage", () => {
  it("lists every target, outdated first, with status, users and digests", async () => {
    api();
    renderPage();
    expect(screen.getByRole("heading", { name: "Updates" })).toBeInTheDocument();
    await screen.findByText("nginx:1.27");
    const r = rows();
    expect(r).toHaveLength(6);
    // The list is split by what there is to do.
    const table = within(screen.getByRole("table"));
    expect(table.getByRole("columnheader", { name: /^Update ready/ })).toBeInTheDocument();
    expect(table.getByRole("columnheader", { name: /^Up to date/ })).toBeInTheDocument();
    expect(r[0]).toHaveTextContent("boxship");
    expect(r[1]).toHaveTextContent("nginx:1.27");
    expect(r[1]).toHaveTextContent("111111111111 → 222222222222");
    expect(r[2]).toHaveTextContent("postgres:17");
    expect(r[2]).toHaveTextContent("stack · db");
    expect(r[3]).toHaveTextContent("sign-in needed");
    expect(r[4]).toHaveTextContent("pinned by digest");
    expect(screen.getByText(/^Last check/)).toBeInTheDocument();
    // BoxShip's own container has no Update button here.
    expect(within(r[0]).queryByRole("button", { name: /^Update/ })).not.toBeInTheDocument();
    expect(within(r[0]).getByText("BoxShip")).toBeInTheDocument();
  });

  it("filters by status through ?show=", async () => {
    api();
    renderPage();
    await screen.findByText("nginx:1.27");
    const user = userEvent.setup();
    const filter = screen.getByRole("combobox", { name: "Filter images" });
    expect(within(filter).getByRole("option", { name: "Update ready (3)" })).toBeInTheDocument();
    await user.selectOptions(filter, "not-checkable");
    expect(screen.getByLabelText("search")).toHaveTextContent("?show=not-checkable");
    expect(rows()).toHaveLength(1);
    expect(rows()[0]).toHaveTextContent("pinned by digest");
    await user.selectOptions(filter, "errors");
    expect(rows()[0]).toHaveTextContent("registry.example.com/app:2");
    await user.selectOptions(filter, "updates");
    expect(rows()).toHaveLength(3);
    await user.selectOptions(filter, "all");
    expect(screen.getByLabelText("search")).toBeEmptyDOMElement();
  });

  it("opens with a filter from the URL", async () => {
    api();
    renderPage("/hosts/local/updates?show=errors");
    expect(await screen.findByText("sign-in needed")).toBeInTheDocument();
    expect(rows()).toHaveLength(1);
    expect(screen.getByRole("combobox", { name: "Filter images" })).toHaveValue("errors");
  });

  it("updates a container and a stack with the digest shown", async () => {
    const fetch = api();
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Update web" }));
    await user.click(within(screen.getByRole("dialog", { name: "Update web?" })).getByRole("button", { name: "Update" }));
    expect(await screen.findByRole("dialog", { name: "Update web" })).toBeInTheDocument();
    expect(JSON.parse(String(b4Calls(fetch, "POST", `/api/hosts/local/containers/${B4_ID_WEB}/update`)[0].body))).toEqual({
      digest: B4_REMOTE,
    });
    await user.click(screen.getByRole("button", { name: "Close" }));

    await user.click(screen.getByRole("button", { name: "Update stack blog" }));
    await user.click(within(screen.getByRole("dialog", { name: "Update stack blog?" })).getByRole("button", { name: "Update" }));
    await screen.findByRole("dialog", { name: "Update web" });
    expect(JSON.parse(String(b4Calls(fetch, "POST", "/api/hosts/local/stacks/blog/update")[0].body))).toEqual({
      services: { db: B4_REMOTE },
    });
  });

  it("lets an administrator turn automatic updates on (after a confirmation) and off", async () => {
    const autoWeb = b4Target({
      containers: [{ ...web.containers[0], auto: true, autoFailedAt: "2026-12-01T10:00:00Z" }],
    });
    const fetch = api({ targets: [autoWeb, blog, self, pinned], onPost: (url) => (url.endsWith("/updates/auto") ? jsonResponse(204) : undefined) });
    renderPage("/hosts/local/updates", true);
    const user = userEvent.setup();

    // On already for web, with the failed version explained; off for the stack.
    const webAuto = await screen.findByRole("checkbox", { name: "Update web automatically" });
    const stackAuto = screen.getByRole("checkbox", { name: "Update stack blog automatically" });
    expect(webAuto).toBeChecked();
    expect(stackAuto).not.toBeChecked();
    expect(screen.getByText(/automatic update to this version failed/)).toBeInTheDocument();
    // Never for BoxShip's own container or an image that cannot be checked.
    expect(screen.queryByRole("checkbox", { name: "Update boxship automatically" })).not.toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Update cache automatically" })).not.toBeInTheDocument();

    // Turning on asks first.
    await user.click(stackAuto);
    expect(b4Calls(fetch, "PUT", "/api/hosts/local/updates/auto")).toHaveLength(0);
    const dialog = screen.getByRole("dialog", { name: "Update stack blog automatically?" });
    expect(dialog).toHaveTextContent(/without asking/);
    await user.click(within(dialog).getByRole("button", { name: "Turn on" }));
    expect(JSON.parse(String(b4Calls(fetch, "PUT", "/api/hosts/local/updates/auto")[0].body))).toEqual({
      kind: "stack",
      target: "blog",
      enabled: true,
    });

    // Turning off is immediate.
    await user.click(screen.getByRole("checkbox", { name: "Update web automatically" }));
    expect(JSON.parse(String(b4Calls(fetch, "PUT", "/api/hosts/local/updates/auto")[1].body))).toEqual({
      kind: "container",
      target: "web",
      enabled: false,
    });
  });

  it("shows other users which updates are automatic, without the switch", async () => {
    api({ targets: [b4Target({ containers: [{ ...web.containers[0], auto: true }] }), blog] });
    renderPage();
    await screen.findByText("nginx:1.27");
    expect(screen.getByRole("columnheader", { name: "Automatic" })).toBeInTheDocument();
    expect(within(rows()[0]).getByText("On")).toBeInTheDocument();
    expect(within(rows()[1]).getByText("Off")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: /automatically/ })).not.toBeInTheDocument();
  });

  it("ignores a version and shows it again", async () => {
    const fetch = api();
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Ignore this version of nginx:1.27" }));
    expect(JSON.parse(String(b4Calls(fetch, "POST", "/api/hosts/local/updates/ignore")[0].body))).toEqual({
      imageRef: "docker.io/library/nginx:1.27",
      digest: B4_REMOTE,
    });
    await user.click(screen.getByRole("button", { name: "Show updates of alpine:3 again" }));
    await vi.waitFor(() => expect(b4Calls(fetch, "DELETE", "/api/hosts/local/updates/ignore")).toHaveLength(1));
  });

  it("explains the Check now rate limit with Retry-After", async () => {
    api({
      onPost: (url) =>
        url.endsWith("/updates/check")
          ? new Response(JSON.stringify({ error: "too soon" }), { status: 429, headers: { "Retry-After": "45" } })
          : undefined,
    });
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Check now" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("checked less than a minute ago. Try again in 45 s.");
    expect(screen.getByRole("button", { name: "Check now" })).toBeDisabled();
  });

  it("starts a check", async () => {
    const fetch = api();
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Check now" }));
    expect(await screen.findByText(/Checking this host now/)).toBeInTheDocument();
    expect(b4Calls(fetch, "POST", "/api/hosts/local/updates/check")).toHaveLength(1);
  });

  it("checks one image on its own", async () => {
    const fetch = api({ onPost: (url) => (url.endsWith("/updates/check-image") ? new Response(null, { status: 204 }) : undefined) });
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Check alpine:3 now" }));
    await vi.waitFor(() => expect(b4Calls(fetch, "POST", "/api/hosts/local/updates/check-image")).toHaveLength(1));
    const [, init] = fetch.mock.calls.find(([u]) => String(u).endsWith("/updates/check-image"))!;
    expect(JSON.parse(String(init?.body))).toEqual({ imageRef: "docker.io/library/alpine:3" });
    // The list is read again once the check is done.
    await vi.waitFor(() =>
      expect(fetch.mock.calls.filter(([u, i]) => u === "/api/hosts/local/updates" && (i?.method ?? "GET") === "GET").length).toBeGreaterThan(1),
    );
  });

  it("explains the rate limit of one image's check", async () => {
    api({
      onPost: (url) =>
        url.endsWith("/updates/check-image")
          ? new Response(JSON.stringify({ error: "too soon" }), { status: 429, headers: { "Retry-After": "8" } })
          : undefined,
    });
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Check alpine:3 now" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("alpine:3 was checked a moment ago.");
  });

  it("confirms Update all with the order: containers, then stacks, without BoxShip", async () => {
    const fetch = api();
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Update all (2)" }));
    const dialog = screen.getByRole("dialog", { name: "Update everything on this host?" });
    expect(dialog).toHaveTextContent("It stops at the first update that fails");
    expect(within(dialog).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["web", "stack blog"]);
    await user.click(within(dialog).getByRole("button", { name: "Update 2" }));
    expect(await screen.findByRole("dialog", { name: "Update web" })).toBeInTheDocument();
    expect(b4Calls(fetch, "POST", "/api/hosts/local/updates/all")).toHaveLength(1);
  });

  it("says what a check found once it ends, and that nothing was updated", async () => {
    let checked = false;
    let polls = 0;
    mockFetch((url, init) => {
      const method = init.method ?? "GET";
      if (method === "POST" && url.endsWith("/check")) {
        checked = true;
        return jsonResponse(202);
      }
      if (url === "/api/hosts") return jsonResponse(200, [host]);
      if (url === "/api/hosts/local/updates") {
        // The first answer after Check now says it runs, the next one that it ended.
        const running = checked && polls++ === 0;
        return jsonResponse(200, b4HostUpdates([web, blog, failing], { running }));
      }
      if (url === "/api/hosts/local/updates/jobs?limit=20") return jsonResponse(200, []);
      return jsonResponse(404, { error: "not found" });
    });
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Check now" }));
    expect(await screen.findByText(/A check never updates anything/)).toBeInTheDocument();
    expect(await screen.findByText(/Check finished\. 2 workloads ready\. Nothing was updated/, undefined, { timeout: 6000 })).toBeInTheDocument();
    expect(screen.getByText(/1 workload could not be checked/)).toBeInTheDocument();
  }, 10_000);

  it("tells when an automatic item will update", async () => {
    api({ targets: [b4Target({ containers: [{ ...web.containers[0], auto: true }] }), blog] });
    renderPage();
    expect(await screen.findByText("Updates automatically at the next scheduled check.")).toBeInTheDocument();
  });

  it("shows a running job's progress", async () => {
    api({
      jobs: [
        b4Job({
          id: "1111111111111111",
          kind: "container",
          target: "web",
          status: "running",
          progress: { step: 1, steps: 3, label: "Downloading the new image", percent: 50 },
        }),
      ],
    });
    renderPage();
    expect(await screen.findByText(/Downloading the new image/)).toBeInTheDocument();
    expect(screen.getByText("(17%)")).toBeInTheDocument();
  });

  it("shows recent jobs and a running one blocks new updates", async () => {
    api({
      jobs: [
        b4Job({ id: "1111111111111111", kind: "host-all", target: "local", status: "running" }),
        b4Job({ id: "2222222222222222", status: "rolled-back", error: "unhealthy" }),
      ],
    });
    renderPage();
    expect(await screen.findByText(/is running on this host/)).toBeInTheDocument();
    const jobs = screen.getByRole("region", { name: "Recent updates" });
    expect(within(jobs).getByText("Rolled back")).toBeInTheDocument();
    expect(within(jobs).getByText("unhealthy")).toBeInTheDocument();
    await screen.findByText("nginx:1.27");
    expect(screen.getByRole("button", { name: /^Update all/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Update web" })).toBeDisabled();
  });

  it("keeps an offline host's results but disables checks and updates", async () => {
    api({ hostStatus: "offline" });
    renderPage();
    expect(await screen.findByText(/This host is not connected/)).toBeInTheDocument();
    await screen.findByText("nginx:1.27");
    expect(screen.getByRole("button", { name: "Check now" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Update web" })).toBeDisabled();
  });

  it("shows load errors and an empty state", async () => {
    mockFetch((url) =>
      url === "/api/hosts/local/updates" ? jsonResponse(500, { error: "database is locked" }) : jsonResponse(200, []),
    );
    renderPage();
    expect(await screen.findByText("database is locked")).toBeInTheDocument();
  });

  it("says when nothing was checked yet", async () => {
    api({ targets: [] });
    renderPage();
    expect(await screen.findByText(/Nothing checked yet/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Update all" })).toBeDisabled();
  });

  it("words a check's result", () => {
    const autoWeb = b4Target({ containers: [{ ...web.containers[0], auto: true }] });
    expect(checkResultText([autoWeb, blog], "Dec 14, 9:00 PM")).toBe(
      "Check finished. 2 workloads ready · 1 automatic. Nothing was updated: review the updates when you are ready. The automatic one updates at the next scheduled check (Dec 14, 9:00 PM).",
    );
    expect(checkResultText([pinned])).toBe("Check finished. Everything that can be checked is up to date.");
    expect(checkResultText([self])).toBe("Check finished. Everything that can be checked is up to date.");
  });

  it("plans Update all without duplicates", () => {
    const twice = b4Target({ imageId: "sha256:" + "3".repeat(64) });
    expect(updateAllPlan([web, twice, blog, self, pinned])).toEqual({ containers: ["web"], stacks: ["blog"] });
  });
});
