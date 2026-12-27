/** The first letter of a name on a disc; `quiet` for a list, where many stand below each other. */
export function Avatar({ name, size = 40, quiet = false }: { name: string; size?: number; quiet?: boolean }) {
  return (
    <span
      aria-hidden="true"
      className={`flex shrink-0 items-center justify-center rounded-full font-semibold ${quiet ? "bg-accent-soft text-accent" : "bg-primary primary-fill text-primary-fg"}`}
      style={{ width: size, height: size, fontSize: size * 0.42 }}
    >
      {name.slice(0, 1).toUpperCase()}
    </span>
  );
}
