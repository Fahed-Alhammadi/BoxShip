// Accent colour maths for the branding: the dark-mode variant, the text
// colour on the accent, and the contrast warning.

/** Text on a light accent (the dark theme's accent-fg in index.css). */
export const DARK_TEXT = "#0b1220";
export const WHITE = "#ffffff";

/** The surfaces an accent is shown on (index.css --surface). */
export const SURFACE = { light: "#ffffff", dark: "#131c29" } as const;

/** How far the dark-mode accent moves toward white. */
export const DARK_MIX = 0.4;

const HEX = /^#[0-9a-f]{6}$/i;

export function isHexColor(v: string): boolean {
  return HEX.test(v);
}

function channels(hex: string): [number, number, number] {
  const n = parseInt(hex.slice(1), 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}

function toHex(c: [number, number, number]): string {
  return "#" + c.map((v) => Math.round(Math.min(255, Math.max(0, v))).toString(16).padStart(2, "0")).join("");
}

/** Mixes a toward b by t (0 = a, 1 = b). */
export function mix(a: string, b: string, t: number): string {
  const ca = channels(a);
  const cb = channels(b);
  return toHex([0, 1, 2].map((i) => ca[i] + (cb[i] - ca[i]) * t) as [number, number, number]);
}

/** WCAG relative luminance. */
export function luminance(hex: string): number {
  const [r, g, b] = channels(hex).map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

/** WCAG contrast ratio, 1–21. */
export function contrast(a: string, b: string): number {
  const la = luminance(a);
  const lb = luminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

/** Text colour on the accent: white when it reaches 4.5:1, else the dark text colour. */
export function foregroundOn(accent: string): string {
  return contrast(WHITE, accent) >= 4.5 ? WHITE : DARK_TEXT;
}

export interface AccentVars {
  light: { accent: string; fg: string };
  dark: { accent: string; fg: string };
}

/** The CSS variable values for an accent colour (lowercase #rrggbb). */
export function accentVars(hex: string): AccentVars {
  const light = hex.toLowerCase();
  const dark = mix(light, WHITE, DARK_MIX);
  return { light: { accent: light, fg: foregroundOn(light) }, dark: { accent: dark, fg: foregroundOn(dark) } };
}

/** Accents under 3:1 against the surface are hard to see as links and outlines. */
export const MIN_SURFACE_CONTRAST = 3;

/** Which themes the accent is hard to see in ([] when fine or not a colour). */
export function lowContrastThemes(hex: string): ("light" | "dark")[] {
  if (!isHexColor(hex)) return [];
  const v = accentVars(hex);
  const out: ("light" | "dark")[] = [];
  if (contrast(v.light.accent, SURFACE.light) < MIN_SURFACE_CONTRAST) out.push("light");
  if (contrast(v.dark.accent, SURFACE.dark) < MIN_SURFACE_CONTRAST) out.push("dark");
  return out;
}

/** The stylesheet that sets the accent for both themes; "" for an invalid colour. */
export function accentCss(hex: string): string {
  if (!isHexColor(hex)) return "";
  const v = accentVars(hex);
  return (
    `:root:not([data-theme="dark"]){--accent:${v.light.accent};--accent-fg:${v.light.fg}}` +
    `:root[data-theme="dark"]{--accent:${v.dark.accent};--accent-fg:${v.dark.fg}}`
  );
}
