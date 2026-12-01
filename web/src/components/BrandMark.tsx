import type { Branding } from "../api/types";
import { useBranding } from "../branding/useBranding";
import { Logo } from "./Logo";

/** Widest a custom logo may be, as a multiple of its height. */
const MAX_ASPECT = 6;

/** The rendered size of a w×h logo at the given height, kept within MAX_ASPECT. */
export function logoBox(width: number, height: number, size: number): { width: number; height: number } {
  const h = Math.min(size, height);
  let w = (width * h) / height;
  if (w > h * MAX_ASPECT) w = h * MAX_ASPECT;
  return { width: Math.max(1, Math.round(w)), height: Math.max(1, Math.round((w * height) / width)) };
}

/**
 * The app's mark: the custom logo, or BoxShip's built-in Logo. size is
 * the height in px. `logo` overrides the current branding (the settings
 * preview).
 */
export function BrandMark({
  size = 28,
  className = "",
  logo,
}: {
  size?: number;
  className?: string;
  logo?: Branding["logo"];
}) {
  const current = useBranding().logo;
  const image = logo === undefined ? current : logo;
  if (!image) return <Logo size={size} className={className} />;
  const box = logoBox(image.width, image.height, size);
  return (
    <img
      src={image.url}
      alt=""
      width={box.width}
      height={box.height}
      className={`shrink-0 object-contain ${className}`}
      draggable={false}
    />
  );
}
