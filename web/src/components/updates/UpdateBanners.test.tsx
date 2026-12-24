import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { StackRollback, UpdateJob, UpdateTarget } from "../../api/types";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";
import { b4Calls, b4HostUpdates, b4Job, b4StackRollback, b4Target, B4_ID_DB, B4_ID_SELF, B4_ID_WEB, B4_JOB, B4_REMOTE } from "./updatesFixtures";
import { ContainerUpdateBanner } from "./ContainerUpdateBanner";
import { StackUpdateBanner } from "./StackUpdateBanner";
import { UpdateJobDialog } from "./UpdateJobDialog";

afterEach(() => vi.unstubAllGlobals());

const rollback = {
  id: 3,
  oldImageId: "sha256:" + "0".repeat(64),
  newImageId: "sha256:" + "b".repeat(64),
  tag: "boxship-rollback:c.web",
  at: "2026-12-01T09:00:00Z",
  expires: "2026-12-08T09:00:00Z",
};

/** Answers the host's targets, starts jobs (202) and serves the job's states in turn. */
function api(targets: UpdateTarget[], jobs: UpdateJob[] = [b4Job()], fail?: { status: number; body: unknown }, stackRollbacks: StackRollback[] = []) {
  let n = 0;
  return mockFetch((url, init) => {
    const method = init.method ?? "GET";
    if (url === "/api/hosts/local/updates") return jsonResponse(200, { ...b4HostUpdates(targets), stackRollbacks });
    if (url === `/api/updates/jobs/${B4_JOB}`) return jsonResponse(200, jobs[Math.min(n++, jobs.length - 1)]);
    if (method !== "GET") {
      if (fail) return jsonResponse(fail.status, fail.body);
      if (url.endsWith("/ignore") || method === "DELETE") return jsonResponse(204);
      return jsonResponse(202, { jobId: B4_JOB });
    }
    return jsonResponse(404, { error: "not found" });
  });
}

function renderContainer(isProtected = false, id = B4_ID_WEB) {
  return renderWithProviders(
    <ContainerUpdateBanner hostId="local" containerId={id} containerName="web" isProtected={isProtected} />,
  );
}

describe("ContainerUpdateBanner", () => {
  it("offers Update and starts the job with the digest that was shown", async () => {
    const fetch = api([b4Target()], [b4Job(), b4Job({ status: "done", endedAt: "2026-12-01T10:01:00Z" })]);
    renderContainer();
    expect(await screen.findByText(/A newer image is available for/)).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Update" }));
    const dialog = screen.getByRole("dialog", { name: "Update web?" });
    expect(dialog).toHaveTextContent(/Data in volumes is kept/);
    await user.click(within(dialog).getByRole("button", { name: "Update" }));

    const job = await screen.findByRole("dialog", { name: "Update web" });
    expect(within(job).getByText("Pulling nginx@sha256:2222")).toBeInTheDocument();
    const [post] = b4Calls(fetch, "POST", `/api/hosts/local/containers/${B4_ID_WEB}/update`);
    expect(JSON.parse(String(post.body))).toEqual({ digest: B4_REMOTE });
    expect(await within(job).findByText(/Updated: the new image runs/, undefined, { timeout: 3000 })).toBeInTheDocument();
  });

  it("says when a newer image is already downloaded", async () => {
    api([b4Target({ status: "pulled" })]);
    renderContainer();
    expect(await screen.findByText(/is already on this host/)).toBeInTheDocument();
  });

  it("offers Roll back while the previous image is kept", async () => {
    const fetch = api([b4Target({ status: "current", rollback })]);
    renderContainer();
    expect(await screen.findByText(/The previous image is kept until/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Update" })).not.toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Roll back" }));
    await user.click(within(screen.getByRole("dialog", { name: "Roll back web?" })).getByRole("button", { name: "Roll back" }));
    expect(await screen.findByRole("dialog", { name: "Update web" })).toBeInTheDocument();
    expect(b4Calls(fetch, "POST", `/api/hosts/local/containers/${B4_ID_WEB}/rollback`)).toHaveLength(1);
  });

  it("sends BoxShip's own container to Settings", async () => {
    const fetch = api([
      b4Target({ containers: [{ id: B4_ID_SELF, name: "boxship", managed: false, protected: true, state: "running" }] }),
    ]);
    renderContainer(true, B4_ID_SELF);
    expect(await screen.findByRole("link", { name: "Settings → Maintenance" })).toHaveAttribute("href", "/settings/updates");
    expect(screen.getByRole("status")).toHaveTextContent(
      "A newer BoxShip image is available. BoxShip updates itself from Settings → Maintenance (administrators).",
    );
    expect(screen.queryByRole("button", { name: "Update" })).not.toBeInTheDocument();
    expect(fetch.mock.calls.every(([, i]) => (i?.method ?? "GET") === "GET")).toBe(true);
  });

  it("explains a 409 when another update runs", async () => {
    api([b4Target()], [], { status: 409, body: { error: "an update is already running on this host" } });
    renderContainer();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Update" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Update" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("An update is already running on this host");
  });

  it("offers Update anyway when dependants need force", async () => {
    const fetch = api([b4Target()], [], { status: 409, body: { error: "app depends on web.", field: "force" } });
    renderContainer();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Update" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Update" }));
    await user.click(await screen.findByRole("button", { name: "Update anyway" }));
    const posts = b4Calls(fetch, "POST", `/api/hosts/local/containers/${B4_ID_WEB}/update`);
    expect(posts).toHaveLength(2);
    expect(JSON.parse(String(posts[1].body))).toEqual({ digest: B4_REMOTE, force: true });
  });

  it("renders nothing when current or not checked", async () => {
    const fetch = api([b4Target({ status: "current" })]);
    const { container } = renderContainer();
    await vi.waitFor(() => expect(fetch).toHaveBeenCalled());
    expect(container).toBeEmptyDOMElement();
  });
});

const blog = (over: Partial<UpdateTarget> = {}) =>
  b4Target({
    imageRef: "docker.io/library/postgres:17",
    containers: [{ id: B4_ID_DB, name: "blog-db-1", stack: "blog", service: "db", managed: true, protected: false, state: "running" }],
    ...over,
  });

describe("StackUpdateBanner", () => {
  it("lists the services and updates exactly those", async () => {
    const fetch = api([blog()]);
    renderWithProviders(<StackUpdateBanner hostId="local" stack="blog" changed={false} />);
    expect(await screen.findByText(/A newer image is available for/)).toHaveTextContent("db (postgres:17)");
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Update stack" }));
    await user.click(within(screen.getByRole("dialog", { name: "Update stack blog?" })).getByRole("button", { name: "Update stack" }));
    expect(await screen.findByRole("dialog", { name: "Update web" })).toBeInTheDocument();
    const [post] = b4Calls(fetch, "POST", "/api/hosts/local/stacks/blog/update");
    expect(JSON.parse(String(post.body))).toEqual({ services: { db: B4_REMOTE } });
  });

  it("is disabled with the reason while changes are not deployed", async () => {
    api([blog()]);
    renderWithProviders(<StackUpdateBanner hostId="local" stack="blog" changed />);
    const button = await screen.findByRole("button", { name: "Update stack" });
    expect(button).toBeDisabled();
    expect(button).toHaveAccessibleDescription(/Deploy or discard the undeployed changes first/);
  });

  it("offers Roll back after an update and names exactly the services that go back", async () => {
    // web was updated too, but earlier: only db goes back.
    const web = blog({
      status: "current",
      imageRef: "docker.io/library/nginx:1.27",
      containers: [{ id: B4_ID_WEB, name: "blog-web-1", stack: "blog", service: "web", managed: true, protected: false, state: "running" }],
      rollback,
    });
    const fetch = api([blog({ status: "current" }), web], undefined, undefined, [b4StackRollback(["db"])]);
    renderWithProviders(<StackUpdateBanner hostId="local" stack="blog" changed={false} />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Roll back" }));
    const items = within(screen.getByRole("list", { name: "Services that go back" })).getAllByRole("listitem");
    expect(items).toHaveLength(1);
    expect(items[0]).toHaveTextContent("db postgres:17: bbbbbbbbbbbb → 000000000000");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Roll back" }));
    await screen.findByRole("dialog", { name: "Update web" });
    const [post] = b4Calls(fetch, "POST", "/api/hosts/local/stacks/blog/rollback");
    expect(JSON.parse(String(post.body))).toEqual({ services: ["db"] });
  });

  it("ignores other stacks", async () => {
    const fetch = api([blog()]);
    const { container } = renderWithProviders(<StackUpdateBanner hostId="local" stack="other" changed={false} />);
    await vi.waitFor(() => expect(fetch).toHaveBeenCalled());
    expect(container).toBeEmptyDOMElement();
  });
});

describe("UpdateJobDialog", () => {
  it("explains a rollback: the previous container runs again, data is not rolled back", async () => {
    api([], [b4Job({ status: "rolled-back", error: "container exited (code 1)", steps: [
      { at: "2026-12-01T10:00:00Z", level: "info", text: "Recreating web" },
      { at: "2026-12-01T10:00:05Z", level: "error", text: "web exited" },
    ] })]);
    renderWithProviders(<UpdateJobDialog jobId={B4_JOB} onClose={() => {}} />);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The update did not work and was rolled back.");
    expect(alert).toHaveTextContent("container exited (code 1)");
    expect(alert).toHaveTextContent("The previous container is running again");
    expect(alert).toHaveTextContent("Data in volumes and bind mounts is never rolled back.");
    expect(screen.getByText("web exited")).toBeInTheDocument();
    expect(screen.getByText("Rolled back")).toBeInTheDocument();
  });

  it("shows each target of an update-all job", async () => {
    api([], [b4Job({ kind: "host-all", target: "local", status: "failed", error: "stopped at blog", items: [
      { kind: "container", target: "web", status: "done" },
      { kind: "stack", target: "blog", status: "rolled-back", error: "db unhealthy" },
      { kind: "container", target: "zeta", status: "skipped" },
    ] })]);
    renderWithProviders(<UpdateJobDialog jobId={B4_JOB} onClose={() => {}} />);
    const list = await screen.findByRole("list", { name: "Targets" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(3);
    expect(items[0]).toHaveTextContent(/^1\.web.*Done$/);
    expect(items[1]).toHaveTextContent(/^2\.blog\(db unhealthy\).*Rolled back$/);
    expect(items[2]).toHaveTextContent(/^3\.zeta.*Skipped$/);
    expect(screen.getByRole("alert")).toHaveTextContent("Stopped at the first failure: stopped at blog");
  });

  it("derives the headline from every item and shows each change", async () => {
    api([], [b4Job({ kind: "host-all", target: "local", status: "rolled-back", error: "stopped at db", items: [
      { kind: "container", target: "web", status: "failed", error: "edit lock busy" },
      { kind: "container", target: "db", status: "rolled-back", previousImage: "sha256:" + "1".repeat(64), newImage: "sha256:" + "2".repeat(64) },
    ] })]);
    renderWithProviders(<UpdateJobDialog jobId={B4_JOB} onClose={() => {}} />);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("1 failed · 1 restored");
    // The header says Failed, not the job's own "rolled-back".
    expect(within(screen.getByRole("dialog")).getAllByText("Failed").length).toBeGreaterThan(0);
    expect(screen.getByRole("list", { name: "Changes of db" })).toHaveTextContent("111111111111 → 222222222222");
  });

  it("shows how far a running update is", async () => {
    api([], [b4Job({ progress: { step: 1, steps: 3, label: "Downloading the new image", percent: 60, doneBytes: 62914560, totalBytes: 104857600 } })]);
    renderWithProviders(<UpdateJobDialog jobId={B4_JOB} onClose={() => {}} />);
    const bar = await screen.findByRole("progressbar", { name: "Update progress" });
    expect(bar).toHaveAttribute("aria-valuenow", "20");
    expect(screen.getByText(/Step 1 of 3 · Downloading the new image/)).toBeInTheDocument();
    expect(screen.getByText(/60 MiB downloaded/)).toBeInTheDocument();
    expect(screen.getByText("20%")).toBeInTheDocument();
  });

  it("counts finished targets of an update-all job", async () => {
    api([], [b4Job({ kind: "host-all", target: "local", items: [
      { kind: "container", target: "web", status: "done" },
      { kind: "container", target: "db", status: "running" },
    ], progress: { step: 2, steps: 3, label: "Replacing the container" } })]);
    renderWithProviders(<UpdateJobDialog jobId={B4_JOB} onClose={() => {}} />);
    const bar = await screen.findByRole("progressbar", { name: "Update progress" });
    expect(bar).toHaveAttribute("aria-valuenow", "67");
    expect(screen.getByText(/Item 2 of 2 · Step 2 of 3 · Replacing the container/)).toBeInTheDocument();
  });

  it("has no progress bar once the job ended", async () => {
    api([], [b4Job({ status: "done" })]);
    renderWithProviders(<UpdateJobDialog jobId={B4_JOB} onClose={() => {}} />);
    expect(await screen.findByRole("status")).toHaveTextContent("Updated");
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  });

  it("closes while running and says the job continues", async () => {
    const onClose = vi.fn();
    api([], [b4Job()]);
    renderWithProviders(<UpdateJobDialog jobId={B4_JOB} onClose={onClose} />);
    expect(await screen.findByText("Closing this keeps the update running.")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });
});
