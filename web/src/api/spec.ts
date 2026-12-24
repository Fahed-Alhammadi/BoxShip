import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { hostPath } from "./hosts";

// Container spec (the create/edit form model, M2 plan Tasks 8-9): types,
// API calls and the client-side checks that mirror the server's
// ContainerSpec.Validate (same field paths, so errors land on the same input).

export type MountType = "bind" | "volume" | "tmpfs";
export type PullPolicy = "missing" | "always" | "never";

export interface PortBinding {
  hostIp: string;
  /** 0 = a random free host port. */
  hostPort: number;
  containerPort: number;
  protocol: string;
}

export interface MountSpec {
  type: MountType;
  /** Host path (bind), volume name ("" = new anonymous volume), "" (tmpfs). */
  source: string;
  target: string;
  readOnly: boolean;
  tmpfsSizeBytes: number;
}

export interface RestartSpec {
  name: string;
  maxRetries: number;
}

export interface ResourceSpec {
  memoryBytes: number;
  memoryReservationBytes: number;
  nanoCpus: number;
  cpuShares: number;
  pidsLimit: number;
}

export interface DeviceSpec {
  hostPath: string;
  containerPath: string;
  perms: string;
}

export interface ContainerSpec {
  image: string;
  name: string;
  cmd: string[];
  entrypoint: string[];
  workingDir: string;
  user: string;
  hostname: string;
  tty: boolean;
  openStdin: boolean;
  env: string[];
  labels: Record<string, string>;
  ports: PortBinding[];
  mounts: MountSpec[];
  network: string;
  aliases: string[];
  ipv4: string;
  restart: RestartSpec;
  resources: ResourceSpec;
  capAdd: string[];
  capDrop: string[];
  privileged: boolean;
  devices: DeviceSpec[];
  /** NVIDIA GPU request (Milestone 5); missing or null = none. */
  gpu?: GpuSpec | null;
}

/**
 * GPU modes: "" none, "all", "count", "devices", or "custom" (set outside
 * BoxShip: shown read-only and sent back unchanged).
 */
export type GpuMode = "" | "all" | "count" | "devices" | "custom";

/** The GPU request of the form (HostConfig.DeviceRequests, driver nvidia). */
export interface GpuSpec {
  mode: GpuMode;
  /** Mode "count": 1-64. */
  count?: number;
  /** Mode "devices": 1-16 GPU indexes, GPU-… UUIDs or MIG-… IDs. */
  deviceIds?: string[] | null;
  /** Subset of gpu, utility, compute, graphics, video, display, compat32; must contain gpu. */
  capabilities?: string[] | null;
}

/** NVIDIA driver capabilities a GPU request may name (validate.GPUCapabilityNames). */
export const GPU_CAPABILITIES = ["gpu", "utility", "compute", "graphics", "video", "display", "compat32"] as const;
/** Ticked for a new GPU request (validate.DefaultGPUCapabilities). */
export const DEFAULT_GPU_CAPABILITIES = ["gpu", "utility", "compute"];
export const MAX_GPU_COUNT = 64;
export const MAX_GPU_DEVICE_IDS = 16;

const reGpuIndex = /^[0-9]{1,2}$/;
const reGpuUuid = /^GPU-[0-9a-fA-F-]{36}$/;
const reMigId = /^MIG-[0-9A-Za-z/-]{1,64}$/;

/** A GPU index ("0"), GPU UUID ("GPU-…") or MIG device ("MIG-…"). */
export function isGpuDeviceId(s: string): boolean {
  return reGpuIndex.test(s) || reGpuUuid.test(s) || reMigId.test(s);
}

/**
 * Checks a GPU request like the server (internal/docker/spec_gpu.go), with
 * the same field paths. "custom" carries no fields (the server sends it
 * bare and keeps the request as it is); whether it is allowed for this
 * container is the server's check.
 */
export function validateGpu(g: GpuSpec | null | undefined): FieldError | null {
  if (!g) return null;
  const err = (field: string, message: string): FieldError => ({ field, message });
  const modes: GpuMode[] = ["", "all", "count", "devices", "custom"];
  if (!modes.includes(g.mode)) return err("gpu.mode", "GPU mode must be none, all, count or devices");
  const count = g.count ?? 0;
  const ids = g.deviceIds ?? [];
  const caps = g.capabilities ?? [];
  if (g.mode === "count") {
    if (!Number.isInteger(count) || count < 1 || count > MAX_GPU_COUNT)
      return err("gpu.count", `number of GPUs must be 1-${MAX_GPU_COUNT}`);
  } else if (count !== 0) return err("gpu.count", 'a number of GPUs applies only to the "number of GPUs" mode');
  if (g.mode === "devices") {
    if (ids.length === 0 || ids.length > MAX_GPU_DEVICE_IDS) return err("gpu.deviceIds", `choose 1-${MAX_GPU_DEVICE_IDS} GPUs`);
    const seen = new Set<string>();
    for (let i = 0; i < ids.length; i++) {
      if (!isGpuDeviceId(ids[i])) return err(`gpu.deviceIds[${i}]`, "GPU must be an index, a GPU-… UUID or a MIG-… device");
      if (seen.has(ids[i])) return err(`gpu.deviceIds[${i}]`, "GPU listed twice");
      seen.add(ids[i]);
    }
  } else if (ids.length) return err("gpu.deviceIds", 'GPU devices apply only to the "specific GPUs" mode');
  if (caps.length) {
    if (g.mode === "" || g.mode === "custom") return err("gpu.capabilities", "capabilities apply only to a GPU request");
    const unknown = caps.find((c) => !(GPU_CAPABILITIES as readonly string[]).includes(c));
    if (unknown !== undefined) return err("gpu.capabilities", `unknown GPU capability "${unknown}"`);
    if (new Set(caps).size !== caps.length) return err("gpu.capabilities", "GPU capability listed twice");
    if (!caps.includes("gpu")) return err("gpu.capabilities", 'GPU capabilities must include "gpu"');
  }
  return null;
}

/** The spec as the server sends it: empty lists and maps may be null. */
export type RawContainerSpec = {
  [K in keyof ContainerSpec]: ContainerSpec[K] extends unknown[] | Record<string, string>
    ? ContainerSpec[K] | null
    : ContainerSpec[K];
};

export function emptySpec(): ContainerSpec {
  return {
    image: "",
    name: "",
    cmd: [],
    entrypoint: [],
    workingDir: "",
    user: "",
    hostname: "",
    tty: false,
    openStdin: false,
    env: [],
    labels: {},
    ports: [],
    mounts: [],
    network: "bridge",
    aliases: [],
    ipv4: "",
    restart: { name: "no", maxRetries: 0 },
    resources: { memoryBytes: 0, memoryReservationBytes: 0, nanoCpus: 0, cpuShares: 0, pidsLimit: 0 },
    capAdd: [],
    capDrop: [],
    privileged: false,
    devices: [],
  };
}

export function normalizeSpec(raw: RawContainerSpec): ContainerSpec {
  const e = emptySpec();
  return {
    ...e,
    ...raw,
    cmd: raw.cmd ?? [],
    entrypoint: raw.entrypoint ?? [],
    env: raw.env ?? [],
    labels: raw.labels ?? {},
    ports: raw.ports ?? [],
    mounts: raw.mounts ?? [],
    network: raw.network || "bridge",
    aliases: raw.aliases ?? [],
    restart: raw.restart ?? e.restart,
    resources: raw.resources ?? e.resources,
    capAdd: raw.capAdd ?? [],
    capDrop: raw.capDrop ?? [],
    devices: raw.devices ?? [],
  };
}

export interface CreateResult {
  id: string;
  warnings: string[];
}

export function specKey(hostId: string, id: string) {
  return ["container-spec", hostId, id];
}

/** GET …/containers/{id}/spec: the form model of an existing container. */
export function useContainerSpec(hostId: string, id: string, enabled = true) {
  return useQuery({
    queryKey: specKey(hostId, id),
    queryFn: () =>
      api.get<RawContainerSpec>(`${hostPath(hostId)}/containers/${encodeURIComponent(id)}/spec`).then(normalizeSpec),
    enabled,
    // Always load the container as it is now: a stale form would revert
    // changes made since.
    staleTime: 0,
    gcTime: 0,
    refetchOnMount: "always",
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
}

export function createContainer(hostId: string, body: { spec: ContainerSpec; pull: PullPolicy; start: boolean }) {
  return api.post<CreateResult>(`${hostPath(hostId)}/containers`, body);
}

/**
 * POST …/recreate. A 409 ApiError with field "force" means other containers
 * depend on this one (named in the message); retry with force to go ahead.
 */
export function recreateContainer(
  hostId: string,
  id: string,
  body: { spec: ContainerSpec; pull: PullPolicy; force?: boolean },
) {
  return api.post<CreateResult>(`${hostPath(hostId)}/containers/${encodeURIComponent(id)}/recreate`, body);
}

export const COMPOSE_PROJECT_LABEL = "com.docker.compose.project";

/** Engine-generated (anonymous) volume names are 64 hex characters. */
export function isAnonymousVolumeName(name: string): boolean {
  return /^[a-f0-9]{64}$/.test(name);
}

/** User-defined network (aliases and a fixed IP only apply there). */
export function isUserNetwork(network: string): boolean {
  return !!network && !["bridge", "default", "host", "none"].includes(network) && !network.startsWith("container:");
}

export interface DuplicateResult {
  spec: ContainerSpec;
  /** What was changed so the copy does not clash with the original. */
  notices: string[];
}

/**
 * The spec of a copy: name "<name>-copy", fixed host ports set to random
 * ones, no fixed IP, fresh anonymous volumes instead of the original's, and
 * no Compose labels (Compose would treat the copy as one of its own).
 */
export function duplicateSpec(spec: ContainerSpec): DuplicateResult {
  const notices: string[] = [];
  const ports = spec.ports.map((p) => (p.hostPort ? { ...p, hostPort: 0 } : p));
  if (spec.ports.some((p) => p.hostPort)) notices.push("Host ports cleared to avoid a conflict; the copy gets random ones.");
  if (spec.ipv4) notices.push("Fixed IP address cleared to avoid a conflict.");
  const mounts = spec.mounts.map((m) =>
    m.type === "volume" && isAnonymousVolumeName(m.source) ? { ...m, source: "" } : m,
  );
  if (spec.mounts.some((m) => m.type === "volume" && isAnonymousVolumeName(m.source)))
    notices.push("Anonymous volumes are new, empty ones for the copy.");
  const labels = Object.fromEntries(Object.entries(spec.labels).filter(([k]) => !k.startsWith("com.docker.compose.")));
  if (Object.keys(labels).length !== Object.keys(spec.labels).length)
    notices.push("Compose labels removed: the copy is not part of the stack.");
  const shared = mounts
    .filter((m) => (m.type === "volume" && m.source) || m.type === "bind")
    .map((m) => (m.type === "bind" ? `folder ${m.source}` : `volume ${m.source}`));
  if (shared.length)
    notices.push(
      `Shares data with the original: ${shared.join(", ")}. Two containers writing the same files can corrupt them, so the copy is not started unless you choose to.`,
    );
  // A GPU request set outside BoxShip cannot be sent for a new
  // container (the server keeps "custom" only for its own container).
  const customGpu = spec.gpu?.mode === "custom";
  if (customGpu) notices.push("The GPU request set outside BoxShip is not copied: choose the GPUs in the GPU section.");
  notices.push(
    "Settings the form does not show (log driver, healthcheck, DNS, extra hosts, ulimits, sysctls, extra networks, security options…) are not copied.",
  );
  const copy: ContainerSpec = { ...spec, name: spec.name ? `${spec.name}-copy` : "", ports, mounts, labels, ipv4: "" };
  if (customGpu) delete copy.gpu;
  return { spec: copy, notices };
}

// ---- unit conversion ---------------------------------------------------

const MiB = 1024 * 1024;

/** "512" (MB) → bytes; "" → 0; NaN for invalid input. */
export function mbToBytes(s: string): number {
  if (s.trim() === "") return 0;
  const n = Number(s);
  return Number.isFinite(n) && n >= 0 ? Math.round(n * MiB) : NaN;
}

/** bytes → "512" (MB, up to 2 decimals); 0 → "". */
export function bytesToMb(n: number): string {
  if (!n) return "";
  return String(Math.round((n / MiB) * 100) / 100);
}

/** "1.5" (CPUs) → nano CPUs; "" → 0; NaN for invalid input. */
export function cpusToNano(s: string): number {
  if (s.trim() === "") return 0;
  const n = Number(s);
  return Number.isFinite(n) && n >= 0 ? Math.round(n * 1e9) : NaN;
}

/** nano CPUs → "1.5"; 0 → "". */
export function nanoToCpus(n: number): string {
  if (!n) return "";
  return String(Math.round((n / 1e9) * 1000) / 1000);
}

// ---- .env parsing ------------------------------------------------------

export interface EnvParseResult {
  entries: string[];
  errors: string[];
}

/**
 * Parses a .env file: blank lines and # comments are skipped, an
 * "export " prefix is dropped, values may be "double quoted" (with \n, \t,
 * \" and \\ escapes) or 'single quoted' (literal); unquoted values end at
 * " #" (inline comment) and are trimmed.
 */
export function parseEnvFile(text: string): EnvParseResult {
  const entries: string[] = [];
  const errors: string[] = [];
  text.split(/\r?\n/).forEach((raw, i) => {
    let line = raw.trim();
    if (!line || line.startsWith("#")) return;
    if (line.startsWith("export ")) line = line.slice(7).trimStart();
    const eq = line.indexOf("=");
    const key = eq < 0 ? "" : line.slice(0, eq).trim();
    if (eq < 0 || !key || /\s/.test(key)) {
      errors.push(`line ${i + 1}: expected KEY=value`);
      return;
    }
    let rest = line.slice(eq + 1).trimStart();
    let value: string;
    if (rest.startsWith('"')) {
      let out = "";
      let j = 1;
      let closed = false;
      for (; j < rest.length; j++) {
        const c = rest[j];
        if (c === "\\" && j + 1 < rest.length) {
          const n = rest[++j];
          out += n === "n" ? "\n" : n === "t" ? "\t" : n === "r" ? "\r" : n;
        } else if (c === '"') {
          closed = true;
          break;
        } else out += c;
      }
      if (!closed) {
        errors.push(`line ${i + 1}: missing closing quote`);
        return;
      }
      value = out;
    } else if (rest.startsWith("'")) {
      const end = rest.indexOf("'", 1);
      if (end < 0) {
        errors.push(`line ${i + 1}: missing closing quote`);
        return;
      }
      value = rest.slice(1, end);
    } else {
      const hash = rest.search(/\s#/);
      if (hash >= 0) rest = rest.slice(0, hash);
      value = rest.trimEnd();
    }
    entries.push(`${key}=${value}`);
  });
  return { entries, errors };
}

// ---- client-side validation (mirrors the server) -----------------------

export interface FieldError {
  field: string;
  message: string;
}

const reName = /^\/?[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/;
const reRef = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/;
const reVolume = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$/;
const reUser = /^[A-Za-z0-9_.-]{1,64}(:[A-Za-z0-9_.-]{1,64})?$/;
const reIPv4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;
const reIPv6 = /^[0-9A-Fa-f:.]+$/;
const reHostname = /^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$/;

export const CAPABILITIES = [
  "AUDIT_CONTROL", "AUDIT_READ", "AUDIT_WRITE", "BLOCK_SUSPEND", "BPF", "CHECKPOINT_RESTORE", "CHOWN",
  "DAC_OVERRIDE", "DAC_READ_SEARCH", "FOWNER", "FSETID", "IPC_LOCK", "IPC_OWNER", "KILL", "LEASE",
  "LINUX_IMMUTABLE", "MAC_ADMIN", "MAC_OVERRIDE", "MKNOD", "NET_ADMIN", "NET_BIND_SERVICE", "NET_BROADCAST",
  "NET_RAW", "PERFMON", "SETFCAP", "SETGID", "SETPCAP", "SETUID", "SYS_ADMIN", "SYS_BOOT", "SYS_CHROOT",
  "SYS_MODULE", "SYS_NICE", "SYS_PACCT", "SYS_PTRACE", "SYS_RAWIO", "SYS_RESOURCE", "SYS_TIME",
  "SYS_TTY_CONFIG", "SYSLOG", "WAKE_ALARM",
];

function isCapability(c: string): boolean {
  const u = c.toUpperCase();
  return u === "ALL" || CAPABILITIES.includes(u.replace(/^CAP_/, ""));
}

/** Absolute, clean path: "/srv/data" (not "srv", "/a/../b", "/a/", "/a//b"). */
export function isAbsPath(p: string): boolean {
  if (!p.startsWith("/") || p.includes("\0")) return false;
  if (p === "/") return true;
  if (p.endsWith("/")) return false;
  return p
    .slice(1)
    .split("/")
    .every((seg) => seg !== "" && seg !== "." && seg !== "..");
}

function isIP(s: string): boolean {
  return reIPv4.test(s) || (s.includes(":") && reIPv6.test(s));
}

/** Returns the first invalid field, or null. Same rules and paths as the server. */
export function validateSpec(s: ContainerSpec): FieldError | null {
  const err = (field: string, message: string): FieldError => ({ field, message });
  if (!s.image.trim()) return err("image", "image is required");
  if (/\s/.test(s.image) || s.image.length > 512) return err("image", "invalid image reference");
  if (s.name && !reName.test(s.name))
    return err("name", "name must start with a letter or digit and contain only letters, digits, _ . - (at most 128)");
  for (const [field, list] of [["cmd", s.cmd], ["entrypoint", s.entrypoint]] as const) {
    const i = list.findIndex((a) => a.includes("\0"));
    if (i >= 0) return err(`${field}[${i}]`, "argument must not contain NUL");
  }
  if (s.workingDir && !isAbsPath(s.workingDir)) return err("workingDir", "working directory must be an absolute, clean path");
  if (s.user && !reUser.test(s.user)) return err("user", "user must be a name or ID, optionally with :group");
  if (s.hostname && (s.hostname.length > 253 || !reHostname.test(s.hostname))) return err("hostname", "invalid hostname");
  for (let i = 0; i < s.env.length; i++) {
    const eq = s.env[i].indexOf("=");
    if (eq <= 0) return err(`env[${i}]`, eq < 0 ? "must be KEY=value" : "name must not be empty");
  }
  for (const k of Object.keys(s.labels)) {
    if (!k || k.length > 256 || k.includes("=")) return err("labels", `label invalid key "${k}"`);
  }
  const seen = new Map<string, number>();
  for (let i = 0; i < s.ports.length; i++) {
    const p = s.ports[i];
    const f = `ports[${i}]`;
    if (!Number.isInteger(p.containerPort) || p.containerPort < 1 || p.containerPort > 65535)
      return err(`${f}.containerPort`, "container port must be 1-65535");
    if (!Number.isInteger(p.hostPort) || p.hostPort < 0 || p.hostPort > 65535)
      return err(`${f}.hostPort`, "host port must be 0-65535 (empty = random)");
    if (p.hostIp && !isIP(p.hostIp)) return err(`${f}.hostIp`, "invalid host IP");
    const proto = p.protocol || "tcp";
    if (!["tcp", "udp", "sctp"].includes(proto)) return err(`${f}.protocol`, "protocol must be tcp, udp or sctp");
    if (p.hostPort) {
      const key = `${p.hostIp}|${p.hostPort}|${proto}`;
      const j = seen.get(key);
      if (j !== undefined) return err(`${f}.hostPort`, `host port ${p.hostPort}/${proto} is already used by ports[${j}]`);
      seen.set(key, i);
    }
  }
  const targets = new Map<string, number>();
  for (let i = 0; i < s.mounts.length; i++) {
    const m = s.mounts[i];
    const f = `mounts[${i}]`;
    if (!isAbsPath(m.target)) return err(`${f}.target`, "target must be an absolute, clean path");
    const j = targets.get(m.target);
    if (j !== undefined) return err(`${f}.target`, `target is already used by mounts[${j}]`);
    targets.set(m.target, i);
    if (m.type === "bind" && !isAbsPath(m.source)) return err(`${f}.source`, "host path must be an absolute, clean path");
    if (m.type === "volume" && m.source && !reVolume.test(m.source)) return err(`${f}.source`, "invalid volume name");
    if (m.type === "tmpfs" && m.readOnly) return err(`${f}.readOnly`, "tmpfs cannot be read-only");
    if (!(m.tmpfsSizeBytes >= 0)) return err(`${f}.tmpfsSizeBytes`, "size must not be negative");
  }
  for (let i = 0; i < s.mounts.length; i++) {
    const m = s.mounts[i];
    if (m.target.includes(":")) return err(`mounts[${i}].target`, "path must not contain ':'");
    if (m.type === "bind" && m.source.includes(":")) return err(`mounts[${i}].source`, "path must not contain ':'");
  }
  const userNet = isUserNetwork(s.network);
  if (s.network.startsWith("container:")) {
    if (s.ports.length) return err("ports", "ports cannot be published with another container's network");
    if (s.hostname) return err("hostname", "the hostname comes from the other container with its network");
  }
  if (s.network.startsWith("container:") && !reRef.test(s.network.slice(10)))
    return err("network", "invalid container in network mode");
  if (userNet && !reRef.test(s.network)) return err("network", "invalid network name");
  if (s.aliases.length && !userNet) return err("aliases", "aliases need a user-defined network");
  for (let i = 0; i < s.aliases.length; i++) {
    if (!reRef.test(s.aliases[i]))
      return err(`aliases[${i}]`, "alias must start with a letter or digit and contain only letters, digits, _ . -");
  }
  if (s.ipv4) {
    if (!userNet) return err("ipv4", "a fixed IP needs a user-defined network");
    if (!reIPv4.test(s.ipv4)) return err("ipv4", "invalid IPv4 address");
  }
  if (s.restart.name === "on-failure") {
    if (!Number.isInteger(s.restart.maxRetries) || s.restart.maxRetries < 0)
      return err("restart.maxRetries", "retries must be a whole number, 0 or more");
  }
  const r = s.resources;
  const resourceFields: [keyof ResourceSpec, string][] = [
    ["memoryBytes", "resources.memoryBytes"],
    ["memoryReservationBytes", "resources.memoryReservationBytes"],
    ["nanoCpus", "resources.nanoCpus"],
    ["cpuShares", "resources.cpuShares"],
    ["pidsLimit", "resources.pidsLimit"],
  ];
  for (const [k, field] of resourceFields) {
    if (!Number.isInteger(r[k]) || r[k] < 0) return err(field, "must be a number, 0 or more");
  }
  if (r.memoryBytes > 0 && r.memoryReservationBytes > r.memoryBytes)
    return err("resources.memoryReservationBytes", "reservation must not exceed the memory limit");
  for (const [field, list] of [["capAdd", s.capAdd], ["capDrop", s.capDrop]] as const) {
    const i = list.findIndex((c) => !isCapability(c));
    if (i >= 0) return err(`${field}[${i}]`, `unknown capability "${list[i]}"`);
  }
  for (let i = 0; i < s.devices.length; i++) {
    const d = s.devices[i];
    const f = `devices[${i}]`;
    if (!isAbsPath(d.hostPath) || !d.hostPath.startsWith("/dev/")) return err(`${f}.hostPath`, "host path must be under /dev/");
    if (d.containerPath && !isAbsPath(d.containerPath)) return err(`${f}.containerPath`, "container path must be an absolute, clean path");
    if (d.perms && !/^(?!.*(.).*\1)[rwm]{1,3}$/.test(d.perms))
      return err(`${f}.perms`, "permissions must be a combination of r, w and m");
  }
  return validateGpu(s.gpu);
}
