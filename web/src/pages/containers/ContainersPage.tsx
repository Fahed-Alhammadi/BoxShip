import { Fragment, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useSearchParams } from "react-router";
import { api } from "../../api/client";
import { useContainerList } from "../../api/containers";
import { useHost } from "../../api/hosts";
import { useActionsBlocked, useLive, useStackChanges } from "../../api/live";
import { useContainerRows } from "../../api/metrics";
import { isOutdated, useOutdatedOnly, useUpdateIndex } from "../../api/updates";
import {
  isSelfContainer,
  type Container,
  type ContainerAction,
} from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { MenuButton, MenuDivider, MenuLink, RowMenu } from "../../components/RowMenu";
import { ContainerLink } from "../../components/ContainerLink";
import { StackCards } from "../../components/StackCards";
import { useSheet } from "../../components/useSheet";
import { LoadFailed, useLoadFailed } from "../../components/LoadFailed";
import { RenameDialog } from "../../components/RenameDialog";
import { TableFrame } from "../../components/TableFrame";
import { Toolbar } from "../../components/Toolbar";
import { Pager, usePager } from "../../components/Pager";
import { BulkBar, SelectAllCell, SelectCell, useBulk, useSelection } from "../../components/Selection";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { Box, ChartNoAxesColumn, ChevronDown, Layers, Play, Plus, RotateCw, ScrollText, Square, SquareTerminal, Trash2 } from "lucide-react";
import { concerns } from "../../components/concerns";
import { Badge, Button, ButtonLink, ErrorBanner, FilterChip, FilterMenu, IconButton, iconButtonClass, NotRefreshed, PageHeader, Pending, panelClass, Pill, SearchField, Switch, table, TableMessage, Notice, Segmented, FilterSelect, LineSkeleton, SortTh, sortRows, useSort, type Tone } from "../../components/ui";
import { useUrlText } from "../../components/useUrlText";
import { formatPercent } from "../../components/charts/scale";
import { formatBytes, sentenceCase } from "../../format";
import { toast } from "../../toast";
import { ImageName } from "../../components/ImageName";
import { useChangedRows, useHeldOrder, usePendingRows, useSeenRows } from "../../components/liveRows";
import { useRowFocus } from "../../components/useRowFocus";
import { useMounted } from "../../components/useMounted";
import { SELF_REFUSED, STOPPED_STATES, actionWords, actionsFor, mergedState } from "./containerState";
import { hostLinkAddress } from "./portLink";
import { STATE_FILTERS, matchesState, HEALTHS, healthOf } from "./containerFilters";
import { PortList } from "./PortList";

/** The poll while the live stream is cut. */
const REFRESH_MS = 5000;
const GROUPED_KEY = "boxship-containers-grouped";
const CARDS_KEY = "boxship-containers-cards";
const NOUN = ["container", "containers"] as const;

function readGrouped(): boolean {
  try {
    return localStorage.getItem(GROUPED_KEY) === "1";
  } catch {
    return false;
  }
}
/** Whether the stack cards above the list are open; remembered on this device. On a small window the list comes first. */
function useCardsOpen(): [boolean, () => void] {
  const [open, setOpen] = useState(() => {
    try {
      const was = localStorage.getItem(CARDS_KEY);
      if (was !== null) return was === "1";
    } catch {
      // storage blocked: the default counts
    }
    return window.matchMedia?.("(min-width: 1024px)").matches ?? false;
  });
  const toggle = () =>
    setOpen((o) => {
      try {
        localStorage.setItem(CARDS_KEY, o ? "0" : "1");
      } catch {
        // storage blocked: the choice lasts until the page is left
      }
      return !o;
    });
  return [open, toggle];
}

const LONG_TIME = /(?:About an?|Less than a|\d+) (second|minute|hour|day|week|month|year)s?/;
const UNITS: Record<string, string> = { second: "s", minute: "min", hour: "h", day: "d", week: "wk", month: "mo", year: "y" };
/** "13 minutes" as "13 min": the engine's own words are in the tooltip. */
function shortTime(text: string, unit: string): string {
  const n = text.startsWith("Less") ? "<1" : (text.match(/\d+/)?.[0] ?? "1");
  return `${n} ${UNITS[unit]}`;
}

/** The state and health of a row as one word, and since when. */
function stateLook(c: Container): { label: string; tone: Tone; since: string } {
  // "Up 2 hours (healthy)" and "Exited (0) 3 days ago": the word is in the label already.
  const plain = c.status.replace(/ \((un)?healthy\)| \(health: starting\)/, "").replace(/^(Up|Exited|Restarting) /, "").replace(LONG_TIME, shortTime);
  const code = Number(plain.match(/^\((\d+)\)/)?.[1] ?? 0);
  const since = plain.replace(/^\(\d+\) ?/, "");
  return { ...mergedState(c.state, healthOf(c), code), since: since === "Created" ? "" : since };
}

/** A figure over a thin bar: its share of the whole, as everywhere (`of` says of what, in the tooltip). Without a known whole there is no bar. */
function UsageCell({ value, share, of }: { value: string; share: number | null; of: string }) {
  return (
    <div title={share === null ? undefined : `${formatPercent(share * 100)} of ${of}`} className="figures ml-auto w-16 text-right whitespace-nowrap in-data-stacked:w-auto">
      {value}
      {share !== null && (
        <div aria-hidden="true" className="mt-0.5 h-1 overflow-hidden rounded-full bg-idle-bg in-data-stacked:hidden">
          <div className="h-full rounded-full bg-cpu meter-fill" style={{ width: `${Math.max(2, Math.min(100, share * 100))}%` }} />
        </div>
      )}
    </div>
  );
}

/** What counts as a change of a row: not the engine's "Up 3 minutes", which changes by itself. */
const rowSign = (c: Container) => [c.name, c.state, healthOf(c), c.imageId].join("|");

type View = "all" | "running" | "stopped" | "updates";
type SortKey = "name" | "state" | "cpu" | "memory";

const SORTS: { id: SortKey | ""; label: string }[] = [
  { id: "", label: "Default order" },
  { id: "name", label: "By name" },
  { id: "state", label: "By state" },
  { id: "cpu", label: "By CPU" },
  { id: "memory", label: "By memory" },
];

/** Below this the rows become two lines; from WIDE on, every quick action has its own button and the image names still fit. */
const STACK_BELOW = 988;
const WIDE_FROM = 1240;
/** Below this the stack has no column of its own: the filters and the container's page still name it. */
const SLIM_BELOW = 1080;

/** Rows under one section line; `label` null shows no line. `running` and `total` count the whole stack, also what a filter hides. */
interface Group {
  key: string;
  label: string | null;
  rows: Container[];
  stack?: boolean;
  running?: number;
  total?: number;
}

interface RemoveTarget {
  container: Container;
  volumes: boolean;
}

/** Remove always stops a running container first (`stop=1`), so it never ends in "stop it first". */
function removeQuery(volumes: boolean): string {
  return volumes ? "?stop=1&volumes=1" : "?stop=1";
}

export function ContainersPage() {
  const { hostId = "" } = useParams();
  const { host } = useHost(hostId);
  const [params, setParams] = useSearchParams();
  const rawState = params.get("state");
  const stateFilter = STATE_FILTERS.find((f) => f === rawState);
  const queryClient = useQueryClient();
  // Search and filters live in the address, so going back from a container returns to the same list.
  // "-" stands for containers outside any compose project (a project name never starts with "-").
  const stackParam = params.get("stack");
  const stack = stackParam === null ? null : stackParam === "-" ? "" : stackParam;
  const health = HEALTHS.find((h) => h === params.get("health")) ?? "any";
  const setParam = (key: string, value: string) =>
    setParams(
      (p) => {
        const n = new URLSearchParams(p);
        if (value) n.set(key, value);
        else n.delete(key);
        return n;
      },
      { replace: true },
    );
  const [search, setSearch] = useUrlText(params.get("q") ?? "", (v) => setParam("q", v));
  const [sort, onSort, setSort] = useSort<SortKey>(["cpu", "memory"]);
  const [grouped, setGroupedState] = useState(readGrouped);
  const setGrouped = (on: boolean) => {
    setGroupedState(on);
    try {
      localStorage.setItem(GROUPED_KEY, on ? "1" : "0");
    } catch {
      // storage blocked: the choice lasts until the page is left
    }
  };
  const [actionError, setActionError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [bulkRemove, setBulkRemove] = useState<{ volumes: boolean } | null>(null);
  const [killTarget, setKillTarget] = useState<Container | null>(null);
  const [removeTarget, setRemoveTarget] = useState<RemoveTarget | null>(null);
  const [renameFor, setRenameFor] = useState<Container | null>(null);
  const updateIndex = useUpdateIndex(hostId);
  const [outdatedOnly] = useOutdatedOnly();
  const [cardsOpen, toggleCards] = useCardsOpen();
  const sheet = useSheet();
  // Actions need the engine: they wait while the host or the server is away.
  const blocked = useActionsBlocked(host);
  const offline = blocked !== "";
  const stackBusy = useStackChanges(hostId);
  const unknown = useLive().state === "offline";
  const tip = (label: string) => blocked || label;

  const base = `/hosts/${encodeURIComponent(hostId)}/containers`;
  const page = base; // in-app route prefix (same shape as the API path)
  const hostPage = `/hosts/${encodeURIComponent(hostId)}`;
  const listKey = ["containers", hostId];

  const list = useContainerList(hostId, { refetchInterval: REFRESH_MS });
  const changed = useChangedRows(list.data, rowSign);
  const { pending, begin, end } = usePendingRows();
  const mounted = useMounted();
  const [menuOpen, setMenuOpen] = useState(false);
  const [ticked, setTicked] = useState(false);

  /** One action on one container: only its row waits, until the list shows the new state. */
  async function perform(c: Container, what: ContainerAction | "remove", work: () => Promise<unknown>) {
    const words = actionWords[what];
    begin([c.id], words.doing);
    setActionError(null);
    try {
      await work();
      // The row says it already; a removed one, or one of a page that was left, does not.
      toast(`${words.done} ${c.name}.`, { quiet: mounted.current && what !== "remove" });
    } catch (e) {
      const message = `Could not ${words.verb} ${c.name}: ${e instanceof Error ? e.message : String(e)}`;
      if (mounted.current) setActionError(message);
      else toast(message, { tone: "bad" });
    }
    // On success and on failure: a 404 means the list is old.
    await queryClient.invalidateQueries({ queryKey: listKey });
    end(c.id);
  }

  const outdatedCount = (list.data ?? []).filter((c) => isOutdated(updateIndex.byContainer.get(c.id))).length;
  // Rows of the chosen state stay when their state changes, until the user changes a filter.
  const stays = useSeenRows(
    useMemo(() => (stateFilter ? (list.data ?? []).filter((c) => matchesState(c, stateFilter)).map((c) => c.id) : []), [list.data, stateFilter]),
    JSON.stringify([stateFilter, search, outdatedOnly, stack, health]),
  );
  const visible = useMemo(() => {
    const needle = search.trim().toLowerCase();
    return (list.data ?? []).filter((c) => {
      if (outdatedOnly && !isOutdated(updateIndex.byContainer.get(c.id))) return false;
      if (stack !== null && c.composeProject !== stack) return false;
      if (health !== "any" && healthOf(c) !== health) return false;
      if (stateFilter && !matchesState(c, stateFilter) && !stays.has(c.id)) return false;
      if (!needle) return true;
      return [c.name, c.image, c.composeProject, c.id].some((f) => f.toLowerCase().includes(needle));
    });
  }, [list.data, search, stateFilter, stays, outdatedOnly, updateIndex, stack, health]);

  // The compose projects on the host, for the stack filter.
  const projects = useMemo(() => {
    const counts = new Map<string, number>();
    for (const c of list.data ?? []) counts.set(c.composeProject, (counts.get(c.composeProject) ?? 0) + 1);
    return [...counts.entries()].sort(([a], [b]) => (a === "" ? 1 : b === "" ? -1 : a.localeCompare(b)));
  }, [list.data]);
  // What is wrong with a container, by ID: crashed and unhealthy ones are marked in the list.
  const trouble = useMemo(() => new Map(concerns(list.data ?? []).map((x) => [x.id, x])), [list.data]);
  const hiddenTrouble = trouble.size - visible.filter((c) => trouble.has(c.id)).length;

  // Latest stored CPU and memory by container name; the columns show only when history has any.
  const metricRows = useContainerRows(hostId).data;
  const usage = useMemo(
    () => new Map((Array.isArray(metricRows) ? metricRows : []).flatMap((r) => (r?.latest ? [[r.name, r.latest] as const] : []))),
    [metricRows],
  );
  const showUsage = usage.size > 0;
  const columns = 7 + (showUsage ? 2 : 0) + (grouped ? 0 : 1);

  const linkAddress = hostLinkAddress(host);
  // Rows in the order shown: by stack, or as the engine lists them.
  const wanted = useMemo(
    () =>
      sortRows(visible, sort, {
        name: (c) => c.name,
        state: (c) => c.state,
        cpu: (c) => usage.get(c.name)?.cpu,
        memory: (c) => usage.get(c.name)?.memUsed,
      }).map((c) => c.id),
    [visible, sort, usage],
  );
  const byId = useMemo(() => new Map((list.data ?? []).map((c) => [c.id, c])), [list.data]);
  // Nothing moves under the pointer while a menu is open or rows are ticked.
  const order = useHeldOrder(
    wanted,
    (id) => byId.has(id),
    menuOpen || ticked,
    JSON.stringify([search, stateFilter, outdatedOnly, stack, health, grouped, sort]),
  );
  const groups: Group[] = useMemo(() => {
    const sorted = order.flatMap((id) => byId.get(id) ?? []);
    if (!grouped) return [{ key: "all", label: null, rows: sorted }];
    // A stack gets a line of its own from two containers on (counted on the host, not in the filtered
    // list, so a search moves nothing). The others share one, and name their stack in the row.
    const sizes = new Map(projects);
    const sum = (all: Container[]) => ({ running: all.filter((c) => c.state === "running").length, total: all.length });
    const single = (c: Container) => !c.composeProject || (sizes.get(c.composeProject) ?? 0) <= 1;
    const stacks = new Map<string, Container[]>();
    const singles: Container[] = [];
    for (const c of sorted) {
      if (!single(c)) stacks.set(c.composeProject, [...(stacks.get(c.composeProject) ?? []), c]);
      else singles.push(c);
    }
    const out: Group[] = [...stacks.entries()].map(([name, rows]) => ({
      key: `s:${name}`,
      label: name,
      rows,
      stack: true,
      ...sum((list.data ?? []).filter((c) => c.composeProject === name)),
    }));
    if (singles.length > 0) out.push({ key: "singles", label: out.length > 0 ? "Single containers" : null, rows: singles, ...sum((list.data ?? []).filter(single)) });
    return out;
  }, [grouped, order, byId, projects, list.data]);

  // The rows of the page in view; a stack may go on on the next one.
  const all = useMemo(() => groups.flatMap((g) => g.rows), [groups]);
  const pager = usePager(all.length, JSON.stringify([search, stateFilter, outdatedOnly, stack, health, grouped, sort]));
  const shown = useMemo(() => all.slice(pager.from, pager.to), [all, pager.from, pager.to]);
  const inView = useMemo(() => {
    const on = new Set(shown);
    return groups.map((g) => ({ ...g, rows: g.rows.filter((c) => on.has(c)) })).filter((g) => g.rows.length > 0);
  }, [groups, shown]);
  const elsewhere = visible.filter((c) => trouble.has(c.id)).length - shown.filter((c) => trouble.has(c.id)).length;
  // Ticked rows, in the order shown, and what each bulk action applies to.
  const shownIds = useMemo(() => shown.map((c) => c.id), [shown]);
  const selection = useSelection(shownIds);
  const rowFocus = useRowFocus(shownIds);
  if (ticked !== selection.ids.length > 0) setTicked(!ticked);
  const bulk = useBulk(
    selection,
    NOUN,
    (o) => {
      setNotice(o.notice);
      setActionError(o.error);
    },
    () => queryClient.invalidateQueries({ queryKey: listKey }),
  );
  const chosen = shown.filter((c) => selection.has(c.id));
  const notSelf = (c: Container) => !isSelfContainer(host, c.id);
  const canStart = chosen.filter((c) => STOPPED_STATES.has(c.state));
  const canStop = chosen.filter((c) => (c.state === "running" || c.state === "restarting") && notSelf(c));
  const canRestart = chosen.filter((c) => c.state === "running");
  const canRemove = chosen.filter((c) => notSelf(c) && stackBusy(c.composeProject) === "");
  /** A bulk action: every chosen row waits, and each is free again once the list shows its new state. */
  const runBulkAction = (label: string, items: Container[], what: ContainerAction | "remove", work: (c: Container) => Promise<unknown>) => {
    if (items.length === 0 || bulk.busy) return;
    begin(items.map((c) => c.id), actionWords[what].doing);
    void bulk.run(label, actionWords[what].done, items, (c) => c.name, async (c) => {
      try {
        await work(c);
      } finally {
        void queryClient.invalidateQueries({ queryKey: listKey }).then(() => end(c.id));
      }
    });
  };
  const act = (label: string, items: Container[], action: ContainerAction) =>
    runBulkAction(label, items, action, (c) => api.post<void>(`${base}/${encodeURIComponent(c.id)}/${action}`));
  const clearParam = (key: string) =>
    setParams((p) => {
      const n = new URLSearchParams(p);
      n.delete(key);
      return n;
    });
  // The secondary filters that hide rows now; each shows as a chip.
  const activeFilters = (stack !== null ? 1 : 0) + (health !== "any" ? 1 : 0);
  // The four views most people switch between; the other states come from links and show as a chip.
  const view: View | "" = outdatedOnly ? "updates" : !stateFilter ? "all" : stateFilter === "running" || stateFilter === "stopped" ? stateFilter : "";
  const setView = (v: View) =>
    setParams(
      (p) => {
        const n = new URLSearchParams(p);
        n.delete("state");
        n.delete("updates");
        if (v === "updates") n.set("updates", "1");
        else if (v !== "all") n.set("state", v);
        return n;
      },
      { replace: true },
    );
  const countOf = (v: "running" | "stopped") => (list.data ?? []).filter((c) => matchesState(c, v)).length;

  function run(c: Container, action: ContainerAction) {
    void perform(c, action, () => api.post<void>(`${base}/${encodeURIComponent(c.id)}/${action}`));
  }

  const iconFor = {
    stop: Square,
    start: Play,
    restart: RotateCw,
    unpause: Play,
  } as const;

  const failed = useLoadFailed(list);

  return (
    <section className="space-y-4">
      <PageHeader
        title="Containers"
        description={
          list.data ? (
            `${list.data.filter((c) => c.state === "running").length} running of ${list.data.length}`
          ) : failed ? undefined : (
            <LineSkeleton />
          )
        }
        actions={
          <>
            {list.data && list.data.length > 0 && (
              <Button aria-expanded={cardsOpen} aria-controls="containers-cards" onClick={toggleCards}>
                <ChevronDown aria-hidden="true" className={`transition-transform ${cardsOpen ? "rotate-180" : ""}`} />
                {cardsOpen ? "Hide stack cards" : "Show stack cards"}
              </Button>
            )}
            {offline ? (
              <Button variant="primary" disabled title={blocked}>
                <Plus aria-hidden="true" />
                Create container
              </Button>
            ) : (
              <ButtonLink to={`${page}/new`} variant="primary">
                <Plus aria-hidden="true" />
                Create container
              </ButtonLink>
            )}
          </>
        }
      />

      {list.data && list.data.length > 0 && cardsOpen && (
        <div id="containers-cards">
          <StackCards hostId={hostId} active={stack} onPick={(name) => (stack === name ? clearParam("stack") : setParam("stack", name || "-"))} />
        </div>
      )}

      {list.data && <NotRefreshed error={list.error} at={list.dataUpdatedAt} />}
      {actionError && <ErrorBanner onDismiss={() => setActionError(null)}>{actionError}</ErrorBanner>}
      {notice && <Notice>{notice}</Notice>}

      <section aria-label="Container list" className={panelClass}>
        {failed ? (
          <LoadFailed q={list} what="containers" />
        ) : (
          <>
            <Toolbar
              end={
                <span className="figures text-xs text-muted max-sm:sr-only" role="status">
                  {list.data && visible.length !== list.data.length ? `${visible.length} of ${list.data.length} shown` : ""}
                  {hiddenTrouble > 0 && `, ${hiddenTrouble} with a problem hidden`}
                  {elsewhere > 0 && `${hiddenTrouble > 0 || visible.length !== list.data?.length ? ", " : ""}${elsewhere} with a problem on another page`}
                </span>
              }
              bulk={
                <BulkBar selection={selection} noun={NOUN} progress={bulk.progress}>
                  <Button disabled={offline || canStart.length === 0} title={blocked || undefined} onClick={() => act("Starting", canStart, "start")}>
                    <Play aria-hidden="true" />
                    Start
                  </Button>
                  <Button disabled={offline || canStop.length === 0} title={blocked || undefined} onClick={() => act("Stopping", canStop, "stop")}>
                    <Square aria-hidden="true" />
                    Stop
                  </Button>
                  <Button
                    disabled={offline || canRestart.length === 0}
                    title={blocked || undefined}
                    onClick={() => act("Restarting", canRestart, "restart")}
                  >
                    <RotateCw aria-hidden="true" />
                    Restart
                  </Button>
                  <Button
                    variant="danger"
                    disabled={offline || canRemove.length === 0}
                    title={blocked || undefined}
                    onClick={() => setBulkRemove({ volumes: false })}
                  >
                    <Trash2 aria-hidden="true" />
                    Remove
                  </Button>
                </BulkBar>
              }
            >
              <SearchField
                label="Search containers"
                placeholder="Search name, image, stack…"
                value={search}
                onChange={setSearch}
                className="w-full sm:w-72"
              />
              <Segmented
                label="Show"
                value={view}
                onChange={setView}
                options={[
                  { id: "all", label: "All", count: list.data?.length },
                  { id: "running", label: "Running", count: list.data && countOf("running") },
                  { id: "stopped", label: "Stopped", count: list.data && countOf("stopped") },
                  { id: "updates", label: "Updates", count: list.data && outdatedCount },
                ]}
              />
              <FilterMenu active={activeFilters}>
                {projects.length > 1 && (
                  <FilterSelect
                    label="Stack"
                    value={stackParam ?? ""}
                    onChange={(v) => setParam("stack", v)}
                    options={[
                      { id: "", label: "All stacks" },
                      ...projects.map(([name, count]) => ({ id: name || "-", label: name || "No stack", count })),
                    ]}
                  />
                )}
                <FilterSelect
                  label="Health"
                  value={health}
                  onChange={(v) => setParam("health", v === "any" ? "" : v)}
                  options={[
                    { id: "any", label: "Any health" },
                    { id: "healthy", label: "Healthy" },
                    { id: "unhealthy", label: "Unhealthy" },
                    { id: "none", label: "No health check" },
                  ]}
                />
                <Switch checked={grouped} onChange={(e) => setGrouped(e.target.checked)}>
                  Group by stack
                </Switch>
                {/* The sortable headings are gone when rows take two lines. */}
                <div className="xl:hidden">
                  <FilterSelect
                    label="Sort"
                    value={sort?.key ?? ""}
                    onChange={(k) => setSort(k === "" ? null : { key: k, desc: k === "cpu" || k === "memory" })}
                    options={SORTS.filter((o) => showUsage || (o.id !== "cpu" && o.id !== "memory"))}
                  />
                </div>
              </FilterMenu>
            </Toolbar>
            {((stateFilter && view === "") || stack !== null || health !== "any" || search) && (
              <div className="flex flex-wrap items-center gap-2 border-b border-line px-4 py-2" aria-label="Active filters" role="group">
                {search && (
                  <FilterChip clearLabel="Clear search" onClear={() => setSearch("")}>
                    “{search}”
                  </FilterChip>
                )}
                {stateFilter && view === "" && (
                  <FilterChip clearLabel="Clear state filter" onClear={() => clearParam("state")}>
                    {sentenceCase(stateFilter)} only
                  </FilterChip>
                )}
                {stack !== null && (
                  <FilterChip clearLabel="Clear stack filter" onClear={() => clearParam("stack")}>
                    Stack: {stack || "No stack"}
                  </FilterChip>
                )}
                {health !== "any" && (
                  <FilterChip clearLabel="Clear health filter" onClear={() => clearParam("health")}>
                    Health: {health === "none" ? "no health check" : health}
                  </FilterChip>
                )}
              </div>
            )}

            <TableFrame stackBelow={STACK_BELOW} wideFrom={WIDE_FROM} slimBelow={SLIM_BELOW}>
              {(mode, slim) => (
                <table className={table.table}>
                  <thead className={table.head}>
                    <tr>
                      <SelectAllCell selection={selection} noun="containers" disabled={bulk.busy} />
                      <SortTh className={table.th} label="Name" k="name" sort={sort} onSort={onSort} />
                      <SortTh className={table.th} label="State" k="state" sort={sort} onSort={onSort} />
                      <th className={table.th}>Quick actions</th>
                      {!grouped && !slim && <th className={table.th}>Stack</th>}
                      <th className={table.th}>Image</th>
                      <th className={table.th}>Published ports</th>
                      {showUsage && <SortTh className={table.th} label="CPU" k="cpu" sort={sort} onSort={onSort} right />}
                      {showUsage && <SortTh className={table.th} label="Memory" k="memory" sort={sort} onSort={onSort} right />}
                      <th className={table.th}>
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody {...rowFocus}>
                    {inView.map(({ key, label, rows, stack: isStack, running = 0, total = 0 }) => (
                      <Fragment key={key}>
                        {label !== null && (
                          <tr className="border-b border-line">
                            <th scope="colgroup" colSpan={columns} className={table.section}>
                              <span className="flex h-full items-center gap-2">
                                {isStack && <Layers aria-hidden="true" className="size-3.5" strokeWidth={1.75} />}
                                <span className={isStack ? "font-semibold text-fg" : "font-medium"}>{label}</span>
                                <span className="figures">
                                  {running < total ? `${running} of ${total} running` : total}
                                  <span className="sr-only"> {total === 1 ? "container" : "containers"}</span>
                                </span>
                              </span>
                            </th>
                          </tr>
                        )}
                        {rows.map((c) => {
                          const self = isSelfContainer(host, c.id);
                          const waiting = pending.get(c.id);
                          const busy = offline || waiting !== undefined;
                          // Its stack is at work: it cannot be replaced or removed meanwhile.
                          const held = stackBusy(c.composeProject) !== "";
                          const update = updateIndex.byContainer.get(c.id);
                          const detail = `${page}/${encodeURIComponent(c.id)}`;
                          const actions = actionsFor(c.state).filter((a) => !(self && SELF_REFUSED.has(a.action)));
                          const state = stateLook(c);
                          const use = c.state === "running" ? usage.get(c.name) : undefined;
                          // Buttons in the row as far as there is room; the rest is in its menu, so nothing waits for a hover.
                          const isInline = (a: ContainerAction) =>
                            mode === "wide" ? a in iconFor : mode === "tight" && (a === "stop" || a === "start" || a === "unpause");
                          const inline = actions.filter((a) => isInline(a.action));
                          const more = actions.filter((a) => !isInline(a.action));
                          return (
                            <tr
                              key={c.id}
                              data-row={c.id}
                              data-live={changed.has(c.id) || undefined}
                              aria-busy={waiting !== undefined || undefined}
                              className={`group cursor-pointer ${table.row} ${selection.has(c.id) ? "bg-accent-soft" : ""}`}
                              onClick={(e) => {
                                // Anywhere beside its links and buttons. Marking a text is not a click.
                                if ((e.target as HTMLElement).closest("a, button, input, label, summary, details") || window.getSelection()?.toString()) return;
                                sheet.open(c.name);
                              }}
                            >
                              <SelectCell selection={selection} id={c.id} name={c.name} />
                              <td className={table.td} data-line="1" data-grow="">
                                <div className="flex min-w-0 items-center gap-2">
                                  <ContainerLink
                                    hostId={hostId}
                                    id={c.id}
                                    name={c.name}
                                    data-row-name=""
                                    title={c.name}
                                    className={`max-w-[16rem] min-w-0 truncate 3xl:max-w-[24rem] in-data-stacked:max-w-none ${table.name}`}
                                  >
                                    {c.name}
                                  </ContainerLink>
                                  {self && <Pill>BoxShip</Pill>}
                                  <UpdateBadge hostId={hostId} targets={update ? [update] : undefined} />
                                  {grouped && !isStack && c.composeProject && c.composeProject !== c.name && (
                                    <span className="min-w-0 truncate text-xs text-muted" title={`Stack ${c.composeProject}`}>
                                      {c.composeProject}
                                    </span>
                                  )}
                                </div>
                              </td>
                              {/* On two lines the second one is a grid of its own from 640 px on: every part starts at the same place in each row. */}
                              <td
                                className={`${table.td} whitespace-nowrap in-data-stacked:min-w-16 in-data-stacked:shrink-0 sm:in-data-stacked:w-44`}
                                data-line="2"
                                title={c.status}
                              >
                                {waiting ? (
                                  <Pending>{waiting}</Pending>
                                ) : (
                                  <span className="flex items-center gap-2">
                                    {/* Nobody knows whether it still runs while the server is away: grey, like the host's dot. */}
                                    <Badge tone={unknown && state.tone === "ok" ? "idle" : state.tone}>{state.label}</Badge>
                                    {state.since && mode !== "tight" && (
                                      <span className="text-xs text-muted in-data-stacked:max-sm:hidden">{state.since}</span>
                                    )}
                                  </span>
                                )}
                              </td>
                              {/* What one looks at most, one press away. On two lines they are in the menu. */}
                              <td className={`${table.td} py-0`}>
                                <div className="-ml-1.5 flex items-center [&>*]:size-7 [&>*]:hover:text-accent">
                                  <ContainerLink hostId={hostId} id={c.id} name={c.name} tab="logs" label="Logs" title="Logs" className={iconButtonClass()}>
                                    <ScrollText aria-hidden="true" />
                                  </ContainerLink>
                                  <ContainerLink hostId={hostId} id={c.id} name={c.name} tab="stats" label="Stats" title="Stats" className={iconButtonClass()}>
                                    <ChartNoAxesColumn aria-hidden="true" />
                                  </ContainerLink>
                                  {!offline && (
                                    <ContainerLink hostId={hostId} id={c.id} name={c.name} tab="console" label="Console" title="Console" className={iconButtonClass()}>
                                      <SquareTerminal aria-hidden="true" />
                                    </ContainerLink>
                                  )}
                                </div>
                              </td>
                              {!grouped && !slim && (
                                <td className={`${table.td} max-w-40 truncate`} title={c.composeProject || undefined}>
                                  {c.composeProject ? (
                                    <button type="button" onClick={() => setParam("stack", c.composeProject)} title={`Only the stack ${c.composeProject}`} className="cursor-pointer text-accent hover:underline">
                                      {c.composeProject}
                                    </button>
                                  ) : (
                                    <span className="text-muted">—</span>
                                  )}
                                </td>
                              )}
                              {/* Takes the room that is left, and gives way first. */}
                              <td className={`${table.td} w-full max-w-28 in-data-stacked:max-w-none`} data-line="2" data-grow="">
                                <div className="min-w-24 font-mono text-xs text-muted" title={c.image}>
                                  {c.imageId ? (
                                    <Link to={`${hostPage}/images/${encodeURIComponent(c.imageId)}`} className="block hover:text-accent hover:underline">
                                      <ImageName image={c.image} />
                                    </Link>
                                  ) : (
                                    <ImageName image={c.image} />
                                  )}
                                </div>
                              </td>
                              {/* On a phone the ports are on the container's page: every row says the same facts. */}
                              <td
                                className={`${table.td} [&_svg]:hidden in-data-stacked:w-36 in-data-stacked:shrink-0 in-data-stacked:overflow-hidden in-data-stacked:max-sm:!hidden [&>div]:max-w-none [&>div]:flex-nowrap [&>div]:gap-3`}
                                data-line="2"
                              >
                                <PortList ports={c.ports.filter((p) => p.public)} address={c.state === "running" ? linkAddress : ""} />
                              </td>
                              {showUsage && (
                                <td
                                  className={`${table.td} text-right sm:in-data-stacked:w-14 ${use?.cpu != null ? "" : "in-data-stacked:max-sm:!hidden"}`}
                                  data-line="2"
                                >
                                  {use?.cpu != null ? (
                                    <UsageCell value={formatPercent(use.cpu)} share={use.cpu / 100} of="one CPU core" />
                                  ) : (
                                    <span className="text-muted">—</span>
                                  )}
                                </td>
                              )}
                              {showUsage && (
                                <td
                                  className={`${table.td} text-right in-data-stacked:mr-3 sm:in-data-stacked:w-18 ${use?.memUsed != null ? "" : "in-data-stacked:max-sm:!hidden"}`}
                                  data-line="2"
                                >
                                  {use?.memUsed != null ? (
                                    <UsageCell value={formatBytes(use.memUsed)} share={use.memLimit ? use.memUsed / use.memLimit : null} of={formatBytes(use.memLimit ?? 0)} />
                                  ) : (
                                    <span className="text-muted">—</span>
                                  )}
                                </td>
                              )}
                              <td className="h-10 py-1 pr-2 pl-1" data-line="1">
                                <div className="flex items-center justify-end">
                                  {inline.map((a) => {
                                    const I = iconFor[a.action as keyof typeof iconFor];
                                    return (
                                      <IconButton key={a.action} label={a.label} title={tip(a.label)} disabled={busy} onClick={() => run(c, a.action)}>
                                        <I
                                          aria-hidden="true"
                                          // Filled stop/start glyphs: an outlined square reads as a checkbox.
                                          {...(a.action === "restart"
                                            ? {}
                                            : {
                                                fill: "currentColor",
                                                className: "!size-3.5",
                                              })}
                                        />
                                      </IconButton>
                                    );
                                  })}
                                  <RowMenu label={`More actions for ${c.name}`} name={c.name} onOpenChange={setMenuOpen}>
                                    {more.map((a) => (
                                      <MenuButton
                                        key={a.action}
                                        danger={a.danger}
                                        disabled={busy}
                                        onClick={() => (a.action === "kill" ? setKillTarget(c) : run(c, a.action))}
                                      >
                                        {a.label}
                                      </MenuButton>
                                    ))}
                                    {mode === "stacked" && <MenuButton onClick={() => sheet.open(c.name, "logs")}>Logs</MenuButton>}
                                    {mode === "stacked" && <MenuButton onClick={() => sheet.open(c.name, "stats")}>Stats</MenuButton>}
                                    {mode === "stacked" && !offline && <MenuButton onClick={() => sheet.open(c.name, "console")}>Console</MenuButton>}
                                    {(more.length > 0 || mode === "stacked") && <MenuDivider />}
                                    <MenuLink to={detail}>Open the full page</MenuLink>
                                    {!self && !offline && !held && <MenuLink to={`${detail}/edit`}>Edit</MenuLink>}
                                    {!offline && <MenuLink to={`${detail}/duplicate`}>Duplicate</MenuLink>}
                                    <MenuButton disabled={offline || held} onClick={() => setRenameFor(c)}>
                                      Rename
                                    </MenuButton>
                                    {!self && (
                                      <>
                                        <MenuDivider />
                                        <MenuButton
                                          danger
                                          disabled={busy || held}
                                          onClick={() =>
                                            setRemoveTarget({
                                              container: c,
                                              volumes: false,
                                            })
                                          }
                                        >
                                          Remove
                                        </MenuButton>
                                      </>
                                    )}
                                  </RowMenu>
                                </div>
                              </td>
                            </tr>
                          );
                        })}
                      </Fragment>
                    ))}
                    {list.isSuccess && visible.length === 0 && (
                      <TableMessage cols={columns} icon={<Box />}>
                        {list.data.length === 0 ? (
                          <div className="space-y-3">
                            <p>No containers on this host yet.</p>
                            <div className="flex flex-wrap justify-center gap-2">
                              <ButtonLink to={`${page}/new`} variant="primary">
                                Create container
                              </ButtonLink>
                              <ButtonLink to={`${hostPage}/images?pull=1`}>Pull image</ButtonLink>
                            </div>
                          </div>
                        ) : (
                          "No containers match. Clear the search or the filters."
                        )}
                      </TableMessage>
                    )}
                    {list.isPending && <TableMessage cols={columns} loading />}
                  </tbody>
                </table>
              )}
            </TableFrame>
            <Pager pager={pager} noun="containers" />
          </>
        )}
      </section>

      {killTarget && (
        <ConfirmDialog
          title={`Kill ${killTarget.name}?`}
          confirmLabel="Kill"
          danger
          onCancel={() => setKillTarget(null)}
          onConfirm={() => {
            run(killTarget, "kill");
            setKillTarget(null);
          }}
        >
          <p>This sends SIGKILL immediately, without a graceful shutdown.</p>
        </ConfirmDialog>
      )}

      {removeTarget && (
        <ConfirmDialog
          title={`Remove ${removeTarget.container.name}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setRemoveTarget(null)}
          onConfirm={() => {
            const { container, volumes } = removeTarget;
            void perform(container, "remove", () => api.del(`${base}/${encodeURIComponent(container.id)}${removeQuery(volumes)}`));
            setRemoveTarget(null);
          }}
        >
          <p>
            {STOPPED_STATES.has(removeTarget.container.state)
              ? "The container is deleted and cannot be recovered."
              : "The container is stopped, then deleted. It cannot be recovered."}
          </p>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={removeTarget.volumes} onChange={(e) => setRemoveTarget({ ...removeTarget, volumes: e.target.checked })} />
            Also remove anonymous volumes
          </label>
        </ConfirmDialog>
      )}

      {bulkRemove && (
        <ConfirmDialog
          title={`Remove ${canRemove.length} ${canRemove.length === 1 ? "container" : "containers"}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setBulkRemove(null)}
          onConfirm={() => {
            const qs = removeQuery(bulkRemove.volumes);
            setBulkRemove(null);
            runBulkAction("Removing", canRemove, "remove", (c) => api.del(`${base}/${encodeURIComponent(c.id)}${qs}`));
          }}
        >
          <p>These containers are deleted and cannot be recovered. Running ones are stopped first:</p>
          <p className="font-mono text-code break-all text-fg">{canRemove.map((c) => c.name).join(", ")}</p>
          {canRemove.length < chosen.length && <p>BoxShip's own container, and containers of a stack with an operation running, are left out.</p>}
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={bulkRemove.volumes} onChange={(e) => setBulkRemove({ ...bulkRemove, volumes: e.target.checked })} />
            Also remove anonymous volumes
          </label>
        </ConfirmDialog>
      )}

      {renameFor && (
        <RenameDialog
          hostId={hostId}
          container={renameFor}
          onClose={() => setRenameFor(null)}
          onRenamed={() => queryClient.invalidateQueries({ queryKey: listKey })}
        />
      )}
    </section>
  );
}
