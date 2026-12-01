import { describe, expect, it } from "vitest";
import { render } from "@testing-library/react";
import { BrandingContext, BUILTIN_BRANDING } from "../branding/useBranding";
import { BrandMark, logoBox } from "./BrandMark";

const logo = { url: "/api/branding/logo?v=" + "b".repeat(64), width: 200, height: 50 };

describe("BrandMark", () => {
  it("shows the built-in logo by default", () => {
    const { getByTestId } = render(<BrandMark size={26} />);
    const tile = getByTestId("boxship-logo");
    expect(tile).toHaveStyle({ width: "26px", height: "26px" });
    expect(tile.querySelector("img")).toHaveAttribute("src", "/boxship-mark-256.png");
  });

  it("shows the custom logo at the requested height", () => {
    const { container } = render(
      <BrandingContext.Provider value={{ ...BUILTIN_BRANDING, logo }}>
        <BrandMark size={28} />
      </BrandingContext.Provider>,
    );
    const img = container.querySelector("img")!;
    expect(img).toHaveAttribute("src", logo.url);
    expect(img).toHaveAttribute("alt", "");
    expect(img).toHaveAttribute("height", "28");
    expect(img).toHaveAttribute("width", "112");
    expect(container.querySelector('[data-testid="boxship-logo"]')).toBeNull();
  });

  it("lets a preview override the logo, including back to the built-in one", () => {
    const { container } = render(
      <BrandingContext.Provider value={{ ...BUILTIN_BRANDING, logo }}>
        <BrandMark size={20} logo={null} />
      </BrandingContext.Provider>,
    );
    expect(container.querySelector(`img[src="${logo.url}"]`)).toBeNull();
    expect(container.querySelector('[data-testid="boxship-logo"]')).not.toBeNull();
  });

  it.each([
    [200, 50, 28, 112, 28],
    [16, 16, 64, 16, 16], // small logos are not scaled up
    [1024, 16, 28, 96, 2], // very wide logos are capped at 6:1
    [100, 400, 64, 16, 64],
  ])("sizes a %i×%i logo at %i px", (w, h, size, bw, bh) => {
    expect(logoBox(w, h, size)).toEqual({ width: bw, height: bh });
  });
});
