import { useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router";
import { api, ApiError } from "../../api/client";
import { hostPath, useHost } from "../../api/hosts";
import { useActionsBlocked } from "../../api/live";
import { networkApi, networksKey, useNetwork, type NetworkDetail, type NetworkEndpoint } from "../../api/networks";
import { isSelfContainer, type RawContainer } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { NotFound } from "../../components/LoadFailed";
import { DetailState, isGone } from "../../components/DetailState";
import { JsonView } from "../../components/JsonView";
import { TableFrame } from "../../components/TableFrame";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { useMounted } from "../../components/useMounted";
import { Link2, Trash2 } from "lucide-react";
import {
  Badge,
  Button,
  Card,
  DetailHeader,
  ErrorBanner,
  Facts,
  FormRow,
  inputClass,
  panelClass,
  Pending,
  SkeletonLines,
  table,
  When,
} from "../../components/ui";
import { toast } from "../../toast";
import { shortId } from "../../format";

const TABS = [
  { id: "info", label: "Overview" },
  { id: "inspect", label: "Inspect" },
] as const;
type TabId = (typeof TABS)[number]["id"];

const mono = "font-mono text-code [overflow-wrap:anywhere]";

/** Name and value pairs in a card of their own; nothing when there are none. */
function MapCard({ title, map }: { title: string; map: Record<string, string> | null | undefined }) {
  const entries = Object.entries(map ?? {}).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return null;
  return (
    <Card title={title}>
      <Facts rows={entries.map(([k, v]) => [k, <span className={mono}>{v}</span>])} />
    </Card>
  );
}

/** Fields whose error shows under them. */
const FIELDS = new Set(["container", "ipv4"]);

function ConnectForm({ hostId, network, blocked }: { hostId: string; network: NetworkDetail; blocked: string }) {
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
      {error && !FIELDS.has(error.field ?? "") && !error.field?.startsWith("aliases") && (
        <ErrorBanner onDismiss={() => setError(null)}>{error.message}</ErrorBanner>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <FormRow label="Container" className="sm:col-span-2" error={error?.field === "container" && error.message}>
          {(f) => (
            <select {...f} className={`${inputClass} w-full`} value={container} onChange={(e) => setContainer(e.target.value)}>
              <option value="">Choose…</option>
              {choices.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name} ({c.state})
                </option>
              ))}
            </select>
          )}
        </FormRow>
        <FormRow label="Aliases" optional error={error?.field?.startsWith("aliases") && error.message}>
          {(f) => (
            <input {...f} className={`${inputClass} w-full`} value={aliases} placeholder="db, cache" onChange={(e) => setAliases(e.target.value)} />
          )}
        </FormRow>
        <FormRow label="IPv4 address" optional error={error?.field === "ipv4" && error.message}>
          {(f) => (
            <input
              {...f}
              className={`${inputClass} w-full`}
              value={ipv4}
              placeholder={network.subnets?.[0]?.subnet ? `inside ${network.subnets[0].subnet}` : ""}
              onChange={(e) => setIpv4(e.target.value)}
            />
          )}
        </FormRow>
      </div>
      <Button type="submit" variant="primary" disabled={!container || connect.isPending || blocked !== ""} title={blocked || undefined}>
        <Link2 aria-hidden="true" />
        {connect.isPending ? "Connecting…" : "Connect"}
      </Button>
    </form>
  );
}

function Endpoints({ hostId, network, blocked }: { hostId: string; network: NetworkDetail; blocked: string }) {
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
        <div className="p-4">
          <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>
        </div>
      )}
      {network.endpoints.length === 0 ? (
        <p className="px-4 py-3 text-sm text-muted">No containers are connected.</p>
      ) : (
        <TableFrame>
          <table className={table.table}>
            <thead className={table.head}>
              <tr>
                <th className={table.th}>Container</th>
                <th className={table.th}>Address</th>
                <th className={table.th}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {network.endpoints.map((ep) => {
                const name = ep.name || shortId(ep.id);
                const leaving = disconnect.isPending && disconnect.variables.id === ep.id;
                return (
                  <tr key={ep.id} className={table.row}>
                    <td className={`${table.td} w-full max-w-28`}>
                      <Link to={`${containersPage}/${encodeURIComponent(ep.id)}`} title={name} className={`block truncate ${table.name}`}>
                        {name}
                      </Link>
                    </td>
                    <td className={`${table.td} font-mono text-xs whitespace-nowrap text-muted`}>
                      {[ep.ipv4, ep.ipv6].filter(Boolean).map((a) => (
                        <div key={a}>{a}</div>
                      ))}
                      {!ep.ipv4 && !ep.ipv6 && "no address"}
                    </td>
                    <td className="h-10 py-1 pr-2 pl-1 text-right">
                      {isSelfContainer(host, ep.id) ? (
                        // The server refuses this too: it could cut off the UI.
                        <span className="pr-2">
                          <Badge tone="idle">BoxShip</Badge>
                        </span>
                      ) : leaving ? (
                        <span className="pr-2">
                          <Pending>Disconnecting…</Pending>
                        </span>
                      ) : (
                        <Button variant="danger" title={blocked || undefined} onClick={() => setTarget(ep)} disabled={disconnect.isPending || blocked !== ""}>
                          Disconnect
                        </Button>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableFrame>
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

/** Network detail: Overview, connect/disconnect, Inspect (M2 plan Task 13). */
export function NetworkDetailPage() {
  const { hostId = "", networkId = "" } = useParams();
  const navigate = useNavigate();
  const q = useNetwork(hostId, networkId);
  const [tab, setTab] = useTabParam<TabId>(TABS.map((t) => t.id));
  const [removing, setRemoving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const qc = useQueryClient();
  const list = `/hosts/${encodeURIComponent(hostId)}/networks`;
  const { host } = useHost(hostId);
  const away = useActionsBlocked(host);
  const mounted = useMounted();
  const remove = useMutation({
    mutationFn: (v: { id: string; name: string }) => networkApi.remove(hostId, v.id),
    onMutate: () => setError(null),
    onSuccess: (_d, v) => {
      toast(`Removed the network ${v.name}.`);
      if (mounted.current && v.id === networkId) navigate(list);
      void qc.invalidateQueries({ queryKey: networksKey(hostId) });
    },
    onError: (e, v) => {
      if (mounted.current && v.id === networkId) setError(e.message);
      else toast(`Could not remove the network ${v.name}: ${e.message}`, { tone: "bad" });
    },
  });

  if (q.error && !q.data) return <NotFound q={q} kind="network" back={{ to: list, label: "Networks" }} all="All networks" />;
  const n = q.data;
  const gone = isGone(q);
  const blocked = gone ? "The network was removed" : away;
  const none = n ? [Object.keys(n.options ?? {}).length === 0 && "options", Object.keys(n.labels ?? {}).length === 0 && "labels"].filter(Boolean).join(" or ") : "";
  return (
    <section className="space-y-4">
      <DetailHeader
        sticky
        oneAction
        back={{ to: list, label: "Networks" }}
        title={n?.name ?? shortId(networkId)}
        badges={
          n && (
            <>
              {gone && <Badge tone="idle">Removed</Badge>}
              {n.predefined && <Badge tone="idle">Built-in</Badge>}
            </>
          )
        }
        subtitle={
          <>
            {n && `Driver ${n.driver}, `}
            <span className="font-mono text-code">{shortId(n?.id ?? networkId)}</span>
          </>
        }
        actions={
          n &&
          !n.predefined &&
          !gone && (
            <Button variant="danger" onClick={() => setRemoving(true)} disabled={remove.isPending || away !== ""} title={away || "Remove"}>
              <Trash2 aria-hidden="true" />
              <span className="max-sm:sr-only">{remove.isPending ? "Removing…" : "Remove"}</span>
            </Button>
          )
        }
      />
      <DetailState q={q} noun="network" list={list} all="All networks" />
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {q.isPending && <SkeletonLines className={panelClass} />}
      {n && (
        <div>
          <Tabs tabs={TABS} active={tab} onChange={setTab} label="Network sections" />
          <TabPanel active={tab}>
            {tab === "info" ? (
              <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-2">
                <div className="min-w-0 space-y-4">
                  <Card title="Details">
                    <Facts
                      known
                      rows={[
                        ...(n.subnets ?? []).flatMap((sn, i, all): [string, ReactNode][] => {
                          const no = all.length > 1 ? ` ${i + 1}` : "";
                          return [
                            [`Subnet${no}`, sn.subnet && <span className={mono}>{sn.subnet}</span>],
                            [`Gateway${no}`, sn.gateway && <span className={mono}>{sn.gateway}</span>],
                            [`IP range${no}`, sn.ipRange && <span className={mono}>{sn.ipRange}</span>],
                          ];
                        }),
                        ["Scope", n.scope],
                        ["Internal", n.internal ? "Yes, no way out of the host" : "No"],
                        ["Attachable", n.attachable ? "Yes" : "No"],
                        ["IPv6", n.enableIPv6 ? "Yes" : "No"],
                        ["Created", n.created && <When iso={n.created} />],
                        ["ID", <span className={mono}>{n.id}</span>],
                      ]}
                    />
                  </Card>
                  <MapCard title="Options" map={n.options} />
                  <MapCard title="Labels" map={n.labels} />
                  {none && <p className="px-1 text-xs text-muted">This network has no {none}.</p>}
                </div>
                <div className="min-w-0 space-y-4">
                  <Card title="Connected containers" actions={<span className="figures text-xs text-muted">{n.endpoints.length}</span>} flush>
                    <Endpoints hostId={hostId} network={n} blocked={blocked} />
                  </Card>
                  <Card title="Connect a container">
                    {n.driver === "host" || n.driver === "null" ? (
                      <p className="text-sm text-muted">Containers join this network only when they are created.</p>
                    ) : (
                      <ConnectForm hostId={hostId} network={n} blocked={blocked} />
                    )}
                  </Card>
                </div>
              </div>
            ) : (
              <Card>
                <JsonView value={n.raw} label="Network inspect" />
              </Card>
            )}
          </TabPanel>
        </div>
      )}
      {removing && n && !gone && (
        <ConfirmDialog
          title={`Remove network ${n.name}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setRemoving(false)}
          onConfirm={() => {
            setRemoving(false);
            remove.mutate({ id: networkId, name: n.name });
          }}
        >
          <p>The network is removed from this host. Containers still connected make the engine refuse.</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
