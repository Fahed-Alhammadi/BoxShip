import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ImportDialog } from "./ImportDialog";
import { PullDialog } from "./PullDialog";
import { mockFetch, renderWithProviders } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

function ndjson(lines: unknown[]): Response {
  return new Response(lines.map((l) => JSON.stringify(l)).join("\n") + "\n", { status: 200 });
}

describe("ImportDialog", () => {
  it("sends the file as the raw body with a tar content type", async () => {
    const fetchFn = mockFetch(() => ndjson([{ stream: "Loaded image: app:1\n" }, { done: true, tags: ["app:1"] }]));
    renderWithProviders(<ImportDialog hostId="local" onClose={() => {}} />);
    const user = userEvent.setup();

    const file = new File(["archive"], "app.tar", { type: "" });
    await user.upload(screen.getByLabelText("Image archive"), file);
    await user.click(screen.getByRole("button", { name: "Import" }));

    expect(await screen.findByText(/Imported\./)).toHaveTextContent("Tagged app:1.");
    const [url, init] = fetchFn.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/hosts/local/images/import");
    expect(init.method).toBe("POST");
    expect(init.body).toBe(file);
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe("application/x-tar");
  });

  it("uses application/gzip for .tar.gz and shows server errors", async () => {
    const fetchFn = mockFetch(() => new Response(JSON.stringify({ error: "upload larger than 1 MB" }), { status: 413 }));
    renderWithProviders(<ImportDialog hostId="local" onClose={() => {}} />);
    const user = userEvent.setup();

    await user.upload(screen.getByLabelText("Image archive"), new File(["gz"], "app.tar.gz"));
    await user.click(screen.getByRole("button", { name: "Import" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("upload larger than 1 MB");
    const init = (fetchFn.mock.calls[0] as unknown as [string, RequestInit])[1];
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe("application/gzip");
  });
});

describe("PullDialog", () => {
  it("pulls a reference and shows per-layer progress", async () => {
    const fetchFn = mockFetch(() =>
      ndjson([
        { id: "layer1", status: "Downloading", current: 50, total: 100 },
        { done: true, imageId: "sha256:abc", tags: ["nginx:latest"] },
      ]),
    );
    renderWithProviders(<PullDialog hostId="local" onClose={() => {}} />);
    const user = userEvent.setup();

    await user.type(screen.getByRole("textbox", { name: "Image reference" }), "nginx");
    await user.click(screen.getByRole("button", { name: "Pull" }));

    expect(await screen.findByText(/Pulled\./)).toBeInTheDocument();
    expect(screen.getByRole("progressbar", { name: "Layer layer1" })).toHaveAttribute("aria-valuenow", "50");
    // The first call may be the registries list (the dialog's login hint).
    const pull = fetchFn.mock.calls.find(([u]) => String(u).endsWith("/pull"));
    const init = (pull as unknown as [string, RequestInit])[1];
    expect(init.body).toBe(JSON.stringify({ ref: "nginx" }));
  });

  it("shows a failure when the stream ends without a result", async () => {
    mockFetch(() => ndjson([{ id: "layer1", status: "Downloading", current: 1, total: 2 }]));
    renderWithProviders(<PullDialog hostId="local" onClose={() => {}} />);
    const user = userEvent.setup();
    await user.type(screen.getByRole("textbox", { name: "Image reference" }), "nginx");
    await user.click(screen.getByRole("button", { name: "Pull" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("ended without a result");
  });

  it("shows an engine error line once", async () => {
    mockFetch(() => ndjson([{ error: "manifest unknown" }]));
    renderWithProviders(<PullDialog hostId="local" onClose={() => {}} />);
    const user = userEvent.setup();
    await user.type(screen.getByRole("textbox", { name: "Image reference" }), "nope");
    await user.click(screen.getByRole("button", { name: "Pull" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("manifest unknown");
    await screen.findByRole("button", { name: "Pull" });
    expect(screen.getAllByRole("alert")).toHaveLength(1);
  });

  it("closes on Escape", async () => {
    const onClose = vi.fn();
    renderWithProviders(<PullDialog hostId="local" onClose={onClose} />);
    await userEvent.setup().keyboard("{Escape}");
    expect(onClose).toHaveBeenCalled();
  });
});
