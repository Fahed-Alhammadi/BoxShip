import type { ComponentType } from "react";
import { Box, Cable, HardDrive, Layers, Network, Package, RefreshCw, type LucideProps } from "lucide-react";

/** The families a symbol is coloured by. Everything else stays neutral. */
export type Resource =
  | "container"
  | "stack"
  | "image"
  | "network"
  | "port"
  | "volume"
  | "update"
  | "activity"
  | "metrics"
  | "gpu"
  | "template"
  | "host"
  | "user"
  | "settings"
  | "neutral";

/** Text colour of each family's symbol (Tailwind classes from the --res-* tokens): only on its tile. */
const resourceText: Record<Resource, string> = {
  container: "text-res-container",
  stack: "text-res-stack",
  image: "text-res-image",
  network: "text-res-network",
  port: "text-res-network",
  volume: "text-res-volume",
  update: "text-res-update",
  activity: "text-res-activity",
  metrics: "text-res-metrics",
  gpu: "text-res-gpu",
  template: "text-res-template",
  host: "text-res-host",
  user: "text-res-user",
  settings: "text-res-settings",
  neutral: "text-res-neutral",
};

const tileBg: Record<Resource, string> = {
  container: "bg-res-container-bg",
  stack: "bg-res-stack-bg",
  image: "bg-res-image-bg",
  network: "bg-res-network-bg",
  port: "bg-res-network-bg",
  volume: "bg-res-volume-bg",
  update: "bg-res-update-bg",
  activity: "bg-res-activity-bg",
  metrics: "bg-res-metrics-bg",
  gpu: "bg-res-gpu-bg",
  template: "bg-res-template-bg",
  host: "bg-res-host-bg",
  user: "bg-res-user-bg",
  settings: "bg-res-settings-bg",
  neutral: "bg-res-neutral-bg",
};

const icons: Partial<Record<Resource, ComponentType<LucideProps>>> = {
  container: Box,
  stack: Layers,
  image: Package,
  network: Network,
  port: Cable,
  volume: HardDrive,
  update: RefreshCw,
};

/**
 * A resource's symbol on a small tinted tile: blue containers, violet
 * stacks, magenta images, teal networks and ports, ochre volumes. Decorative:
 * the name beside it says what it is.
 */
export function ResourceIcon({
  kind,
  icon,
  size = "md",
  className = "",
}: {
  kind: Resource;
  /** Another symbol in the family's colour (families without their own symbol need one). */
  icon?: ComponentType<LucideProps>;
  size?: "sm" | "md";
  className?: string;
}) {
  const I = icon ?? icons[kind] ?? Box;
  const box = size === "sm" ? "size-6 rounded-sm" : "size-7 rounded-md";
  return (
    <span aria-hidden="true" className={`inline-flex shrink-0 items-center justify-center ${box} ${tileBg[kind]} ${resourceText[kind]} ${className}`}>
      <I className={size === "sm" ? "size-3.5" : "size-4"} strokeWidth={1.75} />
    </span>
  );
}
