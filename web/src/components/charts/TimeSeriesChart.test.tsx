import { describe, expect, it } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { chartSummary, TimeSeriesChart } from "./TimeSeriesChart";
import { LazyTimeSeriesChart } from "./LazyTimeSeriesChart";
import { Meter, meterTone } from "./Meter";

const T0 = Date.UTC(2026, 11, 1, 10, 0) / 1000;
const times = [T0, T0 + 60, T0 + 120, T0 + 180];
const props = {
  title: "Network",
  times,
  step: 60,
  from: T0 - 60,
  to: T0 + 240,
  unit: "rate" as const,
  series: [
    { key: "rx", label: "In", values: [1024, 2048, null, 4096] },
    { key: "tx", label: "Out", values: [512, 512, 512, 512] },
  ],
};

describe("TimeSeriesChart", () => {
  it("summarises every series for screen readers", () => {
    expect(chartSummary("CPU", "percent", [{ key: "c", label: "CPU", values: [10, 20, null, 30] }], 3600)).toBe(
      "CPU over the last 1 h. latest 30 %, average 20 %, peak 30 %.",
    );
    expect(chartSummary("Net", "rate", [{ key: "a", label: "In", values: [null] }, { key: "b", label: "Out", values: [] }], 600)).toBe(
      "Net over the last 10 min. In: no data; Out: no data.",
    );
  });

  it("renders a labelled chart with a legend, a summary and a table of values", () => {
    const { container } = render(<TimeSeriesChart {...props} />);
    const plot = screen.getByRole("group", { name: "Network chart" });
    expect(plot).toHaveAccessibleDescription(/In: latest 4.0 KiB\/s.*Out: latest 512 B\/s/);
    expect(within(plot).getByRole("img")).toHaveAttribute("aria-label", expect.stringContaining("Network over the last"));
    const table = screen.getByRole("table");
    expect(within(table).getAllByRole("row")).toHaveLength(5);
    expect(within(table).getAllByRole("cell")[4]).toHaveTextContent("—");
    // The shade under "In", then two lines: a gap splits "In" into two runs; "Out" is dashed.
    expect(container.querySelectorAll("path")).toHaveLength(3);
    const paths = container.querySelectorAll("path[stroke]");
    expect(paths[0].getAttribute("d")?.match(/M/g)).toHaveLength(2);
    expect(paths[1]).toHaveAttribute("stroke-dasharray");
    expect(container.querySelector("figcaption")).toHaveTextContent(/In.*Out/);
  });

  it("uses theme tokens only (no hard-coded colours, so light and dark both work)", () => {
    const { container } = render(<TimeSeriesChart {...props} />);
    const html = container.innerHTML;
    expect(html).not.toMatch(/#[0-9a-f]{3,8}\b|rgba?\(|hsl\(/i);
    expect(html).toContain("text-chart-1");
    for (const el of container.querySelectorAll("[class*='orange']")) expect(el.getAttribute("class")).toMatch(/dark:text-orange/);
  });

  it("moves the readout one point per arrow key", async () => {
    const user = userEvent.setup();
    render(<TimeSeriesChart {...props} />);
    const plot = screen.getByRole("group", { name: "Network chart" });
    await user.tab();
    expect(plot).toHaveFocus();
    expect(screen.queryByTestId("chart-tooltip")).not.toBeInTheDocument();
    await user.keyboard("{ArrowLeft}");
    expect(screen.getByTestId("chart-tooltip")).toHaveTextContent("4.0 KiB/s");
    await user.keyboard("{ArrowLeft}");
    expect(screen.getByTestId("chart-tooltip")).toHaveTextContent("—");
    await user.keyboard("{Home}");
    expect(screen.getByTestId("chart-tooltip")).toHaveTextContent("1.0 KiB/s");
    await user.keyboard("{ArrowLeft}");
    expect(screen.getByTestId("chart-tooltip")).toHaveTextContent("1.0 KiB/s");
    await user.keyboard("{ArrowRight}");
    expect(screen.getByTestId("chart-tooltip")).toHaveTextContent("2.0 KiB/s");
    // The readout is also announced.
    expect(screen.getByText(/In 2.0 KiB\/s, Out 512 B\/s/)).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(screen.queryByTestId("chart-tooltip")).not.toBeInTheDocument();
  });

  it("follows the pointer to the nearest point", async () => {
    render(<TimeSeriesChart {...props} />);
    const plot = screen.getByRole("group", { name: "Network chart" });
    plot.getBoundingClientRect = () => ({ left: 0, top: 0, width: 300, height: 140, right: 300, bottom: 140, x: 0, y: 0, toJSON: () => ({}) });
    const { fireEvent } = await import("@testing-library/react");
    // x = 60 of 300 → t = from + 60 s = T0 → first point.
    fireEvent.pointerMove(plot, { clientX: 60 });
    expect(screen.getByTestId("chart-tooltip")).toHaveTextContent("1.0 KiB/s");
    fireEvent.pointerLeave(plot);
    expect(screen.queryByTestId("chart-tooltip")).not.toBeInTheDocument();
  });

  it("says when a range has no data", () => {
    render(<TimeSeriesChart {...props} times={[]} series={[{ key: "a", label: "A", values: [] }]} />);
    expect(screen.getByText("No data in this range")).toBeInTheDocument();
  });

  it("loads lazily behind a placeholder", async () => {
    render(<LazyTimeSeriesChart {...props} />);
    expect(await screen.findByRole("group", { name: "Network chart" })).toBeInTheDocument();
  });
});

describe("Meter", () => {
  it.each([
    [0, "ok"],
    [69.9, "ok"],
    [70, "warn"],
    [89.9, "warn"],
    [90, "bad"],
    [100, "bad"],
  ] as const)("%s %% is %s", (v, tone) => expect(meterTone(v)).toBe(tone));

  it("exposes its value with ARIA and colours by threshold", () => {
    const { rerender } = render(<Meter label="Memory" value={75} detail="6 GiB of 8 GiB" />);
    const m = screen.getByRole("meter", { name: "Memory" });
    expect(m).toHaveAttribute("aria-valuenow", "75");
    expect(m).toHaveAttribute("aria-valuetext", "75 %, 6 GiB of 8 GiB");
    expect(m.firstElementChild).toHaveAttribute("data-tone", "warn");
    rerender(<Meter label="Memory" value={null} />);
    expect(screen.getByRole("meter", { name: "Memory" })).not.toHaveAttribute("aria-valuenow");
    expect(screen.getByRole("meter", { name: "Memory" })).toHaveAttribute("aria-valuetext", "not measured");
    rerender(<Meter label="Memory" value={95} stale />);
    expect(screen.getByRole("meter", { name: "Memory" }).firstElementChild).toHaveAttribute("data-tone", "stale");
  });
});
