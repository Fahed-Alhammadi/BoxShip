import { HostStatusBadge } from "../../components/HostStatusBadge";
import { useState } from "react";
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
  HostStatus,
  SystemUpdate,
  UpdateJob,
  UpdateJobStarted,
} from "../../api/types";
import { useAuth } from "../../auth/context";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { FormSection, SettingsHeader, settingsPage } from "../../components/SettingsList";
import { Badge, Button, ErrorBanner, Facts, table, Loading, Notice, Switch, WrappingRef } from "../../components/ui";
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
import { formatDate, sentenceCase } from "../../format";
import { DatabaseBackups } from "./DatabaseBackups";

/** Used when the server settings cannot be read: the default health wait (120 s) + 120 s. */
const DEFAULT_RESTART_TIMEOUT = 240;

const MANUAL_COMMAND = "docker compose pull && docker compose up -d";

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
        className="rounded-lg border border-line bg-surface px-3 py-2 text-sm text-muted"
      >
        Finishing the update…
      </p>
    );
  if (job.status === "done")
    return (
<Notice onDismiss={onDismiss}>Updated to BoxShip {version}.</Notice>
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
        BoxShip {version} is running.
        {job.steps?.some((s) => s.text.startsWith("Database backed up"))
          ? " Your data was backed up before the update."
          : ""}
      </p>
    </div>
  );
}

/** A background download of the new version that failed; BoxShip tries again later. */
function DownloadFailed({
  download,
}: {
  download: NonNullable<SystemUpdate["download"]>;
}) {
  return (
    <div
      role="status"
      className="space-y-1 rounded-md border border-warn bg-warn-bg px-3 py-2.5 text-sm text-warn"
    >
      <p className="font-medium">Download failed</p>
      {download.error && <p className="[overflow-wrap:anywhere]">{download.error}</p>}
      <p>
        {download.failures > 1 ? `Failed ${download.failures} times. ` : ""}
        Next try at {formatDate(download.nextAttempt)}. Update server downloads it now.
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
    return <p className="p-4 text-sm text-muted">No agent hosts.</p>;
  return (
    <div className="overflow-x-auto">
      <table className={`${table.table} min-w-[32rem]`}>
        <caption className="sr-only">
          Agent hosts and their BoxShip version
        </caption>
        <thead className={table.head}>
          <tr>
            <th scope="col" className={table.th}>
              Host
            </th>
            <th scope="col" className={table.th}>
              Version
            </th>
            <th scope="col" className={table.th}>
              Status
            </th>
            <th scope="col" className={table.th}>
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
              <tr key={a.hostId} className={`${table.row} align-top`}>
                <td className={table.td}>
                  <Link
                    to={`/hosts/${encodeURIComponent(a.hostId)}`}
                    className="font-medium hover:text-accent hover:underline"
                  >
                    {a.name}
                  </Link>
                </td>
                <td className={`${table.td} tabular-nums`}>
                  {a.version || "—"}
                </td>
                <td className={table.td}>
                  <div className="flex flex-wrap items-center gap-1">
                    <HostStatusBadge status={a.status as HostStatus} />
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
                  {/* A reason that only repeats the badge ("offline") is left out. */}
                  {a.reason && a.reason.toLowerCase() !== a.status && (
                    <p className="mt-1 text-xs text-muted">{sentenceCase(a.reason)}</p>
                  )}
                </td>
                <td className={`${table.td} text-right`}>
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
  // Copy the database before a server update (on unless the admin turns it off in the dialog).
  const [backupFirst, setBackupFirst] = useState(true);
  const [jobId, setJobId] = useState<string | null>(null);
  const [restartJob, setRestartJob] = useState<string | null>(null);
  const [restarted, setRestarted] = useState<string | null>(takeRestartedJob);
  const [checked, setChecked] = useState<"" | "checked" | "checking">("");
  const [checkFailed, setCheckFailed] = useState("");

  const health = settings.data?.values?.selfUpdateHealthSeconds;
  const timeout =
    typeof health === "number" && health > 0
      ? health + 120
      : DEFAULT_RESTART_TIMEOUT;
  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: systemUpdateKey });

  const check = useMutation({
    mutationFn: checkSystemUpdate,
    onMutate: () => {
      setChecked("");
      setCheckFailed("");
    },
    // The reply comes after the registry answered, so the reload shows the result.
    onSuccess: async (res) => {
      await refresh();
      if (res?.status === "failed")
        setCheckFailed(res.error || "The check did not get an answer.");
      else setChecked(res?.status === "checking" ? "checking" : "checked");
    },
  });

  const act = useMutation({
    mutationFn: (p: Pending): Promise<UpdateJobStarted> => {
      if (p.kind === "server") return updateServer(sys.available?.digest ?? "", backupFirst);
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
      {checkFailed && (
        <ErrorBanner onDismiss={() => setCheckFailed("")}>
          Could not check for a new version: {checkFailed}
        </ErrorBanner>
      )}
      {check.error && (
        <ErrorBanner onDismiss={() => check.reset()}>
          {actionError(check.error)}
        </ErrorBanner>
      )}

      <FormSection
        title="This server"
        description="The version this installation runs."
        actions={
          sys.supported && (
            <Button onClick={() => check.mutate()} disabled={check.isPending}>
              {check.isPending ? "Checking…" : "Check now"}
            </Button>
          )
        }
      >
        <div className="space-y-3">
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
                  <span className="font-mono text-code [overflow-wrap:anywhere]">
                    <WrappingRef text={sys.current.imageRef} />
                  </span>
                ),
              ],
              [
                "Image ID",
                sys.current.imageId && (
                  <span className="font-mono text-code">
                    {shortDigest(sys.current.imageId)}
                  </span>
                ),
              ],
              [
                "Digest",
                sys.current.digest && (
                  <span className="font-mono text-code">
                    {shortDigest(sys.current.digest)}
                  </span>
                ),
              ],
            ]}
          />

          {!sys.supported ? (
            <div className="space-y-2 rounded-md border border-line bg-surface-2 px-3 py-2.5 text-sm">
              <p>
                <span className="font-medium">
                  Updating from here is not available.
                </span>{" "}
                {sys.reason && <span className="text-muted">{sys.reason}</span>}
              </p>
              <p className="text-muted">
                Update by hand in the folder of docker-compose.yaml:
              </p>
              <pre className="overflow-x-auto rounded-lg border border-line bg-surface p-2 font-mono text-code">
                {MANUAL_COMMAND}
              </pre>
            </div>
          ) : avail ? (
            <>
              <div className="space-y-2 rounded-md border border-accent/30 bg-accent/5 px-3 py-2.5 text-sm">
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
                  onClick={() => {
                    setBackupFirst(true);
                    setPending({ kind: "server" });
                  }}
                >
                  Update server
                </Button>
              </div>
              {sys.download?.state === "failed" && !avail.downloaded && (
                <DownloadFailed download={sys.download} />
              )}
            </>
          ) : (
            <p className="flex items-center gap-2 text-sm">
              <Badge tone="ok">Up to date</Badge>
              {checked === "checked" && (
                <span className="text-muted">Checked just now.</span>
              )}
              {checked === "checking" && (
                <span className="text-muted">
                  Still checking. The result will appear here.
                </span>
              )}
            </p>
          )}
          {sys.lastJob && <JobLine job={sys.lastJob} onOpen={setJobId} />}
        </div>
      </FormSection>

      <FormSection
        flush
        title="Agents"
        description={
          avail && updatable.length > 0
            ? "Update the server first; the agents then follow its version."
            : "The agents on your other hosts follow the server's version."
        }
        actions={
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
        <AgentsTable
          agents={sys.agents}
          canAct={canAct}
          onUpdate={(a) => setPending({ kind: "agent", agent: a })}
          onOpen={setJobId}
        />
      </FormSection>

      {pending?.kind === "server" && avail && (
        <ConfirmDialog
          title={`Update BoxShip to ${avail.version !== "unknown" ? avail.version : shortDigest(avail.digest)}?`}
          confirmLabel="Update server"
          onCancel={() => setPending(null)}
          onConfirm={() => run(pending)}
        >
          <p>
            BoxShip restarts with the new version; you stay signed in. If the
            new version does not start, the current one is restored
            automatically.
          </p>
          <Switch
            checked={backupFirst}
            onChange={(e) => setBackupFirst(e.target.checked)}
            className="pt-1 text-fg"
          >
            Back up the database first
          </Switch>
          <p className="text-xs">
            {backupFirst
              ? "A copy goes to Database backups below; the newest 3 are kept."
              : "No copy is made: if the new version changes your data, the update cannot be undone with a backup."}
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
    <FormSection
      title="Image updates on all hosts"
      description="Hosts are checked on the schedule in Settings → Server. Check every online host now; results appear on each host's Updates page."
    >
      <div className="flex flex-wrap items-center gap-3">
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
    </FormSection>
  );
}

/** /settings/updates (admins): BoxShip's version, Update server, the agents table. */
export function BoxShipUpdatesPage() {
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const q = useSystemUpdate(isAdmin);

  return (
    <section className={settingsPage.wide}>
      <SettingsHeader
        title="BoxShip maintenance"
        description="New versions for this installation and its agents, and database backups. Nothing is updated without a click."
      />
      {!isAdmin ? (
        <p className="text-sm text-muted">
          Only administrators can update BoxShip.
        </p>
      ) : (
        <>
          {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
          {q.isPending && <Loading />}
          {q.data && <UpdatesBody sys={q.data} />}
          <DatabaseBackups />
          <CheckAllHosts />
        </>
      )}
    </section>
  );
}
