import { sentenceCase } from "../../format";
import { useId, useState, type FormEvent } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router";
import { stackApi, stacksKey, externalKey, useExternalStack, type ExternalResult } from "../../api/stacks";
import { normalizeContainer } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { useMounted } from "../../components/useMounted";
import { toast } from "../../toast";
import { Play, Square } from "lucide-react";
import {
  Badge,
  Button,
  ButtonLink,
  Card,
  DetailHeader,
  ErrorBanner,
  Facts,
  LineSkeleton,
  Pending,
  Pill,
  TableMessage,
  inputClass,
  table,
} from "../../components/ui";
import { DetailState, isGone } from "../../components/DetailState";
import { NotFound } from "../../components/LoadFailed";
import { MenuButton, MenuDivider, RowMenu } from "../../components/RowMenu";
import { TableFrame } from "../../components/TableFrame";
import { useHost } from "../../api/hosts";
import { STACK_RUNNING, useActionsBlocked, useRunningStacks } from "../../api/live";
import { stateTone } from "../containers/containerState";
import { ContainerLink } from "../../components/ContainerLink";
import { StackExplorer } from "./StackExplorer";
import { opButtons, ProtectedBadge, StackStatusBadge } from "./shared";

function failures(r: ExternalResult): string | null {
  const f = r.failed ?? [];
  if (f.length === 0) return null;
  return f.map((x) => `${x.kind} ${x.name}: ${x.error}`).join("; ");
}

function RemoveExternalDialog({
  project,
  busy,
  onCancel,
  onConfirm,
}: {
  project: string;
  busy: boolean;
  onCancel: () => void;
  onConfirm: (volumes: boolean) => void;
}) {
  const [typed, setTyped] = useState("");
  const [volumes, setVolumes] = useState(false);
  const [mismatch, setMismatch] = useState(false);
  const inputId = useId();
  function confirm(e?: FormEvent) {
    e?.preventDefault();
    if (busy) return;
    if (typed !== project) {
      setMismatch(true);
      return;
    }
    onConfirm(volumes);
  }
  return (
    <ConfirmDialog title={`Remove ${project}?`} confirmLabel={busy ? "Removing…" : "Remove"} busy={busy} danger onCancel={onCancel} onConfirm={confirm}>
      <form onSubmit={confirm} className="space-y-3 text-fg">
        <p className="text-muted">
          Removes the stack's containers and networks. The compose files on the host are not touched.
        </p>
        <label className="flex items-start gap-2.5">
          <input type="checkbox" className="mt-0.5" checked={volumes} onChange={(e) => setVolumes(e.target.checked)} />
          <span>
            Also remove the stack's <strong>named volumes</strong>. Their data is deleted for good.
          </span>
        </label>
        <label htmlFor={inputId} className="flex flex-col gap-1">
          <span className="text-muted">
            Type <span className="font-mono text-fg">{project}</span> to confirm
          </span>
          <input
            id={inputId}
            className={inputClass}
            value={typed}
            aria-invalid={mismatch && typed !== project}
            onChange={(e) => setTyped(e.target.value)}
          />
        </label>
        {mismatch && typed !== project && <p className="text-xs text-bad">The name does not match.</p>}
      </form>
    </ConfirmDialog>
  );
}

/** A compose stack BoxShip does not manage: containers, start, stop, remove, adopt. */
export function ExternalStackPage() {
  const { hostId = "", project = "" } = useParams();
  return <ExternalStack key={`${hostId}/${project}`} />;
}

function ExternalStack() {
  const { hostId = "", project = "" } = useParams();
  const mounted = useMounted();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const q = useExternalStack(hostId, project);
  const base = `/hosts/${encodeURIComponent(hostId)}/stacks`;
  const [error, setError] = useState<string | null>(null);
  const [removing, setRemoving] = useState(false);

  const act = useMutation({
    mutationFn: (a: "start" | "stop") => stackApi.externalAction(hostId, project, a),
    onMutate: () => setError(null),
    onSuccess: (r) => setError(failures(r)),
    onError: (e) => setError(e.message),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: externalKey(hostId, project) });
      void qc.invalidateQueries({ queryKey: stacksKey(hostId) });
    },
  });
  const remove = useMutation({
    mutationFn: (volumes: boolean) => stackApi.removeExternal(hostId, project, volumes),
    onMutate: () => setError(null),
    onSuccess: (r) => {
      void qc.invalidateQueries({ queryKey: stacksKey(hostId) });
      const f = failures(r);
      const notice = f ? `Removed ${project}, with problems: ${f}` : `Removed ${project}.`;
      // Whoever went on to another page stays there.
      if (mounted.current) navigate(base, { state: { notice } });
      else toast(notice, { tone: f ? "bad" : "ok", link: { to: base, label: "Stacks" } });
    },
    onError: (e) => {
      if (!mounted.current) toast(`Could not remove ${project}: ${e.message}`, { tone: "bad" });
      setRemoving(false);
      setError(e.message);
    },
  });

  const d = q.data;
  const containers = (d?.containers ?? []).map(normalizeContainer);
  const locked = !!d?.protected;
  const running = useRunningStacks(hostId).has(project);
  const away = useActionsBlocked(useHost(hostId).host);
  const busy = act.isPending || remove.isPending;
  const blocked = away || (running && !busy ? STACK_RUNNING : "");
  const off = busy || locked || blocked !== "";
  const why = blocked || undefined;
  const gone = isGone(q);
  const { inline, more } = opButtons(d?.status);

  if (q.error && !d) return <NotFound q={q} kind="stack" back={{ to: base, label: "Stacks" }} all="All stacks" />;

  return (
    <section className="space-y-4">
      <DetailHeader
        sticky
        back={{ to: base, label: "Stacks" }}
        title={project}
        badges={
          <>
            {d &&
              (gone ? (
                <Badge tone="idle">Removed</Badge>
              ) : act.isPending ? (
                <Pending>{act.variables === "start" ? "Starting…" : "Stopping…"}</Pending>
              ) : running && !busy ? (
                <Pending>Operation running</Pending>
              ) : (
                <StackStatusBadge status={d.status} />
              ))}
            <Pill>External</Pill>
            {locked && <ProtectedBadge />}
          </>
        }
        subtitle={d ? d.workingDir && <span className="font-mono text-code">{d.workingDir}</span> : <LineSkeleton />}
        actions={
          d &&
          !gone && (
            <>
              {inline.includes("start") && (
                <Button disabled={off} title={why ?? "Start"} onClick={() => act.mutate("start")}>
                  <Play aria-hidden="true" fill="currentColor" className="!size-3.5" />
                  <span className="max-sm:sr-only">Start</span>
                </Button>
              )}
              {inline.includes("stop") && (
                <Button disabled={off} title={why ?? "Stop"} onClick={() => act.mutate("stop")}>
                  <Square aria-hidden="true" fill="currentColor" className="!size-3.5" />
                  <span className="max-sm:sr-only">Stop</span>
                </Button>
              )}
              {locked || blocked ? (
                <Button variant="primary" disabled title={why}>
                  Adopt
                </Button>
              ) : (
                <ButtonLink to={`${base}/external/${encodeURIComponent(project)}/adopt`} variant="primary">
                  Adopt
                </ButtonLink>
              )}
              <RowMenu label="More actions" name={project}>
                {more.includes("start") && (
                  <MenuButton disabled={off} onClick={() => act.mutate("start")}>
                    Start
                  </MenuButton>
                )}
                {more.includes("stop") && (
                  <MenuButton disabled={off} onClick={() => act.mutate("stop")}>
                    Stop
                  </MenuButton>
                )}
                {(more.includes("start") || more.includes("stop")) && <MenuDivider />}
                <MenuButton danger disabled={off} onClick={() => setRemoving(true)}>
                  Remove
                </MenuButton>
              </RowMenu>
            </>
          )
        }
      />

      <DetailState q={q} noun="stack" list={base} all="All stacks" />
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {locked && <p className="text-sm text-muted">This is BoxShip's own stack. It cannot be stopped, removed or adopted from here.</p>}

      <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)] min-[90rem]:grid-cols-[13.5rem_minmax(0,1fr)_19rem]">
        <StackExplorer hostId={hostId} current={project} />
        <Card title="Containers" flush className="min-w-0">
          <TableFrame stackBelow={640}>
            <table className={table.table}>
              <caption className="sr-only">Containers</caption>
              <thead className={table.head}>
                <tr>
                  <th className={table.th}>Container</th>
                  <th className={table.th}>State</th>
                  <th className={table.th}>Service</th>
                  <th className={table.th}>Image</th>
                </tr>
              </thead>
              <tbody>
                {containers.map((c) => (
                  <tr key={c.id} className={table.row}>
                    <td className={`${table.td} whitespace-nowrap in-data-stacked:whitespace-normal`} data-line="1" data-grow="">
                      <ContainerLink hostId={hostId} id={c.id} name={c.name} className={table.name}>
                        {c.name}
                      </ContainerLink>
                    </td>
                    <td className={table.td} data-line="2">
                      <Badge tone={stateTone(c.state)}>{sentenceCase(c.state)}</Badge>
                    </td>
                    <td className={`${table.td} whitespace-nowrap`}>{c.labels["com.docker.compose.service"] ?? "—"}</td>
                    <td className={`${table.td} w-full max-w-28 font-mono text-xs text-muted in-data-stacked:max-w-none`} data-line="2" data-grow="">
                      <div className="truncate" title={c.image}>
                        {c.image}
                      </div>
                    </td>
                  </tr>
                ))}
                {d && containers.length === 0 && <TableMessage cols={4}>No containers.</TableMessage>}
                {!d && <TableMessage cols={4} loading />}
              </tbody>
            </table>
          </TableFrame>
        </Card>

        <Card title="Details">
          {d ? (
            <Facts
              known
              rows={[
                ["Services", (d.services ?? []).join(", ")],
                ["Folder", <span className="font-mono text-code [overflow-wrap:anywhere]">{d.workingDir || "unknown"}</span>],
                ["Compose files", <span className="font-mono text-code [overflow-wrap:anywhere]">{(d.configFiles ?? []).join(", ") || "unknown"}</span>],
                ["Environment file", d.envFile && <span className="font-mono text-code [overflow-wrap:anywhere]">{d.envFile}</span>],
              ]}
            />
          ) : (
            <div className="space-y-3">
              <LineSkeleton />
              <LineSkeleton />
              <LineSkeleton />
            </div>
          )}
        </Card>
      </div>

      {removing && (
        <RemoveExternalDialog
          project={project}
          busy={remove.isPending}
          onCancel={() => setRemoving(false)}
          onConfirm={(volumes) => remove.mutate(volumes)}
        />
      )}
    </section>
  );
}
