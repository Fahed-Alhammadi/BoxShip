import { useState, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router";
import { useServerSettings } from "../../api/settings";
import {
  checkAllUpdates,
  checkSystemUpdate,
  RateLimitedError,
  updatesKey,
  isFinalJob,
  shortDigest,
  systemUpdateKey,
  updateAgent,
  updateAllAgents,
  updateServer,
  useSystemUpdate,
  useUpdateJob,
} from "../../api/updates";
import type {
  AgentUpdate,
  SystemUpdate,
  UpdateJob,
  UpdateJobStarted,
} from "../../api/types";
import { useAuth } from "../../auth/context";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { Badge, Button, ErrorBanner } from "../../components/ui";
import {
  RestartOverlay,
  SELF_UPDATE_JOB_KEY,
} from "../../components/updates/RestartOverlay";
import {
  actionError,
  jobLook,
  jobTitle,
} from "../../components/updates/shared";
import { UpdateJobDialog } from "../../components/updates/UpdateJobDialog";
import { formatDate } from "../../format";

/** Used when the server settings cannot be read: the default health wait (120 s) + 120 s. */
const DEFAULT_RESTART_TIMEOUT = 240;

const MANUAL_COMMAND = "docker compose pull && docker compose up -d";

function Card({
  title,
  children,
  action,
}: {
  title: string;
  children: ReactNode;
  action?: ReactNode;
}) {
  return (
    <section className="space-y-3 rounded-xl border border-line bg-surface p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-sm font-semibold">{title}</h2>
        {action}
      </div>
      {children}
    </section>
  );
}

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-all">{v || "—"}</dd>
        </div>
      ))}
    </dl>
  );
}

/** Reads (once) and forgets the job of an update that restarted the page. */
function takeRestartedJob(): string | null {
  try {
    const id = sessionStorage.getItem(SELF_UPDATE_JOB_KEY);
    if (id) sessionStorage.removeItem(SELF_UPDATE_JOB_KEY);
    return id && /^[0-9a-f]{16}$/.test(id) ? id : null;
  } catch {
    return null;
  }
}

/** After the restart: "Updated to X.Y.Z" or "The update was rolled back: …". */
function RestartResult({
  jobId,
  version,
  onDismiss,
}: {
  jobId: string;
  version: string;
  onDismiss: () => void;
}) {
  const { data: job, error } = useUpdateJob(jobId, true);
  if (error && !job) return null;
  if (!job || !isFinalJob(job.status))
    return (
      <p
        role="status"
        className="rounded-md border border-line bg-bg px-3 py-2 text-sm text-muted"
      >
        Finishing the update…
      </p>
    );
  if (job.status === "done")
    return (
      <p
        role="status"
        className="flex items-start justify-between gap-3 rounded-md bg-ok-bg px-3 py-2 text-sm text-ok"
      >
        <span>Updated to BoxShip {version}.</span>
        <button
          type="button"
          onClick={onDismiss}
          aria-label="Dismiss"
          className="cursor-pointer font-bold"
        >
          ×
        </button>
      </p>
    );
  return (
    <div
      role="alert"
      className="space-y-1 rounded-md border border-warn bg-warn-bg px-3 py-2 text-sm text-warn"
    >
      <p className="font-medium">
        {job.status === "rolled-back"
          ? "The update was rolled back"
          : "The update failed"}
        {job.error ? `: ${job.error}` : "."}
      </p>
      <p>
        BoxShip {version} is running. Your data was backed up before the
        update.
      </p>
    </div>
  );
}

function JobLine({
  job,
  onOpen,
}: {
  job: UpdateJob;
  onOpen: (id: string) => void;
}) {
  const l = jobLook(job.status);
  return (
    <p className="flex flex-wrap items-center gap-2 text-xs text-muted">
      Last update {formatDate(job.startedAt)}
      <Badge tone={l.tone}>{l.label}</Badge>
      <button
        type="button"
        className="cursor-pointer text-accent hover:underline"
        onClick={() => onOpen(job.id)}
      >
        Details<span className="sr-only"> of {jobTitle(job)}</span>
      </button>
    </p>
  );
}

function AgentsTable({
  agents,
  canAct,
  onUpdate,
  onOpen,
}: {
  agents: AgentUpdate[];
  canAct: boolean;
  onUpdate: (a: AgentUpdate) => void;
  onOpen: (id: string) => void;
}) {
  if (agents.length === 0)
    return <p className="text-sm text-muted">No agent hosts.</p>;
  return (
    <div className="-mx-4 overflow-x-auto px-4">
      <table className="w-full min-w-[32rem] text-left text-sm">
        <caption className="sr-only">
          Agent hosts and their BoxShip version
        </caption>
        <thead className="text-xs text-muted uppercase">
          <tr>
            <th scope="col" className="py-1 pr-3 font-medium">
              Host
            </th>
            <th scope="col" className="py-1 pr-3 font-medium">
              Version
            </th>
            <th scope="col" className="py-1 pr-3 font-medium">
              Status
            </th>
            <th scope="col" className="py-1 font-medium">
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {agents.map((a) => {
            const job = a.lastJob;
            const running = job && !isFinalJob(job.status);
            const upToDate = !a.canUpdate && !a.reason;
            return (
              <tr key={a.hostId} className="border-t border-line align-top">
                <td className="py-2 pr-3">
                  <Link
                    to={`/hosts/${encodeURIComponent(a.hostId)}`}
                    className="font-medium hover:text-accent hover:underline"
                  >
                    {a.name}
                  </Link>
                </td>
                <td className="py-2 pr-3 tabular-nums">{a.version || "—"}</td>
                <td className="py-2 pr-3">
                  <div className="flex flex-wrap items-center gap-1">
                    <Badge tone={a.status === "online" ? "ok" : "idle"}>
                      {a.status}
                    </Badge>
                    {upToDate && <Badge tone="ok">Up to date</Badge>}
                    {job && (
                      <button
                        type="button"
                        className="cursor-pointer"
                        onClick={() => onOpen(job.id)}
                        aria-label={`Last update of ${a.name}: ${jobLook(job.status).label}`}
                      >
                        <Badge tone={jobLook(job.status).tone}>
                          {running ? "Updating…" : jobLook(job.status).label}
                        </Badge>
                      </button>
                    )}
                  </div>
                  {a.reason && (
                    <p className="mt-1 text-xs text-muted">{a.reason}</p>
                  )}
                </td>
                <td className="py-2 text-right">
                  {a.canUpdate && (
                    <Button
                      disabled={!canAct || !!running}
                      aria-label={`Update agent on ${a.name}`}
                      onClick={() => onUpdate(a)}
                    >
                      Update agent
                    </Button>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

type Pending =
  | { kind: "server" }
  | { kind: "agent"; agent: AgentUpdate }
  | { kind: "agents" };

function UpdatesBody({ sys }: { sys: SystemUpdate }) {
  const queryClient = useQueryClient();
  const settings = useServerSettings();
  const [pending, setPending] = useState<Pending | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [restartJob, setRestartJob] = useState<string | null>(null);
  const [restarted, setRestarted] = useState<string | null>(takeRestartedJob);
  const [checked, setChecked] = useState(false);

  const health = settings.data?.values?.selfUpdateHealthSeconds;
  const timeout =
    typeof health === "number" && health > 0
      ? health + 120
      : DEFAULT_RESTART_TIMEOUT;
  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: systemUpdateKey });

  const check = useMutation({
    mutationFn: checkSystemUpdate,
    onSuccess: () => {
      setChecked(true);
      void refresh();
    },
  });

  const act = useMutation({
    mutationFn: (p: Pending): Promise<UpdateJobStarted> => {
      if (p.kind === "server") return updateServer(sys.available?.digest ?? "");
      if (p.kind === "agent") return updateAgent(p.agent.hostId);
      return updateAllAgents();
    },
    onSuccess: (res, p) => {
      if (p.kind === "server") setRestartJob(res.jobId);
      else setJobId(res.jobId);
      void refresh();
    },
  });

  function run(p: Pending) {
    setPending(null);
    act.mutate(p);
  }

  const avail = sys.available;
  const serverJobRunning = !!sys.lastJob && !isFinalJob(sys.lastJob.status);
  const canAct = !act.isPending && !serverJobRunning;
  const updatable = sys.agents.filter((a) => a.canUpdate);
  // Agents follow the server: offered only once the server runs the target version.
  const showAllAgents = !avail && updatable.length > 0;

  return (
    <>
      {restarted && (
        <RestartResult
          jobId={restarted}
          version={sys.current.version}
          onDismiss={() => setRestarted(null)}
        />
      )}
      {act.error && (
        <ErrorBanner onDismiss={() => act.reset()}>
          {actionError(act.error)}
        </ErrorBanner>
      )}
      {check.error && (
        <ErrorBanner onDismiss={() => check.reset()}>
          {actionError(check.error)}
        </ErrorBanner>
      )}

      <Card
        title="This server"
        action={
          sys.supported && (
            <Button onClick={() => check.mutate()} disabled={check.isPending}>
              {check.isPending ? "Checking…" : "Check now"}
            </Button>
          )
        }
      >
        <Facts
          rows={[
            [
              "Version",
              <span className="font-medium">
                {sys.current.version || "unknown"}
              </span>,
            ],
            [
              "Image",
              sys.current.imageRef && (
                <span className="font-mono text-xs">
                  {sys.current.imageRef}
                </span>
              ),
            ],
            [
              "Image ID",
              sys.current.imageId && (
                <span className="font-mono text-xs">
                  {shortDigest(sys.current.imageId)}
                </span>
              ),
            ],
            [
              "Digest",
              sys.current.digest && (
                <span className="font-mono text-xs">
                  {shortDigest(sys.current.digest)}
                </span>
              ),
            ],
          ]}
        />

        {!sys.supported ? (
          <div className="space-y-2 rounded-md border border-line bg-bg px-3 py-2 text-sm">
            <p>
              <span className="font-medium">
                Updating from here is not available.
              </span>{" "}
              {sys.reason && <span className="text-muted">{sys.reason}</span>}
            </p>
            <p className="text-muted">
              Update by hand in the folder of docker-compose.yaml:
            </p>
            <pre className="overflow-x-auto rounded-md border border-line bg-surface p-2 font-mono text-xs">
              {MANUAL_COMMAND}
            </pre>
          </div>
        ) : avail ? (
          <div className="space-y-2 rounded-md border border-accent/40 bg-accent/10 px-3 py-2 text-sm">
            <p className="font-medium">
              BoxShip{" "}
              {avail.version !== "unknown"
                ? avail.version
                : shortDigest(avail.digest)}{" "}
              is available.
            </p>
            <p className="text-muted">
              {avail.downloaded
                ? "Downloaded and ready to install."
                : "Not downloaded yet: it is downloaded when you update."}
              {avail.changelogUrl && (
                <>
                  {" "}
                  <a
                    href={avail.changelogUrl}
                    target="_blank"
                    rel="noreferrer"
                    className="text-accent hover:underline"
                  >
                    What's new<span aria-hidden="true"> ↗</span>
                    <span className="sr-only"> (opens in a new tab)</span>
                  </a>
                </>
              )}
            </p>
            <Button
              variant="primary"
              disabled={!canAct}
              onClick={() => setPending({ kind: "server" })}
            >
              Update server
            </Button>
          </div>
        ) : (
          <p className="flex items-center gap-2 text-sm">
            <Badge tone="ok">Up to date</Badge>
            {checked && <span className="text-muted">Checked just now.</span>}
          </p>
        )}
        {sys.lastJob && <JobLine job={sys.lastJob} onOpen={setJobId} />}
      </Card>

      <Card
        title="Agents"
        action={
          showAllAgents && (
            <Button
              variant="primary"
              disabled={!canAct}
              onClick={() => setPending({ kind: "agents" })}
            >
              Update all agents
            </Button>
          )
        }
      >
        {avail && updatable.length > 0 && (
          <p className="text-xs text-muted">
            Update the server first; the agents then follow its version.
          </p>
        )}
        <AgentsTable
          agents={sys.agents}
          canAct={canAct}
          onUpdate={(a) => setPending({ kind: "agent", agent: a })}
          onOpen={setJobId}
        />
      </Card>

      {pending?.kind === "server" && avail && (
        <ConfirmDialog
          title={`Update BoxShip to ${avail.version !== "unknown" ? avail.version : shortDigest(avail.digest)}?`}
          confirmLabel="Update server"
          onCancel={() => setPending(null)}
          onConfirm={() => run(pending)}
        >
          <p>
            BoxShip restarts with the new version; you stay signed in. The
            database is backed up first.
          </p>
          <p>
            If the new version does not start, the current one is restored
            automatically.
          </p>
        </ConfirmDialog>
      )}
      {pending?.kind === "agent" && (
        <ConfirmDialog
          title={`Update the agent on ${pending.agent.name}?`}
          confirmLabel="Update agent"
          onCancel={() => setPending(null)}
          onConfirm={() => run(pending)}
        >
          <p>
            The agent restarts with the server's version
            {pending.agent.version ? ` (now ${pending.agent.version})` : ""}.
            The host is unavailable for a moment; if the new agent does not
            connect, the previous one is restored.
          </p>
        </ConfirmDialog>
      )}
      {pending?.kind === "agents" && (
        <ConfirmDialog
          title="Update all agents?"
          confirmLabel={`Update ${updatable.length} agents`}
          onCancel={() => setPending(null)}
          onConfirm={() => run(pending)}
        >
          <p>
            One host at a time, in this order; it stops at the first agent that
            fails (that one is restored):
          </p>
          <ol className="list-decimal pl-5 text-fg">
            {updatable.map((a) => (
              <li key={a.hostId}>{a.name}</li>
            ))}
          </ol>
        </ConfirmDialog>
      )}

      {jobId && (
        <UpdateJobDialog jobId={jobId} onClose={() => setJobId(null)} />
      )}
      {restartJob && (
        <RestartOverlay jobId={restartJob} timeoutSeconds={timeout} />
      )}
    </>
  );
}

/** Admins: check every online host for image updates now (not only on schedule). */
function CheckAllHosts() {
  const queryClient = useQueryClient();
  const m = useMutation({
    mutationFn: checkAllUpdates,
    onSuccess: () =>
      void queryClient.invalidateQueries({ queryKey: updatesKey }),
  });
  const err = m.error;
  return (
    <div className="rounded-lg border border-line bg-surface p-4">
      <h2 className="text-sm font-semibold">Image updates on all hosts</h2>
      <p className="mt-1 text-sm text-muted">
        Hosts are checked on the schedule in Settings → Server. Check every
        online host now; results appear on each host's Updates tab.
      </p>
      <div className="mt-3 flex items-center gap-3">
        <Button onClick={() => m.mutate()} disabled={m.isPending}>
          {m.isPending ? "Starting…" : "Check all hosts now"}
        </Button>
        {m.isSuccess && <span className="text-sm text-muted">Started.</span>}
        {err instanceof RateLimitedError && (
          <span className="text-sm text-muted">
            Checked recently: try again in {err.retryAfter} s.
          </span>
        )}
      </div>
      {err && !(err instanceof RateLimitedError) && (
        <div className="mt-2">
          <ErrorBanner>{err.message}</ErrorBanner>
        </div>
      )}
    </div>
  );
}

/** /settings/updates (admins): BoxShip's version, Update server, the agents table. */
export function BoxShipUpdatesPage() {
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const q = useSystemUpdate(isAdmin);

  return (
    <section className="mx-auto max-w-2xl space-y-4">
      <div className="flex items-center gap-2">
        <Link to="/settings" className="text-sm text-muted hover:text-fg">
          Settings
        </Link>
        <span aria-hidden="true" className="text-muted">
          /
        </span>
        <h1 className="text-lg font-semibold">BoxShip updates</h1>
      </div>
      {!isAdmin ? (
        <p className="text-sm text-muted">
          Only administrators can update BoxShip.
        </p>
      ) : (
        <>
          {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
          {q.isPending && <p className="text-sm text-muted">Loading…</p>}
          {q.data && <UpdatesBody sys={q.data} />}
          <CheckAllHosts />
        </>
      )}
    </section>
  );
}
