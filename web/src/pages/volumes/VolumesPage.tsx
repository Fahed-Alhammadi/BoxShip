import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useSearchParams } from "react-router";
import { ApiError } from "../../api/client";
import { shortVolumeName, useVolumes, volumeApi, volumesKey, type VolumeSummary } from "../../api/volumes";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { KeyValueEditor, toRecord, type KeyValue } from "../../components/KeyValueEditor";
import { Badge, Button, ErrorBanner, inputClass } from "../../components/ui";
import { formatBytes, formatDate } from "../../format";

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

  const needle = search.trim().toLowerCase();
  const rows = (list.data ?? []).filter((v) => {
    const used = v.usedBy.length > 0;
    if (useFilter === "used" && !used) return false;
    if (useFilter === "unused" && used) return false;
    return !needle || [v.name, v.driver, ...v.usedBy].some((f) => f.toLowerCase().includes(needle));
  });
  const page = `/hosts/${encodeURIComponent(hostId)}/volumes`;

  return (
    <section className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-base font-semibold">Volumes</h2>
          <Button variant="primary" onClick={() => setCreating(true)}>
            Create volume
          </Button>
          <Button onClick={() => setPruning(true)}>Prune</Button>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <div role="group" aria-label="Filter by use" className="inline-flex overflow-hidden rounded-md border border-line">
            {USE_FILTERS.map((f) => (
              <button
                key={f}
                type="button"
                aria-pressed={useFilter === f}
                onClick={() => setUse(f)}
                className={`cursor-pointer px-2.5 py-1 text-xs font-medium ${
                  useFilter === f ? "bg-accent text-accent-fg" : "bg-surface text-fg hover:bg-idle-bg"
                }`}
              >
                {f === "all" ? "All" : f === "used" ? "In use" : "Unused"}
              </button>
            ))}
          </div>
          <input
            type="search"
            aria-label="Search volumes"
            placeholder="Search name, driver, container…"
            className={`${inputClass} w-64 max-w-full`}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
      </div>

      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {notice && (
        <p role="status" className="text-sm text-muted">
          {notice}
        </p>
      )}

      <div className="overflow-x-auto rounded-lg border border-line bg-surface">
        <table className="w-full min-w-[40rem] text-left text-sm">
          <thead className="border-b border-line text-xs text-muted uppercase">
            <tr>
              <th className="px-3 py-2 font-medium">Name</th>
              <th className="px-3 py-2 font-medium">Driver</th>
              <th className="px-3 py-2 font-medium">Created</th>
              <th className="px-3 py-2 font-medium">Used by</th>
              <th className="px-3 py-2 font-medium">Actions</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((v) => (
              <tr key={v.name} className="border-b border-line last:border-0 hover:bg-bg">
                <td className="px-3 py-2 font-medium">
                  <Link
                    to={`${page}/${encodeURIComponent(v.name)}`}
                    title={v.name}
                    className="font-mono text-xs break-all hover:text-accent hover:underline"
                  >
                    {shortVolumeName(v)}
                  </Link>
                  {v.anonymous && (
                    <span className="ml-2">
                      <Badge tone="idle">Anonymous</Badge>
                    </span>
                  )}
                </td>
                <td className="px-3 py-2">{v.driver}</td>
                <td className="px-3 py-2 text-muted">{formatDate(v.created)}</td>
                <td className="px-3 py-2">
                  {v.usedBy.length > 0 ? (
                    <span>In use by {v.usedBy.join(", ")}</span>
                  ) : (
                    <span className="text-muted">Unused</span>
                  )}
                </td>
                <td className="px-3 py-2">
                  <Button
                    variant="danger"
                    disabled={remove.isPending}
                    onClick={() => {
                      setForce(false);
                      setRemoveTarget(v);
                    }}
                  >
                    Remove
                  </Button>
                </td>
              </tr>
            ))}
            {list.isSuccess && rows.length === 0 && (
              <tr>
                <td colSpan={5} className="px-3 py-6 text-center text-muted">
                  No volumes to show.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {creating && <CreateVolumeDialog hostId={hostId} onClose={() => setCreating(false)} />}
      {pruning && <PruneDialog hostId={hostId} onClose={() => setPruning(false)} onDone={setNotice} />}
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
