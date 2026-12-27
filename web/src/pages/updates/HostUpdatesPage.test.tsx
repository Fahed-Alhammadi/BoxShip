import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useLocation } from "react-router";
import type { StackRollback, UpdateJob, UpdateTarget } from "../../api/types";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";
import {
  B4AuthAs,
  b4Calls,
  b4HostUpdates,
  b4Job,
  b4StackRollback,
  b4Target,
  B4_ID_DB,
  B4_ID_SELF,
  B4_JOB,
  B4_REMOTE,
} from "../../components/updates/updatesFixtures";
import { HostUpdatesPage } from "./HostUpdatesPage";
import { checkResultText } from "./updateUnits";

afterEach(() => vi.unstubAllGlobals());

const host = { id: "local", name: "atlas", kind: "local", status: "online", error: "", engine: {} };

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

const plan = {
  items: [
    { kind: "container", target: "web", digest: B4_REMOTE, services: [{ service: "web", container: "web", image: "docker.io/library/nginx:1.27", digest: B4_REMOTE }] },
    { kind: "stack", target: "blog", digest: B4_REMOTE, services: [{ service: "db", container: "blog-db-1", image: "docker.io/library/postgres:17", digest: B4_REMOTE }] },
  ],
  incomplete: false,
  unreadable: [],
  limit: 500,
};

interface Opts {
  targets?: UpdateTarget[];
  stackRollbacks?: StackRollback[];
  jobs?: UpdateJob[];
  hostStatus?: string;
  plans?: unknown[];
  onPost?: (url: string, init: RequestInit) => Response | undefined;
}

function api({ targets = [web, blog, self, pinned, failing, ignored], jobs = [], hostStatus = "online", plans = [plan], onPost, stackRollbacks = [] }: Opts = {}) {
  let planCalls = 0;
  return mockFetch((url, init) => {
    const method = init.method ?? "GET";
    if (method !== "GET") {
      const r = onPost?.(url, init);
      if (r) return r;
      if (url.endsWith("/ignore") || url.endsWith("/check")) return jsonResponse(202);
      if (url.endsWith("/updates/auto")) return jsonResponse(204);
      return jsonResponse(202, { jobId: B4_JOB });
    }
    if (url === "/api/hosts") return jsonResponse(200, [{ ...host, status: hostStatus }]);
    if (url === "/api/hosts/local/updates") return jsonResponse(200, { ...b4HostUpdates(targets), stackRollbacks });
    if (url === "/api/hosts/local/updates/plan") return jsonResponse(200, plans[Math.min(planCalls++, plans.length - 1)]);
    if (url === "/api/hosts/local/updates/jobs?limit=20") return jsonResponse(200, jobs);
    if (url === `/api/updates/jobs/${B4_JOB}`) return jsonResponse(200, b4Job());
    if (url === "/api/users") return jsonResponse(200, [{ id: 2, username: "mona", firstName: "Mona", isAdmin: false }]);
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

// The workload rows (not the details rows under them).
const rows = () =>
  within(screen.getByRole("table"))
    .getAllByRole("row")
    .filter((r) => r.hasAttribute("data-workload"));
const rowOf = (name: string) => rows().find((r) => within(r).queryByRole("link", { name }))!;

describe("HostUpdatesPage", () => {
  it("lists workloads that need attention first, one row per container or stack", async () => {
    api();
    renderPage();
    expect(screen.getByRole("heading", { name: "Updates" })).toBeInTheDocument();
    await screen.findByRole("link", { name: "web" });
    expect(screen.getByRole("tab", { name: "Needs attention 4" })).toHaveAttribute("aria-selected", "true");
    const r = rows();
    expect(r.map((x) => x.getAttribute("data-workload"))).toEqual(["s:blog", `c:${"a".repeat(64)}`, `c:${B4_ID_SELF}`, `c:${"6".repeat(64)}`]);
    expect(r[0]).toHaveTextContent("1 service changed");
    expect(r[1]).toHaveTextContent("New image available");
    expect(r[3]).toHaveTextContent("Could not be checked");
    expect(r[3]).toHaveTextContent("sign-in needed");
    expect(screen.getByText(/^Last checked/)).toBeInTheDocument();
    // BoxShip's own container has no Review here.
    expect(within(r[2]).queryByRole("button", { name: /^Review/ })).not.toBeInTheDocument();
    expect(within(r[2]).getByText("BoxShip")).toBeInTheDocument();
    expect(screen.getByText(/BoxShip's own containers update from/)).toBeInTheDocument();
  });

  it("shows every workload on All workloads and filters by status through ?show=", async () => {
    api();
    renderPage();
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "web" });
    await user.click(screen.getByRole("tab", { name: "All workloads" }));
    expect(screen.getByLabelText("search")).toHaveTextContent("?tab=all");
    expect(rows()).toHaveLength(6);
    const filter = screen.getByRole("combobox", { name: "Filter workloads" });
    expect(within(filter).getByRole("option", { name: "Update ready (3)" })).toBeInTheDocument();
    await user.selectOptions(filter, "not-checkable");
    expect(screen.getByLabelText("search")).toHaveTextContent("show=not-checkable");
    expect(rows()).toHaveLength(1);
    expect(rows()[0]).toHaveTextContent("Not checked");
    await user.selectOptions(filter, "errors");
    expect(rows()[0]).toHaveTextContent("app");
    await user.selectOptions(filter, "updates");
    expect(rows()).toHaveLength(3);
  });

  it("opens an older ?show= link on All workloads with that filter", async () => {
    api();
    renderPage("/hosts/local/updates?show=errors");
    expect(await screen.findByText("sign-in needed")).toBeInTheDocument();
    expect(rows()).toHaveLength(1);
    expect(screen.getByRole("tab", { name: "All workloads" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("combobox", { name: "Filter workloads" })).toHaveValue("errors");
  });

  it("opens ?show=updates on Needs attention", async () => {
    api();
    renderPage("/hosts/local/updates?show=updates");
    await screen.findByRole("link", { name: "web" });
    expect(screen.getByRole("tab", { name: /Needs attention/ })).toHaveAttribute("aria-selected", "true");
  });

  it("moves between tabs with the arrow keys", async () => {
    api();
    renderPage();
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "web" });
    screen.getByRole("tab", { name: /Needs attention/ }).focus();
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "All workloads" })).toHaveFocus();
    expect(screen.getByRole("tab", { name: "All workloads" })).toHaveAttribute("aria-selected", "true");
    await user.keyboard("{End}");
    expect(screen.getByRole("tab", { name: "History" })).toHaveAttribute("aria-selected", "true");
  });

  it("shows a stack's services, digests and check results in its disclosure", async () => {
    api();
    renderPage();
    const user = userEvent.setup();
    const toggle = await screen.findByRole("button", { name: "Show services (1) of stack blog" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    const images = screen.getByRole("list", { name: "Images of stack blog" });
    expect(images).toHaveTextContent("db");
    expect(images).toHaveTextContent("postgres:17");
    expect(images).toHaveTextContent("111111111111 → 222222222222");
    expect(within(images).getByRole("button", { name: "Check postgres:17 now" })).toBeInTheDocument();
  });

  it("reviews one workload from the server's plan and updates exactly that", async () => {
    const fetch = api();
    renderPage();
    const user = userEvent.setup();
    const button = await screen.findByRole("button", { name: "Review web" });
    await user.click(button);
    const dialog = screen.getByRole("dialog", { name: "Update web on atlas?" });
    const list = await within(dialog).findByRole("list", { name: "Workloads to update" });
    expect(within(list).getAllByRole("listitem").filter((li) => li.parentElement === list)).toHaveLength(1);
    expect(dialog).toHaveTextContent("nginx:1.27");
    expect(dialog).toHaveTextContent("111111111111 → 222222222222");
    expect(dialog).toHaveTextContent("A failed update is put back to the previous version when it had already started.");
    expect(dialog).toHaveTextContent("database migrations");
    await user.click(within(dialog).getByRole("button", { name: "Update 1 workload" }));
    expect(await screen.findByRole("dialog", { name: "Update web" })).toBeInTheDocument();
    expect(JSON.parse(String(b4Calls(fetch, "POST", "/api/hosts/local/updates/all")[0].body))).toEqual({
      items: [{ kind: "container", target: "web", digest: B4_REMOTE }],
    });
  });

  it("returns focus to the Review button when the dialog closes", async () => {
    api();
    renderPage();
    const user = userEvent.setup();
    const button = await screen.findByRole("button", { name: "Review web" });
    await user.click(button);
    await within(screen.getByRole("dialog")).findByRole("list", { name: "Workloads to update" });
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(button).toHaveFocus();
  });

  it("shows the server's plan beside the list, without BoxShip, and starts exactly that", async () => {
    const fetch = api();
    renderPage();
    const user = userEvent.setup();
    const list = await screen.findByRole("list", { name: "Workloads to update" });
    expect(within(list).getAllByRole("listitem").map((li) => li.querySelector(".font-semibold:not(.figures)")?.textContent)).toEqual(["web", "blogstack"]);
    expect(b4Calls(fetch, "POST", "/api/hosts/local/updates/all")).toHaveLength(0);
    await user.click(screen.getByRole("button", { name: "Update 2 workloads" }));
    await screen.findByRole("dialog", { name: "Update web" });
    expect(JSON.parse(String(b4Calls(fetch, "POST", "/api/hosts/local/updates/all")[0].body))).toEqual({
      items: [
        { kind: "container", target: "web", digest: B4_REMOTE },
        { kind: "stack", target: "blog", digest: B4_REMOTE },
      ],
    });
  });

  it("leaves out what is not ticked", async () => {
    const fetch = api();
    renderPage();
    const user = userEvent.setup();
    await screen.findByRole("button", { name: "Update 2 workloads" });
    const all = screen.getByRole("checkbox", { name: "All (2 of 2 ticked)" });
    await user.click(all);
    expect(screen.getByRole("button", { name: "Update 0 workloads" })).toBeDisabled();
    expect(screen.getByText("Tick a workload in the list to update it.")).toBeInTheDocument();
    await user.click(screen.getByRole("checkbox", { name: "Update stack blog" }));
    expect(screen.getByRole("checkbox", { name: "All (1 of 2 ticked)" })).toBePartiallyChecked();
    await user.click(screen.getByRole("button", { name: "Update 1 of 2 workloads" }));
    await vi.waitFor(() => expect(b4Calls(fetch, "POST", "/api/hosts/local/updates/all")).toHaveLength(1));
    expect(JSON.parse(String(b4Calls(fetch, "POST", "/api/hosts/local/updates/all")[0].body))).toEqual({ items: [{ kind: "stack", target: "blog", digest: B4_REMOTE }] });
  });

  it("shows the plan again when it changed before the start", async () => {
    const third = { kind: "container", target: "cache", digest: "sha256:" + "3".repeat(64), services: [] };
    let posts = 0;
    const fetch = api({
      plans: [plan, { ...plan, items: [...plan.items, third] }],
      onPost: (url) =>
        url.endsWith("/updates/all") && posts++ === 0 ? jsonResponse(409, { error: "the plan changed", code: "plan-changed" }) : undefined,
    });
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Update 2 workloads" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The updates changed since you opened this. Look at them again.");
    await user.click(await screen.findByRole("button", { name: "Update 3 workloads" }));
    await screen.findByRole("dialog", { name: "Update web" });
    const bodies = b4Calls(fetch, "POST", "/api/hosts/local/updates/all").map((c) => JSON.parse(String(c.body)));
    expect(bodies[0].items).toHaveLength(2);
    expect(bodies[1].items).toHaveLength(3);
  });

  it("warns when the server could not read every container", async () => {
    api({ plans: [{ ...plan, incomplete: true, unreadable: ["db", "cache"] }] });
    renderPage();
    expect(await screen.findByRole("note")).toHaveTextContent("Could not read 2 containers on this host; the list may be incomplete.");
  });

  it("lets an administrator turn automatic updates on (after a confirmation) and off", async () => {
    const autoWeb = b4Target({
      containers: [{ ...web.containers[0], auto: true, autoFailedAt: "2026-12-01T10:00:00Z" }],
    });
    const fetch = api({ targets: [autoWeb, blog, self, pinned] });
    renderPage("/hosts/local/updates?tab=all", true);
    const user = userEvent.setup();

    const webAuto = await screen.findByRole("checkbox", { name: "Update web automatically" });
    const stackAuto = screen.getByRole("checkbox", { name: "Update stack blog automatically" });
    expect(webAuto).toBeChecked();
    expect(stackAuto).not.toBeChecked();
    expect(screen.getByText(/automatic update to this version failed/)).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Update boxship automatically" })).not.toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Update cache automatically" })).not.toBeInTheDocument();

    // Turning on asks first; an update is waiting, so it says it installs now.
    await user.click(stackAuto);
    expect(b4Calls(fetch, "PUT", "/api/hosts/local/updates/auto")).toHaveLength(0);
    const dialog = screen.getByRole("dialog", { name: "Update stack blog automatically?" });
    expect(dialog).toHaveTextContent(/installed right away/);
    await user.click(within(dialog).getByRole("button", { name: "Enable and update now" }));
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

  it("says Turn on when nothing waits for the workload", async () => {
    api({ targets: [b4Target({ status: "current", remoteDigest: undefined })] });
    renderPage("/hosts/local/updates?tab=all", true);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("checkbox", { name: "Update web automatically" }));
    expect(within(screen.getByRole("dialog")).getByRole("button", { name: "Turn on" })).toBeInTheDocument();
    expect(screen.getByRole("dialog")).not.toHaveTextContent(/installed right away/);
  });

  it("shows other users which updates are automatic, without the switch", async () => {
    api({ targets: [b4Target({ containers: [{ ...web.containers[0], auto: true }] }), blog] });
    renderPage();
    await screen.findByRole("link", { name: "web" });
    expect(screen.getByRole("columnheader", { name: "Auto" })).toBeInTheDocument();
    expect(within(rowOf("web")).getByText("On")).toBeInTheDocument();
    expect(within(rowOf("blog")).getByText("Off")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: /automatically/ })).not.toBeInTheDocument();
  });

  it("tells when an automatic workload will update and how its last automatic update went", async () => {
    api({
      targets: [b4Target({ containers: [{ ...web.containers[0], auto: true }] }), blog],
      jobs: [
        b4Job({
          id: "3333333333333333",
          kind: "host-all",
          target: "local",
          status: "done",
          steps: [{ at: "2026-12-01T10:00:00Z", level: "info", text: "Automatic update of 1 item" }],
          items: [{ kind: "container", target: "web", status: "done" }],
        }),
      ],
    });
    renderPage();
    expect(await screen.findByText(/^Updates automatically at the next scheduled check \(.+\)\.$/)).toBeInTheDocument();
    expect(await screen.findByText(/^Last automatic update: Done \(/)).toBeInTheDocument();
  });

  it("ignores a version and shows it again from the disclosure", async () => {
    const fetch = api();
    renderPage("/hosts/local/updates?tab=all");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Show details of web" }));
    await user.click(screen.getByRole("button", { name: "Ignore this version of nginx:1.27" }));
    expect(JSON.parse(String(b4Calls(fetch, "POST", "/api/hosts/local/updates/ignore")[0].body))).toEqual({
      imageRef: "docker.io/library/nginx:1.27",
      digest: B4_REMOTE,
    });
    await user.click(screen.getByRole("button", { name: "Show details of tool" }));
    await user.click(screen.getByRole("button", { name: "Show updates of alpine:3 again" }));
    await vi.waitFor(() => expect(b4Calls(fetch, "DELETE", "/api/hosts/local/updates/ignore")).toHaveLength(1));
  });

  it("rolls back from the disclosure after a confirmation", async () => {
    const updated = b4Target({
      status: "current",
      remoteDigest: undefined,
      rollback: { id: 1, oldImageId: "sha256:" + "9".repeat(64), newImageId: "sha256:" + "b".repeat(64), tag: "boxship-rollback:c.web", at: "2026-12-01T10:00:00Z", expires: "2026-12-08T10:00:00Z" },
    });
    const fetch = api({ targets: [updated] });
    renderPage("/hosts/local/updates?tab=all");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Show details of web" }));
    expect(screen.getByText(/The previous image is kept until/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Roll back web" }));
    await user.click(within(screen.getByRole("dialog", { name: "Roll back web?" })).getByRole("button", { name: "Roll back" }));
    await screen.findByRole("dialog", { name: "Update web" });
    expect(b4Calls(fetch, "POST", `/api/hosts/local/containers/${"a".repeat(64)}/rollback`)).toHaveLength(1);
  });

  it("names the services a stack rollback takes back", async () => {
    const db = b4Target({
      status: "current",
      remoteDigest: undefined,
      imageRef: "docker.io/library/postgres:17",
      containers: [{ id: "c".repeat(64), name: "blog-db-1", stack: "blog", service: "db", managed: true, protected: false, state: "running" }],
    });
    const fetch = api({ targets: [db], stackRollbacks: [b4StackRollback(["backup", "db"])] });
    renderPage("/hosts/local/updates?tab=all");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /Show services/ }));
    await user.click(screen.getByRole("button", { name: "Roll back stack blog" }));
    const dialog = screen.getByRole("dialog", { name: "Roll back stack blog?" });
    expect(within(dialog).getAllByRole("listitem").map((li) => li.textContent?.split(" ")[0])).toEqual(["backup", "db"]);
    await user.click(within(dialog).getByRole("button", { name: "Roll back" }));
    await vi.waitFor(() => expect(b4Calls(fetch, "POST", "/api/hosts/local/stacks/blog/rollback")).toHaveLength(1));
    expect(JSON.parse(String(b4Calls(fetch, "POST", "/api/hosts/local/stacks/blog/rollback")[0].body))).toEqual({ services: ["backup", "db"] });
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
    renderPage("/hosts/local/updates?tab=all");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Show details of tool" }));
    await user.click(screen.getByRole("button", { name: "Check alpine:3 now" }));
    await vi.waitFor(() => expect(b4Calls(fetch, "POST", "/api/hosts/local/updates/check-image")).toHaveLength(1));
    const [, init] = fetch.mock.calls.find(([u]) => String(u).endsWith("/updates/check-image"))!;
    expect(JSON.parse(String(init?.body))).toEqual({ imageRef: "docker.io/library/alpine:3" });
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
    renderPage("/hosts/local/updates?tab=all");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Show details of tool" }));
    await user.click(screen.getByRole("button", { name: "Check alpine:3 now" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("alpine:3 was checked a moment ago.");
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

  it("shows a running job's progress and blocks new updates", async () => {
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
    expect(screen.getByText(/is running on this host/)).toBeInTheDocument();
    await screen.findByRole("link", { name: "web" });
    expect(await screen.findByRole("button", { name: /^Update \d+ workload/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Review web" })).toBeDisabled();
  });

  it("lists the host's jobs on History with who, outcome counts and changes", async () => {
    api({
      jobs: [
        b4Job({
          id: B4_JOB,
          kind: "host-all",
          target: "local",
          status: "failed",
          startedBy: 1,
          error: "stopped at app",
          items: [
            { kind: "container", target: "web", status: "done", previousImage: "sha256:" + "1".repeat(64), newImage: "sha256:" + "2".repeat(64) },
            { kind: "container", target: "app", status: "failed", error: "edit lock busy" },
            { kind: "stack", target: "blog", status: "rolled-back", services: [{ service: "db", previousImage: "sha256:" + "3".repeat(64) }] },
            { kind: "container", target: "tool", status: "skipped" },
          ],
        }),
        b4Job({ id: "4444444444444444", status: "done", startedBy: 2 }),
      ],
    });
    renderPage("/hosts/local/updates?tab=history", true);
    const history = await screen.findByRole("list", { name: "Update history" });
    const jobs = within(history).getAllByRole("listitem").filter((li) => li.parentElement === history);
    expect(jobs[0]).toHaveTextContent("Update all");
    expect(jobs[0]).toHaveTextContent("By you");
    expect(jobs[0]).toHaveTextContent("1 updated · 1 failed · 1 restored · 1 skipped");
    expect(within(jobs[0]).getAllByText("Failed").length).toBeGreaterThan(0);
    expect(jobs[0]).toHaveTextContent("111111111111 → 222222222222");
    expect(jobs[0]).toHaveTextContent("Restored");
    expect(await within(history).findByText(/By Mona/)).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(within(jobs[0]).getByRole("button", { name: "See what happened to app" }));
    expect(await screen.findByRole("dialog", { name: "Update web" })).toBeInTheDocument();
  });

  it("keeps an offline host's results but disables checks and updates", async () => {
    api({ hostStatus: "offline" });
    renderPage();
    expect(await screen.findByText(/This host is not connected/)).toBeInTheDocument();
    await screen.findByRole("link", { name: "web" });
    expect(screen.getByRole("button", { name: "Check now" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Review web" })).toBeDisabled();
  });

  it("shows load errors", async () => {
    mockFetch((url) =>
      url === "/api/hosts/local/updates" ? jsonResponse(500, { error: "database is locked" }) : jsonResponse(200, []),
    );
    renderPage();
    expect(await screen.findByText("Database is locked.")).toBeInTheDocument();
  });

  it("says when nothing was checked yet", async () => {
    api({ targets: [] });
    renderPage();
    expect(await screen.findByText(/Nothing checked yet/)).toBeInTheDocument();
    // Nothing to review: the button is not there at all.
    expect(screen.queryByRole("button", { name: /^Review/ })).not.toBeInTheDocument();
  });

  it("words a check's result per workload", () => {
    const autoWeb = b4Target({ containers: [{ ...web.containers[0], auto: true }] });
    expect(checkResultText([autoWeb, blog], "Dec 14, 9:00 PM")).toBe(
      "Check finished. 2 workloads ready · 1 automatic. Nothing was updated: review the updates when you are ready. The automatic one updates at the next scheduled check (Dec 14, 9:00 PM).",
    );
    expect(checkResultText([pinned])).toBe("Check finished. Everything that can be checked is up to date.");
    expect(checkResultText([self])).toBe("Check finished. Everything that can be checked is up to date.");
  });
});
