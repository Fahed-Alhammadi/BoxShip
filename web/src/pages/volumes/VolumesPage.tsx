import { Fragment, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useSearchParams } from "react-router";
import { ApiError } from "../../api/client";
import { shortVolumeName, useVolumes, volumeApi, volumesKey, type VolumeSummary } from "../../api/volumes";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { BulkBar, SelectAllCell, SelectCell, useBulk, useSelection } from "../../components/Selection";
import { KeyValueEditor, toRecord, type KeyValue } from "../../components/KeyValueEditor";
import { Plus, Trash2, HardDrive } from "lucide-react";
import { Badge, Button, ErrorBanner, inputClass, IconButton, FilterSelect, PageHeader, SearchField, SortTh, sortRows, useSort, TableMessage, When, table } from "../../components/ui";
import { formatBytes } from "../../format";
import { ResourceIcon } from "../../components/ResourceIcon";

const NAME_RE = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$/;
const USE_FILTERS = ["all", "used", "unused"] as const;
type UseFilter = (typeof USE_FILTERS)[number];

function CreateVolumeDialog({ hostId, onClose }: { hostId: string; onClose: () => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [driver, setDriver] = useState("local");
  const [options, setOptions] = useState<KeyValue[]>([]);
  const [labels, setLabels] = useState<KeyValue[]>([]);
  const [error, setError] = useState<{ field?: string; message: string } | null>(null);
  const create = useMutation({
    mutationFn: () =>
      volumeApi.create(hostId, {
        name: name.trim(),
        driver: driver.trim() || "local",
        driverOpts: toRecord(options),
        labels: toRecord(labels),
      }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: volumesKey(hostId) });
      onClose();
    },
    onError: (e) => setError({ field: e instanceof ApiError ? e.field : undefined, message: e.message }),
  });

  function submit() {
    if (name.trim() && !NAME_RE.test(name.trim())) {
      setError({ field: "name", message: "Use letters, digits, '_', '.' and '-', starting with a letter or digit." });
      return;
    }
    setError(null);
    create.mutate();
  }

  return (
    <ConfirmDialog
      title="Create volume"
      confirmLabel={create.isPending ? "Creating…" : "Create"}
      onConfirm={submit}
      onCancel={onClose}
    >
      <div className="max-h-[70vh] space-y-3 overflow-y-auto pr-1 text-fg">
        {error && !["name", "driver"].includes(error.field ?? "") && <ErrorBanner>{error.message}</ErrorBanner>}
        <div className="space-y-1">
          <label className="block space-y-1">
            <span className="text-xs font-medium">Name (optional)</span>
            <input
              className={`${inputClass} w-full`}
              value={name}
              placeholder="Leave empty for a generated name"
              aria-invalid={error?.field === "name"}
              aria-describedby={error?.field === "name" ? "vol-name-error" : undefined}
              onChange={(e) => setName(e.target.value)}
            />
          </label>
          {error?.field === "name" && (
            <p id="vol-name-error" className="text-xs text-bad">
              {error.message}
            </p>
          )}
        </div>
        <div className="space-y-1">
          <label className="block space-y-1">
            <span className="text-xs font-medium">Driver</span>
            <input
              className={`${inputClass} w-full`}
              value={driver}
              aria-invalid={error?.field === "driver"}
              aria-describedby={error?.field === "driver" ? "vol-driver-error" : undefined}
              onChange={(e) => setDriver(e.target.value)}
            />
          </label>
          {error?.field === "driver" && (
            <p id="vol-driver-error" className="text-xs text-bad">
              {error.message}
            </p>
          )}
        </div>
        <KeyValueEditor label="Driver options" value={options} onChange={setOptions} />
        <KeyValueEditor label="Labels" value={labels} onChange={setLabels} />
      </div>
    </ConfirmDialog>
  );
}

function PruneDialog({ hostId, onClose, onDone }: { hostId: string; onClose: () => void; onDone: (msg: string) => void }) {
  const qc = useQueryClient();
  const [all, setAll] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const prune = useMutation({
    mutationFn: () => volumeApi.prune(hostId, all),
    onSuccess: (r) => {
      const n = r.deleted?.length ?? 0;
      onDone(
        n === 0
          ? "No unused volumes to remove."
          : `Removed ${n} volume${n === 1 ? "" : "s"}, freed ${formatBytes(r.spaceReclaimed)}.`,
      );
      onClose();
    },
    onError: (e) => setError(e.message),
    onSettled: () => qc.invalidateQueries({ queryKey: volumesKey(hostId) }),
  });
  return (
    <ConfirmDialog
      title="Remove unused volumes?"
      confirmLabel={prune.isPending ? "Pruning…" : "Prune"}
      danger
      onCancel={onClose}
      onConfirm={() => prune.mutate()}
    >
      {error && <ErrorBanner>{error}</ErrorBanner>}
      <p>
        By default only <strong>anonymous</strong> volumes that no container uses are removed: the ones the engine created
        without a name.
      </p>
      <label className="flex items-start gap-2 text-fg">
        <input type="checkbox" className="mt-1" checked={all} onChange={(e) => setAll(e.target.checked)} />
        <span>
          Also remove unused <strong>named</strong> volumes. Their data is deleted for good.
        </span>
      </label>
    </ConfirmDialog>
  );
}

const NOUN = ["volume", "volumes"] as const;

/** Volume list, create, remove and prune (M2 plan Task 14). */
export function VolumesPage() {
  const { hostId = "" } = useParams();
  const qc = useQueryClient();
  const list = useVolumes(hostId);
  const [params, setParams] = useSearchParams();
  const raw = params.get("use");
  const useFilter: UseFilter = USE_FILTERS.find((f) => f === raw) ?? "all";
  const [search, setSearch] = useState("");
  const [creating, setCreating] = useState(false);
  const [pruning, setPruning] = useState(false);
  const [removeTarget, setRemoveTarget] = useState<VolumeSummary | null>(null);
  const [force, setForce] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const remove = useMutation({
    mutationFn: (v: { name: string; force: boolean }) => volumeApi.remove(hostId, v.name, v.force),
    onMutate: () => setError(null),
    onError: (e) => setError(e.message),
    onSettled: () => qc.invalidateQueries({ queryKey: volumesKey(hostId) }),
  });

  function setUse(f: UseFilter) {
    setParams(
      (p) => {
        const n = new URLSearchParams(p);
        if (f === "all") n.delete("use");
        else n.set("use", f);
        return n;
      },
      { replace: true },
    );
  }

  const [sort, onSort] = useSort<"name" | "driver" | "created" | "used">(["created", "used"]);
  const needle = search.trim().toLowerCase();
  const rows = sortRows(
    (list.data ?? []).filter((v) => {
      const used = v.usedBy.length > 0;
      if (useFilter === "used" && !used) return false;
      if (useFilter === "unused" && used) return false;
      return !needle || [v.name, v.driver, ...v.usedBy].some((f) => f.toLowerCase().includes(needle));
    }),
    sort,
    { name: (v) => v.name, driver: (v) => v.driver, created: (v) => v.created, used: (v) => v.usedBy.length },
  );
  const page = `/hosts/${encodeURIComponent(hostId)}/volumes`;
  const selection = useSelection(rows.map((v) => v.name));
  const bulk = useBulk(
    selection,
    NOUN,
    (o) => {
      setNotice(o.notice);
      setError(o.error);
    },
    () => qc.invalidateQueries({ queryKey: volumesKey(hostId) }),
  );
  const chosen = rows.filter((v) => selection.has(v.name));
  const [bulkRemove, setBulkRemove] = useState<{ force: boolean } | null>(null);
  const busy = remove.isPending || bulk.busy;

  return (
    <section className="space-y-3">
      <PageHeader
        title="Volumes"
        description={list.data ? `${list.data.length} volumes` : undefined}
        actions={
          <>
            <Button onClick={() => setPruning(true)}>Prune</Button>
            <Button variant="primary" onClick={() => setCreating(true)}>
              <Plus aria-hidden="true" />
              Create volume
            </Button>
          </>
        }
      />
      <div className="flex flex-wrap items-center gap-3">
        <SearchField label="Search volumes" placeholder="Search name, driver, container…" value={search} onChange={setSearch} />
        <FilterSelect
          label="Filter by use"
          options={USE_FILTERS.map((f) => ({ id: f, label: f === "all" ? "All volumes" : f === "used" ? "In use" : "Unused" }))}
          value={useFilter}
          onChange={setUse}
        />
      </div>

      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {notice && (
        <p role="status" className="text-sm text-muted">
          {notice}
        </p>
      )}

      <BulkBar selection={selection} noun={NOUN} progress={bulk.progress}>
        <Button variant="danger" onClick={() => setBulkRemove({ force: false })}>
          <Trash2 aria-hidden="true" />
          Remove
        </Button>
      </BulkBar>

      <div className={table.wrap}>
        <table className={`${table.table} min-w-[40rem]`}>
          <thead className={table.head}>
            <tr>
              <SelectAllCell selection={selection} noun="volumes" disabled={bulk.busy} />
              <SortTh label="Name" k="name" sort={sort} onSort={onSort} />
              <SortTh label="Driver" k="driver" sort={sort} onSort={onSort} />
              <SortTh label="Created" k="created" sort={sort} onSort={onSort} />
              <SortTh label="Used by" k="used" sort={sort} onSort={onSort} />
              <th scope="col" className={`${table.th} text-right`}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((v) => (
              <tr
                key={v.name}
                className={`${table.row} ${selection.has(v.name) ? "bg-accent-soft/50" : ""}`}
              >
                <SelectCell selection={selection} id={v.name} name={shortVolumeName(v)} />
                <td className="px-4 py-2.5 font-medium">
                  <ResourceIcon kind="volume" size="sm" className="mr-2.5 align-middle" />
                  <Link
                    to={`${page}/${encodeURIComponent(v.name)}`}
                    title={v.name}
                    className={`break-all ${table.name} ${v.anonymous ? "font-mono text-code" : ""}`}
                  >
                    {shortVolumeName(v)}
                  </Link>
                  {v.anonymous && (
                    <span className="ml-2">
                      <Badge tone="idle">Anonymous</Badge>
                    </span>
                  )}
                </td>
                <td className="px-4 py-2.5">{v.driver}</td>
                <td className="px-4 py-2.5 text-muted">
                  <When iso={v.created} />
                </td>
                <td className="px-4 py-2.5">
                  {v.usedBy.length > 0 ? (
                    <span>
                      In use by{" "}
                      {v.usedBy.map((name, i) => (
                        <Fragment key={name}>
                          {i > 0 && ", "}
                          <Link to={`/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(name)}`} className="text-accent hover:underline">
                            {name}
                          </Link>
                        </Fragment>
                      ))}
                    </span>
                  ) : (
                    <span className="text-muted">Unused</span>
                  )}
                </td>
                <td className="px-4 py-1.5 text-right">
                  <IconButton
                    tone="danger"
                    label="Remove"
                    disabled={busy}
                    onClick={() => {
                      setForce(false);
                      setRemoveTarget(v);
                    }}
                  >
                    <Trash2 aria-hidden="true" />
                  </IconButton>
                </td>
              </tr>
            ))}
            {list.isSuccess && rows.length === 0 && (
              <TableMessage cols={6} icon={<HardDrive />}>
No volumes to show.
</TableMessage>
            )}
          </tbody>
        </table>
      </div>

      {creating && <CreateVolumeDialog hostId={hostId} onClose={() => setCreating(false)} />}
      {pruning && <PruneDialog hostId={hostId} onClose={() => setPruning(false)} onDone={setNotice} />}
      {bulkRemove && (
        <ConfirmDialog
          title={`Remove ${chosen.length} ${chosen.length === 1 ? "volume" : "volumes"}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setBulkRemove(null)}
          onConfirm={() => {
            const f = bulkRemove.force;
            setBulkRemove(null);
            void bulk.run("Removing", "Removed", chosen, shortVolumeName, (v) => volumeApi.remove(hostId, v.name, f));
          }}
        >
          <p>The data in these volumes is deleted for good:</p>
          <p className="font-mono text-code break-all text-fg">{chosen.map(shortVolumeName).join(", ")}</p>
          {chosen.some((v) => v.usedBy.length > 0) && (
            <p>Some are in use. The engine refuses those until their containers are removed.</p>
          )}
          <label className="flex items-center gap-2 text-fg">
            <input type="checkbox" checked={bulkRemove.force} onChange={(e) => setBulkRemove({ force: e.target.checked })} />
            Force (ignore errors from the volume driver)
          </label>
        </ConfirmDialog>
      )}
      {removeTarget && (
        <ConfirmDialog
          title={`Remove volume ${shortVolumeName(removeTarget)}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setRemoveTarget(null)}
          onConfirm={() => {
            remove.mutate({ name: removeTarget.name, force });
            setRemoveTarget(null);
          }}
        >
          <p>Its data is deleted for good.</p>
          {removeTarget.usedBy.length > 0 && (
            <p>
              In use by {removeTarget.usedBy.join(", ")}: the engine refuses until those containers are removed.
            </p>
          )}
          <label className="flex items-center gap-2 text-fg">
            <input type="checkbox" checked={force} onChange={(e) => setForce(e.target.checked)} />
            Force (ignore errors from the volume driver)
          </label>
        </ConfirmDialog>
      )}
    </section>
  );
}
