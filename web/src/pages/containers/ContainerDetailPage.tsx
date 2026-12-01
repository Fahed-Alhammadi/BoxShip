import { useState, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useNavigate, useParams } from "react-router";
import { api } from "../../api/client";
import {
  containerPath,
  inspectKey,
  useContainerInspect,
  useContainerTop,
  type ContainerInspect,
} from "../../api/containers";
import { useHost } from "../../api/hosts";
import { isSelfContainer, type ContainerAction } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { ConsolePanel } from "../../components/ConsolePanel";
import { JsonView } from "../../components/JsonView";
import { LogsViewer } from "../../components/LogsViewer";
import { RenameDialog } from "../../components/RenameDialog";
import { StatsPanel } from "../../components/StatsPanel";
import { ContainerHistory } from "../../components/metrics/ContainerHistory";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { ContainerUpdateBanner } from "../../components/updates/ContainerUpdateBanner";
import { Badge, Button, ErrorBanner } from "../../components/ui";
import { formatDate, shortId } from "../../format";
import { SELF_REFUSED, actionsFor, stateTone } from "./containerState";

const TABS = [
  { id: "info", label: "Info" },
  { id: "logs", label: "Logs" },
  { id: "console", label: "Console" },
  { id: "stats", label: "Stats" },
  { id: "processes", label: "Processes" },
  { id: "inspect", label: "Inspect" },
] as const;
type TabId = (typeof TABS)[number]["id"];
const TAB_IDS = TABS.map((t) => t.id);

const linkButton =
  "inline-flex items-center rounded-md border border-line bg-surface px-2.5 py-1 text-xs font-medium hover:bg-idle-bg";

/** Container detail: header actions and tabs Info · Logs · Console · Stats · Processes · Inspect (tab in `?tab=`). */
export function ContainerDetailPage() {
  const { hostId = "", id = "" } = useParams();
  const navigate = useNavigate();
  const loc = useLocation();
  const queryClient = useQueryClient();
  const { host } = useHost(hostId);
  const [tab, setTab] = useTabParam<TabId>(TAB_IDS);
  const inspect = useContainerInspect(hostId, id);
  const [actionError, setActionError] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<"kill" | "remove" | null>(null);
  const [renaming, setRenaming] = useState(false);

  const list = `/hosts/${encodeURIComponent(hostId)}/containers`;
  const c = inspect.data;
  const name = c?.Name?.replace(/^\//, "") || id;
  const state = c?.State?.Status ?? "";
  const running = state === "running";
  const self = !!c && isSelfContainer(host, c.Id);
  const page = `${list}/${encodeURIComponent(id)}`;

  const mutation = useMutation({
    mutationFn: (req: { action: ContainerAction } | { remove: true }) =>
      "action" in req
        ? api.post<void>(`${containerPath(hostId, id)}/${req.action}`)
        : api.del(`${containerPath(hostId, id)}?force=1`),
    onMutate: () => setActionError(null),
    onError: (err) => setActionError(err.message),
    onSuccess: (_d, req) => {
      if ("remove" in req) navigate(list, { replace: true });
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: inspectKey(hostId, id) });
      void queryClient.invalidateQueries({ queryKey: ["containers", hostId] });
    },
  });

  if (inspect.isPending) return <p className="text-sm text-muted">Loading…</p>;
  if (inspect.error && !c) {
    return (
      <div className="space-y-3">
        <BackLink to={list} />
        <ErrorBanner>{inspect.error.message}</ErrorBanner>
      </div>
    );
  }
  if (!c) return null;

  return (
    <section className="space-y-3">
      <BackLink to={list} />
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="flex flex-wrap items-center gap-2 text-lg font-semibold break-all">
            {name}
            <Badge tone={stateTone(state)}>{state || "unknown"}</Badge>
            {self && <Badge tone="idle">BoxShip</Badge>}
          </h2>
          <p className="font-mono text-xs break-all text-muted">{c.Config?.Image}</p>
        </div>
        <div className="flex flex-wrap gap-1">
          {actionsFor(state)
            .filter((a) => !(self && SELF_REFUSED.has(a.action)))
            .map((a) => (
              <Button
                key={a.action}
                variant={a.danger ? "danger" : "default"}
                disabled={mutation.isPending}
                onClick={() => (a.action === "kill" ? setConfirm("kill") : mutation.mutate({ action: a.action }))}
              >
                {a.label}
              </Button>
            ))}
          <Button onClick={() => setRenaming(true)}>Rename</Button>
          {!self && (
            <Link to={`${page}/edit`} className={linkButton}>
              Edit
            </Link>
          )}
          <Link to={`${page}/duplicate`} className={linkButton}>
            Duplicate
          </Link>
          {!self && (
            <Button variant="danger" disabled={mutation.isPending} onClick={() => setConfirm("remove")}>
              Remove
            </Button>
          )}
        </div>
      </div>

      {actionError && <ErrorBanner onDismiss={() => setActionError(null)}>{actionError}</ErrorBanner>}
      <ContainerUpdateBanner hostId={hostId} containerId={c.Id} containerName={name} isProtected={self} />
      {self && (
        <p className="text-xs text-muted">
          This is the container BoxShip runs in: stop, kill, pause, remove and edit are not offered.
        </p>
      )}

      <Tabs tabs={TABS} active={tab} onChange={setTab} label="Container sections" idPrefix="container-tab" />
      <TabPanel active={tab} idPrefix="container-tab">
        {tab === "info" && <InfoTab c={c} hostId={hostId} />}
        {tab === "logs" && <LogsTab hostId={hostId} container={{ id: c.Id, name }} />}
        {tab === "console" && <ConsolePanel hostId={hostId} containerId={c.Id} running={running} />}
        {tab === "stats" && (
          <div className="space-y-4">
            <StatsPanel hostId={hostId} containerId={c.Id} running={running} />
            <ContainerHistory hostId={hostId} name={name} />
          </div>
        )}
        {tab === "processes" && <ProcessesTab hostId={hostId} id={c.Id} running={running} />}
        {tab === "inspect" && <JsonView value={c} label="Container inspect" />}
      </TabPanel>

      {confirm === "kill" && (
        <ConfirmDialog
          title={`Kill ${name}?`}
          confirmLabel="Kill"
          danger
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            mutation.mutate({ action: "kill" });
            setConfirm(null);
          }}
        >
          <p>This sends SIGKILL immediately, without a graceful shutdown.</p>
        </ConfirmDialog>
      )}
      {confirm === "remove" && (
        <ConfirmDialog
          title={`Remove ${name}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            mutation.mutate({ remove: true });
            setConfirm(null);
          }}
        >
          <p>The container is stopped if needed and deleted. Named volumes are kept.</p>
        </ConfirmDialog>
      )}
      {renaming && (
        <RenameDialog
          hostId={hostId}
          container={{ id: c.Id, name }}
          onClose={() => setRenaming(false)}
          onRenamed={() => {
            void queryClient.invalidateQueries({ queryKey: ["containers", hostId] });
            // The URL may hold the old name: move to the ID, which does not change.
            if (id !== c.Id) navigate(`${list}/${encodeURIComponent(c.Id)}${loc.search}`, { replace: true });
            else void queryClient.invalidateQueries({ queryKey: inspectKey(hostId, id) });
          }}
        />
      )}
    </section>
  );
}

function BackLink({ to }: { to: string }) {
  return (
    <Link to={to} className="text-sm text-muted hover:text-accent">
      <span aria-hidden="true">‹</span> Containers
    </Link>
  );
}

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v === "" || v === undefined || v === null ? "—" : v}</dd>
        </div>
      ))}
    </dl>
  );
}

function Card({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="rounded-lg border border-line bg-surface p-4">
      <h3 className="mb-2 text-sm font-semibold">{title}</h3>
      {children}
    </section>
  );
}

function argv(a: string[] | null | undefined): string {
  return a?.length ? JSON.stringify(a) : "";
}

function InfoTab({ c, hostId }: { c: ContainerInspect; hostId: string }) {
  const st = c.State ?? {};
  const ports = Object.entries(c.NetworkSettings?.Ports ?? {}).flatMap(([port, binds]) =>
    binds?.length ? binds.map((b) => `${b.HostIp ? `${b.HostIp}:` : ""}${b.HostPort} → ${port}`) : [`${port} (not published)`],
  );
  const networks = Object.entries(c.NetworkSettings?.Networks ?? {});
  const mounts = c.Mounts ?? [];
  const labels = Object.entries(c.Config?.Labels ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const rp = c.HostConfig?.RestartPolicy;
  const host = `/hosts/${encodeURIComponent(hostId)}`;

  return (
    <div className="grid gap-3 lg:grid-cols-2">
      <Card title="State">
        <Facts
          rows={[
            ["Status", st.Status],
            ["Health", st.Health?.Status],
            ["Started", st.StartedAt ? formatDate(st.StartedAt) : ""],
            ["Finished", st.Running ? "" : st.FinishedAt ? formatDate(st.FinishedAt) : ""],
            ["Exit code", st.Running ? "" : String(st.ExitCode ?? "")],
            ["Error", st.Error],
            ["Restarts", String(c.RestartCount ?? 0)],
          ]}
        />
      </Card>
      <Card title="Container">
        <Facts
          rows={[
            ["ID", <span className="font-mono text-xs break-all">{c.Id}</span>],
            ["Image", <span className="font-mono text-xs break-all">{c.Config?.Image}</span>],
            [
              "Image ID",
              c.Image ? (
                <Link to={`${host}/images/${encodeURIComponent(c.Image)}`} className="font-mono text-xs hover:text-accent hover:underline">
                  {shortId(c.Image)}
                </Link>
              ) : (
                ""
              ),
            ],
            ["Created", formatDate(c.Created)],
            ["Command", <span className="font-mono text-xs break-all">{argv(c.Config?.Cmd)}</span>],
            ["Entrypoint", <span className="font-mono text-xs break-all">{argv(c.Config?.Entrypoint)}</span>],
            ["Working dir", c.Config?.WorkingDir],
            ["User", c.Config?.User],
            ["Restart policy", rp?.Name ? `${rp.Name}${rp.MaximumRetryCount ? ` (max ${rp.MaximumRetryCount})` : ""}` : "no"],
          ]}
        />
      </Card>
      <Card title="Ports">
        {ports.length === 0 ? (
          <p className="text-sm text-muted">No ports.</p>
        ) : (
          <ul className="space-y-0.5 font-mono text-xs">
            {ports.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        )}
      </Card>
      <Card title="Networks">
        {networks.length === 0 ? (
          <p className="text-sm text-muted">{c.HostConfig?.NetworkMode ? `Network mode: ${c.HostConfig.NetworkMode}` : "No networks."}</p>
        ) : (
          <ul className="space-y-1 text-sm">
            {networks.map(([n, ep]) => (
              <li key={n}>
                <Link to={`${host}/networks/${encodeURIComponent(n)}`} className="font-medium hover:text-accent hover:underline">
                  {n}
                </Link>
                <span className="ml-2 font-mono text-xs text-muted">
                  {[ep?.IPAddress, ep?.MacAddress].filter(Boolean).join(" · ")}
                </span>
              </li>
            ))}
          </ul>
        )}
      </Card>
      <Card title="Mounts">
        {mounts.length === 0 ? (
          <p className="text-sm text-muted">No mounts.</p>
        ) : (
          <ul className="space-y-1 text-sm">
            {mounts.map((m, i) => (
              <li key={i} className="break-all">
                <span className="text-muted">{m.Type}</span>{" "}
                {m.Type === "volume" && m.Name ? (
                  <Link to={`${host}/volumes/${encodeURIComponent(m.Name)}`} className="font-mono text-xs hover:text-accent hover:underline">
                    {m.Name}
                  </Link>
                ) : (
                  <span className="font-mono text-xs">{m.Source}</span>
                )}{" "}
                → <span className="font-mono text-xs">{m.Destination}</span>
                {m.RW === false && <span className="ml-1 text-xs text-muted">(read-only)</span>}
              </li>
            ))}
          </ul>
        )}
      </Card>
      <Card title="Labels">
        {labels.length === 0 ? (
          <p className="text-sm text-muted">No labels.</p>
        ) : (
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-0.5 font-mono text-xs">
            {labels.map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="break-all text-muted">{k}</dt>
                <dd className="min-w-0 break-all">{v}</dd>
              </div>
            ))}
          </dl>
        )}
      </Card>
    </div>
  );
}

/** Logs open in the side panel used by the container list. */
function LogsTab({ hostId, container }: { hostId: string; container: { id: string; name: string } }) {
  const [open, setOpen] = useState(true);
  return (
    <div className="space-y-2">
      <p className="text-sm text-muted">Logs open in a side panel.</p>
      <Button onClick={() => setOpen(true)} disabled={open}>
        Open logs
      </Button>
      {open && <LogsViewer hostId={hostId} container={container} onClose={() => setOpen(false)} />}
    </div>
  );
}

function ProcessesTab({ hostId, id, running }: { hostId: string; id: string; running: boolean }) {
  const top = useContainerTop(hostId, id, running);
  if (!running) return <p className="text-sm text-muted">Processes are listed while the container is running.</p>;
  if (top.isPending) return <p className="text-sm text-muted">Loading…</p>;
  if (top.error) return <ErrorBanner>{top.error.message}</ErrorBanner>;
  const { titles, processes } = top.data;
  return (
    <div className="overflow-x-auto rounded-lg border border-line bg-surface">
      <table className="w-full text-left text-sm">
        <thead className="border-b border-line text-xs text-muted uppercase">
          <tr>
            {titles.map((t) => (
              <th key={t} className="px-3 py-2 font-medium whitespace-nowrap">
                {t}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {processes.map((p, i) => (
            <tr key={i} className="border-b border-line last:border-0">
              {p.map((v, j) => (
                <td key={j} className={`px-3 py-1.5 font-mono text-xs ${j === p.length - 1 ? "break-all" : "whitespace-nowrap"}`}>
                  {v}
                </td>
              ))}
            </tr>
          ))}
          {processes.length === 0 && (
            <tr>
              <td colSpan={Math.max(1, titles.length)} className="px-3 py-6 text-center text-muted">
                No processes.
              </td>
            </tr>
          )}
        </tbody>
      </table>
    </div>
  );
}
