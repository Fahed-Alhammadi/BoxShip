import type { ComponentType, ReactNode } from "react";
import {
  Activity,
  Archive,
  Box,
  Cable,
  ChartNoAxesColumn,
  Cpu,
  FolderOpen,
  HardDrive,
  House,
  Layers,
  LayoutGrid,
  LayoutTemplate,
  Library,
  Network,
  Package,
  RefreshCw,
  Server,
  Settings2,
  SlidersHorizontal,
  Users,
  Wrench,
  type LucideProps,
} from "lucide-react";

export type SquircleColor = "blue" | "sky" | "indigo" | "violet" | "cyan" | "green" | "orange" | "pink" | "red" | "slate";

const fill: Record<SquircleColor, string> = {
  blue: "sq-blue",
  sky: "sq-sky",
  indigo: "sq-indigo",
  violet: "sq-violet",
  cyan: "sq-cyan",
  green: "sq-green",
  orange: "sq-orange",
  pink: "sq-pink",
  red: "sq-red",
  slate: "sq-slate",
};

/** One symbol, one colour, wherever it stands: in the menu, in front of a panel's title, on a tile. */
const colors = new Map<ComponentType<LucideProps>, SquircleColor>([
  [House, "sky"],
  [LayoutGrid, "blue"],
  [LayoutTemplate, "pink"],
  [Layers, "violet"],
  [Box, "indigo"],
  [RefreshCw, "cyan"],
  [Package, "red"],
  [Network, "sky"],
  [HardDrive, "orange"],
  [Archive, "orange"],
  [Cable, "blue"],
  [Activity, "red"],
  [ChartNoAxesColumn, "green"],
  [Cpu, "green"],
  [Server, "blue"],
  [FolderOpen, "slate"],
  [Users, "sky"],
  [Library, "indigo"],
  [Wrench, "orange"],
  [SlidersHorizontal, "slate"],
  [Settings2, "slate"],
]);

const sizes = {
  xs: "size-6 rounded-[7px] [&_svg]:size-3.5",
  sm: "size-7 rounded-[8px] [&_svg]:size-4",
  md: "size-8 rounded-[9px] [&_svg]:size-4",
  lg: "size-10 rounded-[12px] [&_svg]:size-5",
  xl: "size-12 rounded-[14px] [&_svg]:size-6",
} as const;

/** A white symbol on a glossy coloured tile with soft corners. Decorative: the name beside it says what it is. */
export function Squircle({
  icon: Icon,
  color,
  size = "md",
  className = "",
  children,
}: {
  icon?: ComponentType<LucideProps>;
  /** Default: the symbol's own colour. */
  color?: SquircleColor;
  size?: keyof typeof sizes;
  className?: string;
  children?: ReactNode;
}) {
  const own = color ?? (Icon && colors.get(Icon)) ?? "slate";
  return (
    <span aria-hidden="true" className={`squircle ${fill[own]} ${sizes[size]} ${className}`}>
      {Icon ? <Icon strokeWidth={2} /> : children}
    </span>
  );
}
