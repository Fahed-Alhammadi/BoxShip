import { useState } from "react";
import { Link, useLocation, useParams } from "react-router";
import { mountLine, useStacks } from "../../api/stacks";
import type { RunnerInfo } from "../../api/types";
import { isOutdated, useOutdatedOnly, useUpdateIndex } from "../../api/updates";
import { OutdatedFilter } from "../../components/updates/OutdatedFilter";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { Badge, Button, ErrorBanner } from "../../components/ui";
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
    <div role="status" className="space-y-2 rounded-md border border-warn bg-warn-bg px-3 py-2 text-sm text-warn">
      <p className="font-medium">Stacks are not set up on this host</p>
      <p>{reason}</p>
      {needsMount && (
        <div className="space-y-1">
          <p>Add this line under volumes: in BoxShip's docker-compose.yaml on that host, then run docker compose up -d:</p>
          <div className="flex flex-wrap items-center gap-2">
            <code className="rounded bg-surface px-2 py-1 font-mono text-xs break-all text-fg">{line}</code>
            <Button onClick={copy}>{copied ? "Copied" : "Copy"}</Button>
          </div>
        </div>
      )}
    </div>
  );
}

/** Stacks of a host: BoxShip's own, then external compose projects (Milestone 4). */
export function StacksPage() {
  const { hostId = "" } = useParams();
  const location = useLocation();
  const notice = (location.state as { notice?: string } | null)?.notice;
  const list = useStacks(hostId);
  const base = `/hosts/${encodeURIComponent(hostId)}/stacks`;
  const runner = list.data?.runner;
  const updateIndex = useUpdateIndex(hostId);
  const [outdatedOnly] = useOutdatedOnly();
  const outdated = (name: string) => (updateIndex.byStack.get(name) ?? []).some(isOutdated);
  const allStacks = list.data?.stacks ?? [];
  const allExternal = list.data?.external ?? [];
  const outdatedCount = allStacks.filter((s) => outdated(s.name)).length + allExternal.filter((x) => outdated(x.project)).length;
  const stacks = outdatedOnly ? allStacks.filter((s) => outdated(s.name)) : allStacks;
  const external = outdatedOnly ? allExternal.filter((x) => outdated(x.project)) : allExternal;

  return (
    <section className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-base font-semibold">Stacks</h2>
        <Link
          to={`${base}/_new`}
          className="inline-flex items-center rounded-md border border-transparent bg-accent px-2.5 py-1 text-xs font-medium text-accent-fg hover:opacity-90"
        >
          New stack
        </Link>
        <span className="ml-auto">
          <OutdatedFilter count={outdatedCount} />
        </span>
      </div>

      {notice && (
        <p role="status" className="rounded-md bg-ok-bg px-3 py-2 text-sm text-ok">
          {notice}
        </p>
      )}
      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {runner && !runner.enabled && <RunnerBanner runner={runner} />}

      <div className="overflow-x-auto rounded-lg border border-line bg-surface">
        <table className="w-full min-w-[40rem] text-left text-sm">
          <caption className="sr-only">BoxShip stacks</caption>
          <thead className="border-b border-line text-xs text-muted uppercase">
            <tr>
              <th className="px-3 py-2 font-medium">Name</th>
              <th className="px-3 py-2 font-medium">Status</th>
              <th className="px-3 py-2 font-medium">Services</th>
              <th className="px-3 py-2 font-medium">Last deploy</th>
            </tr>
          </thead>
          <tbody>
            {stacks.map((s) => (
              <tr key={s.name} className="border-b border-line last:border-0 hover:bg-bg">
                <td className="px-3 py-2">
                  <Link to={`${base}/${encodeURIComponent(s.name)}`} className="font-medium hover:text-accent hover:underline">
                    {s.name}
                  </Link>
                  <UpdateBadge hostId={hostId} targets={updateIndex.byStack.get(s.name)} />
                  {s.changed && (
                    <span className="ml-2">
                      <Badge tone="warn">Changes not deployed</Badge>
                    </span>
                  )}
                  {s.lastError && (
                    <span className="ml-2" title={s.lastError}>
                      <Badge tone="bad">Last deploy failed</Badge>
                    </span>
                  )}
                </td>
                <td className="px-3 py-2">
                  <StackStatusBadge status={s.status} />
                  {s.containerCount > 0 && (
                    <span className="ml-2 text-xs text-muted">
                      {s.runningCount}/{s.containerCount} running
                    </span>
                  )}
                </td>
                <td className="px-3 py-2">{s.serviceCount}</td>
                <td className="px-3 py-2 text-muted">{s.deployedAt ? formatDate(s.deployedAt) : "Never"}</td>
              </tr>
            ))}
            {list.isSuccess && stacks.length === 0 && (
              <tr>
                <td colSpan={4} className="px-3 py-6 text-center text-muted">
                  No stacks yet. Create one, or adopt an external stack below.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      <div className="space-y-2">
        <h3 className="text-sm font-semibold">External</h3>
        <p className="text-xs text-muted">Compose projects on this host that BoxShip does not manage.</p>
        <div className="overflow-x-auto rounded-lg border border-line bg-surface">
          <table className="w-full min-w-[40rem] text-left text-sm">
            <caption className="sr-only">External stacks</caption>
            <thead className="border-b border-line text-xs text-muted uppercase">
              <tr>
                <th className="px-3 py-2 font-medium">Project</th>
                <th className="px-3 py-2 font-medium">Status</th>
                <th className="px-3 py-2 font-medium">Containers</th>
                <th className="px-3 py-2 font-medium">Folder</th>
              </tr>
            </thead>
            <tbody>
              {external.map((x) => (
                <tr key={x.project} className="border-b border-line last:border-0 hover:bg-bg">
                  <td className="px-3 py-2">
                    <Link
                      to={`${base}/external/${encodeURIComponent(x.project)}`}
                      className="font-medium hover:text-accent hover:underline"
                    >
                      {x.project}
                    </Link>
                    <UpdateBadge hostId={hostId} targets={updateIndex.byStack.get(x.project)} />
                    {x.protected && (
                      <span className="ml-2">
                        <ProtectedBadge />
                      </span>
                    )}
                  </td>
                  <td className="px-3 py-2">
                    <StackStatusBadge status={x.status} />
                  </td>
                  <td className="px-3 py-2">
                    {x.runningCount}/{x.containerCount} running
                  </td>
                  <td className="px-3 py-2 font-mono text-xs break-all text-muted">{x.workingDir || "-"}</td>
                </tr>
              ))}
              {list.isSuccess && external.length === 0 && (
                <tr>
                  <td colSpan={4} className="px-3 py-6 text-center text-muted">
                    No external stacks.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </div>
    </section>
  );
}
