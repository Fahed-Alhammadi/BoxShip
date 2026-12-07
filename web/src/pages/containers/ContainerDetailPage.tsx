import { useState } from "react";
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
import { hostLinkAddress, portUrl } from "./portLink";
import { isSelfContainer, type ContainerAction } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { ConsolePanel } from "../../components/ConsolePanel";
import { JsonView } from "../../components/JsonView";
import { LogsViewer } from "../../components/LogsViewer";
import { RenameDialog } from "../../components/RenameDialog";
import { StatsPanel } from "../../components/StatsPanel";
import { ContainerHistory } from "../../components/metrics/ContainerHistory";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Copy, Eye, EyeOff, Globe, Pause, Pencil, Play, RotateCw, Square, SquareTerminal, TextCursorInput } from "lucide-react";
import { ContainerUpdateBanner } from "../../components/updates/ContainerUpdateBanner";
import { MenuButton, MenuDivider, MenuLink, RowMenu } from "../../components/RowMenu";
import { Badge, BackLink, Button, ButtonLink, Card, DetailHeader, ErrorBanner, Facts, table, Loading, TableMessage, When, type Tone } from "../../components/ui";
import { useContainerRows } from "../../api/metrics";
import { formatPercent, formatRate } from "../../components/charts/scale";
import { Meter } from "../../components/charts/Meter";
import { percentOf } from "../../components/charts/scale";
import { formatBytes, shortId, sentenceCase } from "../../format";
import { SELF_REFUSED, actionsFor, stateTone } from "./containerState";

const TABS = [
  { id: "info", label: "Overview" },
  { id: "logs", label: "Logs" },
  { id: "stats", label: "Stats" },
  { id: "console", label: "Console" },
  { id: "processes", label: "Processes" },
  { id: "inspect", label: "Inspect" },
  { id: "settings", label: "Settings" },
] as const;
type TabId = (typeof TABS)[number]["id"];
const TAB_IDS = TABS.map((t) => t.id);

/** State actions shown as header buttons; the rest go in the "More actions" menu. */
const stateIcons = { start: Play, stop: Square, restart: RotateCw, pause: Pause, unpause: Play } as const;

const healthTone: Record<string, Tone> = { healthy: "ok", unhealthy: "bad", starting: "warn" };

/** Environment values are hidden until asked for: they often hold passwords and keys. */
const MASK = "••••••••";

/** Container detail: header actions and tabs Overview · Logs · Stats · Console · Processes · Inspect · Settings (tab in `?tab=`). */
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
  const health = c?.State?.Health?.Status && c.State.Health.Status !== "none" ? c.State.Health.Status : "";
  const project = c?.Config?.Labels?.["com.docker.compose.project"] ?? "";

  const mutation = useMutation({
    mutationFn: (req: { action: ContainerAction } | { remove: true }) =>
      "action" in req
        ? api.post<void>(`${containerPath(hostId, id)}/${req.action}`)
        : api.del(`${containerPath(hostId, id)}?stop=1`),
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

  if (inspect.isPending) return <Loading />;
  if (inspect.error && !c) {
    return (
      <div className="space-y-3">
        <BackLink to={list}>Containers</BackLink>
        <ErrorBanner>{inspect.error.message}</ErrorBanner>
      </div>
    );
  }
  if (!c) return null;

  const actions = actionsFor(state).filter((a) => !(self && SELF_REFUSED.has(a.action)));
  const inline = actions.filter((a) => a.action in stateIcons);
  const more = actions.filter((a) => !(a.action in stateIcons));

  return (
    <section className="space-y-4">
      <DetailHeader
        back={{ to: list, label: "Containers" }}
        title={name}
        badges={
          <>
            <Badge tone={stateTone(state)}>{sentenceCase(state || "unknown")}</Badge>
            {health && <Badge tone={healthTone[health] ?? "idle"}>{health === "starting" ? "Health check starting" : sentenceCase(health)}</Badge>}
            {self && <Badge tone="idle">BoxShip</Badge>}
          </>
        }
        subtitle={
          <>
            <span className="font-mono text-code">{c.Config?.Image}</span>
            <span className="mt-1 flex flex-wrap items-center gap-x-4 gap-y-1">
              <span>
                Host{" "}
                <Link to={`/hosts/${encodeURIComponent(hostId)}`} className="font-medium text-fg hover:text-accent hover:underline">
                  {host?.name ?? hostId}
                </Link>
              </span>
              {project && <span>Stack {project}</span>}
              {running && c.State?.StartedAt && (
                <span>
                  Up since <When iso={c.State.StartedAt} />
                </span>
              )}
            </span>
          </>
        }
        actions={
          <>
            {inline.map((a) => {
              const I = stateIcons[a.action as keyof typeof stateIcons];
              return (
                <Button key={a.action} disabled={mutation.isPending} onClick={() => mutation.mutate({ action: a.action })}>
                  <I
                    aria-hidden="true"
                    // Filled stop/start glyphs, as in the container list.
                    {...(a.action === "restart" || a.action === "pause" ? {} : { fill: "currentColor", className: "!size-3.5" })}
                  />
                  {a.label}
                </Button>
              );
            })}
            <Button disabled={!running} title={running ? undefined : "The console needs a running container"} onClick={() => setTab("console")}>
              <SquareTerminal aria-hidden="true" />
              Console
            </Button>
            {!self && (
              <ButtonLink to={`${page}/edit`}>
                <Pencil aria-hidden="true" />
                Edit
              </ButtonLink>
            )}
            <RowMenu label="More actions">
              {more.map((a) => (
                <MenuButton
                  key={a.action}
                  danger={a.danger}
                  disabled={mutation.isPending}
                  onClick={() => (a.action === "kill" ? setConfirm("kill") : mutation.mutate({ action: a.action }))}
                >
                  {a.label}
                </MenuButton>
              ))}
              <MenuButton onClick={() => setRenaming(true)}>Rename</MenuButton>
              <MenuLink to={`${page}/duplicate`}>Duplicate</MenuLink>
              {!self && (
                <>
                  <MenuDivider />
                  <MenuButton danger disabled={mutation.isPending} onClick={() => setConfirm("remove")}>
                    Remove
                  </MenuButton>
                </>
              )}
            </RowMenu>
          </>
        }
      />

      {actionError && <ErrorBanner onDismiss={() => setActionError(null)}>{actionError}</ErrorBanner>}
      <ContainerUpdateBanner hostId={hostId} containerId={c.Id} containerName={name} isProtected={self} />
      {self && (
        <p className="text-xs text-muted">
          This is the container BoxShip runs in: stop, kill, pause, remove and edit are not offered.
        </p>
      )}

      <Tabs tabs={TABS} active={tab} onChange={setTab} label="Container sections" idPrefix="container-tab" />
      <TabPanel active={tab} idPrefix="container-tab">
        {tab === "info" && <InfoTab c={c} hostId={hostId} name={name} address={hostLinkAddress(host)} />}
        {tab === "logs" && <LogsViewer inline hostId={hostId} container={{ id: c.Id, name }} />}
        {tab === "console" && (
          <Card>
            <ConsolePanel hostId={hostId} containerId={c.Id} running={running} />
          </Card>
        )}
        {tab === "stats" && (
          <div className="space-y-4">
            <StatsPanel hostId={hostId} containerId={c.Id} running={running} />
            <ContainerHistory hostId={hostId} name={name} />
          </div>
        )}
        {tab === "processes" && <ProcessesTab hostId={hostId} id={c.Id} running={running} />}
        {tab === "inspect" && <InspectTab c={c} />}
        {tab === "settings" && (
          <Card title="Configuration">
            <div className="max-w-2xl space-y-3 text-sm">
              <p>
                A container's image, ports, mounts, environment and limits are fixed when it is created. Editing them makes BoxShip
                create a new container with the new configuration and remove this one; data in volumes and bind mounts is kept,
                anything written inside the container itself is lost.
              </p>
              {self ? (
                <p className="text-muted">This is the container BoxShip runs in, so it cannot be edited from here.</p>
              ) : (
                <div className="flex flex-wrap gap-2">
                  <ButtonLink to={`${page}/edit`} variant="primary">
                    <Pencil aria-hidden="true" />
                    Edit configuration
                  </ButtonLink>
                  <ButtonLink to={`${page}/duplicate`}>
                    <Copy aria-hidden="true" />
                    Duplicate
                  </ButtonLink>
                  <Button onClick={() => setRenaming(true)}>
                    <TextCursorInput aria-hidden="true" />
                    Rename
                  </Button>
                </div>
              )}
              <p className="text-muted">Renaming does not recreate the container.</p>
            </div>
          </Card>
        )}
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

function argv(a: string[] | null | undefined): string {
  return a?.length ? JSON.stringify(a) : "";
}

const publishedPort =
  "inline-flex items-center gap-1 rounded border border-accent/40 bg-accent/10 px-1.5 font-mono text-code leading-6 text-accent";

/** The container's last stored CPU, memory and network use. */
function UsageCard({ hostId, name, running }: { hostId: string; name: string; running: boolean }) {
  const rows = useContainerRows(hostId);
  const u = (Array.isArray(rows.data) ? rows.data : []).find((r) => r.name === name)?.latest ?? null;
  let body;
  if (!running) body = <p className="text-sm text-muted">Resource use is measured while the container is running.</p>;
  else if (!u) body = <p className="text-sm text-muted">No sample yet. Live values are on the Stats tab.</p>;
  else
    body = (
      <div className="grid grid-cols-1 gap-x-8 gap-y-4 sm:grid-cols-3">
        <div className="space-y-1">
          <p className="text-sm text-muted">CPU</p>
          <p className="figures text-xl font-semibold">{formatPercent(u.cpu)}</p>
          <p className="text-xs text-muted">100 % is one full core</p>
        </div>
        <div className="space-y-2">
          <Meter
            label="Memory"
            value={u.memLimit ? percentOf(u.memUsed, u.memLimit) : null}
            detail={u.memUsed != null ? `${formatBytes(u.memUsed)}${u.memLimit ? ` of ${formatBytes(u.memLimit)}` : ""}` : "—"}
          />
        </div>
        <div className="space-y-1">
          <p className="text-sm text-muted">Network</p>
          <p className="figures text-sm font-medium">
            ↓ {formatRate(u.netRx)} · ↑ {formatRate(u.netTx)}
          </p>
        </div>
      </div>
    );
  return (
    <Card title="Resources" className="xl:col-span-2">
      {body}
    </Card>
  );
}

/** The variables the container was started with; values stay hidden until asked for. */
function EnvCard({ env }: { env: string[] }) {
  const [shown, setShown] = useState(false);
  const Icon = shown ? EyeOff : Eye;
  return (
    <Card
      title={`Environment (${env.length})`}
      flush
      className="xl:col-span-2"
      actions={
        env.length > 0 && (
          <Button onClick={() => setShown((v) => !v)}>
            <Icon aria-hidden="true" />
            {shown ? "Hide values" : "Show values"}
          </Button>
        )
      }
    >
      {env.length === 0 ? (
        <p className="px-4 pb-4 text-sm text-muted">No environment variables.</p>
      ) : (
        <div className="overflow-x-auto border-t border-line">
          <table className={table.table}>
            <tbody>
              {env.map((line) => {
                const at = line.indexOf("=");
                const key = at < 0 ? line : line.slice(0, at);
                return (
                  <tr key={line} className={table.row}>
                    <td className={`${table.td} pl-4 align-top font-mono text-code break-all text-muted`}>{key}</td>
                    <td className={`${table.td} font-mono text-code break-all`}>{shown ? (at < 0 ? "" : line.slice(at + 1)) : MASK}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

/** The engine's own document, with environment values hidden until asked for. */
function InspectTab({ c }: { c: ContainerInspect }) {
  const [shown, setShown] = useState(false);
  const env = c.Config?.Env ?? [];
  const value =
    shown || env.length === 0
      ? c
      : { ...c, Config: { ...c.Config, Env: env.map((line) => (line.includes("=") ? `${line.slice(0, line.indexOf("="))}=${MASK}` : line)) } };
  return (
    <Card>
      {env.length > 0 && (
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2 text-sm text-muted">
          <p>{shown ? "Environment values are shown." : "Environment values are hidden. Copy also leaves them out."}</p>
          <Button onClick={() => setShown((v) => !v)}>{shown ? "Hide environment values" : "Show environment values"}</Button>
        </div>
      )}
      <JsonView value={value} label="Container inspect" />
    </Card>
  );
}

function InfoTab({ c, hostId, name, address }: { c: ContainerInspect; hostId: string; name: string; address: string }) {
  const st = c.State ?? {};
  const ports = Object.entries(c.NetworkSettings?.Ports ?? {}).flatMap(([port, binds]) =>
    binds?.length
      ? binds.map((b) => ({
          text: `${b.HostIp ? `${b.HostIp}:` : ""}${b.HostPort} → ${port}`,
          published: true,
          // Wildcard binds (0.0.0.0, ::) are reached at the host's address; a specific one only at that IP.
          url: st.Running
            ? portUrl(
                b.HostIp && b.HostIp !== "0.0.0.0" && b.HostIp !== "::" ? b.HostIp : address,
                Number(b.HostPort),
                b.HostIp,
                port.split("/")[1] ?? "tcp",
              )
            : null,
        }))
      : [{ text: `${port} (not published)`, published: false, url: null }],
  );
  const networks = Object.entries(c.NetworkSettings?.Networks ?? {});
  const mounts = c.Mounts ?? [];
  const labels = Object.entries(c.Config?.Labels ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const rp = c.HostConfig?.RestartPolicy;
  const host = `/hosts/${encodeURIComponent(hostId)}`;
  const mono = "font-mono text-code break-all";

  return (
    <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-2">
      <UsageCard hostId={hostId} name={name} running={!!st.Running} />
      <Card title="State">
        <Facts
          rows={[
            ["Status", st.Status && sentenceCase(st.Status)],
            ["Health", st.Health?.Status && sentenceCase(st.Health.Status)],
            ["Started", st.StartedAt ? <When iso={st.StartedAt} empty="" /> : ""],
            ["Finished", st.Running ? "" : st.FinishedAt ? <When iso={st.FinishedAt} empty="" /> : ""],
            ["Exit code", st.Running ? "" : String(st.ExitCode ?? "")],
            ["Error", st.Error],
            ["Restarts", String(c.RestartCount ?? 0)],
          ]}
        />
      </Card>
      <Card title="Container">
        <Facts
          rows={[
            ["ID", <span className={mono}>{c.Id}</span>],
            ["Image", <span className={mono}>{c.Config?.Image}</span>],
            [
              "Image ID",
              c.Image ? (
                <Link to={`${host}/images/${encodeURIComponent(c.Image)}`} className="font-mono text-code text-accent hover:underline">
                  {shortId(c.Image)}
                </Link>
              ) : (
                ""
              ),
            ],
            ["Created", <When iso={c.Created} />],
            ["Command", argv(c.Config?.Cmd) && <span className={mono}>{argv(c.Config?.Cmd)}</span>],
            ["Entrypoint", argv(c.Config?.Entrypoint) && <span className={mono}>{argv(c.Config?.Entrypoint)}</span>],
            ["Working dir", c.Config?.WorkingDir && <span className={mono}>{c.Config.WorkingDir}</span>],
            ["User", c.Config?.User],
            ["Restart policy", rp?.Name ? `${rp.Name}${rp.MaximumRetryCount ? ` (max ${rp.MaximumRetryCount})` : ""}` : "no"],
          ]}
        />
      </Card>
      <Card title="Ports">
        {ports.length === 0 ? (
          <p className="text-sm text-muted">No ports.</p>
        ) : (
          <ul className="flex flex-wrap gap-1.5">
            {ports.map((p) =>
              p.published ? (
                <li key={p.text}>
                  {p.url ? (
                    <a
                      href={p.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      title={`Open ${p.url}`}
                      className={`${publishedPort} hover:border-accent hover:bg-accent/20 hover:underline`}
                    >
                      <Globe aria-hidden className="size-3.5 shrink-0" />
                      {p.text}
                      <span className="sr-only"> (opens in a new tab)</span>
                    </a>
                  ) : (
                    <span title="Published on the host" className={publishedPort}>
                      <Globe aria-hidden className="size-3.5 shrink-0" />
                      {p.text}
                    </span>
                  )}
                </li>
              ) : (
                <li key={p.text} className="rounded border border-line bg-surface-2 px-1.5 font-mono text-code leading-6 text-muted">
                  {p.text}
                </li>
              ),
            )}
          </ul>
        )}
      </Card>
      <Card title="Networks" flush>
        {networks.length === 0 ? (
          <p className="px-4 pb-4 text-sm text-muted">
            {c.HostConfig?.NetworkMode ? `Network mode: ${c.HostConfig.NetworkMode}` : "No networks."}
          </p>
        ) : (
          <div className="overflow-x-auto border-t border-line">
            <table className={table.table}>
              <thead className={table.head}>
                <tr>
                  <th className={`${table.th} pl-4`}>Network</th>
                  <th className={table.th}>IP address</th>
                  <th className={table.th}>MAC address</th>
                </tr>
              </thead>
              <tbody>
                {networks.map(([n, ep]) => (
                  <tr key={n} className={table.row}>
                    <td className={`${table.td} pl-4 font-medium`}>
                      <Link to={`${host}/networks/${encodeURIComponent(n)}`} className="text-accent hover:underline">
                        {n}
                      </Link>
                    </td>
                    <td className={`${table.td} font-mono text-code`}>{ep?.IPAddress || <span className="text-muted">—</span>}</td>
                    <td className={`${table.td} font-mono text-code`}>{ep?.MacAddress || <span className="text-muted">—</span>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      <Card title="Mounts" flush className="xl:col-span-2">
        {mounts.length === 0 ? (
          <p className="px-4 pb-4 text-sm text-muted">No mounts.</p>
        ) : (
          <div className="overflow-x-auto border-t border-line">
            <table className={`${table.table} min-w-[36rem]`}>
              <thead className={table.head}>
                <tr>
                  <th className={`${table.th} pl-4`}>Type</th>
                  <th className={table.th}>Source</th>
                  <th className={table.th}>Container path</th>
                  <th className={table.th}>Mode</th>
                </tr>
              </thead>
              <tbody>
                {mounts.map((m, i) => (
                  <tr key={i} className={table.row}>
                    <td className={`${table.td} pl-4 text-muted`}>{m.Type}</td>
                    <td className={`${table.td} ${mono}`}>
                      {m.Type === "volume" && m.Name ? (
                        <Link to={`${host}/volumes/${encodeURIComponent(m.Name)}`} className="text-accent hover:underline">
                          {m.Name}
                        </Link>
                      ) : (
                        m.Source
                      )}
                    </td>
                    <td className={`${table.td} ${mono}`}>{m.Destination}</td>
                    <td className={`${table.td} text-muted`}>{m.RW === false ? "read-only" : "read-write"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      <EnvCard env={c.Config?.Env ?? []} />
      <Card title="Labels" flush className="xl:col-span-2">
        {labels.length === 0 ? (
          <p className="px-4 pb-4 text-sm text-muted">No labels.</p>
        ) : (
          <div className="overflow-x-auto border-t border-line">
            <table className={table.table}>
              <thead className={table.head}>
                <tr>
                  <th className={`${table.th} pl-4`}>Key</th>
                  <th className={table.th}>Value</th>
                </tr>
              </thead>
              <tbody>
                {labels.map(([k, v]) => (
                  <tr key={k} className={table.row}>
                    <td className={`${table.td} pl-4 align-top ${mono} text-muted`}>{k}</td>
                    <td className={`${table.td} ${mono}`}>{v}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </div>
  );
}

function ProcessesTab({ hostId, id, running }: { hostId: string; id: string; running: boolean }) {
  const top = useContainerTop(hostId, id, running);
  if (!running) return <p className="text-sm text-muted">Processes are listed while the container is running.</p>;
  if (top.isPending) return <Loading />;
  if (top.error) return <ErrorBanner>{top.error.message}</ErrorBanner>;
  const { titles, processes } = top.data;
  return (
    <div className={table.wrap}>
      <table className={table.table}>
        <thead className={table.head}>
          <tr>
            {titles.map((t) => (
              <th key={t} className={table.th}>
                {t}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {processes.map((p, i) => (
            <tr key={i} className={table.row}>
              {p.map((v, j) => (
                <td key={j} className={`px-3 py-1.5 font-mono text-code ${j === p.length - 1 ? "break-all" : "whitespace-nowrap"}`}>
                  {v}
                </td>
              ))}
            </tr>
          ))}
          {processes.length === 0 && (
            <TableMessage cols={Math.max(1, titles.length)}>
No processes.
</TableMessage>
          )}
        </tbody>
      </table>
    </div>
  );
}
