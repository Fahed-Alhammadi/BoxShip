import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import type { Host } from "../../api/types";
import { HostSummaryStrip, diskOf } from "./HostSummaryStrip";
import { GiB, hostPoint, hostSummary, PROC_NOTE, T0, withAuth } from "./fixtures";

const engine = { version: "29.0", os: "linux", arch: "amd64" };
const online: Host = { id: "h", name: "h", kind: "local", status: "online", error: "", engine };

describe("HostSummaryStrip", () => {
  it("renders nothing until there is a summary row", () => {
    const { container } = render(<HostSummaryStrip host={online} />);
    expect(container).toBeEmptyDOMElement();
  });

  it("shows CPU, memory and disk meters, network, counts and the GPU badge", () => {
    render(<HostSummaryStrip host={online} summary={hostSummary("h", { gpus: 2 })} />);
    expect(screen.getByRole("meter", { name: "CPU" })).toHaveAttribute("aria-valuenow", "42");
    expect(screen.getByRole("meter", { name: "Memory" })).toHaveAttribute("aria-valuenow", "75");
    const disk = screen.getByRole("meter", { name: "Disk" });
    expect(disk).toHaveAttribute("aria-valuenow", "95");
    expect(disk.firstElementChild).toHaveAttribute("data-tone", "bad");
    expect(screen.getByText(/2.0 KiB\/s/)).toBeInTheDocument();
    expect(screen.getByText("3 running · 1 stopped")).toBeInTheDocument();
    expect(screen.getByText("GPU ×2")).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "CPU over the last hour" })).toBeInTheDocument();
  });

  it("greys an offline host's last values and says when they were taken", () => {
    const old = Math.floor(Date.now() / 1000) - 10 * 60;
    render(<HostSummaryStrip host={{ ...online, status: "offline" }} summary={hostSummary("h", { latest: hostPoint(old), gpus: 0 })} />);
    expect(screen.getByRole("meter", { name: "CPU" }).firstElementChild).toHaveAttribute("data-tone", "stale");
    expect(screen.getByText("Last values from 10 min ago")).toBeInTheDocument();
    expect(screen.queryByText(/GPU/)).not.toBeInTheDocument();
  });

  it("waits for the first sample and says when network is not measured", () => {
    const { rerender } = render(<HostSummaryStrip host={online} summary={hostSummary("h", { latest: null })} />);
    expect(screen.getByText("Waiting for the first sample…")).toBeInTheDocument();
    expect(screen.getByText("3 running · 1 stopped")).toBeInTheDocument();
    rerender(<HostSummaryStrip host={online} summary={hostSummary("h", { latest: hostPoint(T0, { netRx: null, netTx: null }) })} />);
    expect(screen.getByText("Network not measured")).toBeInTheDocument();
  });

  it("shows the /proc compose line to admins only", () => {
    const s = hostSummary("h", { notes: [PROC_NOTE] });
    const { unmount } = render(withAuth(<HostSummaryStrip host={online} summary={s} />, true));
    expect(screen.getByText("- /proc:/host/proc:ro")).toBeInTheDocument();
    unmount();
    render(withAuth(<HostSummaryStrip host={online} summary={s} />, false));
    expect(screen.queryByText("- /proc:/host/proc:ro")).not.toBeInTheDocument();
  });

  it("takes disk use from the sample, else from the disk helper", () => {
    expect(diskOf(hostPoint(T0), null)).toEqual({ used: 95 * GiB, total: 100 * GiB });
    const disks = [
      { path: "/", used: 1, total: 4, at: T0 },
      { path: "/data/docker", used: 2, total: 8, at: T0 },
    ];
    expect(diskOf(hostPoint(T0, { diskUsed: null, diskTotal: null }), disks)).toEqual({ used: 2, total: 8 });
    expect(diskOf(null, [])).toBeNull();
  });
});
