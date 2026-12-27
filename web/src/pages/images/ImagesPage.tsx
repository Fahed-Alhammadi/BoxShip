import { useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useSearchParams } from "react-router";
import { exportUrl, imagesKey, pruneImages, removeImage, tagImage, useImages, type ImageSummary } from "../../api/images";
import { useHost } from "../../api/hosts";
import { useActionsBlocked } from "../../api/live";
import { useUpdateIndex } from "../../api/updates";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { ImportDialog } from "../../components/ImportDialog";
import { LoadFailed, useLoadFailed } from "../../components/LoadFailed";
import { PullDialog } from "../../components/PullDialog";
import { BulkBar, SelectAllCell, SelectCell, useBulk, useSelection } from "../../components/Selection";
import { RollbackImageChip } from "../../components/updates/RollbackImageChip";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { Download, FileDown, Hammer, Tag, Trash2, Upload, Package } from "lucide-react";
import { Badge, Button, ButtonLink, ErrorBanner, IconButton, PageHeader, FilterSelect, SearchField, SortTh, sortRows, useSort, inputClass, iconButtonClass, table, TableMessage, Notice, When, LineSkeleton, NotRefreshed, panelClass, Pill } from "../../components/ui";
import { MenuButton, MenuDivider, MenuDownload, RowMenu } from "../../components/RowMenu";
import { Toolbar } from "../../components/Toolbar";
import { ListHead } from "../../components/ListHead";
import { Pager, usePager } from "../../components/Pager";
import { TableFrame } from "../../components/TableFrame";
import { useChangedRows } from "../../components/liveRows";
import { useRowFocus } from "../../components/useRowFocus";
import { formatBytes, shortId } from "../../format";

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

/** What makes a row count as changed. */
const rowSign = (i: ImageSummary) => `${i.repoTags.join()}|${i.containers}`;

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
  const { host } = useHost(hostId);
  const blocked = useActionsBlocked(host);
  const changed = useChangedRows(list.data, rowSign);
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
  const found = useMemo(() => {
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

  const shownText = list.data && found.length !== list.data.length ? `${found.length} of ${list.data.length} shown` : "";
  const largest = Math.max(1, ...found.map((i) => i.size));
  const pager = usePager(found.length, JSON.stringify([search, filter, sort]));
  const visible = useMemo(() => found.slice(pager.from, pager.to), [found, pager.from, pager.to]);
  const ids = useMemo(() => visible.map((i) => i.id), [visible]);
  const selection = useSelection(ids);
  const rowFocus = useRowFocus(ids);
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
  const busy = mutation.isPending || bulk.busy || blocked !== "";
  const tip = blocked || undefined;

  function confirm(d: Dialog) {
    setDialog(null);
    mutation.mutate(d);
  }

  const failed = useLoadFailed(list);

  return (
    <section className="space-y-4">
      <PageHeader
        title="Images"
        description={
          list.data ? (
            `${list.data.length} images, ${formatBytes(list.data.reduce((n, i) => n + i.size, 0))} in total`
          ) : failed ? undefined : (
            <LineSkeleton />
          )
        }
      />
      {list.data && <NotRefreshed error={list.error} at={list.dataUpdatedAt} />}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {notice && <Notice onDismiss={() => setNotice(null)}>{notice}</Notice>}

      <section className={panelClass}>
        <ListHead
          icon={Package}
          title="Image list"
          actions={
            <>
              <Button disabled={busy} title={tip} onClick={() => setDialog({ kind: "prune", all: false })}>
                Prune
              </Button>
              <Button disabled={blocked !== ""} title={tip} onClick={() => setDialog({ kind: "import" })}>
                <Upload aria-hidden="true" />
                Import
              </Button>
              {blocked ? (
                <Button disabled title={tip}>
                  <Hammer aria-hidden="true" />
                  Build
                </Button>
              ) : (
                <ButtonLink to={`${page}/build`}>
                  <Hammer aria-hidden="true" />
                  Build
                </ButtonLink>
              )}
              <Button variant="primary" disabled={blocked !== ""} title={tip} onClick={() => setDialog({ kind: "pull" })}>
                <Download aria-hidden="true" />
                Pull
              </Button>
            </>
          }
        />
        {failed ? (
          <LoadFailed q={list} what="images" />
        ) : (
          <>
            <Toolbar
              bulk={
                <BulkBar selection={selection} noun={NOUN} progress={bulk.progress}>
                  <Button variant="danger" disabled={busy} title={tip} onClick={() => setBulkRemove({ force: false })}>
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
              <SearchField label="Search images" placeholder="Search tag or ID…" value={search} onChange={setSearch} />
              <FilterSelect
                label="Filter images"
                options={FILTERS.map((f) => ({ ...f, count: (list.data ?? []).filter((img) => matches(img, f.id)).length }))}
                value={filter}
                onChange={setFilter}
              />
            </Toolbar>
            <TableFrame stackBelow={720}>
              {(mode) => (
                <table className={table.table}>
                  <thead className={table.head}>
                    <tr>
                      <SelectAllCell selection={selection} noun="images" disabled={bulk.busy} />
                      <SortTh label="Image" k="image" sort={sort} onSort={onSort} />
                      <th className={table.th}>ID</th>
                      <SortTh label="Usage" k="usage" sort={sort} onSort={onSort} />
                      <SortTh label="Created" k="created" sort={sort} onSort={onSort} />
                      <SortTh label="Size" k="size" sort={sort} onSort={onSort} right />
                      <th className={table.th}>
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody {...rowFocus}>
                    {visible.map((img) => {
                      const detail = `${page}/${encodeURIComponent(img.id)}`;
                      const name = imageName(img);
                      return (
                        <tr
                          key={img.id}
                          data-row={img.id}
                          data-live={changed.has(img.id) || undefined}
                          className={`${table.row} ${selection.has(img.id) ? "bg-accent-soft/50" : ""}`}
                        >
                          <SelectCell selection={selection} id={img.id} name={name === "<none>" ? shortId(img.id) : name} />
                          <td className={`${table.td} max-w-[30rem] in-data-stacked:max-w-none`} data-line="1" data-grow="">
                            <div className="flex min-w-0 flex-wrap items-center gap-x-2" title={name}>
                              <Link
                                to={detail}
                                data-row-name=""
                                className={`min-w-0 font-mono in-data-stacked:py-1 text-code font-medium [overflow-wrap:anywhere] hover:text-accent hover:underline ${img.repoTags.length ? "text-fg" : "text-muted"}`}
                              >
                                {name}
                              </Link>
                              {img.repoTags.length > 1 && (
                                <span title={img.repoTags.slice(1).join("\n")}>
                                  <Pill>+{img.repoTags.length - 1}</Pill>
                                </span>
                              )}
                              <UpdateBadge hostId={hostId} targets={updateIndex.byImage.get(img.id)} />
                              <RollbackImageChip repoTags={img.repoTags} />
                            </div>
                          </td>
                          {/* On a phone only an image without a name needs its ID. */}
                          <td className={`${table.td} font-mono text-xs text-muted`} data-line={img.repoTags.length === 0 ? "2" : undefined}>
                            {shortId(img.id)}
                          </td>
                          <td className={`${table.td} whitespace-nowrap`} data-line="2" data-grow="">
                            <UsageBadge img={img} />
                          </td>
                          <td className={`${table.td} whitespace-nowrap text-muted`} data-line="2">
                            <When iso={img.created} day />
                          </td>
                          <td className={`${table.td} figures text-right whitespace-nowrap in-data-stacked:mr-3 in-data-stacked:min-w-16`} data-line="2">
                            {formatBytes(img.size)}
                            {/* How big this image is next to the largest one listed. */}
                            <div
                              aria-hidden="true"
                              className="mt-0.5 ml-auto h-[3px] w-16 overflow-hidden rounded-full bg-idle-bg in-data-stacked:hidden"
                            >
                              <div
                                className="h-full rounded-full bg-primary"
                                style={{ width: `${Math.max(3, Math.round((img.size / largest) * 100))}%` }}
                              />
                            </div>
                          </td>
                          <td className="h-10 py-1 pr-2 pl-1" data-line="1">
                            {mode === "stacked" ? (
                              <RowMenu label={`More actions for ${name}`} name={name}>
                                <MenuButton disabled={busy} onClick={() => setDialog({ kind: "tag", image: img, ref: "" })}>
                                  Tag
                                </MenuButton>
                                <MenuDownload href={exportUrl(hostId, img.id)}>Export</MenuDownload>
                                <MenuDivider />
                                <MenuButton danger disabled={busy} onClick={() => setDialog({ kind: "remove", image: img, force: false })}>
                                  Remove
                                </MenuButton>
                              </RowMenu>
                            ) : (
                              <div className="flex items-center justify-end">
                                <IconButton label={`Tag ${name}`} disabled={busy} onClick={() => setDialog({ kind: "tag", image: img, ref: "" })}>
                                  <Tag aria-hidden="true" />
                                </IconButton>
                                <a href={exportUrl(hostId, img.id)} download aria-label={`Export ${name}`} title="Export" className={iconButtonClass()}>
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
                            )}
                          </td>
                        </tr>
                      );
                    })}
                    {list.isSuccess && visible.length === 0 && (
                      <TableMessage cols={7} icon={<Package />}>
                        {list.data.length === 0 ? "No images on this host yet." : "No images match. Clear the search or the filter."}
                      </TableMessage>
                    )}
                    {list.isPending && <TableMessage cols={7} loading />}
                  </tbody>
                </table>
              )}
            </TableFrame>
            <Pager pager={pager} noun="images" />
          </>
        )}
      </section>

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
          <p className="font-mono text-code break-all text-fg">{chosen.map((i) => (i.repoTags[0] ? i.repoTags[0] : shortId(i.id))).join(", ")}</p>
          {chosen.some((i) => i.inUse) && <p>Some are used by containers. A running container always blocks removal; stopped ones need force.</p>}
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
        <ConfirmDialog title="Prune images?" confirmLabel="Prune" danger onCancel={() => setDialog(null)} onConfirm={() => confirm(dialog)}>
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
          busy={dialog.ref.trim() === ""}
          onConfirm={() => confirm(dialog)}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (dialog.ref.trim()) confirm(dialog);
            }}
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
          </form>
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
                  {dialog.image.containers === 1 ? "1 container uses" : `${dialog.image.containers} containers use`} this image. A running container
                  always blocks removal; stopped ones need force.
                </p>
              )}
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={dialog.force} onChange={(e) => setDialog({ ...dialog, force: e.target.checked })} />
                Force
              </label>
            </>
          )}
        </ConfirmDialog>
      )}
    </section>
  );
}
