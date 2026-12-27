import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { AuthProvider } from "../auth/AuthProvider";
import { ServerSettingsPage } from "./ServerSettingsPage";
import { SERVER_GROUPS } from "../components/serverSettingsGroups";
import { groupAnchor } from "../components/SettingsList";
import { ToastArea } from "../components/ToastArea";
import { jsonResponse, mockFetch, refetchAll, renderWithProviders, sentOf } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

const defaults = {
  sessionTtlHours: 168, sessionMaxDays: 30, loginMaxFailures: 5, loginWindowMinutes: 15, logLevel: "info",
  uploadLimitMb: 2048, volumeDownloadLimitMb: 10, consoleIdleMinutes: 30, agentJoinTokenHours: 24,
  stackDeployTimeoutMinutes: 15, stackFileLimitKb: 512, templatesUrl: "", templateCacheMinutes: 60,
  fetchPrivateNetworks: false,
  metricsEnabled: true, metricsIntervalSeconds: 60, metricsRetentionHours: 24, metricsMaxContainersPerHost: 100,
  metricsLiveSeconds: 2, metricsDiskMinutes: 10,
  updatesCheckEnabled: true, updatesCheckHours: 6, updatesHubThroughEngine: false, updatesHealthSeconds: 60,
  updatesStableSeconds: 10, updatesKeepRollbackDays: 7, selfUpdateDownload: true, selfUpdateHealthSeconds: 120,
};
const bounds = {
  sessionTtlHours: [1, 720], sessionMaxDays: [1, 365], loginMaxFailures: [3, 100], loginWindowMinutes: [1, 1440],
  uploadLimitMb: [1, 65536], volumeDownloadLimitMb: [1, 1024], consoleIdleMinutes: [0, 1440],
  agentJoinTokenHours: [1, 168],
  stackDeployTimeoutMinutes: [1, 120], stackFileLimitKb: [16, 4096], templateCacheMinutes: [0, 1440],
  metricsIntervalSeconds: [15, 600], metricsRetentionHours: [1, 168], metricsMaxContainersPerHost: [0, 500],
  metricsLiveSeconds: [1, 30], metricsDiskMinutes: [0, 1440],
  updatesCheckHours: [1, 168], updatesHealthSeconds: [10, 600], updatesStableSeconds: [0, 120],
  updatesKeepRollbackDays: [0, 90], selfUpdateHealthSeconds: [30, 600],
};
const response = (values: typeof defaults) => ({ values, defaults, bounds, logLevels: ["debug", "info", "warn", "error"] });

/** What another admin saved meanwhile. */
let others: Partial<typeof defaults> = {};
afterEach(() => (others = {}));

function renderPage(put: (body: typeof defaults) => Response, isAdmin = true, del?: () => Response) {
  const fetchFn = mockFetch((url, init) => {
    // Like the server: fields the body leaves out keep their value.
    const current = { ...defaults, sessionTtlHours: 24, ...others };
    if (url === "/api/metrics" && init.method === "DELETE") return del ? del() : new Response(null, { status: 204 });
    if (url === "/api/auth/me") return jsonResponse(200, { user: { id: 1, username: "admin", isAdmin }, csrfToken: "t" });
    if (url === "/api/settings/server" && init.method === "PUT") return put({ ...current, ...JSON.parse(String(init.body)) });
    if (url === "/api/settings/server") return jsonResponse(200, response(current));
    return jsonResponse(404, { error: "not found" });
  });
  renderWithProviders(
    <AuthProvider>
      <Routes>
        <Route path="/settings/server" element={<ServerSettingsPage />} />
      </Routes>
      <ToastArea />
    </AuthProvider>,
    "/settings/server",
  );
  return fetchFn;
}

describe("ServerSettingsPage", () => {
  it("has a group for every entry that the settings menu lists under Server", async () => {
    renderPage((b) => jsonResponse(200, response(b)));
    await screen.findByRole("spinbutton", { name: "Session length" });
    expect(screen.getAllByRole("group").map((g) => g.id).filter(Boolean)).toEqual(SERVER_GROUPS.map(groupAnchor));
  });

  it("renders values; the save bar shows only after a change", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const ttl = await screen.findByRole("spinbutton", { name: "Session length" });
    expect(ttl).toHaveValue(24);
    expect(screen.getByText(/1–720 hours/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();

    await user.clear(ttl);
    await user.type(ttl, "12");
    const save = screen.getByRole("button", { name: "Save" });
    expect(save).toBeEnabled();
    await user.click(save);

    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const put = fetchFn.mock.calls.find(([, init]) => init?.method === "PUT")!;
    expect(sentOf(put[1]!.body)).toEqual({ sessionTtlHours: 12 });
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("shows the server's field error under the right input", async () => {
    renderPage(() => jsonResponse(400, { error: "must be between 3 and 100", field: "loginMaxFailures" }));
    const user = userEvent.setup();
    await user.selectOptions(await screen.findByRole("combobox", { name: "Log level" }), "debug");
    await user.click(screen.getByRole("button", { name: "Save" }));
    const input = screen.getByRole("spinbutton", { name: "Failed sign-ins allowed" });
    expect(await screen.findByText("must be between 3 and 100")).toBeInTheDocument();
    expect(input).toHaveAttribute("aria-invalid", "true");
  });

  it("checks bounds before sending", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const upload = await screen.findByRole("spinbutton", { name: /Upload size/ });
    await user.clear(upload);
    await user.type(upload, "0");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("must be between 1 and 65536")).toBeInTheDocument();
    expect(fetchFn.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(false);
  });

  it("Reset to defaults fills the defaults", async () => {
    renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    expect(await screen.findByRole("spinbutton", { name: "Session length" })).toHaveValue(24);
    await user.click(screen.getByRole("button", { name: "Reset to defaults" }));
    expect(screen.getByRole("spinbutton", { name: "Session length" })).toHaveValue(168);
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
  });

  it("edits the join-token lifetime in the Hosts card", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const field = await screen.findByRole("spinbutton", { name: "Join token valid for" });
    expect(field).toHaveValue(24);
    expect(within(screen.getByRole("group", { name: "Hosts" })).getByText(/1–168 hours/)).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Hosts" })).toContainElement(field);
    await user.clear(field);
    await user.type(field, "200");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("must be between 1 and 168")).toBeInTheDocument();
    expect(fetchFn.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(false);
    await user.clear(field);
    await user.type(field, "48");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const put = fetchFn.mock.calls.find(([, init]) => init?.method === "PUT")!;
    expect(sentOf(put[1]!.body).agentJoinTokenHours).toBe(48);
  });

  it("shows the Stacks card and checks its bounds", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const timeout = await screen.findByRole("spinbutton", { name: "Stack operation timeout" });
    const size = screen.getByRole("spinbutton", { name: "Stack file size" });
    const card = screen.getByRole("group", { name: "Stacks" });
    expect(card).toContainElement(timeout);
    expect(card).toContainElement(size);
    expect(timeout).toHaveValue(15);
    expect(size).toHaveValue(512);
    expect(screen.getByText(/16–4096 KiB/)).toBeInTheDocument();
    await user.clear(size);
    await user.type(size, "8");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("must be between 16 and 4096")).toBeInTheDocument();
    expect(size).toHaveAttribute("aria-invalid", "true");
    expect(fetchFn.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(false);
    await user.clear(size);
    await user.type(size, "1024");
    await user.clear(timeout);
    await user.type(timeout, "30");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const put = fetchFn.mock.calls.find(([, init]) => init?.method === "PUT")!;
    expect(sentOf(put[1]!.body)).toEqual({ stackFileLimitKb: 1024, stackDeployTimeoutMinutes: 30 });
  });

  it("edits the App templates card; the list address must be https", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const card = await screen.findByRole("group", { name: "App templates" });
    const url = screen.getByRole("textbox", { name: "Template list address" });
    const cache = screen.getByRole("spinbutton", { name: "Keep the fetched list for" });
    const priv = screen.getByRole("checkbox", { name: /private networks/ });
    for (const el of [url, cache, priv]) expect(card).toContainElement(el);
    expect(url).toHaveValue("");
    expect(cache).toHaveValue(60);
    expect(priv).not.toBeChecked();

    await user.type(url, "http://templates.example.com/list.json");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("must be empty or an https:// address")).toBeInTheDocument();
    expect(url).toHaveAttribute("aria-invalid", "true");
    expect(fetchFn.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(false);

    await user.clear(url);
    await user.type(url, "https://templates.example.com/list.json");
    await user.clear(cache);
    await user.type(cache, "0");
    await user.click(priv);
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const put = fetchFn.mock.calls.find(([, init]) => init?.method === "PUT")!;
    expect(sentOf(put[1]!.body)).toMatchObject({
      templatesUrl: "https://templates.example.com/list.json",
      templateCacheMinutes: 0,
      fetchPrivateNetworks: true,
    });
  });

  it("shows the server's error for the list address under the field", async () => {
    renderPage(() => jsonResponse(400, { error: "templates address must not contain a user name or password", field: "templatesUrl" }));
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "Template list address" }), "https://u@x.example");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/must not contain a user name/)).toBeInTheDocument();
  });

  it("shows the Metrics card with bounds and a size estimate", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const card = await screen.findByRole("group", { name: "Metrics" });
    const enabled = screen.getByRole("checkbox", { name: "Keep metrics history" });
    const interval = screen.getByRole("spinbutton", { name: "Sample every" });
    const retention = screen.getByRole("spinbutton", { name: "Keep history for" });
    const cap = screen.getByRole("spinbutton", { name: "Containers per host" });
    const live = screen.getByRole("spinbutton", { name: "Live view refresh" });
    const disk = screen.getByRole("spinbutton", { name: "Check disk space every" });
    for (const el of [enabled, interval, retention, cap, live, disk]) expect(card).toContainElement(el);
    expect(enabled).toBeChecked();
    expect(interval).toHaveValue(60);
    expect(screen.getByText(/15–600 seconds/)).toBeInTheDocument();
    // 1440 samples × (120 + 30 × 100) bytes ≈ 4.3 MiB; with 100 containers ≈ 14 MiB.
    expect(card).toHaveTextContent("about 4.3 MiB per host with 30 containers, up to 14 MiB with 100");

    await user.clear(retention);
    await user.type(retention, "200");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("must be between 1 and 168")).toBeInTheDocument();
    expect(retention).toHaveAttribute("aria-invalid", "true");
    expect(fetchFn.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(false);

    await user.clear(retention);
    await user.type(retention, "48");
    await user.clear(cap);
    await user.type(cap, "0");
    expect(card).toHaveTextContent("per host with 0 containers");
    await user.click(enabled);
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const put = fetchFn.mock.calls.find(([, init]) => init?.method === "PUT")!;
    expect(sentOf(put[1]!.body)).toEqual({
      metricsEnabled: false,
      metricsRetentionHours: 48,
      metricsMaxContainersPerHost: 0,
    });
  });

  it("deletes the history after a confirmation", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Delete history" }));
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("Delete all metrics history?");
    expect(fetchFn.mock.calls.some(([u, init]) => String(u) === "/api/metrics" && init?.method === "DELETE")).toBe(false);
    await user.click(screen.getAllByRole("button", { name: "Delete history" }).at(-1)!);
    expect(await screen.findByText("History deleted.")).toBeInTheDocument();
    expect(fetchFn.mock.calls.some(([u, init]) => String(u) === "/api/metrics" && init?.method === "DELETE")).toBe(true);
  });

  it("shows the Image updates card; the Docker Hub switch states its cost", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const card = await screen.findByRole("group", { name: "Image updates" });
    const enabled = screen.getByRole("checkbox", { name: "Check for newer images" });
    const hours = screen.getByRole("spinbutton", { name: "Check every" });
    const health = screen.getByRole("spinbutton", { name: "Wait for an updated container" });
    const stable = screen.getByRole("spinbutton", { name: "Running time without a health check" });
    const keepSwitch = screen.getByRole("checkbox", { name: "Keep the previous version after an update" });
    const keep = screen.getByRole("spinbutton", { name: "Keep it for" });
    expect(keepSwitch).toBeChecked();
    expect(card).toContainElement(keepSwitch);
    const hub = screen.getByRole("checkbox", { name: /Ask Docker Hub through each host/ });
    for (const el of [enabled, hours, health, stable, keep, hub]) expect(card).toContainElement(el);
    expect(enabled).toBeChecked();
    expect(hub).not.toBeChecked();
    expect(hours).toHaveValue(6);
    expect(keep).toHaveValue(7);
    expect(within(card).getByText(/1–168 hours/)).toBeInTheDocument();
    expect(within(card).queryByRole("note")).not.toBeInTheDocument();
    await user.click(hub);
    expect(within(card).getByRole("note")).toHaveTextContent(/counts as a Docker Hub pull/);

    await user.clear(health);
    await user.type(health, "5");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("must be between 10 and 600")).toBeInTheDocument();
    expect(health).toHaveAttribute("aria-invalid", "true");
    expect(fetchFn.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(false);

    await user.clear(health);
    await user.type(health, "90");
    // Off: the previous version is deleted after an update (0 days) and the days field goes away.
    await user.click(keepSwitch);
    expect(keepSwitch).not.toBeChecked();
    expect(screen.queryByRole("spinbutton", { name: "Keep it for" })).not.toBeInTheDocument();
    expect(within(card).getByText(/deleted right after a successful update/)).toBeInTheDocument();
    await user.click(enabled);
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const put = fetchFn.mock.calls.find(([, init]) => init?.method === "PUT")!;
    expect(sentOf(put[1]!.body)).toMatchObject({
      updatesCheckEnabled: false,
      updatesHubThroughEngine: true,
      updatesHealthSeconds: 90,
      updatesKeepRollbackDays: 0,
    });
  });

  it("turns keeping the previous version back on with 7 days, and never allows 0 while on", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const keepSwitch = await screen.findByRole("checkbox", { name: "Keep the previous version after an update" });
    await user.clear(screen.getByRole("spinbutton", { name: "Keep it for" }));
    await user.type(screen.getByRole("spinbutton", { name: "Keep it for" }), "3");
    await user.click(keepSwitch); // off: 0 days
    expect(keepSwitch).not.toBeChecked();
    await user.click(keepSwitch); // on again: the default, not 0
    const keep = screen.getByRole("spinbutton", { name: "Keep it for" });
    expect(keep).toHaveValue(7);
    expect(keep).toHaveAttribute("min", "1");
    await user.clear(keep);
    await user.type(keep, "30");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const put = fetchFn.mock.calls.find(([, init]) => init?.method === "PUT")!;
    expect(sentOf(put[1]!.body)).toMatchObject({ updatesKeepRollbackDays: 30 });
  });

  it("shows the BoxShip updates card", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const card = await screen.findByRole("group", { name: "BoxShip updates" });
    const download = screen.getByRole("checkbox", { name: "Download new versions in the background" });
    const wait = screen.getByRole("spinbutton", { name: "Wait for the new version" });
    expect(card).toContainElement(download);
    expect(card).toContainElement(wait);
    expect(download).toBeChecked();
    expect(wait).toHaveValue(120);
    expect(within(card).getByText(/30–600 seconds/)).toBeInTheDocument();
    await user.clear(wait);
    await user.type(wait, "29");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("must be between 30 and 600")).toBeInTheDocument();
    await user.clear(wait);
    await user.type(wait, "300");
    await user.click(download);
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const put = fetchFn.mock.calls.find(([, init]) => init?.method === "PUT")!;
    expect(sentOf(put[1]!.body)).toMatchObject({ selfUpdateDownload: false, selfUpdateHealthSeconds: 300 });
  });

  it("is not available to non-admins", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)), false);
    expect(await screen.findByText(/Only administrators/)).toBeInTheDocument();
    expect(fetchFn.mock.calls.some(([u]) => String(u) === "/api/settings/server")).toBe(false);
  });

  it("shows what another admin saved and never sends it back", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const ttl = await screen.findByRole("spinbutton", { name: "Session length" });
    others = { updatesCheckEnabled: false };
    await refetchAll();
    expect(screen.getByRole("checkbox", { name: "Check for newer images" })).not.toBeChecked();
    expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
    await user.clear(ttl);
    await user.type(ttl, "12");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const put = fetchFn.mock.calls.find(([, init]) => init?.method === "PUT")!;
    expect(sentOf(put[1]!.body)).toEqual({ sessionTtlHours: 12 });
  });

  it("asks which value to keep when the same setting changed meanwhile", async () => {
    renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const ttl = await screen.findByRole("spinbutton", { name: "Session length" });
    await user.clear(ttl);
    await user.type(ttl, "12");
    others = { sessionTtlHours: 48 };
    await refetchAll();
    expect(ttl).toHaveValue(12);
    const banner = screen.getByRole("alert");
    expect(banner).toHaveTextContent("Session length");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.click(within(banner).getByRole("button", { name: "Keep mine" }));
    expect(ttl).toHaveValue(12);
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();

    others = { sessionTtlHours: 72 };
    await refetchAll();
    await user.click(screen.getByRole("button", { name: "Use the new values" }));
    expect(ttl).toHaveValue(72);
    expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
  });

  it("saves nothing when somebody was faster, and shows the new value with a choice", async () => {
    let first = true;
    const fetchFn = renderPage((b) => {
      if (!first) return jsonResponse(200, response(b));
      first = false;
      // Another admin's save arrived at the server just before this one.
      others = { sessionTtlHours: 48 };
      return jsonResponse(409, { error: "someone else changed this since you opened it: nothing was saved. Look at the new values and save again", code: "changed-meanwhile", fields: ["sessionTtlHours"] });
    });
    const user = userEvent.setup();
    const ttl = await screen.findByRole("spinbutton", { name: "Session length" });
    await user.clear(ttl);
    await user.type(ttl, "12");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Changed by someone else while you were editing")).toBeInTheDocument();
    expect(screen.queryByText("Settings saved.")).not.toBeInTheDocument();
    expect(ttl).toHaveValue(12);
    await user.click(screen.getByRole("button", { name: "Keep mine" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const puts = fetchFn.mock.calls.filter(([, init]) => init?.method === "PUT").map(([, init]) => (JSON.parse(String(init!.body)) as { base: { sessionTtlHours: number } }).base.sessionTtlHours);
    expect(puts.at(-1)).toBe(48);
  });

  it("keeps the typed values when a refresh fails", async () => {
    const fetchFn = renderPage((b) => jsonResponse(200, response(b)));
    const user = userEvent.setup();
    const ttl = await screen.findByRole("spinbutton", { name: "Session length" });
    await user.clear(ttl);
    await user.type(ttl, "12");
    fetchFn.mockImplementation(() => Promise.resolve(jsonResponse(500, { error: "database is locked" })));
    await refetchAll();
    expect(screen.getByRole("alert")).toHaveTextContent("Not refreshed: database is locked");
    expect(screen.getByRole("spinbutton", { name: "Session length" })).toHaveValue(12);
  });
});
