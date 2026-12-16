import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { AgentUpdate, SystemUpdate, UpdateJob } from "../../api/types";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";
import { B4AuthAs, b4Calls, b4Job, b4System, B4_JOB, B4_REMOTE } from "../../components/updates/b4Fixtures";
import { SELF_UPDATE_JOB_KEY } from "../../components/updates/RestartOverlay";
import { formatDate } from "../../format";
import { BoxShipUpdatesPage } from "./BoxShipUpdatesPage";

beforeEach(() => sessionStorage.clear());
afterEach(() => vi.unstubAllGlobals());

const agent = (over: Partial<AgentUpdate>): AgentUpdate => ({
  hostId: "aaaaaaaaaaaa",
  name: "nas",
  status: "online",
  version: "0.9.0",
  canUpdate: true,
  ...over,
});

const BACKUP = "backup-1.0.0-to-1.1.0-20261208T043934Z.db";
const backupList = (names: string[]) => ({
  folder: "/data/backups",
  backups: names.map((name) => ({ name, size: 2_621_440, createdAt: "2026-12-08T04:39:34Z" })),
});

function api(sys: SystemUpdate, job: UpdateJob = b4Job({ kind: "agent", target: "nas" }), backups: string[] = []) {
  let left = [...backups];
  return mockFetch((url, init) => {
    const method = init.method ?? "GET";
    if (url === "/api/system/backups" && method === "GET") return jsonResponse(200, backupList(left));
    if (url.startsWith("/api/system/backups/") && method === "DELETE") {
      left = left.filter((n) => url !== `/api/system/backups/${n}`);
      return new Response(null, { status: 204 });
    }
    if (url === "/api/system/update" && method === "GET") return jsonResponse(200, sys);
    if (url === "/api/settings/server") return jsonResponse(200, { values: { selfUpdateHealthSeconds: 120 } });
    if (url === `/api/updates/jobs/${B4_JOB}`) return jsonResponse(200, job);
    if (url === "/api/health") return jsonResponse(200, { status: "ok", version: sys.current.version });
    if (url === "/api/system/update/check") return jsonResponse(200, { status: "checked" });
    if (method === "POST") return jsonResponse(202, { jobId: B4_JOB });
    return jsonResponse(404, { error: "not found" });
  });
}

function renderPage(admin = true) {
  return renderWithProviders(
    <B4AuthAs admin={admin}>
      <BoxShipUpdatesPage />
    </B4AuthAs>,
    "/settings/updates",
  );
}

const available = { version: "1.1.0", digest: B4_REMOTE, downloaded: true, changelogUrl: "https://example.com/releases/tag/v1.1.0" };

describe("BoxShipUpdatesPage", () => {
  it("is for admins only", () => {
    const fetch = api(b4System());
    renderPage(false);
    expect(screen.getByRole("heading", { name: "BoxShip maintenance" })).toBeInTheDocument();
    expect(screen.getByText("Only administrators can update BoxShip.")).toBeInTheDocument();
    expect(fetch).not.toHaveBeenCalled();
  });

  it("explains when updating from the UI is not possible, with the manual command", async () => {
    api(b4System({ supported: false, reason: "BoxShip does not run in a container." }));
    renderPage();
    expect(await screen.findByText("Updating from here is not available.")).toBeInTheDocument();
    expect(screen.getByText("BoxShip does not run in a container.")).toBeInTheDocument();
    expect(screen.getByText("docker compose pull && docker compose up -d")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Update server" })).not.toBeInTheDocument();
  });

  it("shows the current version, up to date, and checks now", async () => {
    const fetch = api(b4System());
    renderPage();
    expect(await screen.findByText("1.0.0")).toBeInTheDocument();
    expect(screen.getByText("ghcr.io/fahed-alhammadi/boxship:latest")).toBeInTheDocument();
    expect(screen.getByText("Up to date")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Check now" }));
    expect(await screen.findByText("Checked just now.")).toBeInTheDocument();
    expect(b4Calls(fetch, "POST", "/api/system/update/check")).toHaveLength(1);
  });

  it("shows a version found by the check after one click", async () => {
    let found = false;
    mockFetch((url, init) => {
      const method = init.method ?? "GET";
      if (url === "/api/system/update" && method === "GET") return jsonResponse(200, b4System(found ? { available } : {}));
      if (url === "/api/settings/server") return jsonResponse(200, { values: {} });
      if (url === "/api/system/update/check") {
        found = true;
        return jsonResponse(200, { status: "checked" });
      }
      return jsonResponse(404, { error: "not found" });
    });
    renderPage();
    expect(await screen.findByText("Up to date")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Check now" }));
    expect(await screen.findByText("BoxShip 1.1.0 is available.")).toBeInTheDocument();
    expect(screen.queryByText("Checked just now.")).not.toBeInTheDocument();
  });

  it("says why when the check got no answer", async () => {
    mockFetch((url, init) => {
      const method = init.method ?? "GET";
      if (url === "/api/system/update" && method === "GET") return jsonResponse(200, b4System());
      if (url === "/api/settings/server") return jsonResponse(200, { values: {} });
      if (url === "/api/system/update/check") return jsonResponse(200, { status: "failed", error: "registry unreachable" });
      if (url === "/api/system/backups") return jsonResponse(200, backupList([]));
      return jsonResponse(404, { error: "not found" });
    });
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "Check now" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not check for a new version: registry unreachable");
    expect(screen.queryByText("Checked just now.")).not.toBeInTheDocument();
  });

  it("offers a downloaded version with its changelog and updates the server", async () => {
    const fetch = api(b4System({ available }));
    renderPage();
    expect(await screen.findByText("BoxShip 1.1.0 is available.")).toBeInTheDocument();
    expect(screen.getByText(/Downloaded and ready to install/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /What's new/ })).toHaveAttribute("href", available.changelogUrl);

    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Update server" }));
    const dialog = screen.getByRole("dialog", { name: "Update BoxShip to 1.1.0?" });
    expect(dialog).toHaveTextContent("you stay signed in");
    expect(within(dialog).getByRole("checkbox", { name: "Back up the database first" })).toBeChecked();
    expect(dialog).toHaveTextContent("the current one is restored automatically");
    await user.click(within(dialog).getByRole("button", { name: "Update server" }));

    expect(await screen.findByRole("alertdialog", { name: "Updating BoxShip…" })).toBeInTheDocument();
    expect(JSON.parse(String(b4Calls(fetch, "POST", "/api/system/update")[0].body))).toEqual({ digest: B4_REMOTE, backup: true });
  });

  it("updates the server without a backup when the admin turns it off", async () => {
    const fetch = api(b4System({ available }));
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Update server" }));
    const dialog = screen.getByRole("dialog", { name: "Update BoxShip to 1.1.0?" });
    await user.click(within(dialog).getByRole("checkbox", { name: "Back up the database first" }));
    expect(dialog).toHaveTextContent("No copy is made");
    await user.click(within(dialog).getByRole("button", { name: "Update server" }));
    expect(await screen.findByRole("alertdialog", { name: "Updating BoxShip…" })).toBeInTheDocument();
    expect(JSON.parse(String(b4Calls(fetch, "POST", "/api/system/update")[0].body))).toEqual({ digest: B4_REMOTE, backup: false });
  });

  it("lists the database backups with a download link and deletes one after confirming", async () => {
    const fetch = api(b4System(), undefined, [BACKUP]);
    renderPage();
    const section = (await screen.findByRole("group", { name: "Database backups" })) as HTMLElement;
    expect(await within(section).findByText(BACKUP)).toBeInTheDocument();
    expect(section).toHaveTextContent("/data/backups");
    expect(section).toHaveTextContent("2.5 MiB");
    const link = within(section).getByRole("link", { name: `Download ${BACKUP}` });
    expect(link).toHaveAttribute("href", `/api/system/backups/${BACKUP}`);
    expect(link).toHaveAttribute("download", BACKUP);

    const user = userEvent.setup();
    await user.click(within(section).getByRole("button", { name: `Delete ${BACKUP}` }));
    const dialog = screen.getByRole("dialog", { name: "Delete this backup?" });
    expect(dialog).toHaveTextContent("cannot be brought back");
    await user.click(within(dialog).getByRole("button", { name: "Delete backup" }));
    expect(await within(section).findByText(/No backups yet/)).toBeInTheDocument();
    expect(b4Calls(fetch, "DELETE", `/api/system/backups/${BACKUP}`)).toHaveLength(1);
  });

  it("says when the new version is not downloaded yet", async () => {
    api(b4System({ available: { ...available, downloaded: false } }));
    renderPage();
    expect(await screen.findByText(/Not downloaded yet/)).toBeInTheDocument();
  });

  it("shows a failed download apart from the offer, with the next try", async () => {
    const nextAttempt = "2026-12-16T10:15:00Z";
    api(
      b4System({
        available: { ...available, downloaded: false },
        download: { state: "failed", error: "pull: registry timeout", failures: 2, nextAttempt },
      }),
    );
    renderPage();
    expect(await screen.findByText("BoxShip 1.1.0 is available.")).toBeInTheDocument();
    const failed = screen.getByText("Download failed").closest("[role=status]") as HTMLElement;
    expect(failed).toHaveTextContent("pull: registry timeout");
    expect(failed).toHaveTextContent("Failed 2 times.");
    expect(failed).toHaveTextContent(`Next try at ${formatDate(nextAttempt)}.`);
    expect(screen.getByRole("button", { name: "Update server" })).toBeEnabled();
  });

  it("shows no download failure without one", async () => {
    api(b4System({ available: { ...available, downloaded: false } }));
    renderPage();
    expect(await screen.findByText(/Not downloaded yet/)).toBeInTheDocument();
    expect(screen.queryByText("Download failed")).not.toBeInTheDocument();
  });

  it("lists agents with reasons and hides Update all agents until the server is updated", async () => {
    api(
      b4System({
        available,
        agents: [agent({}), agent({ hostId: "bbbbbbbbbbbb", name: "pi", status: "offline", canUpdate: false, reason: "offline" })],
      }),
    );
    renderPage();
    const table = await screen.findByRole("table", { name: "Agent hosts and their BoxShip version" });
    expect(within(table).getByRole("button", { name: "Update agent on nas" })).toBeEnabled();
    // The badge says it; the same word is not repeated as the reason.
    expect(within(table).getAllByRole("row")[2]).toHaveTextContent(/^pi0\.9\.0Offline$/);
    expect(within(table).queryByRole("button", { name: "Update agent on pi" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Update all agents" })).not.toBeInTheDocument();
    expect(screen.getByText(/Update the server first/)).toBeInTheDocument();
  });

  it("updates one agent or all of them once the server runs the target version", async () => {
    const fetch = api(
      b4System({ agents: [agent({}), agent({ hostId: "bbbbbbbbbbbb", name: "pi" }), agent({ hostId: "c", name: "new", version: "1.0.0", canUpdate: false })] }),
    );
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Update all agents" }));
    const dialog = screen.getByRole("dialog", { name: "Update all agents?" });
    expect(within(dialog).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["nas", "pi"]);
    await user.click(within(dialog).getByRole("button", { name: "Update 2 agents" }));
    expect(await screen.findByRole("dialog", { name: "Update agent nas" })).toBeInTheDocument();
    expect(b4Calls(fetch, "POST", "/api/agents/update")).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Close" }));

    await user.click(screen.getByRole("button", { name: "Update agent on pi" }));
    await user.click(within(screen.getByRole("dialog", { name: "Update the agent on pi?" })).getByRole("button", { name: "Update agent" }));
    await screen.findByRole("dialog", { name: "Update agent nas" });
    expect(b4Calls(fetch, "POST", "/api/hosts/bbbbbbbbbbbb/agent/update")).toHaveLength(1);
    const table = screen.getByRole("table", { name: "Agent hosts and their BoxShip version" });
    expect(within(within(table).getAllByRole("row")[3]).getByText("Up to date")).toBeInTheDocument();
  });

  it("shows a 409 when another BoxShip update runs", async () => {
    mockFetch((url, init) =>
      init.method === "POST"
        ? jsonResponse(409, { error: "a BoxShip update is running" })
        : url === "/api/system/update"
          ? jsonResponse(200, b4System({ available }))
          : url === "/api/system/backups"
            ? jsonResponse(200, backupList([]))
            : jsonResponse(404, {}),
    );
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Update server" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Update server" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("a BoxShip update is running");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("after the restart, shows the result of the update", async () => {
    sessionStorage.setItem(SELF_UPDATE_JOB_KEY, B4_JOB);
    api(b4System({ current: { version: "1.1.0" } }), b4Job({ kind: "server", status: "done" }));
    renderPage();
    expect(await screen.findByText("Updated to BoxShip 1.1.0.")).toBeInTheDocument();
    expect(sessionStorage.getItem(SELF_UPDATE_JOB_KEY)).toBeNull();
  });

  it("after the restart, explains a rollback", async () => {
    sessionStorage.setItem(SELF_UPDATE_JOB_KEY, B4_JOB);
    api(b4System(), b4Job({ kind: "server", status: "rolled-back", error: "the new version was not healthy" }));
    renderPage();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The update was rolled back: the new version was not healthy");
    expect(alert).toHaveTextContent("BoxShip 1.0.0 is running.");
    // The fixture job has no "Database backed up" step: the alert does not claim one.
    expect(alert).not.toHaveTextContent("backed up");
  });

  it("shows load errors", async () => {
    mockFetch(() => jsonResponse(503, { error: "updates are not available" }));
    renderPage();
    expect(await screen.findByText("updates are not available")).toBeInTheDocument();
  });

  it("checks all hosts for image updates on request", async () => {
    const fetch = api(b4System());
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "Check all hosts now" }));
    expect(await screen.findByText("Started.")).toBeInTheDocument();
    expect(b4Calls(fetch, "POST", "/api/updates/check")).toHaveLength(1);
  });
});

