// Shared API types. Each area keeps its own types and query hooks in its own
// file: hosts.ts, settings.ts, containers.ts, spec.ts, images.ts,
// networks.ts, volumes.ts, events.ts (Milestone 4: stacks.ts, registries.ts,
// templates.ts; their shared types are at the end of this file).

import type { RawContainerSpec } from "./spec";

export interface User {
  id: number;
  username: string;
  /** Optional profile details ("" when unset). */
  firstName?: string;
  lastName?: string;
  email?: string;
  isAdmin: boolean;
  /** An admin set this password: until it is changed, only the password page works. */
  mustChangePassword?: boolean;
  twoFactorEnabled?: boolean;
  /** Unused two-factor recovery codes (0 when two-factor sign-in is off). */
  recoveryCodesLeft?: number;
}

/** Longest first or last name, and longest email address, the server accepts. */
export const MAX_NAME_LENGTH = 64;
export const MAX_EMAIL_LENGTH = 254;

/** "First Last" when either name is set, else the username. */
export function displayName(u: { username: string; firstName?: string; lastName?: string }): string {
  const full = [u.firstName, u.lastName]
    .map((s) => (s ?? "").trim())
    .filter(Boolean)
    .join(" ");
  return full || u.username;
}

/** Client-side check of a first or last name; null when valid. */
export function nameError(name: string): string | null {
  return [...name.trim()].length > MAX_NAME_LENGTH ? `Use at most ${MAX_NAME_LENGTH} characters.` : null;
}

/** Client-side check of an optional email address; null when valid. The server has the last word. */
export function emailError(email: string): string | null {
  const v = email.trim();
  if (v === "") return null;
  if (v.length > MAX_EMAIL_LENGTH) return `Use at most ${MAX_EMAIL_LENGTH} characters.`;
  if (!/^[^\s@]+@[^\s@]+$/.test(v)) return "Enter an email address like name@example.com.";
  return null;
}

export interface Session {
  user: User;
  csrfToken: string;
}

export interface EngineInfo {
  version: string;
  os: string;
  arch: string;
}

/**
 * online: engine answers · unreachable: connected, engine does not answer ·
 * offline: agent not connected · pending: waiting for the agent's first
 * connect · refused: the agent's last attempt was refused (see `error`).
 */
export type HostStatus = "online" | "unreachable" | "offline" | "pending" | "refused";

export type HostKind = "local" | "agent";

/** Agent details of an agent host. The fields marked admin are only sent to admins. */
export interface AgentInfo {
  version?: string;
  /** E.g. a version difference between agent and server. */
  warning?: string;
  hostname?: string;
  connectedAt?: string;
  lastSeenAt?: string;
  /** admin */
  fingerprint?: string;
  /** admin */
  remoteAddr?: string;
  /** admin */
  firstAddr?: string;
  /** admin; set while a join token is outstanding */
  joinTokenExpiresAt?: string;
}

export interface Host {
  id: string;
  name: string;
  kind: HostKind | string;
  status: HostStatus;
  error: string;
  engine: EngineInfo;
  /** ID of the container BoxShip (server or agent) runs in on this host, if any. */
  selfContainerId?: string;
  /** Containers refused stop/remove/…: the self container plus BoxShip containers of hosts on the same engine. */
  protectedContainerIds?: string[];
  /** Ids of other hosts that are the same Docker engine. */
  sameEngineAs?: string[];
  agent?: AgentInfo;
  /** IP or domain name the host's published ports are reached at (Host settings); absent when not set. */
  address?: string;
}

export interface Port {
  ip: string;
  private: number;
  public: number;
  type: string;
}

export interface MountPoint {
  type: string;
  name: string;
  source: string;
  destination: string;
  rw: boolean;
}

/** Container as sent by the server: `ports` and `labels` may be null. */
export interface RawContainer {
  id: string;
  name: string;
  image: string;
  imageId?: string;
  state: string;
  status: string;
  created: string;
  ports: Port[] | null;
  labels: Record<string, string> | null;
  composeProject: string;
  mounts?: MountPoint[];
}

export interface Container extends RawContainer {
  ports: Port[];
  labels: Record<string, string>;
  mounts: MountPoint[];
}

export type ContainerAction = "start" | "stop" | "restart" | "pause" | "unpause" | "kill";

export function normalizeContainer(c: RawContainer): Container {
  return { ...c, ports: c.ports ?? [], labels: c.labels ?? {}, mounts: c.mounts ?? [] };
}

/**
 * True when the container is protected on this host (full ID match): BoxShip's
 * own container, or one of another host on the same engine.
 */
export function isSelfContainer(host: Host | undefined, containerId: string): boolean {
  if (!host) return false;
  if (host.protectedContainerIds?.includes(containerId)) return true;
  return !!host.selfContainerId && host.selfContainerId === containerId;
}

/** Result of an image, network or volume prune. */
export interface PruneReport {
  deleted: string[] | null;
  spaceReclaimed: number;
}

/** One line of an NDJSON progress stream (pull, build, import). */
export interface ProgressLine {
  id?: string;
  status?: string;
  current?: number;
  total?: number;
  stream?: string;
  error?: string;
  done?: boolean;
  imageId?: string;
  tags?: string[];
}

// ---------------------------------------------------------------------------
// Milestone 4: stacks, registries, app templates. These mirror the server's
// JSON (internal/server stacks_service.go, internal/stacks, internal/compose,
// and the registries and templates handlers); keep both sides in step.

/** Stack status from the containers with the stack's compose project label. */
/** "unknown": the engine did not answer, only the stored files are known. */
export type StackStatus = "running" | "partial" | "stopped" | "not-deployed" | "unknown";

export type StackSourceKind = "editor" | "template" | "git" | "adopted";

/** Whether a host can run stacks (GET /api/hosts/:h/stacks → runner). */
export interface RunnerInfo {
  enabled: boolean;
  /** Why not, with the fix (e.g. the compose line to add). */
  reason?: string;
  dir: string;
  composeVersion?: string;
}

/** One BoxShip stack in the list. */
export interface StackSummary {
  name: string;
  status: StackStatus;
  serviceCount: number;
  containerCount: number;
  runningCount: number;
  /** Saved files differ from the last successful deploy. */
  changed: boolean;
  sourceKind: StackSourceKind;
  /** Template title or Git URL, shown only. */
  sourceRef: string;
  updatedAt: string;
  deployedAt: string | null;
  lastError: string;
}

export interface StackService {
  name: string;
  containers: RawContainer[] | null;
}

/** GET /api/hosts/:h/stacks/:name, and the 201 answer of every create. */
export interface Stack extends StackSummary {
  hostId: string;
  compose: string;
  env: string;
  createdAt: string;
  /** User name; "" when unknown or deleted. */
  createdBy: string;
  updatedBy: string;
  services: StackService[] | null;
}

/** A compose project on the host that BoxShip does not manage. */
export interface ExternalStack {
  project: string;
  status: StackStatus;
  containerCount: number;
  runningCount: number;
  services: string[] | null;
  workingDir: string;
  /** BoxShip's own project: stop, remove and adopt are refused. */
  protected: boolean;
}

/** GET /api/hosts/:h/external-stacks/:project */
export interface ExternalStackDetail extends ExternalStack {
  configFiles: string[] | null;
  envFile: string;
  containers: RawContainer[] | null;
}

/** GET /api/hosts/:h/stacks */
export interface StacksResponse {
  runner: RunnerInfo;
  stacks: StackSummary[] | null;
  external: ExternalStack[] | null;
}

/** A validation error or lint warning at a 1-based line/column (0 = unknown). */
export interface ComposeIssue {
  line: number;
  column: number;
  /** Lint code of a warning ("privileged", "host-mount", …). */
  code?: string;
  message: string;
}

/** POST /api/hosts/:h/stacks/validate (always 200; errors block saving, warnings never do). */
export interface ValidateResult {
  errors: ComposeIssue[] | null;
  warnings: ComposeIssue[] | null;
  services: string[] | null;
  images: string[] | null;
}

/** POST /api/hosts/:h/external-stacks/:project/adopt-preview */
export interface AdoptPreview {
  compose: string;
  env: string;
  /** host: the file as read (paths rewritten); merged: several files merged; reconstructed: rebuilt from the containers. */
  source: "host" | "merged" | "reconstructed";
  warnings: ComposeIssue[] | null;
  /** Paths from the labels that could not be read. */
  unreadable: string[] | null;
}

/** One NDJSON line of a stack operation (deploy, stop, start, restart, remove). */
export interface StackLine {
  type: "output" | "done" | "error";
  text?: string;
  message?: string;
  /** Final line of a removal: folders left in the stack's directory. */
  kept?: string[];
}

export type RegistryKind = "dockerhub" | "ghcr" | "v2";

/** A saved registry login. The password never leaves the server. */
export interface Registry {
  id: number;
  name: string;
  kind: RegistryKind;
  /** Normalised: "docker.io", "ghcr.io" or host[:port]. */
  address: string;
  username: string;
  /** All users may pull with this login. */
  shared: boolean;
  hasPassword: boolean;
  /** Changes with the password; goes back in `base` (updateRegistry). */
  passwordVersion?: string;
  createdAt: string;
  updatedAt: string;
}

/** POST /api/registries/test */
export interface RegistryTestResult {
  ok: boolean;
  message: string;
}

export interface TemplateEnvOption {
  text: string;
  value: string;
  default?: boolean;
}

/** A variable the user fills in when deploying a template. */
export interface TemplateEnvField {
  name: string;
  label: string;
  description: string;
  default: string;
  /** Set by the template; not shown in the form. */
  preset: boolean;
  /** Choices; the value must be one of them. */
  select?: TemplateEnvOption[] | null;
}

export interface TemplateRepository {
  url: string;
  ref?: string;
  stackfile: string;
}

/** One app template (v2/v3 app-template JSON, normalised by the server). */
export interface Template {
  id: string;
  type: "container" | "stack";
  title: string;
  description: string;
  /** Plain text (HTML removed by the server); never rendered as HTML. */
  note: string;
  categories: string[] | null;
  platform: string;
  administratorOnly: boolean;
  env: TemplateEnvField[] | null;
  /** Container templates: the create form's spec, computed by the server. */
  containerSpec?: RawContainerSpec | null;
  /** Stack templates: where the compose file is fetched from, once. */
  repository?: TemplateRepository | null;
}

/** GET /api/templates */
export interface TemplatesResponse {
  source: { url: string; fetchedAt: string | null; error: string };
  /** Templates in the list that were invalid or Swarm-only. */
  skipped: number;
  templates: Template[] | null;
}

// ---- Milestone 5: metrics and GPU (mirror internal/metrics,
// internal/server/gpu_types.go and internal/hostprobe) ----

/** One host sample (history bucket or live frame); null = not measured (a gap, never 0). */
export interface HostPoint {
  /** Unix seconds, start of the bucket. */
  t: number;
  /** % of all CPUs, 0-100. */
  cpu: number | null;
  load1: number | null;
  /** Bytes: total − available. */
  memUsed: number | null;
  memTotal: number | null;
  swapUsed: number | null;
  swapTotal: number | null;
  /** Bytes per second. */
  netRx: number | null;
  netTx: number | null;
  /** Docker data root's file system, last helper result. */
  diskUsed: number | null;
  diskTotal: number | null;
  /** Running containers. */
  running: number | null;
}

/** One container sample. */
export interface ContainerPoint {
  t: number;
  /** 100 = one full CPU (like docker stats). */
  cpu: number | null;
  memUsed: number | null;
  memLimit: number | null;
  /** Bytes per second. */
  netRx: number | null;
  netTx: number | null;
  blkRead: number | null;
  blkWrite: number | null;
}

export type MetricsRange = "1h" | "6h" | "24h" | "72h" | "168h";

/** A bucketed series (at most 360 points). */
export interface History<T> {
  range: MetricsRange;
  /** Seconds per point. */
  step: number;
  /** Oldest first; buckets without data are left out. */
  points: T[] | null;
}

/** One file system's use, from the disk helper. */
export interface Disk {
  /** "/" or the Docker data root. */
  path: string;
  used: number;
  total: number;
  /** Unix seconds of the measurement. */
  at: number;
}

export type MetricsSource = "host" | "container";

/** A frame of the live host socket. */
export type HostLive =
  | (HostPoint & { type: "sample"; source: MetricsSource; notes?: string[] | null })
  | { type: "error"; message: string };

/** One card on the home dashboard. */
export interface HostSummary {
  hostId: string;
  /** null until the first tick. */
  latest: HostPoint | null;
  /** Last 60 minutes, one value per tick. */
  cpu: number[] | null;
  /** % used. */
  mem: number[] | null;
  disk: Disk[] | null;
  running: number;
  stopped: number;
  /** 0 = none or unknown. */
  gpus: number;
  notes: string[] | null;
}

/** GET /api/metrics/summary */
export interface MetricsSummary {
  /** History on (Settings → Server). */
  enabled: boolean;
  /** Seconds. */
  interval: number;
  /** How long history is kept (Settings → Server), for everyone's range picker. */
  retentionHours?: number;
  hosts: HostSummary[] | null;
}

/** GET /api/hosts/{h}/metrics */
export interface HostMetrics {
  host: History<HostPoint>;
  disk: Disk[] | null;
  /** "" while the probe has not answered yet. */
  source: MetricsSource | "";
  notes: string[] | null;
}

/** One row of GET /api/hosts/{h}/metrics/containers. */
export interface ContainerRow {
  name: string;
  containerId: string;
  latest: ContainerPoint | null;
  /** Last 60 minutes. */
  cpu: number[] | null;
}

/** One NVIDIA GPU of a host. */
export interface Gpu {
  /** Order of the PCI bus address (nvidia-smi's order). */
  index: number;
  uuid: string;
  model: string;
  busId: string;
}

/** GET /api/hosts/{h}/gpus */
export interface GpuInfo {
  /** The engine can run GPU containers (nvidia runtime or CDI devices). */
  available: boolean;
  /** "nvidia" is in docker info Runtimes. */
  runtime: boolean;
  defaultRuntime: string;
  /** nvidia.com/gpu=… CDI devices the engine discovered. */
  cdi: string[] | null;
  devices: Gpu[] | null;
  /** "host" when the host probe answered, "" otherwise (old agent, not Linux). */
  source: "host" | "";
  reason?: string;
}

/** One GPU's state as nvidia-smi reported it; null = the GPU does not report it (never 0). */
export interface GpuReading {
  index: number;
  uuid: string;
  /** Percent, 0-100. */
  load: number | null;
  /** °C */
  temperature: number | null;
  /** Bytes. */
  memoryUsed: number | null;
  memoryTotal: number | null;
  /** Watts. */
  power: number | null;
  /** Percent, 0-100. */
  fan: number | null;
}

/** GET /api/hosts/{h}/gpus/readings */
export interface GpuReadings {
  readings: GpuReading[] | null;
  /** Unix seconds of the reading; 0 = none. */
  at: number;
  /** Why there are no readings. */
  note?: string;
}

// Milestone 6: image updates and BoxShip updates. These mirror
// internal/updates/updates.go and internal/selfupdate/selfupdate.go.

/** Update state of one (host, image reference, image ID). */
export type UpdateStatus = "current" | "available" | "pulled" | "not-checkable" | "error" | "ignored";

/** One check result. */
export interface UpdateCheck {
  hostId: string;
  /** Normalised, as the containers use it ("docker.io/library/nginx:1.27"). */
  imageRef: string;
  /** sha256:… the containers run. */
  imageId: string;
  status: UpdateStatus;
  reason?: string;
  localDigest?: string;
  remoteDigest?: string;
  /** "hub" (the server asked Docker Hub), "engine" (the host's engine asked), "" (not checked). */
  source: "hub" | "engine" | "";
  checkedAt: string;
  lastOkAt?: string;
}

/** A container that runs a target's image. */
export interface UpdateContainerRef {
  id: string;
  name: string;
  /** BoxShip stack (managed) or compose project (external). */
  stack?: string;
  service?: string;
  managed: boolean;
  /** BoxShip's own container: updated from Settings → BoxShip updates only. */
  protected: boolean;
  state: string;
  /** An administrator set this container (or its BoxShip stack) to update automatically. */
  auto?: boolean;
  /** The automatic update to the offered version failed at this time; it is not tried again for that version. */
  autoFailedAt?: string;
}

/** A kept previous image a manual rollback restores. */
export interface UpdateRollback {
  id: number;
  oldImageId: string;
  newImageId: string;
  /** boxship-rollback:… */
  tag: string;
  at: string;
  expires: string;
}

/** One row of GET /api/hosts/{h}/updates. */
export interface UpdateTarget extends UpdateCheck {
  containers: UpdateContainerRef[];
  rollback?: UpdateRollback;
}

/** A host's update counts. */
export interface UpdatesHostSummary {
  hostId: string;
  /** Containers (not images) with available or pulled. */
  available: number;
  /** Stacks with at least one. */
  stacks: number;
  notCheckable: number;
  errors: number;
  lastRun?: string;
  nextRun?: string;
  running: boolean;
}

/** GET /api/hosts/{h}/updates */
export interface HostUpdates {
  summary: UpdatesHostSummary;
  targets: UpdateTarget[];
  /** What Roll back does to each stack that offers it: its last update only. */
  stackRollbacks?: StackRollback[];
}

/** One service a stack rollback takes to another image. */
export interface StackRollbackService {
  service: string;
  imageRef: string;
  /** What it runs now, and what it runs after the rollback. */
  fromImageId: string;
  toImageId: string;
}

export interface StackRollback {
  stack: string;
  at: string;
  expires: string;
  /** Exactly the services that go back, by name. */
  services: StackRollbackService[];
}

/** GET /api/updates/summary (only hosts the caller may use). */
export interface UpdatesSummary {
  enabled: boolean;
  intervalHours: number;
  total: number;
  hosts: UpdatesHostSummary[];
  boxShip: { current: string; available?: { version: string } };
}

export type UpdateJobKind =
  | "container"
  | "stack"
  | "host-all"
  | "rollback-container"
  | "rollback-stack"
  | "server"
  | "agent"
  | "agents-all"
  /** A change of a container's settings that could not be finished (only those are listed). */
  | "edit-container";

export type UpdateJobStatus = "running" | "done" | "failed" | "rolled-back" | "handed-over" | "interrupted";

/** One line of a job's log. */
export interface UpdateStep {
  at: string;
  level: "info" | "warn" | "error";
  text: string;
}

/** One target of an update-all job. */
export interface UpdateJobItem {
  kind: UpdateJobKind;
  target: string;
  hostId?: string;
  status: UpdateJobStatus | "pending" | "skipped";
  error?: string;
  /** The digest the item was updated to (stacks: sorted, comma-joined). Absent in older jobs. */
  digest?: string;
  /** Image ID before and after the update, when the server recorded them. */
  previousImage?: string;
  newImage?: string;
  /** A stack's services and their images before and after. */
  services?: { service: string; previousImage?: string; newImage?: string }[];
}

/** GET /api/updates/jobs/{id} */
export interface UpdateJob {
  id: string;
  kind: UpdateJobKind;
  hostId?: string;
  target: string;
  status: UpdateJobStatus;
  error?: string;
  steps: UpdateStep[];
  items?: UpdateJobItem[];
  startedBy: number;
  startedAt: string;
  endedAt?: string;
  /** Where a running job is; absent before its first stage and once it ended. */
  progress?: UpdateProgress;
}

/** Stage `step` of `steps`, and how much of a download is done. */
export interface UpdateProgress {
  step: number;
  steps: number;
  label: string;
  /** Percent of this stage; absent when the stage cannot be measured. */
  percent?: number;
  doneBytes?: number;
  totalBytes?: number;
}

/** 202 answer of every update, rollback and self-update request. */
export interface UpdateJobStarted {
  jobId: string;
}

/** One agent row of the BoxShip updates page. */
export interface AgentUpdate {
  hostId: string;
  name: string;
  status: string;
  version: string;
  imageId?: string;
  targetImageId?: string;
  canUpdate: boolean;
  reason?: string;
  lastJob?: UpdateJob;
}

/** GET /api/system/update (admins). */
export interface SystemUpdate {
  supported: boolean;
  /** Why updating from the UI is not available here. */
  reason?: string;
  current: { version: string; imageRef?: string; imageId?: string; digest?: string };
  available?: { version: string; digest: string; downloaded: boolean; changelogUrl?: string; imageId?: string };
  /** The failed background download of the available image; absent without a failure. */
  download?: { state: "failed"; error: string; failures: number; nextAttempt: string };
  lastJob?: UpdateJob;
  agents: AgentUpdate[];
}
