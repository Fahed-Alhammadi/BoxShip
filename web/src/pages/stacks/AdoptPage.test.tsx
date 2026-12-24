import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router";
import { startLiveRefresh } from "../../api/liveRefresh";
import { jsonResponse, mockFetch } from "../../test-utils";
import { AdoptPage } from "./AdoptPage";

afterEach(() => vi.unstubAllGlobals());

describe("AdoptPage", () => {
  it("reads the project once, however long the page stays open", async () => {
    const fetchFn = mockFetch((url) =>
      url === "/api/hosts" ? jsonResponse(200, []) : url.endsWith("/adopt-preview")
        ? jsonResponse(200, { compose: "services: {}\n", env: "", source: "host", warnings: [], unreadable: [] })
        : jsonResponse(200, { errors: [], warnings: [], services: [], images: [] }),
    );
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const stop = startLiveRefresh(qc);
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/hosts/local/stacks/external/legacy/adopt"]}>
          <Routes>
            <Route path="/hosts/:hostId/stacks/external/:project/adopt" element={<AdoptPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("Read from the host")).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 1_200));
    expect(fetchFn.mock.calls.filter(([u]) => String(u).endsWith("/adopt-preview"))).toHaveLength(1);
    stop();
  });
});
