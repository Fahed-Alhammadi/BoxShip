import { useId, useState, type FormEvent } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router";
import { stackApi, stacksKey, externalKey, useExternalStack, type ExternalResult } from "../../api/stacks";
import { normalizeContainer } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { Badge, Button, ErrorBanner, inputClass } from "../../components/ui";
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
    <section className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <Link to={base} className="text-sm text-muted hover:text-fg">
          Stacks
        </Link>
        <span aria-hidden="true" className="text-muted">
          /
        </span>
        <h2 className="text-base font-semibold">{project}</h2>
        <Badge tone="idle">External</Badge>
        {d && <StackStatusBadge status={d.status} />}
        {locked && <ProtectedBadge />}
      </div>

      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {locked && (
        <p className="rounded-md border border-line bg-bg px-3 py-2 text-sm text-muted">
          This is BoxShip's own compose project. It cannot be stopped, removed or adopted from here.
        </p>
      )}

      {d && (
        <>
          <div className="flex flex-wrap gap-2">
            <Button disabled={busy || locked} onClick={() => act.mutate("start")}>
              Start
            </Button>
            <Button disabled={busy || locked} onClick={() => act.mutate("stop")}>
              Stop
            </Button>
            <Button variant="danger" disabled={busy || locked} onClick={() => setRemoving(true)}>
              Remove
            </Button>
            {locked ? (
              <Button variant="primary" disabled>
                Adopt
              </Button>
            ) : (
              <Link
                to={`${base}/external/${encodeURIComponent(project)}/adopt`}
                className="inline-flex items-center rounded-md border border-transparent bg-accent px-2.5 py-1 text-xs font-medium text-accent-fg hover:opacity-90"
              >
                Adopt
              </Link>
            )}
          </div>

          <dl className="grid gap-x-4 gap-y-1 rounded-lg border border-line bg-surface p-4 text-sm sm:grid-cols-[10rem_1fr]">
            <dt className="text-muted">Folder</dt>
            <dd className="font-mono text-xs break-all">{d.workingDir || "unknown"}</dd>
            <dt className="text-muted">Compose files</dt>
            <dd className="font-mono text-xs break-all">{(d.configFiles ?? []).join(", ") || "unknown"}</dd>
            {d.envFile && (
              <>
                <dt className="text-muted">Environment file</dt>
                <dd className="font-mono text-xs break-all">{d.envFile}</dd>
              </>
            )}
            <dt className="text-muted">Services</dt>
            <dd>{(d.services ?? []).join(", ") || "-"}</dd>
          </dl>

          <div className="overflow-x-auto rounded-lg border border-line bg-surface">
            <table className="w-full min-w-[36rem] text-left text-sm">
              <caption className="sr-only">Containers</caption>
              <thead className="border-b border-line text-xs text-muted uppercase">
                <tr>
                  <th className="px-3 py-2 font-medium">Container</th>
                  <th className="px-3 py-2 font-medium">Service</th>
                  <th className="px-3 py-2 font-medium">State</th>
                  <th className="px-3 py-2 font-medium">Image</th>
                </tr>
              </thead>
              <tbody>
                {containers.map((c) => (
                  <tr key={c.id} className="border-b border-line last:border-0 hover:bg-bg">
                    <td className="px-3 py-2">
                      <Link
                        to={`/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(c.id)}`}
                        className="font-mono text-xs hover:text-accent hover:underline"
                      >
                        {c.name}
                      </Link>
                    </td>
                    <td className="px-3 py-2">{c.labels["com.docker.compose.service"] ?? "-"}</td>
                    <td className="px-3 py-2">
                      <Badge tone={c.state === "running" ? "ok" : "idle"}>{c.state}</Badge>
                    </td>
                    <td className="px-3 py-2 font-mono text-xs break-all">{c.image}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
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
