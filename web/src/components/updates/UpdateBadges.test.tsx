import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useLocation } from "react-router";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";
import { b4Summary, b4Target, B4AuthAs } from "./b4Fixtures";
import { HostUpdatesBadge } from "./HostUpdatesBadge";
import { HostUpdatesCard } from "./HostUpdatesCard";
import { OutdatedFilter } from "./OutdatedFilter";
import { RollbackImageChip } from "./RollbackImageChip";
import { UpdateBadge } from "./UpdateBadge";
import { UpdatesHeaderCount } from "./UpdatesHeaderCount";

afterEach(() => vi.unstubAllGlobals());

function Search() {
  return <output aria-label="search">{useLocation().search}</output>;
}

describe("UpdateBadge", () => {
  it.each([
    ["available", "Update", /A newer image is available for nginx:1\.27/],
    ["pulled", "Update", /already on this host/],
    ["error", "Error", /The last check of nginx:1\.27 failed: registry timeout/],
    ["not-checkable", "Not checked", /is not checked: pinned by digest/],
    ["ignored", "Ignored", /is ignored/],
  ] as const)("shows %s as %s with an explanation", (status, label, name) => {
    const reason = status === "error" ? "registry timeout" : status === "not-checkable" ? "pinned by digest" : undefined;
    renderWithProviders(<UpdateBadge hostId="local" targets={[b4Target({ status, reason })]} />);
    const link = screen.getByRole("link", { name });
    expect(link).toHaveTextContent(label);
    expect(link.getAttribute("href")).toMatch(/^\/hosts\/local\/updates/);
  });

  it("renders nothing when current or unknown", () => {
    const { container } = renderWithProviders(
      <>
        <UpdateBadge hostId="local" targets={undefined} />
        <UpdateBadge hostId="local" targets={[]} />
        <UpdateBadge hostId="local" targets={[b4Target({ status: "current" })]} />
      </>,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("prefers an update over an error and counts several", () => {
    renderWithProviders(
      <UpdateBadge
        hostId="local"
        targets={[b4Target({ status: "error" }), b4Target({ status: "available" }), b4Target({ status: "pulled" })]}
      />,
    );
    const link = screen.getByRole("link", { name: /2 images have updates/ });
    expect(link).toHaveTextContent("Update");
    expect(link).toHaveAttribute("href", "/hosts/local/updates?show=updates");
  });
});

describe("RollbackImageChip", () => {
  it("marks images kept for a rollback and says for what", () => {
    renderWithProviders(<RollbackImageChip repoTags={["nginx:1.27", "boxship-rollback:s.blog.db"]} />);
    expect(screen.getByText("Kept for rollback")).toBeInTheDocument();
    expect(screen.getByText(/stack blog, service db/)).toBeInTheDocument();
  });

  it("shows nothing for other images", () => {
    const { container } = renderWithProviders(<RollbackImageChip repoTags={["nginx:1.27"]} />);
    expect(container).toBeEmptyDOMElement();
  });
});

describe("HostUpdatesBadge", () => {
  it("counts updates and hides at zero", () => {
    const { rerender } = renderWithProviders(<HostUpdatesBadge summary={b4Summary().hosts[1]} />);
    expect(screen.getByText("3 updates")).toBeInTheDocument();
    rerender(<HostUpdatesBadge summary={b4Summary().hosts[0]} />);
    expect(screen.queryByText(/update/)).not.toBeInTheDocument();
  });
});

describe("UpdatesHeaderCount", () => {
  it("links the total to the first host with updates", () => {
    renderWithProviders(
      <B4AuthAs admin={false}>
        <UpdatesHeaderCount summary={b4Summary({ boxShip: { current: "1.0.0", available: { version: "1.1.0" } } })} />
      </B4AuthAs>,
    );
    expect(screen.getByRole("link", { name: /3 updates available/ })).toHaveAttribute(
      "href",
      "/hosts/bbbbbbbbbbbb/updates?show=updates",
    );
    // Only admins hear about BoxShip itself.
    expect(screen.queryByText(/BoxShip 1\.1\.0/)).not.toBeInTheDocument();
  });

  it("tells admins about a new BoxShip version", () => {
    renderWithProviders(
      <B4AuthAs admin>
        <UpdatesHeaderCount
          summary={b4Summary({ total: 0, hosts: [], boxShip: { current: "1.0.0", available: { version: "1.1.0" } } })}
        />
      </B4AuthAs>,
    );
    expect(screen.getByRole("link", { name: /BoxShip 1\.1\.0 is available/ })).toHaveAttribute("href", "/settings/updates");
    expect(screen.queryByText(/updates available/)).not.toBeInTheDocument();
  });

  it("renders nothing without updates or data", () => {
    const { container } = renderWithProviders(
      <>
        <UpdatesHeaderCount summary={undefined} />
        <UpdatesHeaderCount summary={b4Summary({ total: 0, hosts: [] })} />
      </>,
    );
    expect(container).toBeEmptyDOMElement();
  });
});

describe("HostUpdatesCard", () => {
  it("shows the host's counts and checks, linking to the tab", async () => {
    mockFetch((url) => (url === "/api/updates/summary" ? jsonResponse(200, b4Summary()) : jsonResponse(404, {})));
    renderWithProviders(<HostUpdatesCard hostId="bbbbbbbbbbbb" />);
    expect(await screen.findByRole("link", { name: /Updates/ })).toHaveAttribute("href", "/hosts/bbbbbbbbbbbb/updates");
    expect(screen.getByText("3")).toBeInTheDocument();
    expect(screen.getByText("containers have a newer image")).toBeInTheDocument();
    expect(screen.getByText("1 stack with updates")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "2 checks failed" })).toHaveAttribute(
      "href",
      "/hosts/bbbbbbbbbbbb/updates?show=errors",
    );
    expect(screen.getByText(/^Last check/)).toBeInTheDocument();
  });

  it("says when background checks are off", async () => {
    mockFetch(() => jsonResponse(200, b4Summary({ enabled: false })));
    renderWithProviders(<HostUpdatesCard hostId="local" />);
    expect(await screen.findByText(/Background checks are off/)).toBeInTheDocument();
  });

  it("renders nothing when the summary fails", async () => {
    const fetch = mockFetch(() => jsonResponse(500, { error: "boom" }));
    const { container } = renderWithProviders(<HostUpdatesCard hostId="local" />);
    await vi.waitFor(() => expect(fetch).toHaveBeenCalled());
    expect(container).toBeEmptyDOMElement();
  });
});

describe("update UI sources", () => {
  // Light and dark mode come from the theme tokens (index.css); a fixed
  // colour would break one of them (the modal backdrop is black/50 in both).
  const sources = import.meta.glob(
    [
      "./*.tsx",
      "!./*.test.tsx",
      "!./b4Fixtures.tsx",
      "../../pages/updates/*.tsx",
      "!../../pages/updates/*.test.tsx",
      "../../pages/settings/BoxShipUpdatesPage.tsx",
    ],
    { query: "?raw", import: "default", eager: true },
  ) as Record<string, string>;

  it("use theme tokens only", () => {
    const files = Object.entries(sources);
    expect(files.length).toBeGreaterThanOrEqual(12);
    for (const [name, src] of files) {
      expect(src, name).not.toMatch(
        /#[0-9a-fA-F]{3,8}\b|\b(?:bg|text|border)-(?:white|gray|slate|zinc|neutral|blue|red|green|amber|yellow)\b/,
      );
    }
  });
});

describe("OutdatedFilter", () => {
  function renderAt(route: string, count: number) {
    renderWithProviders(
      <Routes>
        <Route
          path="/c"
          element={
            <>
              <OutdatedFilter count={count} />
              <Search />
            </>
          }
        />
      </Routes>,
      route,
    );
  }

  it("reads and writes ?updates=1, keeping other parameters", async () => {
    renderAt("/c?state=running", 2);
    const box = screen.getByRole("checkbox", { name: "Only outdated (2)" });
    expect(box).not.toBeChecked();
    await userEvent.click(box);
    expect(box).toBeChecked();
    expect(screen.getByLabelText("search")).toHaveTextContent("?state=running&updates=1");
    await userEvent.click(box);
    expect(screen.getByLabelText("search")).toHaveTextContent("?state=running");
    expect(screen.getByLabelText("search")).not.toHaveTextContent("updates");
  });

  it("stays visible while on, even with nothing outdated", () => {
    renderAt("/c?updates=1", 0);
    expect(screen.getByRole("checkbox", { name: "Only outdated" })).toBeChecked();
  });

  it("is hidden with nothing outdated", () => {
    renderAt("/c", 0);
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  });
});
