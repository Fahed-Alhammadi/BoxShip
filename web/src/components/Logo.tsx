/** The BoxShip ship mark (transparent PNG, web/public, made from assets/brand/boxship-mark.png). */
export const MARK_SRC = "/boxship-mark-256.png";
export const MARK_SRC_SET = "/boxship-mark-256.png 256w, /boxship-mark-512.png 512w";

/** The full logo (ship + "BoxShip") for light and dark backgrounds. */
export const WORDMARK_SRC = {
  light: "/boxship-logo.png",
  dark: "/boxship-logo-white.png",
} as const;
/** Width / height of the wordmark files. */
export const WORDMARK_ASPECT = 640 / 172;

/**
 * The BoxShip mark on its white rounded tile, size px square. The white
 * tile keeps the navy hull readable on dark surfaces and on the brand navy
 * (as in the app icons). Decorative: the app name is always next to it.
 */
export function Logo({ size = 28, className = "" }: { size?: number; className?: string }) {
  const pad = Math.round(size * 0.06);
  return (
    <span
      aria-hidden="true"
      data-testid="boxship-logo"
      className={`inline-flex shrink-0 items-center justify-center bg-white ring-1 ring-black/5 ${className}`}
      style={{
        width: size,
        height: size,
        padding: pad,
        borderRadius: Math.round(size * 0.22),
      }}
    >
      <img
        src={MARK_SRC}
        srcSet={MARK_SRC_SET}
        sizes={`${size - 2 * pad}px`}
        alt=""
        width={size - 2 * pad}
        height={size - 2 * pad}
        className="block h-full w-full object-contain"
        draggable={false}
      />
    </span>
  );
}

/**
 * The full BoxShip logo, height px tall: the normal file in light mode and
 * the white one in dark mode (follows data-theme, also inside previews). On
 * the navy shell (`on="shell"`) it is always the white one.
 */
export function Wordmark({ height = 64, on = "page", className = "" }: { height?: number; on?: "page" | "shell"; className?: string }) {
  const width = Math.round(height * WORDMARK_ASPECT);
  const img = (src: string, show: string) => (
    <img src={src} alt="" width={width} height={height} className={`h-auto max-w-full object-contain ${show}`} draggable={false} />
  );
  return (
    <span className={`inline-block ${className}`} data-testid="boxship-wordmark">
      {on === "shell" ? (
        img(WORDMARK_SRC.dark, "block")
      ) : (
        <>
          {img(WORDMARK_SRC.light, "block dark:hidden")}
          {img(WORDMARK_SRC.dark, "hidden dark:block")}
        </>
      )}
    </span>
  );
}
