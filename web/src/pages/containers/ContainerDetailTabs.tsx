import { useState } from "react";
import { Link } from "react-router";
import { useContainerTop, type ContainerInspect } from "../../api/containers";
import { portUrl } from "./portLink";
import { JsonView } from "../../components/JsonView";
import { Eye, EyeOff, Globe } from "lucide-react";
import { Button, Card, ErrorBanner, Facts, table, Loading, TableMessage, When } from "../../components/ui";
import { useContainerRows } from "../../api/metrics";
import { formatPercent, formatRate } from "../../components/charts/scale";
import { Meter } from "../../components/charts/Meter";
import { percentOf } from "../../components/charts/scale";
import { formatBytes, shortId, sentenceCase } from "../../format";

/** Environment values are hidden until asked for: they often hold passwords and keys. */
const MASK = "••••••••";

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
export function InspectTab({ c }: { c: ContainerInspect }) {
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

export function InfoTab({ c, hostId, name, address }: { c: ContainerInspect; hostId: string; name: string; address: string }) {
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

export function ProcessesTab({ hostId, id, running }: { hostId: string; id: string; running: boolean }) {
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
