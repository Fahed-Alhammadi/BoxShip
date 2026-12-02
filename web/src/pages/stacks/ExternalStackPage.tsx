import { useId, useState, type FormEvent, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router";
import { stackApi, stacksKey, externalKey, useExternalStack, type ExternalResult } from "../../api/stacks";
import { normalizeContainer } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { Play, Square, Trash2 } from "lucide-react";
import { Badge, Button, ButtonLink, Card, DetailHeader, ErrorBanner, Facts, inputClass, table } from "../../components/ui";
import { ProtectedBadge, StackStatusBadge } from "./shared";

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
    <ConfirmDialog title={`Remove ${project}?`} confirmLabel={busy ? "Removing…" : "Remove"} danger onCancel={onCancel} onConfirm={confirm}>
      <form onSubmit={confirm} className="space-y-3 text-fg">
        <p className="text-muted">
          Removes the project's containers and networks. The compose files on the host are not touched.
        </p>
        <label className="flex items-start gap-2">
          <input type="checkbox" className="mt-1" checked={volumes} onChange={(e) => setVolumes(e.target.checked)} />
          <span>
            Also remove the project's <strong>named volumes</strong>. Their data is deleted for good.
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

/** A compose project BoxShip does not manage: containers, start, stop, remove, adopt. */
export function ExternalStackPage() {
  const { hostId = "", project = "" } = useParams();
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
      navigate(base, { state: { notice: f ? `Removed ${project}, with problems: ${f}` : `Removed ${project}.` } });
    },
    onError: (e) => {
      setRemoving(false);
      setError(e.message);
    },
  });

  const d = q.data;
  const containers = (d?.containers ?? []).map(normalizeContainer);
  const locked = !!d?.protected;
  const busy = act.isPending || remove.isPending;

  return (
    <section className="space-y-5">
      <DetailHeader
        back={{ to: base, label: "Stacks" }}
        title={project}
        badges={
          <>
            <Badge tone="idle">External</Badge>
            {d && <StackStatusBadge status={d.status} />}
            {locked && <ProtectedBadge />}
          </>
        }
        subtitle={d?.workingDir ? <span className="font-mono text-code">{d.workingDir}</span> : undefined}
        actions={
          d && (
            <>
              <Button disabled={busy || locked} onClick={() => act.mutate("start")}>
                <Play aria-hidden="true" fill="currentColor" className="!size-3.5" />
                Start
              </Button>
              <Button disabled={busy || locked} onClick={() => act.mutate("stop")}>
                <Square aria-hidden="true" fill="currentColor" className="!size-3.5" />
                Stop
              </Button>
              <Button variant="danger" disabled={busy || locked} onClick={() => setRemoving(true)}>
                <Trash2 aria-hidden="true" />
                Remove
              </Button>
              {locked ? (
                <Button variant="primary" disabled>
                  Adopt
                </Button>
              ) : (
                <ButtonLink to={`${base}/external/${encodeURIComponent(project)}/adopt`} variant="primary">
                  Adopt
                </ButtonLink>
              )}
            </>
          )
        }
      />

      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {locked && (
        <p className="rounded-md border border-line bg-surface-2 px-3 py-2 text-sm text-muted">
          This is BoxShip's own compose project. It cannot be stopped, removed or adopted from here.
        </p>
      )}

      {d && (
        <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
          <Card title="Containers" flush className="min-w-0">
            <div className="overflow-x-auto border-t border-line">
              <table className={`${table.table} min-w-[36rem]`}>
                <caption className="sr-only">Containers</caption>
                <thead className={table.head}>
                  <tr>
                    <th className={table.th}>Container</th>
                    <th className={table.th}>Service</th>
                    <th className={table.th}>State</th>
                    <th className={table.th}>Image</th>
                  </tr>
                </thead>
                <tbody>
                  {containers.map((c) => (
                    <tr key={c.id} className={table.row}>
                      <td className={table.td}>
                        <Link
                          to={`/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(c.id)}`}
                          className="font-mono text-code text-accent hover:underline"
                        >
                          {c.name}
                        </Link>
                      </td>
                      <td className={table.td}>{c.labels["com.docker.compose.service"] ?? "—"}</td>
                      <td className={table.td}>
                        <Badge tone={c.state === "running" ? "ok" : "idle"}>{c.state}</Badge>
                      </td>
                      <td className={`${table.td} font-mono text-code break-all`}>{c.image}</td>
                    </tr>
                  ))}
                  {containers.length === 0 && (
                    <tr>
                      <td colSpan={4} className="px-3 py-8 text-center text-muted">
                        No containers.
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </Card>

          <Card title="Project">
            <Facts
              rows={[
                ["Folder", <span className="font-mono text-code break-all">{d.workingDir || "unknown"}</span>],
                [
                  "Compose files",
                  <span className="font-mono text-code break-all">{(d.configFiles ?? []).join(", ") || "unknown"}</span>,
                ],
                ...(d.envFile
                  ? ([["Environment file", <span className="font-mono text-code break-all">{d.envFile}</span>]] as [string, ReactNode][])
                  : []),
                ["Services", (d.services ?? []).join(", ")],
              ]}
            />
          </Card>
        </div>
      )}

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
