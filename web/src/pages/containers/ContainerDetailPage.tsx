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
import { Globe, Pencil, Play, RotateCw, ScrollText, Square } from "lucide-react";
import { ContainerUpdateBanner } from "../../components/updates/ContainerUpdateBanner";
import { MenuButton, MenuDivider, MenuLink, RowMenu } from "../../components/RowMenu";
import { Badge, BackLink, Button, ButtonLink, Card, DetailHeader, ErrorBanner, Facts, table } from "../../components/ui";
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

/** State actions shown as header buttons; the rest go in the "More actions" menu. */
const stateIcons = { start: Play, stop: Square, restart: RotateCw, unpause: Play } as const;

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

  if (inspect.isPending) return <p className="text-sm text-muted">Loading…</p>;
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
            <Badge tone={stateTone(state)}>{state || "unknown"}</Badge>
            {self && <Badge tone="idle">BoxShip</Badge>}
          </>
        }
        subtitle={<span className="font-mono text-code">{c.Config?.Image}</span>}
        actions={
          <>
            {inline.map((a) => {
              const I = stateIcons[a.action as keyof typeof stateIcons];
              return (
                <Button key={a.action} disabled={mutation.isPending} onClick={() => mutation.mutate({ action: a.action })}>
                  <I
                    aria-hidden="true"
                    // Filled stop/start glyphs, as in the container list.
                    {...(a.action === "restart" ? {} : { fill: "currentColor", className: "!size-3.5" })}
                  />
                  {a.label}
                </Button>
              );
            })}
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
        {tab === "info" && <InfoTab c={c} hostId={hostId} address={hostLinkAddress(host)} />}
        {tab === "logs" && <LogsTab hostId={hostId} container={{ id: c.Id, name }} />}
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
        {tab === "inspect" && (
          <Card>
            <JsonView value={c} label="Container inspect" />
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

function InfoTab({ c, hostId, address }: { c: ContainerInspect; hostId: string; address: string }) {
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
    <div className="grid items-start gap-4 xl:grid-cols-2">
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
            ["Created", formatDate(c.Created)],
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

/** Logs open in the side panel used by the container list. */
function LogsTab({ hostId, container }: { hostId: string; container: { id: string; name: string } }) {
  const [open, setOpen] = useState(true);
  return (
    <Card>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-muted">Logs open in a side panel.</p>
        <Button onClick={() => setOpen(true)} disabled={open}>
          <ScrollText aria-hidden="true" />
          Open logs
        </Button>
      </div>
      {open && <LogsViewer hostId={hostId} container={container} onClose={() => setOpen(false)} />}
    </Card>
  );
}

function ProcessesTab({ hostId, id, running }: { hostId: string; id: string; running: boolean }) {
  const top = useContainerTop(hostId, id, running);
  if (!running) return <p className="text-sm text-muted">Processes are listed while the container is running.</p>;
  if (top.isPending) return <p className="text-sm text-muted">Loading…</p>;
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
