import { Fragment, useEffect, useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useSearchParams } from "react-router";
import { ApiError } from "../../api/client";
import { useHost } from "../../api/hosts";
import {
  checkHostUpdates,
  checkImageUpdates,
  displayRef,
  hostUpdatesKey,
  ignoreUpdate,
  isFinalJob,
  isOutdated,
  RateLimitedError,
  rollbackContainer,
  rollbackStack,
  setAutoUpdate,
  shortDigest,
  unignoreUpdate,
  updateAllOnHost,
  updateContainer,
  updatesKey,
  updateStack,
  useHostUpdateJobs,
  useHostUpdates,
} from "../../api/updates";
import type { UpdateJobStarted, UpdateTarget } from "../../api/types";
import { useAuth } from "../../auth/context";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { ArrowUpCircle, Eye, EyeOff, RefreshCw, Undo2, CircleCheck } from "lucide-react";
import { Badge, Button, ErrorBanner, IconButton, PageHeader, Switch, table, TableMessage, Notice, When, FilterSelect, SearchField, WrappingRef } from "../../components/ui";
import { actionError, jobLook, jobTitle, KeptUntil, StatusChip } from "../../components/updates/shared";
import { UpdateJobDialog } from "../../components/updates/UpdateJobDialog";
import { formatDate } from "../../format";

const FILTERS = [
  { id: "all", label: "All images" },
  { id: "updates", label: "Update ready" },
  { id: "not-checkable", label: "Could not be checked" },
  { id: "errors", label: "Errors" },
] as const;
type Filter = (typeof FILTERS)[number]["id"];

function matches(t: UpdateTarget, f: Filter): boolean {
  switch (f) {
    case "updates":
      return isOutdated(t);
    case "not-checkable":
      return t.status === "not-checkable";
    case "errors":
      return t.status === "error";
    default:
      return true;
  }
}

// Outdated first, then errors, then the rest; by image within a group.
const order: Record<UpdateTarget["status"], number> = {
  available: 0,
  pulled: 0,
  error: 1,
  ignored: 2,
  current: 3,
  "not-checkable": 4,
};

/** The parts of the list, in the order shown. */
const GROUPS = ["Update ready", "Could not be checked", "Up to date or ignored"] as const;

function groupOf(t: UpdateTarget): number {
  if (isOutdated(t)) return 0;
  return t.status === "error" || t.status === "not-checkable" ? 1 : 2;
}

/** What an update or rollback acts on: one container, or one BoxShip stack. */
type Unit =
  | { kind: "container"; id: string; name: string; isProtected: boolean; stack?: string; auto: boolean; autoFailedAt?: string }
  | { kind: "stack"; name: string; services: string[]; auto: boolean; autoFailedAt?: string };

/** The units of a target: managed stack containers grouped per stack; the others one by one. */
export function unitsOf(t: UpdateTarget): Unit[] {
  const stacks = new Map<string, Extract<Unit, { kind: "stack" }>>();
  const out: Unit[] = [];
  for (const c of t.containers) {
    if (c.managed && c.stack && !c.protected) {
      const s = stacks.get(c.stack);
      const svc = c.service || c.name;
      if (s) {
        if (!s.services.includes(svc)) s.services.push(svc);
      } else {
        stacks.set(c.stack, { kind: "stack", name: c.stack, services: [svc], auto: c.auto === true, autoFailedAt: c.autoFailedAt });
      }
    } else {
      out.push({
        kind: "container",
        id: c.id,
        name: c.name,
        isProtected: c.protected,
        stack: c.stack,
        auto: c.auto === true,
        autoFailedAt: c.autoFailedAt,
      });
    }
  }
  out.push(...stacks.values());
  return out;
}

/** What Update all does, in its order: standalone containers by name, then stacks by name. */
export function updateAllPlan(targets: UpdateTarget[]): { containers: string[]; stacks: string[] } {
  const containers = new Set<string>();
  const stacks = new Set<string>();
  for (const t of targets) {
    if (!isOutdated(t)) continue;
    for (const u of unitsOf(t)) {
      if (u.kind === "stack") stacks.add(u.name);
      else if (!u.isProtected) containers.add(u.name);
    }
  }
  const byName = (a: string, b: string) => a.localeCompare(b);
  return { containers: [...containers].sort(byName), stacks: [...stacks].sort(byName) };
}

const unitLabel = (u: Unit) => (u.kind === "stack" ? `stack ${u.name}` : u.name);

type Action =
  | { kind: "update"; unit: Unit; target: UpdateTarget }
  | { kind: "rollback"; unit: Unit; target: UpdateTarget }
  | { kind: "ignore"; target: UpdateTarget }
  | { kind: "unignore"; target: UpdateTarget }
  | { kind: "auto"; unit: Unit; enabled: boolean }
  | { kind: "all" };

type UnitProps = {
  unit: Unit;
  hostId: string;
  target: UpdateTarget;
  canAct: boolean;
  isAdmin: boolean;
  autoBusy: boolean;
  onAction: (a: Action) => void;
  /** Turn automatic updates of the unit on (asks first) or off. */
  onAuto: (unit: Unit, enabled: boolean) => void;
};

/** BoxShip's own container: never updated or set to automatic from this list. */
const isOwn = (u: Unit) => u.kind === "container" && u.isProtected;

/** "Used by": the container or stack, with what it belongs to under its name. */
function UnitName({ unit, hostId, target }: Pick<UnitProps, "unit" | "hostId" | "target">) {
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const to =
    unit.kind === "stack" ? `${base}/stacks/${encodeURIComponent(unit.name)}` : `${base}/containers/${encodeURIComponent(unit.id)}`;
  const under = unit.kind === "stack" ? `stack · ${unit.services.join(", ")}` : unit.stack;
  return (
    <>
      <div className="flex items-center gap-x-2 whitespace-nowrap">
        <Link to={to} className="font-medium text-accent hover:underline">
          {unit.kind === "stack" ? unit.name : unit.name.replace(/^\//, "")}
        </Link>
        {isOwn(unit) && <Badge tone="idle">BoxShip</Badge>}
      </div>
      {under && <div className="mt-0.5 text-xs text-muted">{under}</div>}
      {unit.auto && unit.autoFailedAt && isOutdated(target) && !isOwn(unit) && target.status !== "not-checkable" && (
        <p className="mt-1 max-w-[22rem] text-xs text-warn">
          The automatic update to this version failed on {formatDate(unit.autoFailedAt)} and was rolled back. It is tried
          again with the next version; you can also update by hand.
        </p>
      )}
    </>
  );
}

/** "Automatic": the switch for administrators, On for everyone else. */
function UnitAuto({ unit, target, isAdmin, autoBusy, onAuto }: Pick<UnitProps, "unit" | "target" | "isAdmin" | "autoBusy" | "onAuto">) {
  if (isOwn(unit) || target.status === "not-checkable") return <span className="text-muted">—</span>;
  if (!isAdmin) return unit.auto ? <Badge tone="idle">On</Badge> : <span className="text-muted">Off</span>;
  return (
    <Switch
      checked={unit.auto}
      disabled={autoBusy}
      aria-label={`Update ${unitLabel(unit)} automatically`}
      onChange={(e) => onAuto(unit, e.target.checked)}
    />
  );
}

/** The unit's own buttons: Update and Roll back. */
function UnitButtons({ unit, target, canAct, onAction }: Pick<UnitProps, "unit" | "target" | "canAct" | "onAction">) {
  if (isOwn(unit)) return null;
  return (
    <>
      {isOutdated(target) && (
        <Button disabled={!canAct} aria-label={`Update ${unitLabel(unit)}`} onClick={() => onAction({ kind: "update", unit, target })}>
          <ArrowUpCircle aria-hidden="true" />
          Update
        </Button>
      )}
      {target.rollback && (
        <Button disabled={!canAct} aria-label={`Roll back ${unitLabel(unit)}`} onClick={() => onAction({ kind: "rollback", unit, target })}>
          <Undo2 aria-hidden="true" />
          Roll back
        </Button>
      )}
    </>
  );
}

/** /hosts/:hostId/updates: the host's image update targets, checks and jobs. */
export function HostUpdatesPage() {
  const { hostId = "" } = useParams();
  const queryClient = useQueryClient();
  const { host } = useHost(hostId);
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const q = useHostUpdates(hostId);
  const jobs = useHostUpdateJobs(hostId);
  const [params, setParams] = useSearchParams();
  const shown = params.get("show");
  const filter: Filter = FILTERS.some((f) => f.id === shown) ? (shown as Filter) : "all";
  const [pending, setPending] = useState<Action | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [retryIn, setRetryIn] = useState(0);
  const [notice, setNotice] = useState<string | null>(null);

  const offline = host !== undefined && host.status !== "online";
  const targets = useMemo(() => q.data?.targets ?? [], [q.data]);
  const summary = q.data?.summary;
  const running = (jobs.data ?? []).find((j) => !isFinalJob(j.status));
  const plan = useMemo(() => updateAllPlan(targets), [targets]);
  const planCount = plan.containers.length + plan.stacks.length;

  const [search, setSearch] = useState("");
  const needle = search.trim().toLowerCase();
  const visible = useMemo(
    () =>
      targets
        .filter((t) => matches(t, filter))
        .filter(
          (t) =>
            !needle ||
            displayRef(t.imageRef).toLowerCase().includes(needle) ||
            t.containers.some((c) => c.name.toLowerCase().includes(needle) || (c.stack ?? "").toLowerCase().includes(needle)),
        )
        .sort((a, b) => groupOf(a) - groupOf(b) || order[a.status] - order[b.status] || displayRef(a.imageRef).localeCompare(displayRef(b.imageRef))),
    [targets, filter, needle],
  );
  const counts = useMemo(() => {
    const c: Record<Filter, number> = { all: targets.length, updates: 0, "not-checkable": 0, errors: 0 };
    for (const t of targets) for (const f of FILTERS) if (f.id !== "all" && matches(t, f.id)) c[f.id]++;
    return c;
  }, [targets]);

  // Count the rate limit down to zero.
  useEffect(() => {
    if (retryIn <= 0) return;
    const t = setTimeout(() => setRetryIn((n) => Math.max(0, n - 1)), 1000);
    return () => clearTimeout(t);
  }, [retryIn]);

  const check = useMutation({
    mutationFn: () => checkHostUpdates(hostId),
    onMutate: () => setNotice(null),
    onSuccess: () => {
      setNotice("Checking this host now. Results appear here as they come in.");
      void queryClient.invalidateQueries({ queryKey: hostUpdatesKey(hostId) });
    },
    onError: (err) => {
      if (err instanceof RateLimitedError) setRetryIn(err.retryAfter);
    },
  });

  // Check now for one image: the ref being checked, and the last error.
  const checkOne = useMutation({
    mutationFn: (imageRef: string) => checkImageUpdates(hostId, imageRef),
    onMutate: () => setNotice(null),
    onSettled: () => queryClient.invalidateQueries({ queryKey: hostUpdatesKey(hostId) }),
  });
  const checkOneError =
    checkOne.error instanceof RateLimitedError
      ? `${displayRef(checkOne.variables ?? "")} was checked a moment ago. Try again in a few seconds.`
      : checkOne.error
        ? actionError(checkOne.error)
        : null;

  const act = useMutation({
    mutationFn: async (a: Action): Promise<UpdateJobStarted | null> => {
      switch (a.kind) {
        case "update":
          if (a.unit.kind === "stack") {
            const digest = a.target.remoteDigest ?? "";
            return updateStack(hostId, a.unit.name, Object.fromEntries(a.unit.services.map((s) => [s, digest])));
          }
          return updateContainer(hostId, a.unit.id, { digest: a.target.remoteDigest ?? "" });
        case "rollback":
          return a.unit.kind === "stack" ? rollbackStack(hostId, a.unit.name) : rollbackContainer(hostId, a.unit.id);
        case "ignore":
          await ignoreUpdate(hostId, { imageRef: a.target.imageRef, digest: a.target.remoteDigest ?? "" });
          return null;
        case "unignore":
          await unignoreUpdate(hostId, { imageRef: a.target.imageRef, digest: a.target.remoteDigest ?? "" });
          return null;
        case "auto":
          await setAutoUpdate(hostId, {
            kind: a.unit.kind,
            target: a.unit.name.replace(/^\//, ""),
            enabled: a.enabled,
          });
          return null;
        case "all":
          return updateAllOnHost(hostId);
      }
    },
    onMutate: () => setNotice(null),
    onSuccess: (res) => {
      if (res?.jobId) setJobId(res.jobId);
      void queryClient.invalidateQueries({ queryKey: updatesKey });
    },
  });

  function run(a: Action) {
    setPending(null);
    act.mutate(a);
  }

  const canAct = !offline && !act.isPending && !running;
  const checkError =
    check.error instanceof RateLimitedError
      ? retryIn > 0
        ? `This host was checked less than a minute ago. Try again in ${retryIn} s.`
        : null
      : check.error
        ? actionError(check.error)
        : null;

  function setFilter(f: Filter) {
    setParams(
      (p) => {
        const n = new URLSearchParams(p);
        if (f === "all") n.delete("show");
        else n.set("show", f);
        return n;
      },
      { replace: true },
    );
  }

  return (
    <section className="space-y-4">
      <PageHeader
        title="Updates"
        description={
          <span aria-live="polite">
            {summary?.running
              ? "Checking now…"
              : summary?.lastRun
                ? `Last check ${formatDate(summary.lastRun)}${summary.nextRun ? ` · next ${formatDate(summary.nextRun)}` : ""}`
                : q.data
                  ? "Not checked yet."
                  : ""}
          </span>
        }
        actions={
          <>
            <Button
              onClick={() => check.mutate()}
              disabled={offline || check.isPending || retryIn > 0 || summary?.running === true}
            >
              <RefreshCw aria-hidden="true" />
              {check.isPending || summary?.running ? "Checking…" : "Check now"}
            </Button>
            <Button variant="primary" disabled={!canAct || planCount === 0} onClick={() => setPending({ kind: "all" })}>
              Update all{planCount > 0 ? ` (${planCount})` : ""}
            </Button>
          </>
        }
      />

      {offline && (
        <p role="note" className="rounded-md border border-line bg-surface-2 px-3 py-2 text-sm text-muted">
          This host is not connected. The results below are from its last check; checks and updates need it online.
        </p>
      )}
      {running && (
        <div role="status" className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-accent/40 bg-accent/10 px-3 py-2 text-sm">
          <span>
            <span className="font-medium">{jobTitle(running)}</span> is running on this host. Other updates wait until it ends.
          </span>
          <Button onClick={() => setJobId(running.id)}>View</Button>
        </div>
      )}
      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {checkError && <ErrorBanner onDismiss={() => check.reset()}>{checkError}</ErrorBanner>}
      {checkOneError && <ErrorBanner onDismiss={() => checkOne.reset()}>{checkOneError}</ErrorBanner>}
      {act.error && <ErrorBanner onDismiss={() => act.reset()}>{actionError(act.error)}</ErrorBanner>}
      {notice && (
        <Notice>
          {notice}
        </Notice>
      )}

      <div className="flex flex-wrap items-center gap-3">
        <SearchField label="Search updates" placeholder="Search image, container, stack…" value={search} onChange={setSearch} />
        <FilterSelect
          label="Filter images"
          options={FILTERS.map((f) => (q.data ? { ...f, count: counts[f.id] } : f))}
          value={filter}
          onChange={setFilter}
        />
      </div>

      <div className={table.wrap}>
        <table className={`${table.table} min-w-[62rem]`}>
          <caption className="sr-only">Images in use on this host and their update state</caption>
          <thead className={table.head}>
            <tr>
              <th scope="col" className={table.th}>Image</th>
              <th scope="col" className={`${table.th} w-36`}>Status</th>
              <th scope="col" className={table.th}>Used by</th>
              <th scope="col" className={`${table.th} w-26`}>Automatic</th>
              <th scope="col" className={`${table.th} w-40`}>Checked</th>
              <th scope="col" className={`${table.th} text-right`}>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {visible.map((t, i) => {
              const units = unitsOf(t);
              // One line per container or stack, so the switch and the buttons
              // of every line sit in their own column; the image's cells span them.
              const lines: (Unit | null)[] = units.length > 0 ? units : [null];
              const span = lines.length;
              const group = groupOf(t);
              const opens = i === 0 || groupOf(visible[i - 1]) !== group;
              const changed = !!t.remoteDigest && t.remoteDigest !== t.localDigest;
              // One line: everything centred on it. Several: the image's cells start at the top.
              const valign = span === 1 ? "align-middle" : "align-top";
              return (
                <Fragment key={`${t.imageRef}@${t.imageId}`}>
                  {opens && (
                    <tr className="border-b border-line bg-surface-2">
                      <th scope="colgroup" colSpan={6} className="px-4 py-2 text-left text-sm font-semibold">
                        {GROUPS[group]}
                        <span className="ml-2 font-normal text-muted tabular-nums">
                          {visible.filter((v) => groupOf(v) === group).length}
                        </span>
                      </th>
                    </tr>
                  )}
                  {lines.map((u, k) => (
                    <tr
                      key={u ? (u.kind === "stack" ? `s:${u.name}` : `c:${u.id}`) : "none"}
                      data-image-row={k === 0 ? "" : undefined}
                      className={`align-middle ${k === span - 1 ? "border-b border-line" : ""}`}
                    >
                      {k === 0 && (
                        <td rowSpan={span} className={`${table.td} max-w-[24rem] ${valign} font-mono text-code [overflow-wrap:anywhere]`}>
                          <span title={t.imageRef} className="text-fg">
                            <WrappingRef text={displayRef(t.imageRef)} />
                          </span>
                          <div className="mt-0.5 text-muted tabular-nums">
                            {changed ? (
                              <span title={`${t.localDigest ?? ""} → ${t.remoteDigest}`}>
                                {shortDigest(t.localDigest) || "—"} <span aria-label="to">→</span>{" "}
                                <span className="text-fg">{shortDigest(t.remoteDigest)}</span>
                              </span>
                            ) : (
                              <span title={t.localDigest || t.imageId}>{shortDigest(t.localDigest) || shortDigest(t.imageId)}</span>
                            )}
                          </div>
                        </td>
                      )}
                      {k === 0 && (
                        <td rowSpan={span} className={`${table.td} ${valign}`}>
                          <StatusChip status={t.status} label={t.status === "pulled" ? "Update (downloaded)" : undefined} />
                          {t.reason && (t.status === "error" || t.status === "not-checkable") && (
                            <p className={`mt-1 max-w-[16rem] text-xs ${t.status === "error" ? "text-warn" : "text-muted"}`}>{t.reason}</p>
                          )}
                          {t.status === "error" && t.lastOkAt && (
                            <p className="mt-0.5 text-xs text-muted">Last good check {formatDate(t.lastOkAt)}</p>
                          )}
                        </td>
                      )}
                      <td className={table.td}>
                        {u ? <UnitName unit={u} hostId={hostId} target={t} /> : <span className="text-muted">—</span>}
                        {k === span - 1 && t.rollback && (
                          <p className="mt-1 text-xs text-muted">
                            Updated {formatDate(t.rollback.at)}. <KeptUntil expires={t.rollback.expires} />
                          </p>
                        )}
                      </td>
                      <td className={table.td}>
                        {u ? (
                          <UnitAuto
                            unit={u}
                            target={t}
                            isAdmin={isAdmin}
                            autoBusy={act.isPending}
                            onAuto={(unit, enabled) => {
                              const a: Action = { kind: "auto", unit, enabled };
                              if (enabled) setPending(a);
                              else run(a);
                            }}
                          />
                        ) : (
                          <span className="text-muted">—</span>
                        )}
                      </td>
                      {k === 0 && (
                        <td rowSpan={span} className={`${table.td} ${valign} text-xs whitespace-nowrap text-muted`}>
                          <When iso={t.checkedAt} />
                          {t.source && <div>{t.source === "hub" ? "Docker Hub" : "host engine"}</div>}
                        </td>
                      )}
                      <td className={`${table.td} py-1.5`}>
                        <div className="flex items-center justify-end gap-1">
                          {u && <UnitButtons unit={u} target={t} canAct={canAct} onAction={setPending} />}
                          {k === 0 && (
                            <IconButton
                              disabled={offline || checkOne.isPending || summary?.running === true}
                              label={
                                checkOne.isPending && checkOne.variables === t.imageRef
                                  ? `Checking ${displayRef(t.imageRef)}…`
                                  : `Check ${displayRef(t.imageRef)} now`
                              }
                              onClick={() => checkOne.mutate(t.imageRef)}
                            >
                              <RefreshCw
                                aria-hidden="true"
                                className={checkOne.isPending && checkOne.variables === t.imageRef ? "animate-spin motion-reduce:animate-none" : undefined}
                              />
                            </IconButton>
                          )}
                          {k === 0 && isOutdated(t) && t.remoteDigest && (
                            <IconButton
                              disabled={act.isPending}
                              label={`Ignore this version of ${displayRef(t.imageRef)}`}
                              onClick={() => run({ kind: "ignore", target: t })}
                            >
                              <EyeOff aria-hidden="true" />
                            </IconButton>
                          )}
                          {k === 0 && t.status === "ignored" && (
                            <IconButton
                              disabled={act.isPending}
                              label={`Show updates of ${displayRef(t.imageRef)} again`}
                              onClick={() => run({ kind: "unignore", target: t })}
                            >
                              <Eye aria-hidden="true" />
                            </IconButton>
                          )}
                        </div>
                      </td>
                    </tr>
                  ))}
                </Fragment>
              );
            })}
            {q.data && visible.length === 0 && (
              <TableMessage cols={6} icon={<CircleCheck />}>
{targets.length === 0
                    ? "Nothing checked yet. Running containers are checked in the background, or use Check now."
                    : needle
                      ? "No image, container or stack matches the search."
                      : "Nothing to show with this filter."}
</TableMessage>
            )}
            {q.isPending && (
              <TableMessage cols={6} loading />
            )}
          </tbody>
        </table>
      </div>

      {targets.some((t) => t.containers.some((c) => c.protected) && isOutdated(t)) && (
        <p className="text-xs text-muted">
          BoxShip's own containers update from{" "}
          {isAdmin ? (
            <Link to="/settings/updates" className="text-accent hover:underline">
              Settings → BoxShip updates
            </Link>
          ) : (
            "Settings → BoxShip updates (administrators)"
          )}
          .
        </p>
      )}

      <section aria-labelledby="recent-jobs" className="rounded-lg border border-line bg-surface">
        <h3 id="recent-jobs" className="px-4 pt-3.5 pb-3 text-sm font-semibold">
          Recent updates
        </h3>
        {jobs.error && !(jobs.error instanceof ApiError && jobs.error.status === 501) && (
          <div className="px-4 pb-4">
            <ErrorBanner>{jobs.error.message}</ErrorBanner>
          </div>
        )}
        {jobs.data && jobs.data.length === 0 && <p className="px-4 pb-4 text-sm text-muted">No updates on this host yet.</p>}
        {jobs.data && jobs.data.length > 0 && (
          <ul className="divide-y divide-line border-t border-line">
            {jobs.data.map((j) => {
              const l = jobLook(j.status);
              return (
                <li key={j.id} className="flex flex-wrap items-center justify-between gap-2 px-4 py-2 text-sm hover:bg-surface-2">
                  <span className="min-w-0">
                    <span className="font-medium">{jobTitle(j)}</span>
                    <span className="ml-2 text-xs text-muted">{formatDate(j.startedAt)}</span>
                    {j.error && <span className="block truncate text-xs text-bad">{j.error}</span>}
                  </span>
                  <span className="flex items-center gap-2">
                    <Badge tone={l.tone}>{l.label}</Badge>
                    <Button variant="ghost" aria-label={`Details of ${jobTitle(j)}`} onClick={() => setJobId(j.id)}>
                      Details
                    </Button>
                  </span>
                </li>
              );
            })}
          </ul>
        )}
      </section>

      {pending?.kind === "all" && (
        <ConfirmDialog
          title="Update everything on this host?"
          confirmLabel={`Update ${planCount}`}
          onCancel={() => setPending(null)}
          onConfirm={() => run({ kind: "all" })}
        >
          <p>One at a time, in this order. It stops at the first update that fails (that one is rolled back).</p>
          <ol className="list-decimal space-y-0.5 pl-5 text-fg">
            {plan.containers.map((n) => (
              <li key={`c:${n}`}>{n.replace(/^\//, "")}</li>
            ))}
            {plan.stacks.map((n) => (
              <li key={`s:${n}`}>stack {n}</li>
            ))}
          </ol>
          <p>Data in volumes is never rolled back. BoxShip's own containers are not included.</p>
        </ConfirmDialog>
      )}
      {pending?.kind === "auto" && (
        <ConfirmDialog
          title={`Update ${unitLabel(pending.unit)} automatically?`}
          confirmLabel="Turn on"
          onCancel={() => setPending(null)}
          onConfirm={() => run(pending)}
        >
          <p>
            Whenever a check finds a newer image, BoxShip pulls it and recreates{" "}
            {pending.unit.kind === "stack" ? "the stack's services" : "the container"} without asking, with the same
            configuration. An update that is already waiting is installed right away.
          </p>
          <p>
            If the new version does not start or become healthy, it is rolled back and that version is not tried again. Data
            in volumes is never rolled back, so leave this off for databases and anything that changes its data on upgrade.
          </p>
          <p>Pulls use shared registry logins only.</p>
        </ConfirmDialog>
      )}
      {pending?.kind === "update" && (
        <ConfirmDialog
          title={`Update ${unitLabel(pending.unit)}?`}
          confirmLabel="Update"
          onCancel={() => setPending(null)}
          onConfirm={() => run(pending)}
        >
          <p>
            Pulls <span className="font-mono">{displayRef(pending.target.imageRef)}</span> (
            <span className="font-mono">{shortDigest(pending.target.remoteDigest)}</span>) and recreates{" "}
            {pending.unit.kind === "stack" ? `the services ${pending.unit.services.join(", ")}` : "the container"} with the same
            configuration.
          </p>
          <p>If it does not start or become healthy, it is rolled back automatically. Data in volumes is never rolled back.</p>
        </ConfirmDialog>
      )}
      {pending?.kind === "rollback" && pending.target.rollback && (
        <ConfirmDialog
          title={`Roll back ${unitLabel(pending.unit)}?`}
          confirmLabel="Roll back"
          danger
          onCancel={() => setPending(null)}
          onConfirm={() => run(pending)}
        >
          <p>
            Goes back to the previous image ({shortDigest(pending.target.rollback.oldImageId)}) with the same configuration. Data
            in volumes is not rolled back.
          </p>
        </ConfirmDialog>
      )}
      {jobId && <UpdateJobDialog jobId={jobId} onClose={() => setJobId(null)} />}
    </section>
  );
}
