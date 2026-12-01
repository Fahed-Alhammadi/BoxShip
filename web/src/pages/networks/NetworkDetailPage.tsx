import { useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router";
import { api, ApiError } from "../../api/client";
import { hostPath, useHost } from "../../api/hosts";
import { networkApi, networksKey, useNetwork, type NetworkDetail, type NetworkEndpoint } from "../../api/networks";
import { isSelfContainer, type RawContainer } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { JsonView } from "../../components/JsonView";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Badge, Button, ErrorBanner, inputClass } from "../../components/ui";
import { formatDate, shortId } from "../../format";

const TABS = [
  { id: "info", label: "Info" },
  { id: "inspect", label: "Inspect" },
] as const;
type TabId = (typeof TABS)[number]["id"];

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v || "—"}</dd>
        </div>
      ))}
    </dl>
  );
}

function Card({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-2 rounded-lg border border-line bg-surface p-4">
      <h3 className="text-sm font-semibold">{title}</h3>
      {children}
    </section>
  );
}

function MapList({ map }: { map: Record<string, string> | null | undefined }) {
  const entries = Object.entries(map ?? {}).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return <p className="text-sm text-muted">None.</p>;
  return <Facts rows={entries.map(([k, v]) => [k, <span className="font-mono text-xs">{v}</span>])} />;
}

function ConnectForm({ hostId, network }: { hostId: string; network: NetworkDetail }) {
  const qc = useQueryClient();
  const containers = useQuery({
    queryKey: ["containers", hostId],
    queryFn: () => api.get<RawContainer[]>(`${hostPath(hostId)}/containers?all=1`),
  });
  const [container, setContainer] = useState("");
  const [aliases, setAliases] = useState("");
  const [ipv4, setIpv4] = useState("");
  const [error, setError] = useState<{ field?: string; message: string } | null>(null);
  const attached = new Set(network.endpoints.map((e) => e.id));
  const choices = (containers.data ?? []).filter((c) => !attached.has(c.id));

  const connect = useMutation({
    mutationFn: () =>
      networkApi.connect(hostId, network.id, {
        container,
        aliases: aliases.split(/[\s,]+/).filter(Boolean),
        ipv4: ipv4.trim(),
        ipv6: "",
      }),
    onMutate: () => setError(null),
    onSuccess: () => {
      setContainer("");
      setAliases("");
      setIpv4("");
      void qc.invalidateQueries({ queryKey: networksKey(hostId) });
    },
    onError: (e) => setError({ field: e instanceof ApiError ? e.field : undefined, message: e.message }),
  });

  return (
    <form
      className="space-y-2"
      onSubmit={(e) => {
        e.preventDefault();
        if (container) connect.mutate();
      }}
    >
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error.message}</ErrorBanner>}
      <div className="grid gap-2 sm:grid-cols-3">
        <label className="space-y-1">
          <span className="text-xs font-medium">Container</span>
          <select
            className={`${inputClass} w-full`}
            value={container}
            onChange={(e) => setContainer(e.target.value)}
            aria-invalid={error?.field === "container"}
          >
            <option value="">Choose…</option>
            {choices.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name} ({c.state})
              </option>
            ))}
          </select>
        </label>
        <label className="space-y-1">
          <span className="text-xs font-medium">Aliases (optional)</span>
          <input
            className={`${inputClass} w-full`}
            value={aliases}
            placeholder="db, cache"
            onChange={(e) => setAliases(e.target.value)}
            aria-invalid={error?.field?.startsWith("aliases")}
          />
        </label>
        <label className="space-y-1">
          <span className="text-xs font-medium">IPv4 address (optional)</span>
          <input
            className={`${inputClass} w-full`}
            value={ipv4}
            placeholder={network.subnets?.[0]?.subnet ? `inside ${network.subnets[0].subnet}` : ""}
            onChange={(e) => setIpv4(e.target.value)}
            aria-invalid={error?.field === "ipv4"}
          />
        </label>
      </div>
      <Button type="submit" variant="primary" disabled={!container || connect.isPending}>
        Connect
      </Button>
    </form>
  );
}

function Endpoints({ hostId, network }: { hostId: string; network: NetworkDetail }) {
  const qc = useQueryClient();
  const [target, setTarget] = useState<NetworkEndpoint | null>(null);
  const [error, setError] = useState<string | null>(null);
  const disconnect = useMutation({
    mutationFn: (ep: NetworkEndpoint) => networkApi.disconnect(hostId, network.id, ep.id),
    onMutate: () => setError(null),
    onError: (e) => setError(e.message),
    onSettled: () => qc.invalidateQueries({ queryKey: networksKey(hostId) }),
  });
  const { host } = useHost(hostId);
  const containersPage = `/hosts/${encodeURIComponent(hostId)}/containers`;
  return (
    <>
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {network.endpoints.length === 0 ? (
        <p className="text-sm text-muted">No containers are connected.</p>
      ) : (
        <ul className="divide-y divide-line text-sm">
          {network.endpoints.map((ep) => (
            <li key={ep.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
              <span className="min-w-0">
                <Link to={`${containersPage}/${encodeURIComponent(ep.id)}`} className="font-medium hover:text-accent">
                  {ep.name || shortId(ep.id)}
                </Link>
                <span className="ml-2 font-mono text-xs text-muted">
                  {[ep.ipv4, ep.ipv6].filter(Boolean).join(" · ") || "no address"}
                </span>
              </span>
              {isSelfContainer(host, ep.id) ? (
                // The server refuses this too: it could cut off the UI.
                <Badge tone="idle">BoxShip</Badge>
              ) : (
                <Button variant="danger" onClick={() => setTarget(ep)} disabled={disconnect.isPending}>
                  Disconnect
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {target && (
        <ConfirmDialog
          title={`Disconnect ${target.name || shortId(target.id)}?`}
          confirmLabel="Disconnect"
          danger
          onCancel={() => setTarget(null)}
          onConfirm={() => {
            disconnect.mutate(target);
            setTarget(null);
          }}
        >
          <p>The container loses its connection to {network.name}.</p>
        </ConfirmDialog>
      )}
    </>
  );
}

/** Network detail: Info, connect/disconnect, Inspect (M2 plan Task 13). */
export function NetworkDetailPage() {
  const { hostId = "", networkId = "" } = useParams();
  const navigate = useNavigate();
  const q = useNetwork(hostId, networkId);
  const [tab, setTab] = useTabParam<TabId>(TABS.map((t) => t.id));
  const [removing, setRemoving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const qc = useQueryClient();
  const list = `/hosts/${encodeURIComponent(hostId)}/networks`;
  const remove = useMutation({
    mutationFn: () => networkApi.remove(hostId, networkId),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: networksKey(hostId) });
      navigate(list);
    },
    onError: (e) => setError(e.message),
  });

  const n = q.data;
  return (
    <section className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Link to={list} className="text-sm text-muted hover:text-accent">
            Networks ›
          </Link>
          <h2 className="truncate text-base font-semibold">{n?.name ?? networkId}</h2>
          {n?.predefined && <Badge tone="idle">Built-in</Badge>}
        </div>
        {n && !n.predefined && (
          <Button variant="danger" onClick={() => setRemoving(true)} disabled={remove.isPending}>
            Remove
          </Button>
        )}
      </div>
      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {n && (
        <>
          <Tabs tabs={TABS} active={tab} onChange={setTab} label="Network sections" />
          <TabPanel active={tab}>
            {tab === "info" ? (
              <div className="grid gap-3 lg:grid-cols-2">
                <Card title="Network">
                  <Facts
                    rows={[
                      ["ID", <span className="font-mono text-xs break-all">{n.id}</span>],
                      ["Driver", n.driver],
                      ["Scope", n.scope],
                      ["Internal", n.internal ? "Yes" : "No"],
                      ["Attachable", n.attachable ? "Yes" : "No"],
                      ["IPv6", n.enableIPv6 ? "Yes" : "No"],
                      ["Created", formatDate(n.created)],
                    ]}
                  />
                </Card>
                <Card title="Address pools">
                  {(n.subnets ?? []).length === 0 ? (
                    <p className="text-sm text-muted">None.</p>
                  ) : (
                    <ul className="space-y-1 font-mono text-xs">
                      {(n.subnets ?? []).map((s) => (
                        <li key={s.subnet}>
                          {s.subnet}
                          {s.gateway && ` · gateway ${s.gateway}`}
                          {s.ipRange && ` · range ${s.ipRange}`}
                        </li>
                      ))}
                    </ul>
                  )}
                </Card>
                <Card title="Connected containers">
                  <Endpoints hostId={hostId} network={n} />
                </Card>
                <Card title="Connect a container">
                  {n.driver === "host" || n.driver === "null" ? (
                    <p className="text-sm text-muted">Containers join this network only when they are created.</p>
                  ) : (
                    <ConnectForm hostId={hostId} network={n} />
                  )}
                </Card>
                <Card title="Options">
                  <MapList map={n.options} />
                </Card>
                <Card title="Labels">
                  <MapList map={n.labels} />
                </Card>
              </div>
            ) : (
              <JsonView value={n.raw} label="Network inspect" />
            )}
          </TabPanel>
        </>
      )}
      {removing && n && (
        <ConfirmDialog
          title={`Remove network ${n.name}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setRemoving(false)}
          onConfirm={() => {
            setRemoving(false);
            remove.mutate();
          }}
        >
          <p>The network is removed from this host. Containers still connected make the engine refuse.</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
