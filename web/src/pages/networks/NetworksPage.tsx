import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { ApiError } from "../../api/client";
import { useHost } from "../../api/hosts";
import { useActionsBlocked } from "../../api/live";
import {
  NETWORK_DRIVERS,
  networkApi,
  networksKey,
  useNetworks,
  type NetworkCreate,
  type NetworkSummary,
} from "../../api/networks";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { BulkBar, SelectAllCell, SelectCell, useBulk, useSelection } from "../../components/Selection";
import { KeyValueEditor, toRecord, type KeyValue } from "../../components/KeyValueEditor";
import { Plus, Trash2, Network } from "lucide-react";
import { Button, ErrorBanner, inputClass, IconButton, PageHeader, FilterSelect, SearchField, SortTh, sortRows, useSort, TableMessage, table, LineSkeleton, NotRefreshed, panelClass, Pill, Notice } from "../../components/ui";
import { Toolbar } from "../../components/Toolbar";
import { ListHead } from "../../components/ListHead";
import { Pager, usePager } from "../../components/Pager";
import { LoadFailed, useLoadFailed } from "../../components/LoadFailed";
import { TableFrame } from "../../components/TableFrame";
import { useChangedRows } from "../../components/liveRows";
import { useRowFocus } from "../../components/useRowFocus";

const NAME_RE = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/;

interface CreateForm {
  name: string;
  driver: string;
  subnet: string;
  gateway: string;
  ipRange: string;
  internal: boolean;
  attachable: boolean;
  enableIPv6: boolean;
  parent: string;
  options: KeyValue[];
  labels: KeyValue[];
}

const emptyForm: CreateForm = {
  name: "",
  driver: "bridge",
  subnet: "",
  gateway: "",
  ipRange: "",
  internal: false,
  attachable: false,
  enableIPv6: false,
  parent: "",
  options: [],
  labels: [],
};

/** Client-side checks that mirror the server; returns field → message. */
function validateNetworkForm(f: CreateForm): Record<string, string> {
  const errors: Record<string, string> = {};
  if (!NAME_RE.test(f.name)) errors.name = "Use letters, digits, '_', '.' and '-', starting with a letter or digit.";
  if ((f.gateway || f.ipRange) && !f.subnet) errors.subnet = "A gateway or IP range needs a subnet.";
  if (f.driver !== "bridge" && !f.parent.trim()) errors.parent = `${f.driver} needs the host interface (e.g. eth0).`;
  return errors;
}

function toRequest(f: CreateForm): NetworkCreate {
  const options = toRecord(f.options);
  if (f.driver !== "bridge" && f.parent.trim()) options.parent = f.parent.trim();
  return {
    name: f.name.trim(),
    driver: f.driver,
    internal: f.internal,
    attachable: f.attachable,
    enableIPv6: f.enableIPv6,
    ipam: f.subnet.trim()
      ? [{ subnet: f.subnet.trim(), gateway: f.gateway.trim(), ipRange: f.ipRange.trim() }]
      : [],
    options,
    labels: toRecord(f.labels),
  };
}

/** Maps a server field ("ipam[0].gateway", "options.parent") to a form field. */
function formField(field: string | undefined): keyof CreateForm | "form" {
  if (!field) return "form";
  if (field === "name" || field === "driver") return field;
  if (field.endsWith(".subnet")) return "subnet";
  if (field.endsWith(".gateway")) return "gateway";
  if (field.endsWith(".ipRange")) return "ipRange";
  if (field === "options.parent") return "parent";
  return "form";
}

function FieldError({ id, msg }: { id: string; msg?: string }) {
  if (!msg) return null;
  return (
    <p id={id} className="text-xs text-bad">
      {msg}
    </p>
  );
}

function CreateNetworkDialog({ hostId, onClose }: { hostId: string; onClose: () => void }) {
  const qc = useQueryClient();
  const [form, setForm] = useState<CreateForm>(emptyForm);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const set = <K extends keyof CreateForm>(k: K, v: CreateForm[K]) => setForm((f) => ({ ...f, [k]: v }));
  const create = useMutation({
    mutationFn: () => networkApi.create(hostId, toRequest(form)),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: networksKey(hostId) });
      onClose();
    },
    onError: (err) => {
      const field = formField(err instanceof ApiError ? err.field : undefined);
      setErrors({ [field]: err.message });
    },
  });

  function submit() {
    if (create.isPending) return;
    const errs = validateNetworkForm(form);
    setErrors(errs);
    if (Object.keys(errs).length === 0) create.mutate();
  }

  const input = (k: "name" | "subnet" | "gateway" | "ipRange" | "parent", label: string, placeholder = "") => (
    <div className="space-y-1">
      <label className="block space-y-1">
        <span className="block text-sm font-medium text-fg">{label}</span>
        <input
          className={`${inputClass} w-full`}
          value={form[k]}
          placeholder={placeholder}
          aria-invalid={!!errors[k]}
          aria-describedby={errors[k] ? `net-${k}-error` : undefined}
          onChange={(e) => set(k, e.target.value)}
        />
      </label>
      <FieldError id={`net-${k}-error`} msg={errors[k]} />
    </div>
  );

  return (
    <ConfirmDialog
      title="Create network"
      confirmLabel={create.isPending ? "Creating…" : "Create"}
      busy={create.isPending}
      onConfirm={submit}
      onCancel={onClose}
    >
      <div className="-mx-1 max-h-[70vh] space-y-3 overflow-y-auto px-1 pb-1 text-fg">
        {errors.form && <ErrorBanner>{errors.form}</ErrorBanner>}
        {input("name", "Name", "my-network")}
        <div className="space-y-1">
          <label className="block space-y-1">
            <span className="block text-sm font-medium">Driver</span>
            <select className={`${inputClass} w-full`} value={form.driver} onChange={(e) => set("driver", e.target.value)}>
              {NETWORK_DRIVERS.map((d) => (
                <option key={d} value={d}>
                  {d}
                </option>
              ))}
            </select>
          </label>
          <FieldError id="net-driver-error" msg={errors.driver} />
        </div>
        {form.driver !== "bridge" && input("parent", "Parent interface", "eth0")}
        {input("subnet", "Subnet (optional)", "10.10.0.0/24")}
        {input("gateway", "Gateway (optional)", "10.10.0.1")}
        {input("ipRange", "IP range (optional)", "10.10.0.128/25")}
        <div className="flex flex-wrap gap-4 text-sm">
          <label className="flex items-center gap-1.5">
            <input type="checkbox" checked={form.internal} onChange={(e) => set("internal", e.target.checked)} />
            Internal (no outside access)
          </label>
          <label className="flex items-center gap-1.5">
            <input type="checkbox" checked={form.attachable} onChange={(e) => set("attachable", e.target.checked)} />
            Attachable
          </label>
          <label className="flex items-center gap-1.5">
            <input type="checkbox" checked={form.enableIPv6} onChange={(e) => set("enableIPv6", e.target.checked)} />
            IPv6
          </label>
        </div>
        <KeyValueEditor label="Driver options" value={form.options} onChange={(v) => set("options", v)} addLabel="Add driver option" />
        <KeyValueEditor label="Labels" value={form.labels} onChange={(v) => set("labels", v)} addLabel="Add label" />
      </div>
    </ConfirmDialog>
  );
}

function subnetsText(n: NetworkSummary): string {
  const s = (n.subnets ?? []).map((c) => c.subnet).filter(Boolean);
  return s.length ? s.join(", ") : "—";
}

const NOUN = ["network", "networks"] as const;
/** What makes a row count as changed. */
const rowSign = (n: NetworkSummary) => `${n.name}|${n.containers}`;

/** Network list, create and prune (M2 plan Task 13). */
export function NetworksPage() {
  const { hostId = "" } = useParams();
  const qc = useQueryClient();
  const list = useNetworks(hostId);
  const { host } = useHost(hostId);
  const blocked = useActionsBlocked(host);
  const tip = blocked || undefined;
  const changed = useChangedRows(list.data, rowSign);
  const [creating, setCreating] = useState(false);
  const [pruning, setPruning] = useState(false);
  const [removeTarget, setRemoveTarget] = useState<NetworkSummary | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [search, setSearch] = useState("");

  const refresh = () => qc.invalidateQueries({ queryKey: networksKey(hostId) });
  const remove = useMutation({
    mutationFn: (n: NetworkSummary) => networkApi.remove(hostId, n.id),
    onMutate: () => setError(null),
    onError: (e) => setError(e.message),
    onSettled: refresh,
  });
  const prune = useMutation({
    mutationFn: () => networkApi.prune(hostId),
    onMutate: () => setError(null),
    onSuccess: (r) => {
      const n = r.deleted?.length ?? 0;
      setNotice(n === 0 ? "No unused networks to remove." : `Removed ${n} unused network${n === 1 ? "" : "s"}.`);
    },
    onError: (e) => setError(e.message),
    onSettled: refresh,
  });

  const [sort, onSort] = useSort<"name" | "driver" | "scope" | "containers">(["containers"]);
  const [useFilter, setUseFilter] = useState<"all" | "used" | "unused" | "builtin">("all");
  const needle = search.trim().toLowerCase();
  const found = sortRows(
    (list.data ?? []).filter((n) => {
      if (useFilter === "used" && n.containers === 0) return false;
      if (useFilter === "unused" && (n.containers > 0 || n.predefined)) return false;
      if (useFilter === "builtin" && !n.predefined) return false;
      return !needle || [n.name, n.driver, n.id, subnetsText(n)].some((f) => f.toLowerCase().includes(needle));
    }),
    sort,
    { name: (n) => n.name, driver: (n) => n.driver, scope: (n) => n.scope, containers: (n) => n.containers },
  );
  const page = `/hosts/${encodeURIComponent(hostId)}/networks`;
  const pager = usePager(found.length, JSON.stringify([search, useFilter, sort]));
  const rows = found.slice(pager.from, pager.to);
  const rowFocus = useRowFocus(rows.map((n) => n.id));
  // Built-in networks cannot be removed, so they cannot be ticked.
  const selection = useSelection(rows.filter((n) => !n.predefined).map((n) => n.id));
  const bulk = useBulk(
    selection,
    NOUN,
    (o) => {
      setNotice(o.notice);
      setError(o.error);
    },
    refresh,
  );
  const shownText = list.data && found.length !== list.data.length ? `${found.length} of ${list.data.length} shown` : "";
  const chosen = rows.filter((n) => selection.has(n.id));
  const [bulkRemove, setBulkRemove] = useState(false);
  const busy = remove.isPending || bulk.busy || blocked !== "";

  const failed = useLoadFailed(list);

  return (
    <section className="space-y-4">
      <PageHeader
        title="Networks"
        description={list.data ? `${list.data.length} networks` : failed ? undefined : <LineSkeleton />}
      />
      {list.data && <NotRefreshed error={list.error} at={list.dataUpdatedAt} />}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {notice && <Notice onDismiss={() => setNotice(null)}>{notice}</Notice>}

      <section className={panelClass}>
        <ListHead
          icon={Network}
          title="Network list"
          actions={
            <>
              <Button onClick={() => setPruning(true)} disabled={prune.isPending || busy} title={tip}>
                Prune
              </Button>
              <Button variant="primary" disabled={blocked !== ""} title={tip} onClick={() => setCreating(true)}>
                <Plus aria-hidden="true" />
                Create network
              </Button>
            </>
          }
        />
        {failed ? (
          <LoadFailed q={list} what="networks" />
        ) : (
          <>
            <Toolbar
              bulk={
                <BulkBar selection={selection} noun={NOUN} progress={bulk.progress}>
                  <Button variant="danger" disabled={busy} title={tip} onClick={() => setBulkRemove(true)}>
                    <Trash2 aria-hidden="true" />
                    Remove
                  </Button>
                </BulkBar>
              }
              end={
                shownText && (
                  <span role="status" className="figures text-xs text-muted max-sm:sr-only">
                    {shownText}
                  </span>
                )
              }
            >
              <SearchField label="Search networks" placeholder="Search name, driver, subnet…" value={search} onChange={setSearch} />
              <FilterSelect
                label="Show"
                value={useFilter}
                onChange={setUseFilter}
                options={[
                  { id: "all", label: "All networks" },
                  { id: "used", label: "In use" },
                  { id: "unused", label: "Unused" },
                  { id: "builtin", label: "Built-in" },
                ]}
              />
            </Toolbar>
            <TableFrame stackBelow={720}>
              <table className={table.table}>
                <thead className={table.head}>
                  <tr>
                    <SelectAllCell selection={selection} noun="networks" disabled={bulk.busy} />
                    <SortTh label="Name" k="name" sort={sort} onSort={onSort} />
                    <SortTh label="Driver" k="driver" sort={sort} onSort={onSort} />
                    <SortTh label="Scope" k="scope" sort={sort} onSort={onSort} />
                    <th scope="col" className={table.th}>
                      Subnets
                    </th>
                    <SortTh label="Containers" k="containers" sort={sort} onSort={onSort} />
                    <th scope="col" className={table.th}>
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody {...rowFocus}>
                  {rows.map((n) => (
                    <tr
                      key={n.id}
                      data-row={n.id}
                      data-live={changed.has(n.id) || undefined}
                      className={`${table.row} ${selection.has(n.id) ? "bg-accent-soft/50" : ""}`}
                    >
                      <SelectCell selection={selection} id={n.predefined ? undefined : n.id} name={n.name} />
                      <td className={`${table.td} max-w-[26rem] in-data-stacked:max-w-none`} data-line="1" data-grow="">
                        <div className="flex min-w-0 items-center gap-2">
                          <Link to={`${page}/${encodeURIComponent(n.id)}`} data-row-name="" className={`min-w-0 truncate ${table.name}`} title={n.name}>
                            {n.name}
                          </Link>
                          {n.predefined && <Pill>Built-in</Pill>}
                          {n.internal && <Pill>Internal</Pill>}
                        </div>
                      </td>
                      <td className={`${table.td} in-data-stacked:min-w-14`} data-line="2">
                        {n.driver}
                      </td>
                      <td className={`${table.td} text-muted`}>{n.scope}</td>
                      <td className={`${table.td} font-mono text-xs in-data-stacked:truncate`} data-line="2" data-grow="">
                        {subnetsText(n)}
                      </td>
                      <td className={`${table.td} figures in-data-stacked:mr-3`} data-line="2">
                        {n.containers}
                        <span className="hidden in-data-stacked:inline"> {n.containers === 1 ? "container" : "containers"}</span>
                      </td>
                      <td className="h-10 py-1 pr-2 pl-1 text-right" data-line="1">
                        {!n.predefined && (
                          <IconButton tone="danger" label="Remove" disabled={busy} onClick={() => setRemoveTarget(n)}>
                            <Trash2 aria-hidden="true" />
                          </IconButton>
                        )}
                      </td>
                    </tr>
                  ))}
                  {list.isPending && <TableMessage cols={7} loading />}
                  {list.isSuccess && rows.length === 0 && (
                    <TableMessage cols={7} icon={<Network />}>
                      No networks to show.
                    </TableMessage>
                  )}
                </tbody>
              </table>
            </TableFrame>
            <Pager pager={pager} noun="networks" />
          </>
        )}
      </section>

      {creating && <CreateNetworkDialog hostId={hostId} onClose={() => setCreating(false)} />}
      {removeTarget && (
        <ConfirmDialog
          title={`Remove network ${removeTarget.name}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setRemoveTarget(null)}
          onConfirm={() => {
            remove.mutate(removeTarget);
            setRemoveTarget(null);
          }}
        >
          {removeTarget.containers > 0 ? (
            <p>
              {removeTarget.containers} container{removeTarget.containers === 1 ? " is" : "s are"} still connected. Disconnect them first, or the
              engine refuses.
            </p>
          ) : (
            <p>The network is removed from this host.</p>
          )}
        </ConfirmDialog>
      )}
      {bulkRemove && (
        <ConfirmDialog
          title={`Remove ${chosen.length} ${chosen.length === 1 ? "network" : "networks"}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setBulkRemove(false)}
          onConfirm={() => {
            setBulkRemove(false);
            void bulk.run(
              "Removing",
              "Removed",
              chosen,
              (n) => n.name,
              (n) => networkApi.remove(hostId, n.id),
            );
          }}
        >
          <p>These networks are removed from this host:</p>
          <p className="font-mono text-code break-all text-fg">{chosen.map((n) => n.name).join(", ")}</p>
          {chosen.some((n) => n.containers > 0) && (
            <p>Some still have containers connected. The engine refuses those until the containers are disconnected.</p>
          )}
        </ConfirmDialog>
      )}
      {pruning && (
        <ConfirmDialog
          title="Remove unused networks?"
          confirmLabel="Prune"
          danger
          onCancel={() => setPruning(false)}
          onConfirm={() => {
            setPruning(false);
            setNotice(null);
            prune.mutate();
          }}
        >
          <p>Every network that no container uses is removed. Built-in networks (bridge, host, none) are kept.</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
