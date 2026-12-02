import { useState, type ReactNode } from "react";
import { Link, useLocation, useParams } from "react-router";
import { mountLine, useStacks } from "../../api/stacks";
import type { RunnerInfo } from "../../api/types";
import { isOutdated, useOutdatedOnly, useUpdateIndex } from "../../api/updates";
import { OutdatedFilter } from "../../components/updates/OutdatedFilter";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { MenuLink, RowMenu } from "../../components/RowMenu";
import { Eye, FilePen, Plus } from "lucide-react";
import { Badge, Button, ButtonLink, ErrorBanner, PageHeader, SearchField, table, IconLink } from "../../components/ui";
import { formatDate } from "../../format";
import { ProtectedBadge, StackStatusBadge } from "./shared";

const DEFAULT_DIR = "/opt/boxship/stacks";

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

function EmptyRow({ cols, children }: { cols: number; children: ReactNode }) {
  return (
    <tr>
      <td colSpan={cols} className="px-3 py-10 text-center text-muted">
        {children}
      </td>
    </tr>
  );
}

/** Stacks of a host: BoxShip's own, then external compose projects. */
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
        <p role="status" className="rounded-md border border-ok/30 bg-ok-bg px-3 py-2 text-sm text-ok">
          {notice}
        </p>
      )}
      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {runner && !runner.enabled && <RunnerBanner runner={runner} />}

      <div className={table.wrap}>
        <table className={`${table.table} min-w-[44rem]`}>
          <caption className="sr-only">BoxShip stacks</caption>
          <thead className={table.head}>
            <tr>
              <th className={table.th}>Name</th>
              <th className={table.th}>Status</th>
              <th className={table.th}>Services</th>
              <th className={table.th}>Last deploy</th>
              <th className={`${table.th} text-right`}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {stacks.map((s) => {
              const detail = `${base}/${encodeURIComponent(s.name)}`;
              return (
                <tr key={s.name} className={table.row}>
                  <td className={table.td}>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Link to={detail} className="font-medium text-accent hover:underline">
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
                  <td className={`${table.td} tabular-nums`}>{s.serviceCount}</td>
                  <td className={`${table.td} text-muted`}>{s.deployedAt ? formatDate(s.deployedAt) : "Never"}</td>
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
              <EmptyRow cols={5}>
                {allStacks.length === 0
                  ? "No stacks yet. Create one, or adopt an external stack below."
                  : "No stacks match. Clear the search or the filter."}
              </EmptyRow>
            )}
            {list.isPending && <EmptyRow cols={5}>Loading…</EmptyRow>}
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
                        <Link to={detail} className="font-medium text-accent hover:underline">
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
                <EmptyRow cols={5}>{allExternal.length === 0 ? "No external stacks." : "No external stacks match."}</EmptyRow>
              )}
            </tbody>
          </table>
        </div>
      </div>
    </section>
  );
}
