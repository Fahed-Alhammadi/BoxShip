import { useState } from "react";
import { Link } from "react-router";
import { useContainerTop, type ContainerInspect } from "../../api/containers";
import { portUrl } from "./portLink";
import { JsonView } from "../../components/JsonView";
import { Eye, EyeOff, Globe, ListTree } from "lucide-react";
import { Button, Card, EmptyState, ErrorBanner, Facts, NotRefreshed, SkeletonLines, panelClass, table, TableMessage, When, WrappingRef } from "../../components/ui";
import { TableFrame } from "../../components/TableFrame";
import { RecentLogs } from "../../components/RecentLogs";
import { shortId } from "../../format";

/** Environment values are hidden until asked for: they often hold passwords and keys. */
const MASK = "••••••••";

function argv(a: string[] | null | undefined): string {
  return a?.length ? JSON.stringify(a) : "";
}

const publishedPort =
  "inline-flex items-center gap-1 rounded border border-accent/40 bg-accent/10 px-1.5 font-mono text-code leading-6 text-accent";

/** Names and paths in a narrow cell: they wrap after ".", "-", "_" and "/" (WrappingRef), in the middle of a word only as a last resort. */
const wrapped = "font-mono text-code [overflow-wrap:anywhere]";
const keyCell = `w-[45%] pl-4 align-top ${wrapped} text-muted`;

/** The variables the container was started with; values stay hidden until asked for. */
function EnvCard({ env }: { env: string[] }) {
  const [shown, setShown] = useState(false);
  const Icon = shown ? EyeOff : Eye;
  return (
    <Card
      title={`Environment (${env.length})`}
      flush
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
        <p className="px-4 py-3 text-sm text-muted">No environment variables.</p>
      ) : (
        <div className="overflow-x-auto">
          <table className={table.table}>
            <tbody>
              {env.map((line) => {
                const at = line.indexOf("=");
                const key = at < 0 ? line : line.slice(0, at);
                return (
                  <tr key={line} className={table.row}>
                    <td className={`${table.td} ${keyCell}`}>
                      <WrappingRef fine text={key} />
                    </td>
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
export function InspectTab({ c }: { c: ContainerInspect }) {
  const [shown, setShown] = useState(false);
  const env = c.Config?.Env ?? [];
  const value =
    shown || env.length === 0
      ? c
      : { ...c, Config: { ...c.Config, Env: env.map((line) => (line.includes("=") ? `${line.slice(0, line.indexOf("="))}=${MASK}` : line)) } };
  const Icon = shown ? EyeOff : Eye;
  return (
      <JsonView
        panel
        value={value}
        label="Container inspect"
        actions={
          env.length > 0 && (
            <Button onClick={() => setShown((v) => !v)}>
              <Icon aria-hidden="true" />
              {shown ? "Hide environment values" : "Show environment values"}
            </Button>
          )
        }
        note={env.length > 0 && (shown ? "Environment values are shown." : "Environment values are hidden. Copy also leaves them out.")}
      />
  );
}

/** Overview tab: what is known about the container on the left, what it says and uses on the right. */
export function InfoTab({ c, hostId, address, onLogs, narrow = false }: { c: ContainerInspect; hostId: string; address: string; onLogs?: () => void; /** One column, without the recent logs: in the sheet. */ narrow?: boolean }) {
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
  const project = c.Config?.Labels?.["com.docker.compose.project"] ?? "";
  const host = `/hosts/${encodeURIComponent(hostId)}`;
  const mono = "font-mono text-code break-all";
  // Below two columns the panels of both fall into one, in the order that suits.
  const column = narrow ? "contents" : "flex min-w-0 flex-col gap-4 max-xl:contents";

  return (
    <div className={narrow ? "flex flex-col gap-4" : "grid grid-cols-1 items-start gap-4 xl:grid-cols-2"}>
      <div className={column}>
        <Card title="Details">
          <Facts
            known
            rows={[
              ["Started", st.StartedAt ? <When iso={st.StartedAt} empty="" /> : ""],
              ["Ended", !st.Running && st.FinishedAt && !st.FinishedAt.startsWith("0001-") ? <When iso={st.FinishedAt} empty="" /> : ""],
              ["Exit code", st.Running || st.Status === "created" ? "" : String(st.ExitCode ?? "")],
              ["Error", st.Error && <span className="text-bad">{st.Error}</span>],
              ["Restarts", c.RestartCount ? String(c.RestartCount) : ""],
              ["Restart policy", rp?.Name ? `${rp.Name}${rp.MaximumRetryCount ? ` (max ${rp.MaximumRetryCount})` : ""}` : "no"],
              [
                "Stack",
                project && (
                  <Link to={`${host}/containers?stack=${encodeURIComponent(project)}`} className="text-accent hover:underline">
                    {project}
                  </Link>
                ),
              ],
              ["Image", <span className={mono}>{c.Config?.Image}</span>],
              [
                "Image ID",
                c.Image && (
                  <Link to={`${host}/images/${encodeURIComponent(c.Image)}`} className="font-mono text-code text-accent hover:underline">
                    {shortId(c.Image)}
                  </Link>
                ),
              ],
              ["Created", <When iso={c.Created} />],
              ["Command", argv(c.Config?.Cmd) && <span className={mono}>{argv(c.Config?.Cmd)}</span>],
              ["Entrypoint", argv(c.Config?.Entrypoint) && <span className={mono}>{argv(c.Config?.Entrypoint)}</span>],
              ["Working dir", c.Config?.WorkingDir && <span className={mono}>{c.Config.WorkingDir}</span>],
              ["User", c.Config?.User],
              ["ID", <span className={mono}>{c.Id}</span>],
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
            <p className="px-4 py-3 text-sm text-muted">{c.HostConfig?.NetworkMode ? `Network mode: ${c.HostConfig.NetworkMode}` : "No networks."}</p>
          ) : (
            <div className="overflow-x-auto">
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
        <Card title="Labels" flush className={narrow ? "order-last" : "max-xl:order-last"}>
          {labels.length === 0 ? (
            <p className="px-4 py-3 text-sm text-muted">No labels.</p>
          ) : (
            <div className="overflow-x-auto">
              <table className={table.table}>
                <thead className={table.head}>
                  <tr>
                    <th className={`${table.th} w-[45%] pl-4`}>Key</th>
                    <th className={table.th}>Value</th>
                  </tr>
                </thead>
                <tbody>
                  {labels.map(([k, v]) => (
                    <tr key={k} className={table.row}>
                      <td className={`${table.td} ${keyCell}`}>
                        <WrappingRef fine text={k} />
                      </td>
                      <td className={`${table.td} align-top ${wrapped}`}>
                        <WrappingRef fine text={v} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      </div>
      <div className={column}>
        {onLogs && (
          <div className="min-w-0 max-xl:order-first">
            <RecentLogs hostId={hostId} id={c.Id} running={!!st.Running} onOpen={onLogs} />
          </div>
        )}
        <Card title="Mounts" flush>
          {mounts.length === 0 ? (
            <p className="px-4 py-3 text-sm text-muted">No mounts.</p>
          ) : (
            <div className="overflow-x-auto">
              <table className={`${table.table} min-w-[28rem]`}>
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
                      <td className={`${table.td} ${wrapped}`}>
                        {m.Type === "volume" && m.Name ? (
                          <Link to={`${host}/volumes/${encodeURIComponent(m.Name)}`} className="text-accent hover:underline">
                            <WrappingRef fine text={m.Name} />
                          </Link>
                        ) : (
                          <WrappingRef fine text={m.Source ?? ""} />
                        )}
                      </td>
                      <td className={`${table.td} ${wrapped}`}>
                        <WrappingRef fine text={m.Destination ?? ""} />
                      </td>
                      <td className={`${table.td} whitespace-nowrap text-muted`}>{m.RW === false ? "read-only" : "read-write"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
        <EnvCard env={c.Config?.Env ?? []} />
      </div>
    </div>
  );
}

/** Columns of `ps` that make the second line on a phone, beside the command. */
const PS_FACTS = new Set(["PID", "UID", "USER", "TIME", "%CPU", "%MEM"]);

/** Processes tab: what runs inside the container, as the engine's `top` lists it. */
export function ProcessesTab({ hostId, id, running }: { hostId: string; id: string; running: boolean }) {
  const top = useContainerTop(hostId, id, running);
  if (!running)
    return (
      <div className={panelClass}>
        <EmptyState icon={<ListTree />}>Processes are listed while the container is running.</EmptyState>
      </div>
    );
  if (!top.data)
    return top.error ? (
      <ErrorBanner>{top.error.message}</ErrorBanner>
    ) : (
      <div className={panelClass}>
        <SkeletonLines rows={6} />
      </div>
    );
  const { titles, processes } = top.data;
  const command = titles.length - 1;
  return (
    <div className="space-y-4">
      <NotRefreshed error={top.error} at={top.dataUpdatedAt} />
      <section className={panelClass}>
        <TableFrame stackBelow={640}>
          <table className={table.table}>
            <caption className="sr-only">Processes</caption>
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
                    <td
                      key={j}
                      data-line={j === command ? "1" : PS_FACTS.has(titles[j]) ? "2" : undefined}
                      data-grow={j === command ? "" : undefined}
                      className={`${table.td} font-mono text-code ${j === command ? "[overflow-wrap:anywhere]" : "whitespace-nowrap text-muted"}`}
                    >
                      {j !== command && <span className="hidden font-sans in-data-stacked:inline">{titles[j]} </span>}
                      {v}
                    </td>
                  ))}
                </tr>
              ))}
              {processes.length === 0 && <TableMessage cols={Math.max(1, titles.length)}>No processes.</TableMessage>}
            </tbody>
          </table>
        </TableFrame>
      </section>
    </div>
  );
}
