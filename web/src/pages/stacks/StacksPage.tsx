import { useMemo, useState } from "react";
import { Link, useLocation, useParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { mountLine, runStackOp, stacksKey, useStacks, type StackOp } from "../../api/stacks";
import type { ExternalStack, RunnerInfo, StackSummary } from "../../api/types";
import { isOutdated, useOutdatedOnly, useUpdateIndex } from "../../api/updates";
import { OutdatedFilter } from "../../components/updates/OutdatedFilter";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { MenuLink, RowMenu } from "../../components/RowMenu";
import { BulkBar, SelectAllCell, SelectCell, useBulk, useSelection } from "../../components/Selection";
import { FolderOpen, Eye, FilePen, Play, Plus, RotateCw, Square, TriangleAlert, Layers } from "lucide-react";
import { Badge, Button, ButtonLink, ErrorBanner, NotRefreshed, PageHeader, Pending, SearchField, table, IconLink, TableMessage, Notice, When, panelClass, LineSkeleton } from "../../components/ui";
import { Toolbar } from "../../components/Toolbar";
import { ListHead } from "../../components/ListHead";
import { LoadFailed, useLoadFailed } from "../../components/LoadFailed";
import { TableFrame } from "../../components/TableFrame";
import { ProtectedBadge, SOURCES, StackStatusBadge } from "./shared";
import { useHost } from "../../api/hosts";
import { hostAwayKind } from "../../components/hostAway";
import { STACK_RUNNING, useActionsBlocked, useRunningStacks } from "../../api/live";
import { useChangedRows } from "../../components/liveRows";

const DEFAULT_DIR = "/opt/boxship/stacks";
const NOUN = ["stack", "stacks"] as const;

/** Why stacks are off on this host, with the compose line to add when the folder is missing. */
export function RunnerBanner({ runner }: { runner: RunnerInfo }) {
  const [copied, setCopied] = useState(false);
  const dir = runner.dir || DEFAULT_DIR;
  const reason = runner.reason || "Stacks are not available on this host.";
  const needsMount = /mount|BOXSHIP_STACKS_DIR|stacks folder|stacks dir/i.test(reason) || reason.includes(dir);
  const line = mountLine(dir);
  async function copy() {
    try {
      await navigator.clipboard.writeText(line);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      // clipboard unavailable (plain HTTP): the line can still be selected
    }
  }
  return (
    <div role="status" className="flex items-start gap-2.5 rounded-lg border border-warn/40 bg-warn-bg px-4 py-3 text-sm text-warn">
      <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
      <div className="min-w-0 flex-1 space-y-2">
        <p className="font-medium">Stacks are not set up on this host</p>
        <p>{reason}</p>
        {needsMount && (
          <div className="space-y-1">
            <p>Add this line under volumes: in BoxShip's docker-compose.yaml on that host, then run docker compose up -d:</p>
            <div className="flex flex-wrap items-center gap-2">
              <code className="rounded bg-surface px-2 py-1 font-mono text-code break-all text-fg">{line}</code>
              <Button onClick={copy}>{copied ? "Copied" : "Copy"}</Button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}

const stackSign = (s: StackSummary & { id: string }) => [s.status, s.runningCount, s.containerCount, s.changed, s.lastError, s.deployedAt].join("|");
const externalSign = (x: ExternalStack & { id: string }) => [x.status, x.runningCount, x.containerCount].join("|");

/** The status columns of both tables start at the same place (the lower one has no tick boxes, so its names are wider). */
const NAME_WIDTH = "w-[34%]";
const STATUS_WIDTH = "w-[18%]";

/** Stacks of a host: the ones BoxShip manages, then the external compose stacks. */
export function StacksPage() {
  const { hostId = "" } = useParams();
  const location = useLocation();
  const notice = (location.state as { notice?: string } | null)?.notice;
  const list = useStacks(hostId);
  const base = `/hosts/${encodeURIComponent(hostId)}/stacks`;
  const runner = list.data?.runner;
  const updateIndex = useUpdateIndex(hostId);
  const [outdatedOnly] = useOutdatedOnly();
  const [search, setSearch] = useState("");
  const outdated = (name: string) => (updateIndex.byStack.get(name) ?? []).some(isOutdated);
  const allStacks = list.data?.stacks ?? [];
  const allExternal = list.data?.external ?? [];
  const outdatedCount = allStacks.filter((s) => outdated(s.name)).length + allExternal.filter((x) => outdated(x.project)).length;
  const needle = search.trim().toLowerCase();
  const stacks = allStacks.filter(
    (s) => (!outdatedOnly || outdated(s.name)) && (!needle || s.name.toLowerCase().includes(needle)),
  );
  const external = allExternal.filter(
    (x) =>
      (!outdatedOnly || outdated(x.project)) &&
      (!needle || [x.project, x.workingDir ?? ""].some((f) => f.toLowerCase().includes(needle))),
  );
  const running = allStacks.filter((s) => s.status === "running").length;

  const queryClient = useQueryClient();
  const [bulkNotice, setBulkNotice] = useState<string | null>(null);
  const [bulkError, setBulkError] = useState<string | null>(null);
  const selection = useSelection(stacks.map((s) => s.name));
  const bulk = useBulk(
    selection,
    NOUN,
    (o) => {
      setBulkNotice(o.notice);
      setBulkError(o.error);
    },
    () => queryClient.invalidateQueries({ queryKey: stacksKey(hostId) }),
  );
  const chosen = stacks.filter((s) => selection.has(s.name));
  const act = (label: string, done: string, op: StackOp) =>
    bulk.run(label, done, chosen, (s) => s.name, (s) => runStackOp(hostId, s.name, op, {}, () => {}));
  const shownText = list.data && stacks.length !== allStacks.length ? `${stacks.length} of ${allStacks.length} shown` : "";
  const { host } = useHost(hostId);
  const away = useActionsBlocked(host);
  // Whether stacks are set up is only known from a host that answers.
  const hostAway = hostAwayKind(host) !== "";
  // The server answers for a host it never heard from with empty lists: nothing is known yet.
  const unseen = hostAwayKind(host) === "new" && !list.data?.stacks?.length;
  const failed = useLoadFailed(list) || unseen;
  const operating = useRunningStacks(hostId);
  const changed = useChangedRows(useMemo(() => list.data?.stacks?.map((s) => ({ ...s, id: s.name })), [list.data]), stackSign);
  const changedExternal = useChangedRows(useMemo(() => list.data?.external?.map((x) => ({ ...x, id: x.project })), [list.data]), externalSign);
  const waiting = chosen.some((s) => operating.has(s.name));
  const blocked =
    away || (waiting ? (chosen.length === 1 ? STACK_RUNNING : "An operation is running on one of these stacks") : "") || (runner?.enabled ? "" : "Stacks are not set up on this host");
  const canAct = blocked === "";
  const why = blocked || undefined;

  return (
    <section className="space-y-4">
      <PageHeader
        title="Stacks"
        description={
          list.data && !unseen ? (
            `${allStacks.length} managed by BoxShip, ${running} running · ${allExternal.length} external`
          ) : failed ? undefined : (
            <LineSkeleton />
          )
        }
      />

      {notice && <Notice>{notice}</Notice>}
      {list.data && <NotRefreshed error={list.error} at={list.dataUpdatedAt} />}
      {runner && !runner.enabled && !hostAway && <RunnerBanner runner={runner} />}
      {bulkError && <ErrorBanner onDismiss={() => setBulkError(null)}>{bulkError}</ErrorBanner>}
      {bulkNotice && <Notice>{bulkNotice}</Notice>}

      <section className={panelClass}>
        <ListHead
          icon={Layers}
          title="Managed by BoxShip"
          actions={
            hostAwayKind(host) === "new" ? (
              <Button variant="primary" disabled title={away}>
                <Plus aria-hidden="true" />
                New stack
              </Button>
            ) : (
              <ButtonLink to={`${base}/_new`} variant="primary">
                <Plus aria-hidden="true" />
                New stack
              </ButtonLink>
            )
          }
        />
        {failed ? (
          <LoadFailed q={list} what="stacks" />
        ) : (
          <>
            <Toolbar
              bulk={
                <BulkBar selection={selection} noun={NOUN} progress={bulk.progress}>
                  <Button disabled={!canAct} title={why} onClick={() => act("Starting", "Started", "start")}>
                    <Play aria-hidden="true" />
                    Start
                  </Button>
                  <Button disabled={!canAct} title={why} onClick={() => act("Stopping", "Stopped", "stop")}>
                    <Square aria-hidden="true" />
                    Stop
                  </Button>
                  <Button disabled={!canAct} title={why} onClick={() => act("Restarting", "Restarted", "restart")}>
                    <RotateCw aria-hidden="true" />
                    Restart
                  </Button>
                </BulkBar>
              }
              end={
                shownText && (
                  <span role="status" className="figures text-xs text-muted max-sm:sr-only">
                    {shownText}
                  </span>
                )
              }
            >
              <SearchField label="Search stacks" placeholder="Search name, folder…" value={search} onChange={setSearch} />
              <OutdatedFilter count={outdatedCount} />
            </Toolbar>
            <TableFrame stackBelow={720}>
              <table className={table.table}>
                <caption className="sr-only">BoxShip stacks</caption>
                <thead className={table.head}>
                  <tr>
                    <SelectAllCell selection={selection} noun="stacks" disabled={bulk.busy} />
                    <th className={`${table.th} ${NAME_WIDTH}`}>Name</th>
                    <th className={`${table.th} ${STATUS_WIDTH}`}>Status</th>
                    <th className={table.th}>Source</th>
                    <th className={table.th}>Services</th>
                    <th className={table.th}>Last deploy</th>
                    <th className={table.th}>
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {stacks.map((s) => {
                    const detail = `${base}/${encodeURIComponent(s.name)}`;
                    return (
                      <tr key={s.name} data-live={changed.has(s.name) || undefined} className={`${table.row} ${selection.has(s.name) ? "bg-accent-soft/50" : ""}`}>
                        <SelectCell selection={selection} id={s.name} name={s.name} />
                        <td className={table.td} data-line="1" data-grow="">
                          <div className="flex flex-wrap items-center gap-2">
                            <Link to={detail} className={table.name}>
                              {s.name}
                            </Link>
                            <UpdateBadge hostId={hostId} targets={updateIndex.byStack.get(s.name)} />
                            {s.changed && <Badge tone="warn">Changes not deployed</Badge>}
                            {s.lastError && (
                              <span title={s.lastError}>
                                <Badge tone="bad">Last deploy failed</Badge>
                              </span>
                            )}
                          </div>
                        </td>
                        <td className={`${table.td} whitespace-nowrap`} data-line="2">
                          <div className="flex items-center gap-2">
                            {operating.has(s.name) ? <Pending>Operation running</Pending> : <StackStatusBadge status={s.status} />}
                            {s.containerCount > 0 && (
                              <span className="text-xs text-muted tabular-nums">
                                {s.runningCount}/{s.containerCount} running
                              </span>
                            )}
                          </div>
                        </td>
                        <td className={table.td} data-line="2" data-grow="">
                          <div className="flex max-w-72 min-w-0 items-baseline gap-2">
                            <p className="whitespace-nowrap">{SOURCES[s.sourceKind] ?? s.sourceKind}</p>
                            {s.sourceRef && (
                              <p className="truncate text-xs text-muted" title={s.sourceRef}>
                                {s.sourceRef}
                              </p>
                            )}
                          </div>
                        </td>
                        <td className={`${table.td} tabular-nums`}>{s.serviceCount}</td>
                        <td className={`${table.td} whitespace-nowrap text-muted in-data-stacked:mr-3 in-data-stacked:max-sm:!hidden`} data-line="2">
                          <When iso={s.deployedAt} empty="Never" />
                        </td>
                        <td className="h-10 py-1 pr-2 pl-1" data-line="1">
                          <div className="flex items-center justify-end gap-0.5">
                            <IconLink to={detail} label={`Edit ${s.name}`}>
                              <FilePen aria-hidden="true" />
                            </IconLink>
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                  {list.isSuccess && stacks.length === 0 && (
                    <TableMessage cols={7} icon={<Layers />}>
                      {allStacks.length === 0
                        ? "No stacks yet. Create one, or adopt an external stack below."
                        : "No stacks match. Clear the search or the filter."}
                    </TableMessage>
                  )}
                  {list.isPending && <TableMessage cols={7} loading />}
                </tbody>
              </table>
            </TableFrame>
          </>
        )}
      </section>

      {!failed && (
        <div>
          <section className={panelClass}>
            <ListHead
              icon={FolderOpen}
              title="External"
              actions={<span className="text-xs text-muted">Compose stacks on this host that BoxShip does not manage.</span>}
            />
            <TableFrame stackBelow={720}>
              <table className={table.table}>
                <caption className="sr-only">External stacks</caption>
                <thead className={table.head}>
                  <tr>
                    <th className={`${table.th} w-[37.5%]`}>Name</th>
                    <th className={`${table.th} ${STATUS_WIDTH}`}>Status</th>
                    <th className={table.th}>Containers</th>
                    <th className={table.th}>Folder</th>
                    <th className={table.th}>
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {external.map((x) => {
                    const detail = `${base}/external/${encodeURIComponent(x.project)}`;
                    return (
                      <tr key={x.project} data-live={changedExternal.has(x.project) || undefined} className={table.row}>
                        <td className={table.td} data-line="1" data-grow="">
                          <div className="flex flex-wrap items-center gap-2">
                            <Link to={detail} className={table.name}>
                              {x.project}
                            </Link>
                            <UpdateBadge hostId={hostId} targets={updateIndex.byStack.get(x.project)} />
                            {x.protected && <ProtectedBadge />}
                          </div>
                        </td>
                        <td className={table.td} data-line="2">
                          {operating.has(x.project) ? <Pending>Operation running</Pending> : <StackStatusBadge status={x.status} />}
                        </td>
                        <td className={`${table.td} figures whitespace-nowrap`} data-line="2">
                          {x.runningCount}/{x.containerCount} running
                        </td>
                        <td className={`${table.td} font-mono text-xs break-all text-muted in-data-stacked:truncate`} data-line="2" data-grow="">
                          {x.workingDir || "—"}
                        </td>
                        <td className="h-10 py-1 pr-2 pl-1" data-line="1">
                          <div className="flex items-center justify-end gap-0.5">
                            <IconLink to={detail} label={`Details of ${x.project}`}>
                              <Eye aria-hidden="true" />
                            </IconLink>
                            {!x.protected && (
                              <RowMenu label={`More actions for ${x.project}`} name={x.project}>
                                <MenuLink to={`${detail}/adopt`}>Adopt</MenuLink>
                              </RowMenu>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                  {list.isPending && <TableMessage cols={5} loading />}
                  {list.isSuccess && external.length === 0 && (
                    <TableMessage cols={5} icon={<Layers />}>
                      {allExternal.length === 0 ? "No external stacks." : "No external stacks match."}
                    </TableMessage>
                  )}
                </tbody>
              </table>
            </TableFrame>
          </section>
        </div>
      )}
    </section>
  );
}
