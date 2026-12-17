import { useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useSearchParams } from "react-router";
import { exportUrl, imagesKey, pruneImages, removeImage, tagImage, useImages, type ImageSummary } from "../../api/images";
import { useUpdateIndex } from "../../api/updates";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { ImportDialog } from "../../components/ImportDialog";
import { PullDialog } from "../../components/PullDialog";
import { BulkBar, SelectAllCell, SelectCell, useBulk, useSelection } from "../../components/Selection";
import { RollbackImageChip } from "../../components/updates/RollbackImageChip";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { Download, FileDown, Hammer, Tag, Trash2, Upload, Package } from "lucide-react";
import { Badge, Button, ButtonLink, ErrorBanner, IconButton, PageHeader, FilterSelect, SearchField, SortTh, sortRows, useSort, inputClass, iconButtonClass, table, TableMessage, Notice, When, WrappingRef } from "../../components/ui";
import { formatBytes, shortId } from "../../format";
import { ResourceIcon } from "../../components/ResourceIcon";

const FILTERS = [
  { id: "all", label: "All images" },
  { id: "inUse", label: "In use" },
  { id: "unused", label: "Unused" },
  { id: "dangling", label: "Dangling" },
] as const;
type Filter = (typeof FILTERS)[number]["id"];
const NOUN = ["image", "images"] as const;

function matches(img: ImageSummary, f: Filter): boolean {
  switch (f) {
    case "inUse":
      return img.inUse;
    case "unused":
      return !img.inUse;
    case "dangling":
      return img.dangling;
    default:
      return true;
  }
}

/** First tag, or "<none>" for a dangling image. */
function imageName(img: Pick<ImageSummary, "repoTags">): string {
  return img.repoTags[0] ?? "<none>";
}

function UsageBadge({ img }: { img: ImageSummary }) {
  if (img.inUse) return <Badge tone="ok">In use ({img.containers})</Badge>;
  if (img.dangling) return <Badge tone="warn">Dangling</Badge>;
  return <Badge tone="idle">Unused</Badge>;
}

type Dialog =
  | { kind: "pull" }
  | { kind: "import" }
  | { kind: "prune"; all: boolean }
  | { kind: "tag"; image: ImageSummary; ref: string }
  | { kind: "remove"; image: ImageSummary; force: boolean };

/** Image list with Pull, Build, Import and Prune (M2 plan Tasks 10-12). */
export function ImagesPage() {
  const { hostId = "" } = useParams();
  const queryClient = useQueryClient();
  const list = useImages(hostId);
  const updateIndex = useUpdateIndex(hostId);
  const [filter, setFilter] = useState<Filter>("all");
  const [search, setSearch] = useState("");
  const [params, setParams] = useSearchParams();
  // `?pull=1` (the empty container list links here) opens the Pull dialog.
  const [dialog, setDialog] = useState<Dialog | null>(() => (params.get("pull") === "1" ? { kind: "pull" } : null));
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const page = `/hosts/${encodeURIComponent(hostId)}/images`;
  const refresh = () => queryClient.invalidateQueries({ queryKey: imagesKey(hostId) });

  const mutation = useMutation({
    mutationFn: async (d: Dialog): Promise<string> => {
      switch (d.kind) {
        case "prune": {
          const r = await pruneImages(hostId, d.all);
          const n = r.deleted?.length ?? 0;
          return `Removed ${n} ${n === 1 ? "image" : "images"}, reclaimed ${formatBytes(r.spaceReclaimed)}.`;
        }
        case "tag":
          await tagImage(hostId, d.image.id, d.ref.trim());
          return `Tagged ${shortId(d.image.id)} as ${d.ref.trim()}.`;
        case "remove": {
          const r = await removeImage(hostId, d.image.id, { force: d.force });
          return r.deleted.length > 0 ? `Removed ${imageName(d.image)}.` : `Untagged ${r.untagged.join(", ")}.`;
        }
        default:
          return "";
      }
    },
    onMutate: () => {
      setError(null);
      setNotice(null);
    },
    onSuccess: (msg) => setNotice(msg || null),
    onError: (err) => setError(err.message),
    onSettled: refresh,
  });

  const [sort, onSort] = useSort<"image" | "usage" | "created" | "size">(["usage", "created", "size"]);
  const visible = useMemo(() => {
    const needle = search.trim().toLowerCase();
    const rows = (list.data ?? []).filter(
      (img) =>
        matches(img, filter) &&
        (!needle || img.id.toLowerCase().includes(needle) || img.repoTags.some((t) => t.toLowerCase().includes(needle))),
    );
    return sortRows(rows, sort, {
      image: (i) => i.repoTags[0] ?? "\uffff",
      usage: (i) => i.containers,
      created: (i) => i.created,
      size: (i) => i.size,
    });
  }, [list.data, filter, search, sort]);

  const largest = Math.max(1, ...visible.map((i) => i.size));
  const selection = useSelection(useMemo(() => visible.map((i) => i.id), [visible]));
  const bulk = useBulk(
    selection,
    NOUN,
    (o) => {
      setNotice(o.notice);
      setError(o.error);
    },
    refresh,
  );
  const chosen = visible.filter((i) => selection.has(i.id));
  const [bulkRemove, setBulkRemove] = useState<{ force: boolean } | null>(null);
  const busy = mutation.isPending || bulk.busy;

  function confirm(d: Dialog) {
    setDialog(null);
    mutation.mutate(d);
  }

  return (
    <section className="space-y-3">
      <PageHeader
        title="Images"
        description={list.data ? `${list.data.length} images, ${formatBytes(list.data.reduce((n, i) => n + i.size, 0))} in total` : undefined}
        actions={
          <>
            <Button onClick={() => setDialog({ kind: "prune", all: false })}>Prune</Button>
            <Button onClick={() => setDialog({ kind: "import" })}>
              <Upload aria-hidden="true" />
              Import
            </Button>
            <ButtonLink to={`${page}/build`}>
              <Hammer aria-hidden="true" />
              Build
            </ButtonLink>
            <Button variant="primary" onClick={() => setDialog({ kind: "pull" })}>
              <Download aria-hidden="true" />
              Pull
            </Button>
          </>
        }
      />
      <div className="flex flex-wrap items-center gap-3">
        <SearchField label="Search images" placeholder="Search tag or ID…" value={search} onChange={setSearch} />
        <FilterSelect
          label="Filter images"
          options={FILTERS.map((f) => ({ ...f, count: (list.data ?? []).filter((img) => matches(img, f.id)).length }))}
          value={filter}
          onChange={setFilter}
        />
      </div>

      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {notice && (
        <Notice>
          {notice}
        </Notice>
      )}

      <BulkBar selection={selection} noun={NOUN} progress={bulk.progress}>
        <Button variant="danger" onClick={() => setBulkRemove({ force: false })}>
          <Trash2 aria-hidden="true" />
          Remove
        </Button>
      </BulkBar>

      <div className={table.wrap}>
        <table className={`${table.table} min-w-[44rem]`}>
          <thead className={table.head}>
            <tr>
              <SelectAllCell selection={selection} noun="images" disabled={bulk.busy} />
              <SortTh label="Image" k="image" sort={sort} onSort={onSort} />
              <SortTh label="Usage" k="usage" sort={sort} onSort={onSort} />
              <SortTh label="Created" k="created" sort={sort} onSort={onSort} />
              <SortTh label="Size" k="size" sort={sort} onSort={onSort} right />
              <th className={`${table.th} text-right`}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {visible.map((img) => {
              const detail = `${page}/${encodeURIComponent(img.id)}`;
              const name = imageName(img);
              return (
                <tr key={img.id} className={`${table.row} ${selection.has(img.id) ? "bg-accent-soft/50" : ""}`}>
                  <SelectCell selection={selection} id={img.id} name={name === "<none>" ? shortId(img.id) : name} />
                  <td className="max-w-[28rem] px-4 py-2">
                    <div className="flex items-center gap-2.5">
                    <ResourceIcon kind="image" size="sm" />
                    <div className="min-w-0">
                    <div className="flex min-w-56 flex-wrap items-center gap-x-2 gap-y-0.5">
                      <Link
                        to={detail}
                        className={`font-mono text-code font-medium [overflow-wrap:anywhere] hover:text-accent hover:underline ${img.repoTags.length ? "text-fg" : "text-muted"}`}
                      >
                        <WrappingRef text={name} />
                      </Link>
                      {img.repoTags.length > 1 && (
                        <span
                          className="rounded border border-line bg-surface-2 px-1.5 text-xs text-muted"
                          title={img.repoTags.slice(1).join("\n")}
                        >
                          +{img.repoTags.length - 1}
                        </span>
                      )}
                      <UpdateBadge hostId={hostId} targets={updateIndex.byImage.get(img.id)} />
                      <RollbackImageChip repoTags={img.repoTags} />
                    </div>
                    <div className="font-mono text-xs text-muted">{shortId(img.id)}</div>
                    </div>
                    </div>
                  </td>
                  <td className="px-4 py-2 whitespace-nowrap">
                    <UsageBadge img={img} />
                  </td>
                  <td className="px-4 py-2 whitespace-nowrap text-muted">
                    <When iso={img.created} day />
                  </td>
                  <td className="px-4 py-2 text-right whitespace-nowrap tabular-nums">
                    {formatBytes(img.size)}
                    {/* How big this image is next to the largest one listed. */}
                    <div aria-hidden="true" className="mt-1 ml-auto h-1 w-20 overflow-hidden rounded-full bg-line">
                      <div className="ml-auto h-full rounded-full bg-accent/60" style={{ width: `${Math.max(3, Math.round((img.size / largest) * 100))}%` }} />
                    </div>
                  </td>
                  <td className="px-4 py-1">
                    <div className="flex items-center justify-end gap-0.5">
                      <IconButton label={`Tag ${name}`} onClick={() => setDialog({ kind: "tag", image: img, ref: "" })}>
                        <Tag aria-hidden="true" />
                      </IconButton>
                      <a
                        href={exportUrl(hostId, img.id)}
                        download
                        aria-label={`Export ${name}`}
                        title="Export"
                        className={iconButtonClass()}
                      >
                        <FileDown aria-hidden="true" className="size-4" />
                      </a>
                      <IconButton
                        tone="danger"
                        label={`Remove ${name}`}
                        disabled={busy}
                        onClick={() => setDialog({ kind: "remove", image: img, force: false })}
                      >
                        <Trash2 aria-hidden="true" />
                      </IconButton>
                    </div>
                  </td>
                </tr>
              );
            })}
            {list.isSuccess && visible.length === 0 && (
              <TableMessage cols={6} icon={<Package />}>
{list.data.length === 0 ? "No images on this host yet." : "No images match. Clear the search or the filter."}
</TableMessage>
            )}
            {list.isPending && (
              <TableMessage cols={6} loading />
            )}
          </tbody>
        </table>
      </div>

      {bulkRemove && (
        <ConfirmDialog
          title={`Remove ${chosen.length} ${chosen.length === 1 ? "image" : "images"}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setBulkRemove(null)}
          onConfirm={() => {
            const force = bulkRemove.force;
            setBulkRemove(null);
            void bulk.run("Removing", "Removed", chosen, imageName, (i) => removeImage(hostId, i.id, { force }));
          }}
        >
          <p>These images and their tags will be deleted:</p>
          <p className="font-mono text-code break-all text-fg">
            {chosen.map((i) => (i.repoTags[0] ? i.repoTags[0] : shortId(i.id))).join(", ")}
          </p>
          {chosen.some((i) => i.inUse) && (
            <p>Some are used by containers. A running container always blocks removal; stopped ones need force.</p>
          )}
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={bulkRemove.force} onChange={(e) => setBulkRemove({ force: e.target.checked })} />
            Force
          </label>
        </ConfirmDialog>
      )}

      {dialog?.kind === "pull" && (
        <PullDialog
          hostId={hostId}
          onClose={() => {
            setDialog(null);
            if (params.has("pull")) {
              setParams(
                (p) => {
                  const n = new URLSearchParams(p);
                  n.delete("pull");
                  return n;
                },
                { replace: true },
              );
            }
          }}
        />
      )}
      {dialog?.kind === "import" && <ImportDialog hostId={hostId} onClose={() => setDialog(null)} />}

      {dialog?.kind === "prune" && (
        <ConfirmDialog
          title="Prune images?"
          confirmLabel="Prune"
          danger
          onCancel={() => setDialog(null)}
          onConfirm={() => confirm(dialog)}
        >
          <fieldset className="space-y-1">
            <legend className="sr-only">What to remove</legend>
            <label className="flex items-center gap-2">
              <input type="radio" name="prune" checked={!dialog.all} onChange={() => setDialog({ kind: "prune", all: false })} />
              Dangling images only (no tag, not used)
            </label>
            <label className="flex items-center gap-2">
              <input type="radio" name="prune" checked={dialog.all} onChange={() => setDialog({ kind: "prune", all: true })} />
              All unused images (no container uses them)
            </label>
          </fieldset>
          <p>
            {dialog.all
              ? "Every image that no container uses is deleted, tagged or not. You can pull them again later."
              : "Untagged images that no container uses are deleted."}
          </p>
        </ConfirmDialog>
      )}

      {dialog?.kind === "tag" && (
        <ConfirmDialog
          title={`Tag ${imageName(dialog.image)}`}
          confirmLabel="Add tag"
          onCancel={() => setDialog(null)}
          onConfirm={() => dialog.ref.trim() && confirm(dialog)}
        >
          <label className="block space-y-1">
            <span>New tag</span>
            <input
              className={`${inputClass} w-full font-mono`}
              placeholder="myrepo/app:1.0"
              value={dialog.ref}
              onChange={(e) => setDialog({ ...dialog, ref: e.target.value })}
              autoComplete="off"
              spellCheck={false}
            />
          </label>
          <p>Without a tag part, “latest” is used.</p>
        </ConfirmDialog>
      )}

      {dialog?.kind === "remove" && (
        <ConfirmDialog
          title={`Remove ${imageName(dialog.image)}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setDialog(null)}
          onConfirm={() => confirm(dialog)}
        >
          <p>
            The image {shortId(dialog.image.id)}
            {dialog.image.repoTags.length > 0 && <> and its tags {dialog.image.repoTags.join(", ")}</>} will be deleted.
          </p>
          {(dialog.image.inUse || dialog.image.repoTags.length > 1) && (
            <>
              {dialog.image.inUse && (
                <p>
                  {dialog.image.containers === 1 ? "1 container uses" : `${dialog.image.containers} containers use`} this
                  image. A running container always blocks removal; stopped ones need force.
                </p>
              )}
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={dialog.force}
                  onChange={(e) => setDialog({ ...dialog, force: e.target.checked })}
                />
                Force
              </label>
            </>
          )}
        </ConfirmDialog>
      )}
    </section>
  );
}
