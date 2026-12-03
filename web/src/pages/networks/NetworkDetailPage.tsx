import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router";
import { api, ApiError } from "../../api/client";
import { hostPath, useHost } from "../../api/hosts";
import { networkApi, networksKey, useNetwork, type NetworkDetail, type NetworkEndpoint } from "../../api/networks";
import { isSelfContainer, type RawContainer } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { JsonView } from "../../components/JsonView";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Link2, Trash2 } from "lucide-react";
import { Badge, Button, Card, DetailHeader, ErrorBanner, Facts, inputClass, table, When } from "../../components/ui";
import { shortId } from "../../format";

const TABS = [
  { id: "info", label: "Info" },
  { id: "inspect", label: "Inspect" },
] as const;
type TabId = (typeof TABS)[number]["id"];

function MapList({ map }: { map: Record<string, string> | null | undefined }) {
  const entries = Object.entries(map ?? {}).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return <p className="text-sm text-muted">None.</p>;
  return <Facts rows={entries.map(([k, v]) => [k, <span className="font-mono text-code break-all">{v}</span>])} />;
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
      className="space-y-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (container) connect.mutate();
      }}
    >
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error.message}</ErrorBanner>}
      <div className="grid gap-3 sm:grid-cols-3">
        <label className="space-y-1.5">
          <span className="block text-sm font-medium">Container</span>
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
        <label className="space-y-1.5">
          <span className="block text-sm font-medium">Aliases (optional)</span>
          <input
            className={`${inputClass} w-full`}
            value={aliases}
            placeholder="db, cache"
            onChange={(e) => setAliases(e.target.value)}
            aria-invalid={error?.field?.startsWith("aliases")}
          />
        </label>
        <label className="space-y-1.5">
          <span className="block text-sm font-medium">IPv4 address (optional)</span>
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
        <Link2 aria-hidden="true" />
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
      {error && (
        <div className="px-4 pb-3">
          <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>
        </div>
      )}
      {network.endpoints.length === 0 ? (
        <p className="px-4 pb-4 text-sm text-muted">No containers are connected.</p>
      ) : (
        <div className="overflow-x-auto border-t border-line">
          <table className={`${table.table} min-w-[32rem]`}>
            <thead className={table.head}>
              <tr>
                <th className={`${table.th} pl-4`}>Container</th>
                <th className={table.th}>Address</th>
                <th className={`${table.th} pr-4 text-right`}>Actions</th>
              </tr>
            </thead>
            <tbody>
              {network.endpoints.map((ep) => (
                <tr key={ep.id} className={table.row}>
                  <td className={`${table.td} pl-4 font-medium`}>
                    <Link to={`${containersPage}/${encodeURIComponent(ep.id)}`} className="text-accent hover:underline">
                      {ep.name || shortId(ep.id)}
                    </Link>
                  </td>
                  <td className={`${table.td} font-mono text-code text-muted`}>
                    {[ep.ipv4, ep.ipv6].filter(Boolean).join(" · ") || "no address"}
                  </td>
                  <td className={`${table.td} py-1.5 pr-4 text-right`}>
                    {isSelfContainer(host, ep.id) ? (
                      // The server refuses this too: it could cut off the UI.
                      <Badge tone="idle">BoxShip</Badge>
                    ) : (
                      <Button variant="danger" onClick={() => setTarget(ep)} disabled={disconnect.isPending}>
                        Disconnect
                      </Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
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
    <section className="space-y-4">
      <DetailHeader
        back={{ to: list, label: "Networks" }}
        title={n?.name ?? networkId}
        badges={
          n && (
            <>
              <Badge tone="idle">{n.driver}</Badge>
              {n.predefined && <Badge tone="idle">Built-in</Badge>}
            </>
          )
        }
        subtitle={n && <span className="font-mono text-code">{shortId(n.id)}</span>}
        actions={
          n &&
          !n.predefined && (
            <Button variant="danger" onClick={() => setRemoving(true)} disabled={remove.isPending}>
              <Trash2 aria-hidden="true" />
              Remove
            </Button>
          )
        }
      />
      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {n && (
        <>
          <Tabs tabs={TABS} active={tab} onChange={setTab} label="Network sections" />
          <TabPanel active={tab}>
            {tab === "info" ? (
              <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-2">
                <Card title="Network">
                  <Facts
                    rows={[
                      ["ID", <span className="font-mono text-code break-all">{n.id}</span>],
                      ["Driver", n.driver],
                      ["Scope", n.scope],
                      ["Internal", n.internal ? "Yes" : "No"],
                      ["Attachable", n.attachable ? "Yes" : "No"],
                      ["IPv6", n.enableIPv6 ? "Yes" : "No"],
                      ["Created", <When iso={n.created} />],
                    ]}
                  />
                </Card>
                <Card title="Address pools">
                  {(n.subnets ?? []).length === 0 ? (
                    <p className="text-sm text-muted">None.</p>
                  ) : (
                    <Facts
                      rows={(n.subnets ?? []).map((sn) => [
                        sn.subnet,
                        <span className="font-mono text-code text-muted">
                          {[sn.gateway && `gateway ${sn.gateway}`, sn.ipRange && `range ${sn.ipRange}`].filter(Boolean).join(" · ") ||
                            "—"}
                        </span>,
                      ])}
                    />
                  )}
                </Card>
                <Card title="Connected containers" flush className="xl:col-span-2">
                  <Endpoints hostId={hostId} network={n} />
                </Card>
                <Card title="Connect a container" className="xl:col-span-2">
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
              <Card>
                <JsonView value={n.raw} label="Network inspect" />
              </Card>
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
