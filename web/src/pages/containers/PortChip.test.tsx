import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { PortChip } from "./PortChip";
import { hostLinkAddress, portUrl } from "./portLink";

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

  it("links a published port to the host's address", () => {
    render(<PortChip port={{ ip: "0.0.0.0", private: 80, public: 8081, type: "tcp" }} address="nas.example.com" />);
    const link = screen.getByRole("link", { name: /8081:80\/tcp/ });
    expect(link).toHaveAttribute("href", "http://nas.example.com:8081/");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
  });

  it("does not link UDP ports or ports bound to the host's loopback", () => {
    render(
      <>
        <PortChip port={{ ip: "0.0.0.0", private: 53, public: 53, type: "udp" }} address="nas" />
        <PortChip port={{ ip: "127.0.0.1", private: 5432, public: 5432, type: "tcp" }} address="nas" />
      </>,
    );
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });
});

describe("portUrl", () => {
  it.each([
    ["192.168.1.10", 8080, "http://192.168.1.10:8080/"],
    ["nas", 80, "http://nas/"],
    ["nas", 443, "https://nas/"],
    ["nas", 8443, "https://nas:8443/"],
    ["2001:db8::1", 8080, "http://[2001:db8::1]:8080/"],
    ["[2001:db8::1]", 8443, "https://[2001:db8::1]:8443/"],
    ["[2001:db8::1]", 443, "https://[2001:db8::1]/"],
  ])("%s port %d → %s", (address, port, want) => {
    const url = portUrl(address, port);
    expect(url).toBe(want);
    expect(() => new URL(url ?? "")).not.toThrow();
  });

  it("gives no link for loopback bindings or UDP, also with an IPv6 address", () => {
    expect(portUrl("[2001:db8::1]", 8080, "127.0.0.1")).toBeNull();
    expect(portUrl("[2001:db8::1]", 8080, "::1")).toBeNull();
    expect(portUrl("[2001:db8::1]", 8080, "0.0.0.0", "udp")).toBeNull();
    expect(portUrl("[]", 8080)).toBeNull();
  });

  it("has no link without an address or a published port", () => {
    expect(portUrl("", 8080)).toBeNull();
    expect(portUrl("nas", 0)).toBeNull();
  });
});

describe("hostLinkAddress", () => {
  it("uses the address from Host settings, else the page's own host name for the local host only", () => {
    expect(hostLinkAddress({ kind: "agent", address: "nas.example.com" })).toBe("nas.example.com");
    expect(hostLinkAddress({ kind: "local" })).toBe(window.location.hostname);
    expect(hostLinkAddress({ kind: "agent" })).toBe("");
    expect(hostLinkAddress(undefined)).toBe("");
  });
});
