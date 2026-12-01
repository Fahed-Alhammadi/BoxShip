import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { Registry } from "../api/types";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";
import { PullDialog } from "./PullDialog";

afterEach(() => vi.unstubAllGlobals());

const base = {
  shared: true,
  hasPassword: true,
  createdAt: "2026-11-01T00:00:00Z",
  updatedAt: "2026-11-01T00:00:00Z",
};
const regs: Registry[] = [
  {
    ...base,
    id: 1,
    name: "Hub",
    kind: "dockerhub",
    address: "docker.io",
    username: "hubber",
  },
  {
    ...base,
    id: 2,
    name: "GitHub",
    kind: "ghcr",
    address: "ghcr.io",
    username: "octo",
  },
];

describe("PullDialog registry hint", () => {
  it("names the saved login a pull of the typed reference uses", async () => {
    mockFetch((url) =>
      url === "/api/registries"
        ? jsonResponse(200, regs)
        : jsonResponse(404, { error: "not found" }),
    );
    renderWithProviders(<PullDialog hostId="local" onClose={() => {}} />);
    const user = userEvent.setup();
    const input = screen.getByRole("textbox", { name: "Image reference" });

    await user.type(input, "ghcr.io/octo/app:1");
    expect(await screen.findByText(/Signs in to ghcr.io as/)).toHaveTextContent(
      "Signs in to ghcr.io as octo",
    );

    await user.clear(input);
    await user.type(input, "nginx");
    expect(screen.getByText(/Signs in to docker.io as/)).toHaveTextContent(
      "hubber",
    );

    await user.clear(input);
    await user.type(input, "quay.io/a/b");
    expect(screen.queryByText(/Signs in to/)).not.toBeInTheDocument();
  });

  it("shows nothing when the user may use no registry", async () => {
    mockFetch((url) =>
      url === "/api/registries"
        ? jsonResponse(200, [])
        : jsonResponse(404, { error: "not found" }),
    );
    renderWithProviders(<PullDialog hostId="local" onClose={() => {}} />);
    await userEvent
      .setup()
      .type(
        screen.getByRole("textbox", { name: "Image reference" }),
        "ghcr.io/octo/app",
      );
    expect(screen.queryByText(/Signs in to/)).not.toBeInTheDocument();
  });
});
