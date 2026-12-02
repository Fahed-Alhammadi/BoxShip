import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { PortChip } from "./PortChip";

describe("PortChip", () => {
  it("marks a port published on the host", () => {
    render(<PortChip port={{ ip: "0.0.0.0", private: 80, public: 8081, type: "tcp" }} />);
    const chip = screen.getByTitle("Published on the host at port 8081");
    expect(chip).toHaveTextContent("Published: 8081:80/tcp");
    expect(chip.className).toContain("text-accent");
  });

  it("keeps an unpublished port plain", () => {
    render(<PortChip port={{ ip: "", private: 8080, public: 0, type: "tcp" }} />);
    const chip = screen.getByTitle(/not published/i);
    expect(chip).toHaveTextContent("8080/tcp");
    expect(chip.className).not.toContain("text-accent");
  });
});
