// Milestone 6: image updates and BoxShip updates (API in
// docs/plans/m6-updates.md, "API surface"). The exported hook names,
// parameters and result shapes are used by shared pages and must stay.
import { useEffect, useMemo } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router";
import { api, ApiError, request, send } from "./client";
import { noteVersion, useLivePoll } from "./live";
import type {
  HostUpdates,
  StackRollback,
  SystemUpdate,
  UpdateJob,
  UpdateJobStarted,
  UpdateJobStatus,
  UpdatesHostSummary,
  UpdatesSummary,
  UpdateTarget,
} from "./types";

/** The part of a query result the pages read. useQuery results fit it. */
export interface QueryLike<T> {
  data: T | undefined;
  error: Error | null;
  isPending: boolean;
  /** When the data was last read, in ms (0 = never). */
  dataUpdatedAt: number;
  isFetching: boolean;
  refetch: () => unknown;
}

const enc = encodeURIComponent;
const hostBase = (hostId: string) => `/hosts/${enc(hostId)}`;

// Query keys: everything under ["updates"], so one invalidation refreshes
// every badge, banner and page after a job ends.
export const updatesKey = ["updates"] as const;
export const updatesSummaryKey = ["updates", "summary"] as const;
export const hostUpdatesKey = (hostId: string) => ["updates", "host", hostId] as const;
export const hostUpdateJobsKey = (hostId: string) => ["updates", "host", hostId, "jobs"] as const;
export const updateJobKey = (jobId: string) => ["updates", "job", jobId] as const;
export const systemUpdateKey = ["updates", "system"] as const;

const SUMMARY_POLL_MS = 60_000;
const RUNNING_POLL_MS = 3_000;

// ---- Normalisation: never trust a shape the pages index into. ----

function arr<T>(v: unknown): T[] {
  return Array.isArray(v) ? (v as T[]) : [];
}

function obj(v: unknown): Record<string, unknown> {
  return v !== null && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
}

function normalizeHostSummary(v: unknown, hostId = ""): UpdatesHostSummary {
  const s = obj(v);
  const n = (k: string) => (typeof s[k] === "number" ? (s[k] as number) : 0);
  return {
    hostId: typeof s.hostId === "string" ? s.hostId : hostId,
    available: n("available"),
    stacks: n("stacks"),
    notCheckable: n("notCheckable"),
    errors: n("errors"),
    lastRun: typeof s.lastRun === "string" ? s.lastRun : undefined,
    nextRun: typeof s.nextRun === "string" ? s.nextRun : undefined,
    running: s.running === true,
  };
}

export function normalizeSummary(v: unknown): UpdatesSummary {
  const s = obj(v);
  const dp = obj(s.boxShip);
  const avail = obj(dp.available);
  return {
    enabled: s.enabled !== false,
    intervalHours: typeof s.intervalHours === "number" ? s.intervalHours : 0,
    total: typeof s.total === "number" ? s.total : 0,
    hosts: arr<unknown>(s.hosts).map((h) => normalizeHostSummary(h)),
    boxShip: {
      current: typeof dp.current === "string" ? dp.current : "",
      ...(typeof avail.version === "string" && avail.version ? { available: { version: avail.version } } : {}),
    },
  };
}

export function normalizeHostUpdates(v: unknown, hostId: string): HostUpdates {
  const d = obj(v);
  return {
    summary: normalizeHostSummary(d.summary, hostId),
    targets: arr<UpdateTarget>(d.targets).map((t) => ({ ...t, containers: arr(t.containers) })),
    stackRollbacks: arr<StackRollback>(d.stackRollbacks).map((r) => ({ ...r, services: arr(r.services) })),
  };
}

function normalizeJob(v: unknown): UpdateJob {
  const j = obj(v) as unknown as UpdateJob;
  return { ...j, steps: arr(j.steps), items: j.items ? arr(j.items) : undefined };
}

function normalizeSystem(v: unknown): SystemUpdate {
  const s = obj(v) as unknown as SystemUpdate;
  return {
    ...s,
    supported: s.supported === true,
    current: { version: "", ...obj(s.current) } as SystemUpdate["current"],
    agents: arr(s.agents),
  };
}

// ---- Queries ----

/** GET /api/updates/summary, polled every 60 s. */
export function useUpdatesSummary(): QueryLike<UpdatesSummary> {
  return useQuery({
    queryKey: updatesSummaryKey,
    queryFn: async () => {
      const summary = normalizeSummary(await api.get<unknown>("/updates/summary"));
      noteVersion("summary", summary.boxShip.current);
      return summary;
    },
    refetchInterval: SUMMARY_POLL_MS,
    staleTime: 10_000,
  });
}

/** GET /api/hosts/{h}/updates, polled every 60 s (every 3 s while a check runs) and after a job ends. */
export function useHostUpdates(hostId: string): QueryLike<HostUpdates> {
  return useQuery({
    queryKey: hostUpdatesKey(hostId),
    queryFn: async () => normalizeHostUpdates(await api.get<unknown>(`${hostBase(hostId)}/updates`), hostId),
    enabled: hostId !== "",
    refetchInterval: (q) => (q.state.data?.summary.running ? RUNNING_POLL_MS : SUMMARY_POLL_MS),
    staleTime: 10_000,
  });
}

/** The targets of a host, looked up by container ID, image ID and stack name. */
export interface UpdateIndex {
  byContainer: Map<string, UpdateTarget>;
  byImage: Map<string, UpdateTarget[]>;
  byStack: Map<string, UpdateTarget[]>;
  /** What Roll back does, by stack name. */
  rollbackByStack: Map<string, StackRollback>;
}

function push<K>(m: Map<K, UpdateTarget[]>, k: K, t: UpdateTarget) {
  const list = m.get(k);
  if (!list) m.set(k, [t]);
  else if (!list.includes(t)) list.push(t);
}

/** Builds the lookup maps (pure; exported for tests). */
export function indexTargets(targets: UpdateTarget[], stackRollbacks: StackRollback[] = []): UpdateIndex {
  const byContainer = new Map<string, UpdateTarget>();
  const byImage = new Map<string, UpdateTarget[]>();
  const byStack = new Map<string, UpdateTarget[]>();
  for (const t of targets) {
    if (t.imageId) push(byImage, t.imageId, t);
    for (const c of t.containers) {
      if (c.id) byContainer.set(c.id, t);
      if (c.stack) push(byStack, c.stack, t);
    }
  }
  return { byContainer, byImage, byStack, rollbackByStack: new Map(stackRollbacks.map((r) => [r.stack, r])) };
}

/** Derived from useHostUpdates. */
export function useUpdateIndex(hostId: string): UpdateIndex {
  const { data } = useHostUpdates(hostId);
  return useMemo(() => indexTargets(data?.targets ?? [], data?.stackRollbacks), [data]);
}

/** A target offers an update (available or pulled). */
export function isOutdated(t: UpdateTarget | undefined): boolean {
  return t !== undefined && (t.status === "available" || t.status === "pulled");
}

/** Job states after which nothing changes any more. handed-over is not one: the helper finishes it. */
export function isFinalJob(status: UpdateJobStatus | undefined): boolean {
  return status === "done" || status === "failed" || status === "rolled-back" || status === "interrupted";
}

/**
 * GET /api/updates/jobs/{id}: every second while open is true, else every
 * 5 s; stops at a final state, then refreshes every update view (the
 * containers, stacks and images lists too).
 */
export function useUpdateJob(jobId: string | null, open = true): QueryLike<UpdateJob> {
  const queryClient = useQueryClient();
  const q = useQuery({
    queryKey: updateJobKey(jobId ?? ""),
    queryFn: async () => normalizeJob(await api.get<unknown>(`/updates/jobs/${enc(jobId ?? "")}`)),
    enabled: !!jobId,
    refetchInterval: (query) => (isFinalJob(query.state.data?.status) ? false : open ? 1_000 : 5_000),
    // A job may be unreachable for a moment (the server restarts on a self-update).
    retry: 2,
  });
  const final = isFinalJob(q.data?.status);
  const hostId = q.data?.hostId;
  useEffect(() => {
    if (!final) return;
    void queryClient.invalidateQueries({ queryKey: updatesKey, predicate: (k) => k.queryKey[1] !== "job" });
    if (hostId) {
      void queryClient.invalidateQueries({ queryKey: ["containers", hostId] });
      void queryClient.invalidateQueries({ queryKey: ["stacks", hostId] });
      void queryClient.invalidateQueries({ queryKey: ["images", hostId] });
    }
  }, [final, hostId, queryClient]);
  return q;
}

/** GET /api/hosts/{h}/updates/jobs?limit=20: the host's recent jobs, newest first. */
export function useHostUpdateJobs(hostId: string, limit = 20): QueryLike<UpdateJob[]> {
  return useQuery({
    queryKey: hostUpdateJobsKey(hostId),
    queryFn: async () => {
      const d = await api.get<unknown>(`${hostBase(hostId)}/updates/jobs?limit=${limit}`);
      // An array, or {jobs:[…]}.
      return arr<unknown>(Array.isArray(d) ? d : obj(d).jobs).map(normalizeJob);
    },
    enabled: hostId !== "",
    refetchInterval: (q) => (q.state.data?.some((j) => !isFinalJob(j.status)) ? RUNNING_POLL_MS : SUMMARY_POLL_MS),
  });
}

/** GET /api/system/update (admins); every 3 s while its last job runs, else every 60 s. */
export function useSystemUpdate(enabled = true): QueryLike<SystemUpdate> {
  return useQuery({
    queryKey: systemUpdateKey,
    queryFn: async () => normalizeSystem(await api.get<unknown>("/system/update")),
    enabled,
    refetchInterval: (q) => {
      const d = q.state.data;
      const running = d && [d.lastJob, ...d.agents.map((a) => a.lastJob)].some((j) => j && !isFinalJob(j.status));
      return running ? RUNNING_POLL_MS : SUMMARY_POLL_MS;
    },
  });
}

/** The "Only outdated" filter, kept in the URL as ?updates=1. */
export function useOutdatedOnly(): [boolean, (on: boolean) => void] {
  const [params, setParams] = useSearchParams();
  const on = params.get("updates") === "1";
  const set = (next: boolean) =>
    setParams(
      (p) => {
        const q = new URLSearchParams(p);
        if (next) q.set("updates", "1");
        else q.delete("updates");
        return q;
      },
      { replace: true },
    );
  return [on, set];
}

// ---- Actions ----

/** 429 answer of a Check now: try again after retryAfter seconds. */
export class RateLimitedError extends ApiError {
  readonly retryAfter: number;
  constructor(message: string, retryAfter: number) {
    super(429, message);
    this.name = "RateLimitedError";
    this.retryAfter = retryAfter;
  }
}

/** Seconds of a Retry-After header (seconds or an HTTP date); 60 when missing or odd. */
export function parseRetryAfter(v: string | null, now = Date.now()): number {
  if (!v) return 60;
  const t = v.trim();
  if (/^\d+$/.test(t)) return Math.min(86_400, Math.max(1, Number(t)));
  const at = Date.parse(t);
  if (Number.isNaN(at)) return 60;
  return Math.min(86_400, Math.max(1, Math.ceil((at - now) / 1000)));
}

/**
 * POST of a Check now. Like client.send, but a 429 keeps its Retry-After
 * (RateLimitedError), which the page turns into "try again in N s".
 */
async function postCheck(path: string, body?: unknown): Promise<void> {
  const res = await request(
    "POST",
    path,
    body === undefined ? {} : { body: JSON.stringify(body), headers: { "Content-Type": "application/json" } },
  );
  if (res.ok) return;
  let message = `request failed (${res.status})`;
  try {
    const data = (await res.json()) as { error?: unknown };
    if (typeof data.error === "string" && data.error) message = data.error;
  } catch {
    // keep the generic message
  }
  if (res.status === 429) throw new RateLimitedError(message, parseRetryAfter(res.headers.get("Retry-After")));
  throw new ApiError(res.status, message);
}

/** POST /api/hosts/{h}/updates/check (202; 429 with Retry-After at most once a minute). */
export function checkHostUpdates(hostId: string): Promise<void> {
  return postCheck(`${hostBase(hostId)}/updates/check`);
}

/**
 * POST /api/hosts/{h}/updates/check-image: Check now for one image of the
 * host; resolves when the check is done (429 with Retry-After within 10 s
 * of its last check).
 */
export function checkImageUpdates(hostId: string, imageRef: string): Promise<void> {
  return postCheck(`${hostBase(hostId)}/updates/check-image`, { imageRef });
}

/** POST /api/updates/check: every online host (admins). */
export function checkAllUpdates(): Promise<void> {
  return postCheck("/updates/check");
}

/** A request whose answer body does not matter (202, 204 or an empty 200). */
async function sendJSON(method: string, path: string, body?: unknown): Promise<void> {
  await send(
    method,
    path,
    body === undefined ? {} : { body: JSON.stringify(body), headers: { "Content-Type": "application/json" } },
  );
}

export interface IgnoreBody {
  imageRef: string;
  digest: string;
}

/** POST /api/hosts/{h}/updates/ignore: hide "update available" for this digest. */
export async function ignoreUpdate(hostId: string, body: IgnoreBody): Promise<void> {
  await sendJSON("POST", `${hostBase(hostId)}/updates/ignore`, body);
}

/** DELETE /api/hosts/{h}/updates/ignore: show it again. */
export async function unignoreUpdate(hostId: string, body: IgnoreBody): Promise<void> {
  await sendJSON("DELETE", `${hostBase(hostId)}/updates/ignore`, body);
}

const containerBase = (hostId: string, id: string) => `${hostBase(hostId)}/containers/${enc(id)}`;
const stackBase = (hostId: string, name: string) => `${hostBase(hostId)}/stacks/${enc(name)}`;

export function updateContainer(hostId: string, id: string, body: { digest: string; force?: boolean }) {
  return api.post<UpdateJobStarted>(`${containerBase(hostId, id)}/update`, body);
}

export function rollbackContainer(hostId: string, id: string) {
  return api.post<UpdateJobStarted>(`${containerBase(hostId, id)}/rollback`);
}

export function forgetContainerRollback(hostId: string, id: string): Promise<void> {
  return sendJSON("DELETE", `${containerBase(hostId, id)}/rollback`);
}

/** services: {service: digest}; omitted = every service with an update. */
export function updateStack(hostId: string, name: string, services?: Record<string, string>) {
  return api.post<UpdateJobStarted>(`${stackBase(hostId, name)}/update`, services ? { services } : {});
}

/** services: the ones the user confirmed; the server refuses (409) when others would go back now. */
export function rollbackStack(hostId: string, name: string, services?: string[]) {
  return api.post<UpdateJobStarted>(`${stackBase(hostId, name)}/rollback`, services ? { services } : undefined);
}

export function forgetStackRollback(hostId: string, name: string): Promise<void> {
  return sendJSON("DELETE", `${stackBase(hostId, name)}/rollback`);
}

/** PUT /api/hosts/{h}/updates/auto (admin): update this container or BoxShip stack automatically, or stop. */
export async function setAutoUpdate(
  hostId: string,
  body: { kind: "container" | "stack"; target: string; enabled: boolean },
): Promise<void> {
  await sendJSON("PUT", `${hostBase(hostId)}/updates/auto`, body);
}

// ---- The reviewed update plan (GET /updates/plan, POST /updates/all) ----

/** One service of a planned item: the container and the image it moves to. */
export interface PlanService {
  service: string;
  container: string;
  image: string;
  digest: string;
}

/** One workload the server would update, at the digest it would install. */
export interface PlanItem {
  kind: "container" | "stack";
  target: string;
  /** Stacks: the services' digests, sorted and comma-joined. */
  digest: string;
  services: PlanService[];
}

/** GET /api/hosts/{h}/updates/plan: exactly what Update would run now. */
export interface UpdatePlan {
  items: PlanItem[];
  /** Some containers could not be read: the list may miss workloads. */
  incomplete: boolean;
  unreadable: string[];
  limit: number;
}

/** What a confirmation approves: the server runs these and nothing else. */
export interface PlanChoice {
  kind: "container" | "stack";
  target: string;
  digest: string;
}

const str = (v: unknown) => (typeof v === "string" ? v : "");

export function normalizePlan(v: unknown): UpdatePlan {
  const d = obj(v);
  return {
    items: arr<unknown>(d.items)
      .map(obj)
      .filter((i) => (i.kind === "container" || i.kind === "stack") && typeof i.target === "string" && i.target !== "")
      .map((i) => ({
        kind: i.kind as PlanItem["kind"],
        target: i.target as string,
        digest: str(i.digest),
        services: arr<unknown>(i.services)
          .map(obj)
          .map((s) => ({ service: str(s.service), container: str(s.container), image: str(s.image), digest: str(s.digest) })),
      })),
    incomplete: d.incomplete === true,
    unreadable: arr<unknown>(d.unreadable).filter((n): n is string => typeof n === "string"),
    limit: typeof d.limit === "number" ? d.limit : 0,
  };
}

/** GET /api/hosts/{h}/updates/plan. */
export async function fetchUpdatePlan(hostId: string): Promise<UpdatePlan> {
  return normalizePlan(await api.get<unknown>(`${hostBase(hostId)}/updates/plan`));
}

/** 409 "plan-changed": what the dialog showed is no longer what would run. */
export class PlanChangedError extends ApiError {
  constructor(message: string) {
    super(409, message);
    this.name = "PlanChangedError";
  }
}

/**
 * POST /api/hosts/{h}/updates/all: the reviewed items, one at a time,
 * stopping at the first failure. Without items the server plans itself
 * (older callers). A 409 with code "plan-changed" throws PlanChangedError.
 */
export async function updateAllOnHost(hostId: string, items?: PlanChoice[]): Promise<UpdateJobStarted> {
  const res = await request("POST", `${hostBase(hostId)}/updates/all`, {
    body: JSON.stringify(items ? { items } : {}),
    headers: { "Content-Type": "application/json" },
  });
  let data: Record<string, unknown> = {};
  try {
    data = obj(await res.json());
  } catch {
    // no body
  }
  // Not client.send: it drops the error code.
  if (res.ok) return { jobId: str(data.jobId) };
  const message = str(data.error) || `request failed (${res.status})`;
  if (res.status === 409 && data.code === "plan-changed") throw new PlanChangedError(message);
  throw new ApiError(res.status, message);
}

/** POST /api/system/update/check (admins). */
export function checkSystemUpdate() {
  return api.post<SystemCheckResult>("/system/update/check", {});
}

/**
 * The server waits for the registry's answer: "checked" = GET /system/update
 * now shows it, "failed" = no answer (error says why), "checking" = the
 * answer is taking long and will show up later.
 */
export interface SystemCheckResult {
  status: "checked" | "failed" | "checking";
  error?: string;
}

/** POST /api/system/update: the server restarts. backup = copy the database first. */
export function updateServer(digest: string, backup = true) {
  return api.post<UpdateJobStarted>("/system/update", { digest, backup });
}

/** One pre-update database backup (GET /api/system/backups). */
export interface DatabaseBackup {
  name: string;
  size: number;
  createdAt: string;
}

/** GET /api/system/backups (admins): newest first. */
export interface BackupList {
  folder: string;
  backups: DatabaseBackup[];
}

export const backupsKey = ["system", "backups"] as const;

/** The database backups (admins). */
export function useBackups(enabled: boolean) {
  const poll = useLivePoll(60_000, false);
  return useQuery({
    queryKey: backupsKey,
    enabled,
    refetchInterval: poll,
    queryFn: async (): Promise<BackupList> => {
      const raw = await api.get<Partial<BackupList> | null>("/system/backups");
      return { folder: raw?.folder ?? "", backups: Array.isArray(raw?.backups) ? raw.backups : [] };
    },
  });
}

/** The download address of a backup (a plain GET with the session cookie). */
export const backupDownloadUrl = (name: string) => `/api/system/backups/${encodeURIComponent(name)}`;

/** DELETE /api/system/backups/{name} (admins). */
export function deleteBackup(name: string) {
  return api.del(`/system/backups/${encodeURIComponent(name)}`);
}

/** POST /api/hosts/{h}/agent/update; digest omitted = the server's own. */
export function updateAgent(hostId: string, digest?: string) {
  return api.post<UpdateJobStarted>(`${hostBase(hostId)}/agent/update`, digest ? { digest } : {});
}

/** POST /api/agents/update: every online agent not on the target image. */
export function updateAllAgents() {
  return api.post<UpdateJobStarted>("/agents/update");
}

// ---- Shared text helpers ----

/** "sha256:0123456789ab…" → "0123456789ab" (12 hex), "" stays "". */
export function shortDigest(d: string | undefined): string {
  return d ? d.replace(/^sha256:/, "").slice(0, 12) : "";
}

/** "docker.io/library/nginx:1.27" → "nginx:1.27"; other registries stay as they are. */
export function displayRef(ref: string): string {
  return ref.replace(/^docker\.io\/library\//, "").replace(/^docker\.io\//, "");
}
