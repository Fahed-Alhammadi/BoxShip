import {
  bytesToMb,
  cpusToNano,
  emptySpec,
  mbToBytes,
  nanoToCpus,
  type ContainerSpec,
  type DeviceSpec,
  type GpuSpec,
  type MountType,
} from "../../api/spec";
import { fromRecord, toRecord, type KeyValue } from "../../components/KeyValueEditor";

// ---- form state (strings for number inputs) -----------------------------

interface PortRow {
  hostIp: string;
  hostPort: string;
  containerPort: string;
  protocol: string;
}

interface MountRow {
  type: MountType;
  source: string;
  target: string;
  readOnly: boolean;
  sizeMb: string;
  /** The loaded size, kept exactly unless sizeMb is edited. */
  origSizeBytes: number;
}

export interface Form {
  image: string;
  name: string;
  cmd: string[];
  entrypoint: string[];
  workingDir: string;
  user: string;
  hostname: string;
  tty: boolean;
  openStdin: boolean;
  env: KeyValue[];
  labels: KeyValue[];
  ports: PortRow[];
  mounts: MountRow[];
  network: string;
  aliases: string[];
  ipv4: string;
  restart: string;
  maxRetries: string;
  memoryMb: string;
  memoryReservationMb: string;
  cpus: string;
  cpuShares: string;
  pidsLimit: string;
  capAdd: string[];
  capDrop: string[];
  privileged: boolean;
  devices: DeviceSpec[];
  /** The GPU request, passed through as the GPU section edits it; null = none. */
  gpu: GpuSpec | null;
}

export function envRows(env: string[]): KeyValue[] {
  return env.map((e) => {
    const eq = e.indexOf("=");
    return eq < 0 ? { key: e, value: "" } : { key: e.slice(0, eq), value: e.slice(eq + 1) };
  });
}

export function toForm(s: ContainerSpec): Form {
  const num = (n: number) => (n ? String(n) : "");
  return {
    image: s.image,
    name: s.name,
    cmd: s.cmd,
    entrypoint: s.entrypoint,
    workingDir: s.workingDir,
    user: s.user,
    hostname: s.hostname,
    tty: s.tty,
    openStdin: s.openStdin,
    env: envRows(s.env),
    labels: fromRecord(s.labels),
    ports: s.ports.map((p) => ({
      hostIp: p.hostIp,
      hostPort: num(p.hostPort),
      containerPort: String(p.containerPort),
      protocol: p.protocol || "tcp",
    })),
    mounts: s.mounts.map((m) => ({
      type: m.type,
      source: m.source,
      target: m.target,
      readOnly: m.readOnly,
      sizeMb: bytesToMb(m.tmpfsSizeBytes),
      origSizeBytes: m.tmpfsSizeBytes,
    })),
    network: s.network || "bridge",
    aliases: s.aliases,
    ipv4: s.ipv4,
    restart: s.restart.name || "no",
    maxRetries: num(s.restart.maxRetries),
    memoryMb: bytesToMb(s.resources.memoryBytes),
    memoryReservationMb: bytesToMb(s.resources.memoryReservationBytes),
    cpus: nanoToCpus(s.resources.nanoCpus),
    cpuShares: num(s.resources.cpuShares),
    pidsLimit: num(s.resources.pidsLimit),
    capAdd: s.capAdd,
    capDrop: s.capDrop,
    privileged: s.privileged,
    devices: s.devices,
    gpu: s.gpu ?? null,
  };
}

/** Whole number from an input; "" → 0, anything else invalid → NaN. */
function int(s: string): number {
  const t = s.trim();
  if (t === "") return 0;
  return /^\d+$/.test(t) ? Number(t) : NaN;
}

/**
 * The spec to send, plus the env row of each spec.env index (blank rows are
 * skipped). Sizes and CPUs shown rounded keep their loaded exact value
 * unless their field was edited.
 */
export function toSpec(f: Form, initial: ContainerSpec): { spec: ContainerSpec; envRow: number[] } {
  const exact = (shown: string, orig: number, toShown: (n: number) => string, parse: (s: string) => number) =>
    shown === toShown(orig) ? orig : parse(shown);
  const envRow: number[] = [];
  const env: string[] = [];
  f.env.forEach((r, i) => {
    if (!r.key && !r.value) return;
    envRow.push(i);
    env.push(`${r.key.trim()}=${r.value}`);
  });
  const userNet = !["bridge", "host", "none"].includes(f.network) && !f.network.startsWith("container:");
  return {
    envRow,
    spec: {
      ...emptySpec(),
      image: f.image.trim(),
      name: f.name.trim(),
      cmd: f.cmd,
      entrypoint: f.entrypoint,
      workingDir: f.workingDir.trim(),
      user: f.user.trim(),
      hostname: f.hostname.trim(),
      tty: f.tty,
      openStdin: f.openStdin,
      env,
      labels: toRecord(f.labels),
      ports: f.ports.map((p) => ({
        hostIp: p.hostIp.trim(),
        hostPort: int(p.hostPort),
        containerPort: p.containerPort.trim() === "" ? NaN : int(p.containerPort),
        protocol: p.protocol,
      })),
      mounts: f.mounts.map((m) => ({
        type: m.type,
        source: m.type === "tmpfs" ? "" : m.source.trim(),
        target: m.target.trim(),
        readOnly: m.type === "tmpfs" ? false : m.readOnly,
        tmpfsSizeBytes: m.type === "tmpfs" ? exact(m.sizeMb, m.origSizeBytes, bytesToMb, mbToBytes) : 0,
      })),
      network: f.network.trim(),
      aliases: userNet ? f.aliases.map((a) => a.trim()).filter(Boolean) : [],
      ipv4: userNet ? f.ipv4.trim() : "",
      restart: { name: f.restart, maxRetries: f.restart === "on-failure" ? int(f.maxRetries) : 0 },
      resources: {
        memoryBytes: exact(f.memoryMb, initial.resources.memoryBytes, bytesToMb, mbToBytes),
        memoryReservationBytes: exact(f.memoryReservationMb, initial.resources.memoryReservationBytes, bytesToMb, mbToBytes),
        nanoCpus: exact(f.cpus, initial.resources.nanoCpus, nanoToCpus, cpusToNano),
        cpuShares: int(f.cpuShares),
        pidsLimit: int(f.pidsLimit),
      },
      capAdd: f.capAdd,
      capDrop: f.capDrop,
      privileged: f.privileged,
      devices: f.devices.map((d) => ({
        hostPath: d.hostPath.trim(),
        containerPath: d.containerPath.trim(),
        perms: d.perms.trim(),
      })),
      // Sent only when set, so a container without GPUs sends what it did before Milestone 5.
      ...(f.gpu ? { gpu: f.gpu } : {}),
    },
  };
}

// ---- sections -----------------------------------------------------------

export type SectionId =
  | "general"
  | "command"
  | "ports"
  | "mounts"
  | "env"
  | "labels"
  | "network"
  | "restart"
  | "resources"
  | "gpu"
  | "security";

export const defaultOpen: SectionId[] = ["general", "ports", "mounts", "env", "network", "restart"];

export function sectionOf(field: string): SectionId {
  const head = field.split(/[[.]/)[0];
  const map: Record<string, SectionId> = {
    image: "general",
    name: "general",
    cmd: "command",
    entrypoint: "command",
    workingDir: "command",
    user: "command",
    hostname: "command",
    ports: "ports",
    mounts: "mounts",
    env: "env",
    labels: "labels",
    network: "network",
    aliases: "network",
    ipv4: "network",
    restart: "restart",
    resources: "resources",
    capAdd: "security",
    capDrop: "security",
    privileged: "security",
    devices: "security",
    gpu: "gpu",
  };
  return map[head] ?? "general";
}
