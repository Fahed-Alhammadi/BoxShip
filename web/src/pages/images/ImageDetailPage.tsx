import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useParams } from "react-router";
import { FileDown } from "lucide-react";
import { useHost } from "../../api/hosts";
import { useActionsBlocked } from "../../api/live";
import {
  exportUrl,
  imagesKey,
  removeImage,
  useImageHistory,
  useImageInspect,
  type ImageInspect,
  type ImageSummary,
} from "../../api/images";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { DetailState, isGone } from "../../components/DetailState";
import { JsonView } from "../../components/JsonView";
import { NotFound } from "../../components/LoadFailed";
import { TableFrame } from "../../components/TableFrame";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import {
  Badge,
  buttonClass,
  Card,
  DetailHeader,
  ErrorBanner,
  Facts,
  NotRefreshed,
  panelClass,
  SkeletonLines,
  table,
  TableMessage,
  When,
  WrappingRef,
} from "../../components/ui";
import { formatBytes, shortId } from "../../format";

const TAB_IDS = ["info", "history", "inspect"] as const;
const TABS = [
  { id: "info", label: "Overview" },
  { id: "history", label: "History" },
  { id: "inspect", label: "Inspect" },
] as const;

const mono = "font-mono text-code [overflow-wrap:anywhere]";

function Mono({ items }: { items: string[] }) {
  return (
    <ul className="space-y-0.5 font-mono text-code">
      {items.map((i) => (
        <li key={i} className="[overflow-wrap:anywhere]">
          {i}
        </li>
      ))}
    </ul>
  );
}

function argv(a: string[] | null | undefined): string {
  return a && a.length > 0 ? JSON.stringify(a) : "";
}

const list = (items: string[] | null | undefined) => (items && items.length > 0 ? <Mono items={items} /> : "");

function Info({ img, blocked, onUntag }: { img: ImageInspect; blocked: string; onUntag: (tag: string) => void }) {
  const c = img.Config ?? {};
  const tags = img.RepoTags ?? [];
  const env = c.Env ?? [];
  const labels = Object.entries(c.Labels ?? {}).map(([k, v]) => `${k}=${v}`);
  const none = [env.length === 0 && "environment variables", labels.length === 0 && "labels"].filter(Boolean).join(" or ");
  return (
    <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-2">
      <div className="min-w-0 space-y-4">
        <Card title="Details">
          <Facts
            known
            rows={[
              [
                "Tags",
                tags.length > 0 && (
                  <ul>
                    {tags.map((t) => (
                      <li key={t} className="flex flex-wrap items-center justify-between gap-x-3">
                        <span className={mono}>{t}</span>
                        {tags.length > 1 && (
                          <button
                            type="button"
                            aria-label={`Untag ${t}`}
                            disabled={blocked !== ""}
                            title={blocked || undefined}
                            onClick={() => onUntag(t)}
                            className="-my-2 min-h-10 cursor-pointer text-accent hover:underline disabled:cursor-not-allowed disabled:opacity-50 lg:my-0 lg:min-h-0"
                          >
                            Untag
                          </button>
                        )}
                      </li>
                    ))}
                  </ul>
                ),
              ],
              ["Size", img.Size !== undefined && formatBytes(img.Size)],
              ["Created", img.Created && <When iso={img.Created} />],
              ["Platform", [img.Os, img.Architecture, img.Variant].filter(Boolean).join("/")],
              ["Digests", list(img.RepoDigests)],
              ["ID", <span className={mono}>{img.Id}</span>],
            ]}
          />
        </Card>
        {labels.length > 0 && (
          <Card title="Labels">
            <Mono items={labels} />
          </Card>
        )}
      </div>
      <div className="min-w-0 space-y-4">
        <Card title="Container defaults">
          <Facts
            known
            rows={[
              ["Entrypoint", argv(c.Entrypoint) && <span className={mono}>{argv(c.Entrypoint)}</span>],
              ["Command", argv(c.Cmd) && <span className={mono}>{argv(c.Cmd)}</span>],
              ["Working dir", c.WorkingDir && <span className={mono}>{c.WorkingDir}</span>],
              ["User", c.User],
              ["Exposed ports", list(Object.keys(c.ExposedPorts ?? {}))],
              ["Volumes", list(Object.keys(c.Volumes ?? {}))],
            ]}
          />
        </Card>
        {env.length > 0 && (
          <Card title="Environment">
            <Mono items={env} />
          </Card>
        )}
        {none && <p className="px-1 text-xs text-muted">This image sets no {none}.</p>}
      </div>
    </div>
  );
}

function History({ hostId, imageId }: { hostId: string; imageId: string }) {
  const q = useImageHistory(hostId, imageId);
  if (!q.data && q.error) return <ErrorBanner>{q.error.message}</ErrorBanner>;
  return (
    <div className="space-y-4">
      {q.data && <NotRefreshed error={q.error} at={q.dataUpdatedAt} />}
      <section aria-label="Layers" className={panelClass}>
        <TableFrame stackBelow={720}>
          <table className={table.table}>
            <thead className={table.head}>
              <tr>
                <th className={table.th}>Created by</th>
                <th className={table.th}>Layer</th>
                <th className={table.th}>Created</th>
                <th className={`${table.th} text-right`}>Size</th>
              </tr>
            </thead>
            <tbody>
              {!q.data && <TableMessage cols={4} loading />}
              {q.data?.map((h, i) => (
                <tr key={`${h.id}-${i}`} className={`${table.row} align-top`}>
                  <td className={`${table.td} w-full font-mono text-code [overflow-wrap:anywhere]`} data-line="1" data-grow="">
                    {h.createdBy || "—"}
                    {h.comment && <div className="text-xs text-muted in-data-stacked:hidden">{h.comment}</div>}
                  </td>
                  <td className={`${table.td} font-mono text-xs leading-5 whitespace-nowrap text-muted`}>{h.id === "<missing>" ? "—" : shortId(h.id)}</td>
                  <td className={`${table.td} whitespace-nowrap text-muted`} data-line="2" data-grow="">
                    <When iso={h.created} />
                  </td>
                  <td className={`${table.td} figures text-right whitespace-nowrap in-data-stacked:mr-2`} data-line="2">
                    {formatBytes(h.size)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableFrame>
      </section>
    </div>
  );
}

/** Image detail with tabs Overview · History · Inspect (M2 plan Task 10). */
export function ImageDetailPage() {
  const { hostId = "", imageId = "" } = useParams();
  const queryClient = useQueryClient();
  const [tab, setTab] = useTabParam(TAB_IDS);
  const inspect = useImageInspect(hostId, imageId);
  const [untag, setUntag] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const { host } = useHost(hostId);
  const away = useActionsBlocked(host);
  const page = `/hosts/${encodeURIComponent(hostId)}/images`;

  const untagMutation = useMutation({
    mutationFn: (ref: string) => removeImage(hostId, imageId, { ref }),
    onMutate: () => setError(null),
    onError: (err) => setError(err.message),
    onSettled: () => queryClient.invalidateQueries({ queryKey: imagesKey(hostId) }),
  });

  const img = inspect.data;
  // The list knows the name already: the title does not change when the page has loaded.
  const listed = queryClient.getQueryData<ImageSummary[]>(imagesKey(hostId));
  const known = Array.isArray(listed) ? listed.find((i) => i.id === imageId)?.repoTags[0] : undefined;
  const title = (img ? img.RepoTags?.[0] : known) ?? shortId(imageId);
  const gone = isGone(inspect);
  if (inspect.error && !img) return <NotFound q={inspect} kind="image" back={{ to: page, label: "Images" }} all="All images" />;

  return (
    <section className="space-y-4">
      <DetailHeader
        sticky
        oneAction
        back={{ to: page, label: "Images" }}
        title={
          <span className="font-mono">
            <WrappingRef text={title} />
          </span>
        }
        badges={gone && <Badge tone="idle">Removed</Badge>}
        subtitle={<span className="font-mono text-code">{shortId(img?.Id ?? imageId)}</span>}
        actions={
          !gone && (
            <a href={exportUrl(hostId, imageId)} download title="Export" className={buttonClass()}>
              <FileDown aria-hidden="true" />
              <span className="max-sm:sr-only">Export</span>
            </a>
          )
        }
      />

      <DetailState q={inspect} noun="image" list={page} all="All images" />
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}

      <div>
        <Tabs tabs={TABS} active={tab} onChange={setTab} label="Image sections" idPrefix="image-tab" />
        <TabPanel active={tab} idPrefix="image-tab">
          {tab === "info" &&
            (img ? (
              <Info img={img} blocked={gone ? "The image was removed" : away} onUntag={setUntag} />
            ) : (
              <SkeletonLines className={panelClass} />
            ))}
          {tab === "history" && <History hostId={hostId} imageId={imageId} />}
          {tab === "inspect" &&
            (img ? (
              <Card>
                <JsonView value={img} label="image JSON" />
              </Card>
            ) : (
              <SkeletonLines className={panelClass} />
            ))}
        </TabPanel>
      </div>

      {untag && (
        <ConfirmDialog
          title={`Remove the tag ${untag}?`}
          confirmLabel="Untag"
          danger
          onCancel={() => setUntag(null)}
          onConfirm={() => {
            untagMutation.mutate(untag);
            setUntag(null);
          }}
        >
          <p>Only this tag is removed; the image and its other tags stay.</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
