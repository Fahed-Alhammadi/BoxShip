import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useSearchParams } from "react-router";
import { ApiError } from "../../api/client";
import { useHost } from "../../api/hosts";
import { useActionsBlocked } from "../../api/live";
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
  updatesKey,
  useHostUpdateJobs,
  useHostUpdates,
} from "../../api/updates";
import { useUsers } from "../../api/users";
import { displayName, type UpdateJob } from "../../api/types";
import { useAuth } from "../../auth/context";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { TabPanel, Tabs } from "../../components/Tabs";
import { CircleCheck, RefreshCw, Unplug } from "lucide-react";
import {
  Button,
  ErrorBanner,
  FilterSelect,
  LineSkeleton,
  Notice,
  NotRefreshed,
  PageHeader,
  panelClass,
  SearchField,
  SkeletonLines,
  table,
  TableMessage,
} from "../../components/ui";
import { hostAwayKind } from "../../components/hostAway";
import { LoadFailed } from "../../components/LoadFailed";
import { TableFrame } from "../../components/TableFrame";
import { Toolbar } from "../../components/Toolbar";
import { ReviewUpdatesDialog, type CurrentDigest } from "../../components/updates/ReviewUpdatesDialog";
import { actionError, AUTO_JOB_INTRO, jobTitle, StackRollbackText } from "../../components/updates/shared";
import { overallPercent, UpdateJobDialog } from "../../components/updates/UpdateJobDialog";
import {
  checkResultText,
  clockTime,
  FILTERS,
  type Filter,
  isReviewable,
  needsAttention,
  unitLabel,
  unitTarget,
  type Workload,
  workloadMatches,
  workloadsOf,
  workloadSearch,
} from "./updateUnits";
import { type Action, WorkloadRow } from "./WorkloadRow";
import { planKey, UpdatePlan } from "./UpdatePlan";
import { UpdatesHistory } from "./UpdatesHistory";

const TABS = ["attention", "all", "history"] as const;
type Tab = (typeof TABS)[number];

/** The newest automatic job (jobs come newest first) that ran this workload. */
function lastAutoJob(jobs: UpdateJob[], w: Workload): UpdateJob | undefined {
  const target = unitTarget(w.unit);
  return jobs.find(
    (j) =>
      isFinalJob(j.status) &&
      j.steps[0]?.text.startsWith(AUTO_JOB_INTRO) &&
      (j.items ?? []).some((it) => it.kind === w.unit.kind && it.target === target && it.status !== "skipped"),
  );
}

/**
 * /hosts/:hostId/updates: the host's workloads (standalone containers and
 * BoxShip stacks) and their updates. Check now only checks. Beside what waits
 * stands the server's own plan for the ticked rows, and its button starts
 * exactly that; Review does the same for one row; History lists the jobs.
 */
export function HostUpdatesPage() {
  const { hostId = "" } = useParams();
  const queryClient = useQueryClient();
  const { host } = useHost(hostId);
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const me = state.status === "authenticated" ? state.user.id : undefined;
  const users = useUsers(isAdmin);
  const q = useHostUpdates(hostId);
  const jobs = useHostUpdateJobs(hostId);
  const [params, setParams] = useSearchParams();

  // ?tab= picks the tab; an older ?show= link (other than "updates") opens All workloads with that filter.
  const shown = params.get("show");
  const filter: Filter = FILTERS.some((f) => f.id === shown) ? (shown as Filter) : "all";
  const rawTab = params.get("tab");
  const tab: Tab = (TABS as readonly string[]).includes(rawTab ?? "")
    ? (rawTab as Tab)
    : shown && shown !== "updates" && filter !== "all"
      ? "all"
      : "attention";

  const [pending, setPending] = useState<Action | null>(null);
  // The updates a user took the tick from; what is new is ticked.
  const [skipped, setSkipped] = useState<ReadonlySet<string>>(() => new Set());
  const [review, setReview] = useState<{ only: { kind: "container" | "stack"; target: string } } | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [retryIn, setRetryIn] = useState(0);
  const [notice, setNotice] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());
  const [search, setSearch] = useState("");

  const offline = host !== undefined && host.status !== "online";
  const neverSeen = hostAwayKind(host) === "new";
  const away = useActionsBlocked(host);
  const hostName = host?.name ?? hostId;
  const targets = useMemo(() => q.data?.targets ?? [], [q.data]);
  const summary = q.data?.summary;
  const jobList = useMemo(() => jobs.data ?? [], [jobs.data]);
  const running = jobList.find((j) => !isFinalJob(j.status));
  const workloads = useMemo(() => workloadsOf(targets), [targets]);
  const reviewable = workloads.filter(isReviewable);
  const attention = workloads.filter(needsAttention);
  const keyOf = (w: Workload) => planKey({ kind: w.unit.kind, target: unitTarget(w.unit) });
  const ticks = reviewable.filter((w) => !skipped.has(keyOf(w))).length;
  const planning = tab === "attention" && reviewable.length > 0;
  const tick = (w: Workload) =>
    setSkipped((old) => {
      const next = new Set(old);
      if (!next.delete(keyOf(w))) next.add(keyOf(w));
      return next;
    });
  const nextRun = clockTime(summary?.nextRun) || undefined;
  const names = useMemo(() => new Map((users.data ?? []).map((u) => [u.id, displayName(u)])), [users.data]);

  const needle = search.trim().toLowerCase();
  const visible = useMemo(
    () =>
      workloads
        .filter((w) => (tab === "attention" ? needsAttention(w) : workloadMatches(w, filter)))
        .filter((w) => workloadSearch(w, needle, displayRef)),
    [workloads, tab, filter, needle],
  );
  const counts = useMemo(() => {
    const c: Record<Filter, number> = { all: workloads.length, updates: 0, "not-checkable": 0, errors: 0 };
    for (const w of workloads) for (const f of FILTERS) if (f.id !== "all" && workloadMatches(w, f.id)) c[f.id]++;
    return c;
  }, [workloads]);

  // What runs now, for the "old → new" side of the review.
  const current: CurrentDigest = (kind, target, service) => {
    const w = workloads.find((x) => x.unit.kind === kind && unitTarget(x.unit) === target);
    const s = w?.services.find((x) => kind === "container" || x.service === service);
    return s?.target.localDigest;
  };

  // Count the rate limit down to zero.
  useEffect(() => {
    if (retryIn <= 0) return;
    const t = setTimeout(() => setRetryIn((n) => Math.max(0, n - 1)), 1000);
    return () => clearTimeout(t);
  }, [retryIn]);

  // Set by Check now: when that check ends, its result replaces the "Checking" notice.
  const awaitingCheck = useRef(false);
  const wasRunning = useRef(false);
  useEffect(() => {
    const now = summary?.running === true;
    if (wasRunning.current && !now && awaitingCheck.current) {
      awaitingCheck.current = false;
      setNotice(checkResultText(targets, clockTime(summary?.nextRun) || undefined));
    }
    wasRunning.current = now;
  }, [summary, targets]);

  const check = useMutation({
    mutationFn: () => checkHostUpdates(hostId),
    onMutate: () => setNotice(null),
    onSuccess: () => {
      awaitingCheck.current = true;
      wasRunning.current = true; // the server counts the check as running from now
      setNotice("Checking this host now. A check never updates anything: you choose what to update afterwards.");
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
    mutationFn: async (a: Action): Promise<string | null> => {
      switch (a.kind) {
        case "rollback": {
          const r = a.unit.kind === "stack" ? await rollbackStack(hostId, a.unit.name, a.stack?.services.map((s) => s.service)) : await rollbackContainer(hostId, a.unit.id);
          return r.jobId;
        }
        case "ignore":
          await ignoreUpdate(hostId, { imageRef: a.target.imageRef, digest: a.target.remoteDigest ?? "" });
          return null;
        case "unignore":
          await unignoreUpdate(hostId, { imageRef: a.target.imageRef, digest: a.target.remoteDigest ?? "" });
          return null;
        case "auto":
          await setAutoUpdate(hostId, { kind: a.unit.kind, target: unitTarget(a.unit), enabled: a.enabled });
          return null;
      }
    },
    onMutate: () => setNotice(null),
    onSuccess: (id) => {
      if (id) setJobId(id);
      void queryClient.invalidateQueries({ queryKey: updatesKey });
    },
  });

  function run(a: Action) {
    setPending(null);
    act.mutate(a);
  }

  function onAction(a: Action) {
    if (a.kind === "rollback" || (a.kind === "auto" && a.enabled)) setPending(a);
    else run(a);
  }

  const canAct = away === "" && !act.isPending && !running;
  const checkError =
    check.error instanceof RateLimitedError
      ? retryIn > 0
        ? `This host was checked less than a minute ago. Try again in ${retryIn} s.`
        : null
      : check.error
        ? actionError(check.error)
        : null;

  function setQuery(change: (p: URLSearchParams) => void) {
    setParams(
      (p) => {
        const n = new URLSearchParams(p);
        change(n);
        return n;
      },
      { replace: true },
    );
  }
  const setTab = (t: Tab) =>
    setQuery((n) => {
      if (t === "attention") {
        n.delete("tab");
        n.delete("show");
      } else n.set("tab", t);
    });
  const setFilter = (f: Filter) =>
    setQuery((n) => {
      n.set("tab", "all");
      if (f === "all") n.delete("show");
      else n.set("show", f);
    });

  function toggle(key: string) {
    setExpanded((s) => {
      const n = new Set(s);
      if (n.has(key)) n.delete(key);
      else n.add(key);
      return n;
    });
  }

  const lastChecked = summary?.running
    ? "Checking now…"
    : summary?.lastRun
      ? `Last checked ${clockTime(summary.lastRun)}${nextRun ? ` · next check ${nextRun}` : ""}`
      : q.data
        ? "Not checked yet."
        : "";

  const tabs = [
    { id: "attention" as const, label: "Needs attention", count: q.data && attention.length },
    { id: "all" as const, label: "All workloads" },
    { id: "history" as const, label: "History" },
  ];

  const percent = running ? overallPercent(running) : 0;

  return (
    <section className="space-y-4">
      <PageHeader
        title="Updates"
        description={<span aria-live="polite">{lastChecked || (q.isPending && <LineSkeleton />)}</span>}
        actions={
          <>
            <Button
              onClick={() => check.mutate()}
              disabled={away !== "" || check.isPending || retryIn > 0 || summary?.running === true}
              title={away || "Only checks: nothing is updated"}
            >
              <RefreshCw aria-hidden="true" className={summary?.running ? "animate-spin motion-reduce:animate-none" : undefined} />
              {check.isPending || summary?.running ? "Checking…" : "Check now"}
            </Button>
          </>
        }
      />

      {offline && !neverSeen && (
        <p role="note" className="rounded-md border border-line bg-surface px-3 py-2 text-sm text-muted">
          This host is not connected. The results below are from its last check; checks and updates need it online.
        </p>
      )}
      {running && (
        <div role="status" className="space-y-2 rounded-lg border border-accent/40 bg-accent-soft px-4 py-2.5 text-sm">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>
              <span className="font-medium">{jobTitle(running)}</span> is running on this host
              {running.progress ? (
                <>
                  {": "}
                  {running.progress.label} <span className="figures">({percent}%)</span>
                </>
              ) : null}
              . Other updates wait until it ends.
            </span>
            <Button onClick={() => setJobId(running.id)}>View</Button>
          </div>
          <div aria-hidden="true" className="h-1.5 overflow-hidden rounded-full bg-line">
            <div className="h-full rounded-full bg-primary transition-[width] duration-500 motion-reduce:transition-none" style={{ width: `${percent}%` }} />
          </div>
        </div>
      )}
      {q.data && <NotRefreshed error={q.error} at={q.dataUpdatedAt} />}
      {checkError && <ErrorBanner onDismiss={() => check.reset()}>{checkError}</ErrorBanner>}
      {checkOneError && <ErrorBanner onDismiss={() => checkOne.reset()}>{checkOneError}</ErrorBanner>}
      {act.error && <ErrorBanner onDismiss={() => act.reset()}>{actionError(act.error)}</ErrorBanner>}
      {notice && <Notice onDismiss={() => setNotice(null)}>{notice}</Notice>}

      <div>
        <Tabs tabs={tabs} active={tab} onChange={setTab} label="Update views" idPrefix="updates-tab" />
        <TabPanel active={tab} idPrefix="updates-tab">
          {tab === "history" ? (
            <>
              {jobs.error &&
                !(jobs.error instanceof ApiError && jobs.error.status === 501) &&
                (jobs.data ? (
                  <div className="mb-4">
                    <NotRefreshed error={jobs.error} at={jobs.dataUpdatedAt} />
                  </div>
                ) : (
                  <ErrorBanner>{jobs.error.message}</ErrorBanner>
                ))}
              {jobs.isPending && <SkeletonLines className={panelClass} />}
              {jobs.data && <UpdatesHistory jobs={jobList} me={me} names={names} onOpen={setJobId} />}
            </>
          ) : (
            <div className={planning ? "grid grid-cols-1 items-start gap-4 xl:grid-cols-[minmax(0,1.9fr)_minmax(20rem,1fr)]" : ""}>
            <div className="min-w-0 space-y-3">
              <section aria-label={tab === "attention" ? "Needs attention" : "All workloads"} className={panelClass}>
                {!q.data && q.error ? (
                  <LoadFailed q={q} what="updates" />
                ) : (
                  <>
                    <Toolbar>
                      <SearchField label="Search workloads" placeholder="Search workload, service, image…" value={search} onChange={setSearch} />
                      {tab === "all" && (
                        <FilterSelect
                          label="Filter workloads"
                          options={FILTERS.map((f) => (q.data ? { ...f, count: counts[f.id] } : f))}
                          value={filter}
                          onChange={setFilter}
                        />
                      )}
                      {planning && (
                        <label className="ml-auto inline-flex min-h-10 cursor-pointer items-center gap-2 text-sm font-medium lg:min-h-0">
                          <input
                            type="checkbox"
                            ref={(el) => {
                              if (el) el.indeterminate = ticks > 0 && ticks < reviewable.length;
                            }}
                            checked={ticks === reviewable.length}
                            onChange={() => setSkipped(ticks === reviewable.length ? new Set(reviewable.map(keyOf)) : new Set())}
                          />
                          <span className="figures">
                            All ({ticks} of {reviewable.length} ticked)
                          </span>
                        </label>
                      )}
                    </Toolbar>
                    <TableFrame stackBelow={720}>
                      <table className={table.table}>
                        <caption className="sr-only">
                          {tab === "attention" ? "Workloads that need attention" : "Workloads on this host"} and their update state
                        </caption>
                        <thead className={table.head}>
                          <tr>
                            <th scope="col" className={`${table.th} first:pl-11`}>
                              Workload
                            </th>
                            <th scope="col" className={table.th}>
                              Image
                            </th>
                            <th scope="col" className={table.th}>
                              Change
                            </th>
                            <th scope="col" className={`${table.th} w-20`} title="Updates that install themselves">
                              Auto
                            </th>
                            <th scope="col" className={`${table.th} w-28`}>
                              <span className="sr-only">Action</span>
                            </th>
                          </tr>
                        </thead>
                        {visible.map((w) => (
                          <WorkloadRow
                            key={w.key}
                            workload={w}
                            hostId={hostId}
                            isAdmin={isAdmin}
                            canAct={canAct}
                            away={away}
                            busy={act.isPending}
                            checkingRef={checkOne.isPending ? checkOne.variables : undefined}
                            hostChecking={summary?.running === true}
                            nextRun={nextRun}
                            lastAuto={w.unit.auto ? lastAutoJob(jobList, w) : undefined}
                            stackRollback={w.unit.kind === "stack" ? q.data?.stackRollbacks?.find((r) => r.stack === w.unit.name) : undefined}
                            ticked={!skipped.has(keyOf(w))}
                            onTick={planning ? () => tick(w) : undefined}
                            expanded={expanded.has(w.key)}
                            onToggle={() => toggle(w.key)}
                            onReview={(x) => setReview({ only: { kind: x.unit.kind, target: unitTarget(x.unit) } })}
                            onAction={onAction}
                            onCheckImage={(ref) => checkOne.mutate(ref)}
                          />
                        ))}
                        {(q.isPending || (q.data && visible.length === 0)) && (
                          <tbody>
                            {q.isPending ? (
                              <TableMessage cols={5} loading />
                            ) : (
                              <TableMessage cols={5} icon={neverSeen ? <Unplug /> : <CircleCheck />}>
                                {targets.length === 0
                                  ? neverSeen
                                    ? "Shows up once the agent connects."
                                    : "Nothing checked yet. Running containers are checked in the background, or use Check now."
                                  : needle
                                    ? "No workload, service or image matches the search."
                                    : tab === "attention"
                                      ? "Nothing needs attention. Every workload that can be checked is up to date."
                                      : "Nothing to show with this filter."}
                              </TableMessage>
                            )}
                          </tbody>
                        )}
                      </table>
                    </TableFrame>
                  </>
                )}
              </section>

              <p className="px-1 text-xs text-muted">Check now only checks. Nothing changes until you press Update.</p>

              {targets.some((t) => t.containers.some((c) => c.protected) && isOutdated(t)) && (
                <p className="px-1 text-xs text-muted">
                  BoxShip's own containers update from{" "}
                  {isAdmin ? (
                    <Link to="/settings/updates" className="text-accent underline underline-offset-2">
                      Settings → Maintenance
                    </Link>
                  ) : (
                    "Settings → Maintenance (administrators)"
                  )}
                  .
                </p>
              )}
            </div>
            {planning && (
              <UpdatePlan
                hostId={hostId}
                waiting={reviewable.map((w) => `${keyOf(w)}@${w.targets.map((t) => t.remoteDigest ?? "").join(",")}`).join(" ")}
                skipped={skipped}
                blocked={away || (canAct ? "" : "Another update is running on this host")}
                onStarted={(id) => {
                  setJobId(id);
                  void queryClient.invalidateQueries({ queryKey: updatesKey });
                }}
              />
            )}
            </div>
          )}
        </TabPanel>
      </div>

      {review && (
        <ReviewUpdatesDialog
          hostId={hostId}
          hostName={hostName}
          only={review.only}
          current={current}
          onClose={() => setReview(null)}
          onStarted={(id) => {
            setReview(null);
            setJobId(id);
            void queryClient.invalidateQueries({ queryKey: updatesKey });
          }}
        />
      )}
      {pending?.kind === "auto" && (
        <ConfirmDialog
          title={`Update ${unitLabel(pending.unit)} automatically?`}
          confirmLabel={pending.pending ? "Enable and update now" : "Turn on"}
          onCancel={() => setPending(null)}
          onConfirm={() => run(pending)}
        >
          <p>
            Whenever the scheduled check finds a newer image, BoxShip pulls it and recreates{" "}
            {pending.unit.kind === "stack" ? "the stack's services" : "the container"} without asking, with the same
            configuration. Check now only checks: it never updates anything by itself.
          </p>
          {pending.pending && (
            <p className="font-medium text-fg">
              An update is already waiting for {unitLabel(pending.unit)}: it is installed right away, so{" "}
              {pending.unit.kind === "stack" ? "its services restart" : "the container restarts"} now.
            </p>
          )}
          <p>
            If the new version does not start or become healthy, it is put back to the previous version and that version is not
            tried again. Data in volumes is never rolled back, so leave this off for databases and anything that changes its data
            on upgrade.
          </p>
          <p>Pulls use shared registry logins only.</p>
        </ConfirmDialog>
      )}
      {pending?.kind === "rollback" && (
        <ConfirmDialog
          title={`Roll back ${unitLabel(pending.unit)}?`}
          confirmLabel="Roll back"
          danger
          onCancel={() => setPending(null)}
          onConfirm={() => run(pending)}
        >
          {pending.stack ? (
            <StackRollbackText rollback={pending.stack} />
          ) : (
            <p>
              Goes back to the previous image ({shortDigest(pending.oldImageId)}) with the same configuration. Data in volumes is
              not rolled back.
            </p>
          )}
        </ConfirmDialog>
      )}
      {jobId && <UpdateJobDialog jobId={jobId} onClose={() => setJobId(null)} />}
    </section>
  );
}

