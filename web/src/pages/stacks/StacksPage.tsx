import { useState } from "react";
import { Link, useLocation, useParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { mountLine, runStackOp, stacksKey, useStacks, type StackOp } from "../../api/stacks";
import type { RunnerInfo } from "../../api/types";
import { isOutdated, useOutdatedOnly, useUpdateIndex } from "../../api/updates";
import { OutdatedFilter } from "../../components/updates/OutdatedFilter";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { MenuLink, RowMenu } from "../../components/RowMenu";
import { BulkBar, SelectAllCell, SelectCell, useBulk, useSelection } from "../../components/Selection";
import { Eye, FilePen, Play, Plus, RotateCw, Square, Layers } from "lucide-react";
import { Badge, Button, ButtonLink, ErrorBanner, PageHeader, SearchField, table, IconLink, TableMessage, Notice, When } from "../../components/ui";
import { ProtectedBadge, StackStatusBadge } from "./shared";
import { ResourceIcon } from "../../components/ResourceIcon";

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
    <div role="status" className="space-y-2 rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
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
  );
}

/** Stacks of a host: BoxShip's own, then external compose projects. */
/** Where a stack's compose file came from. */
const SOURCES: Record<string, string> = { editor: "Written here", template: "Template", git: "Git", adopted: "Adopted" };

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
  const canAct = !!runner?.enabled;

  return (
    <section className="space-y-4">
      <PageHeader
        title="Stacks"
        description={
          list.data
            ? `${allStacks.length} managed by BoxShip, ${running} running · ${allExternal.length} external`
            : "Compose projects deployed and managed by BoxShip."
        }
        actions={
          <ButtonLink to={`${base}/_new`} variant="primary">
            <Plus aria-hidden="true" />
            New stack
          </ButtonLink>
        }
      />

      <div className="flex flex-wrap items-center gap-3">
        <SearchField label="Search stacks" placeholder="Search name, folder…" value={search} onChange={setSearch} />
        <OutdatedFilter count={outdatedCount} />
      </div>

      {notice && (
        <Notice>
          {notice}
        </Notice>
      )}
      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {runner && !runner.enabled && <RunnerBanner runner={runner} />}
      {bulkError && <ErrorBanner onDismiss={() => setBulkError(null)}>{bulkError}</ErrorBanner>}
      {bulkNotice && (
        <Notice>
          {bulkNotice}
        </Notice>
      )}

      <BulkBar selection={selection} noun={NOUN} progress={bulk.progress}>
        <Button disabled={!canAct} onClick={() => act("Starting", "Started", "start")}>
          <Play aria-hidden="true" />
          Start
        </Button>
        <Button disabled={!canAct} onClick={() => act("Stopping", "Stopped", "stop")}>
          <Square aria-hidden="true" />
          Stop
        </Button>
        <Button disabled={!canAct} onClick={() => act("Restarting", "Restarted", "restart")}>
          <RotateCw aria-hidden="true" />
          Restart
        </Button>
      </BulkBar>

      <div className={table.wrap}>
        <table className={`${table.table} min-w-[44rem]`}>
          <caption className="sr-only">BoxShip stacks</caption>
          <thead className={table.head}>
            <tr>
              <SelectAllCell selection={selection} noun="stacks" disabled={bulk.busy} />
              <th className={table.th}>Name</th>
              <th className={table.th}>Status</th>
              <th className={table.th}>Source</th>
              <th className={table.th}>Services</th>
              <th className={table.th}>Last deploy</th>
              <th className={`${table.th} text-right`}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {stacks.map((s) => {
              const detail = `${base}/${encodeURIComponent(s.name)}`;
              return (
                <tr key={s.name} className={`${table.row} ${selection.has(s.name) ? "bg-accent-soft/50" : ""}`}>
                  <SelectCell selection={selection} id={s.name} name={s.name} />
                  <td className={table.td}>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <ResourceIcon kind="stack" size="sm" className="mr-1" />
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
                  <td className={table.td}>
                    <div className="flex flex-col items-start gap-0.5">
                      <StackStatusBadge status={s.status} />
                      {s.containerCount > 0 && (
                        <span className="text-xs text-muted tabular-nums">
                          {s.runningCount}/{s.containerCount} running
                        </span>
                      )}
                    </div>
                  </td>
                  <td className={table.td}>
                    <div className="max-w-56">
                      <p>{SOURCES[s.sourceKind] ?? s.sourceKind}</p>
                      {s.sourceRef && (
                        <p className="truncate text-xs text-muted" title={s.sourceRef}>
                          {s.sourceRef}
                        </p>
                      )}
                    </div>
                  </td>
                  <td className={`${table.td} tabular-nums`}>{s.serviceCount}</td>
                  <td className={`${table.td} text-muted`}>
                    <When iso={s.deployedAt} empty="Never" />
                  </td>
                  <td className={`${table.td} py-1.5`}>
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
      </div>

      <div className="space-y-3 pt-2">
        <div className="space-y-0.5">
          <h3 className="text-base font-semibold">External</h3>
          <p className="text-sm text-muted">Compose projects on this host that BoxShip does not manage.</p>
        </div>
        <div className={table.wrap}>
          <table className={`${table.table} min-w-[44rem]`}>
            <caption className="sr-only">External stacks</caption>
            <thead className={table.head}>
              <tr>
                <th className={table.th}>Project</th>
                <th className={table.th}>Status</th>
                <th className={table.th}>Containers</th>
                <th className={table.th}>Folder</th>
                <th className={`${table.th} text-right`}>Actions</th>
              </tr>
            </thead>
            <tbody>
              {external.map((x) => {
                const detail = `${base}/external/${encodeURIComponent(x.project)}`;
                return (
                  <tr key={x.project} className={table.row}>
                    <td className={table.td}>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <ResourceIcon kind="stack" size="sm" className="mr-1" />
                        <Link to={detail} className={table.name}>
                          {x.project}
                        </Link>
                        <UpdateBadge hostId={hostId} targets={updateIndex.byStack.get(x.project)} />
                        {x.protected && <ProtectedBadge />}
                      </div>
                    </td>
                    <td className={table.td}>
                      <StackStatusBadge status={x.status} />
                    </td>
                    <td className={`${table.td} tabular-nums`}>
                      {x.runningCount}/{x.containerCount} running
                    </td>
                    <td className={`${table.td} font-mono text-code break-all text-muted`}>{x.workingDir || "—"}</td>
                    <td className={`${table.td} py-1.5`}>
                      <div className="flex items-center justify-end gap-0.5">
                        <IconLink to={detail} label={`Details of ${x.project}`}>
                          <Eye aria-hidden="true" />
                        </IconLink>
                        {!x.protected && (
                          <RowMenu label={`More actions for ${x.project}`}>
                            <MenuLink to={`${detail}/adopt`}>Adopt</MenuLink>
                          </RowMenu>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
              {list.isSuccess && external.length === 0 && (
                <TableMessage cols={5} icon={<Layers />}>{allExternal.length === 0 ? "No external stacks." : "No external stacks match."}</TableMessage>
              )}
            </tbody>
          </table>
        </div>
      </div>
    </section>
  );
}
