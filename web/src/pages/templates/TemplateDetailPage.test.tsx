import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useLocation } from "react-router";
import { TemplateDetailPage, suggestStackName } from "./TemplateDetailPage";
import { nginxTemplate, templatesResponse, wordpressTemplate } from "./fixtures";
import type { Template } from "../../api/types";
import { jsonResponse, mockFetch, renderWithProviders, type Handler } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

function ShowState() {
  const location = useLocation();
  return <pre data-testid="state">{JSON.stringify({ path: location.pathname, state: location.state })}</pre>;
}

function renderAt(id: string, extra?: Handler, list: Template[] = [nginxTemplate, wordpressTemplate]) {
  const fetchFn = mockFetch((url, init) => {
    if (url === "/api/templates") return jsonResponse(200, templatesResponse(list));
    return extra?.(url, init) ?? jsonResponse(404, { error: "not found" });
  });
  renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/templates/:templateId" element={<TemplateDetailPage />} />
      <Route path="*" element={<ShowState />} />
    </Routes>,
    `/hosts/local/templates/${id}`,
  );
  return fetchFn;
}

function navigated() {
  return JSON.parse(screen.getByTestId("state").textContent ?? "{}") as { path: string; state: Record<string, unknown> };
}

describe("TemplateDetailPage", () => {
  it("shows the details and the note as plain text", async () => {
    renderAt(nginxTemplate.id);
    expect(await screen.findByRole("heading", { name: "Nginx" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Templates" })).toHaveAttribute("href", "/hosts/local/templates");
    // The note's markup is shown as text, never rendered.
    expect(screen.getByRole("note")).toHaveTextContent("<b>not bold</b> plain text");
    expect(document.querySelector("b")).toBeNull();
    expect(screen.getByText("nginx:stable-alpine")).toBeInTheDocument();
    // Presets are not shown.
    expect(screen.queryByLabelText(/Fixed/)).not.toBeInTheDocument();
  });

  it("opens the create form prefilled with the user's values", async () => {
    const user = userEvent.setup();
    renderAt(nginxTemplate.id);
    await screen.findByRole("heading", { name: "Nginx" });
    await user.selectOptions(screen.getByLabelText(/Mode/), "safe");
    await user.clear(screen.getByLabelText(/Greeting/));
    await user.type(screen.getByLabelText(/Greeting/), "hello there");
    await user.click(screen.getByRole("button", { name: "Deploy as container" }));
    const nav = navigated();
    expect(nav.path).toBe("/hosts/local/containers/new");
    const spec = nav.state.templateSpec as { image: string; env: string[]; network: string };
    expect(spec.image).toBe("nginx:stable-alpine");
    expect(spec.env).toEqual(["MODE=safe", "GREETING=hello there", "FIXED=keep"]);
    expect(nav.state.templateTitle).toBe("Nginx");
  });

  it("creates a stack from a stack template and opens its editor", async () => {
    const user = userEvent.setup();
    const fetchFn = renderAt(wordpressTemplate.id, (url, init) => {
      if (url === `/api/hosts/local/templates/${wordpressTemplate.id}/stack` && init.method === "POST")
        return jsonResponse(201, { name: "blog", sourceRef: "https://github.com/Fahed-Alhammadi/BoxShip" });
      return undefined as unknown as Response;
    });
    await screen.findByRole("heading", { name: "WordPress with MariaDB" });
    await user.type(screen.getByLabelText(/Database password/), "s3cret");
    await user.click(screen.getByRole("button", { name: "Create stack" }));
    const dialog = await screen.findByRole("dialog");
    const nameInput = screen.getByLabelText("Stack name");
    expect(nameInput).toHaveValue("wordpress-with-mariadb");
    await user.clear(nameInput);
    await user.type(nameInput, "Bad Name");
    await user.click(screen.getAllByRole("button", { name: "Create stack" }).at(-1)!);
    expect(dialog).toHaveTextContent("lower-case letters");
    await user.clear(nameInput);
    await user.type(nameInput, "blog");
    await user.click(screen.getAllByRole("button", { name: "Create stack" }).at(-1)!);
    const nav = await screen.findByTestId("state");
    expect(nav).toBeInTheDocument();
    expect(navigated()).toEqual({
      path: "/hosts/local/stacks/blog",
      state: { fetchedFrom: "https://github.com/Fahed-Alhammadi/BoxShip" },
    });
    const call = fetchFn.mock.calls.find(([u]) => String(u).endsWith("/stack"));
    expect(JSON.parse(String(call![1]!.body))).toEqual({ name: "blog", env: { DB_PASSWORD: "s3cret" } });
  });

  it("shows the server's fetch error in the dialog", async () => {
    const user = userEvent.setup();
    renderAt(wordpressTemplate.id, (url) => {
      if (url.endsWith("/stack"))
        return jsonResponse(502, { error: "could not fetch the compose file from github.com (timed out); paste it into a new stack instead" });
      return undefined as unknown as Response;
    });
    await screen.findByRole("heading", { name: "WordPress with MariaDB" });
    await user.click(screen.getByRole("button", { name: "Create stack" }));
    await user.click(screen.getAllByRole("button", { name: "Create stack" }).at(-1)!);
    expect(await screen.findByRole("alert")).toHaveTextContent("paste it into a new stack instead");
  });

  it("marks host folders, host networking and privileges as warnings", async () => {
    const risky: Template = {
      ...nginxTemplate,
      id: "eeeeeeeeeeee",
      title: "Risky",
      containerSpec: {
        ...nginxTemplate.containerSpec!,
        network: "host",
        privileged: true,
        mounts: [{ type: "bind", source: "/srv/conf", target: "/etc/conf", readOnly: true, tmpfsSizeBytes: 0 }],
      },
    };
    renderAt(risky.id, undefined, [risky]);
    await screen.findByRole("heading", { name: "Risky" });
    expect(screen.getByText(/host folder \/srv\/conf → \/etc\/conf \(read-only\)/)).toBeInTheDocument();
    for (const label of ["Storage", "Network", "Privileged"]) {
      const dt = screen.getByText(new RegExp(label + "$"), { selector: "dt" });
      expect(dt).toHaveTextContent("⚠");
    }
    expect(screen.getByText(/shares the host's network/)).toBeInTheDocument();
  });

  it("says when the template is not in the catalogue", async () => {
    renderAt("000000000000");
    expect(await screen.findByText("This template does not exist any more.")).toBeInTheDocument();
  });
});

describe("suggestStackName", () => {
  it.each([
    ["WordPress with MariaDB", "wordpress-with-mariadb"],
    ["  Gitea / PostgreSQL ", "gitea-postgresql"],
    ["!!!", "app"],
    ["x".repeat(80), "x".repeat(63)],
  ])("%s → %s", (title, want) => expect(suggestStackName(title)).toBe(want));
});
