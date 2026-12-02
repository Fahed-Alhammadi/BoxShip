import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useParams } from "react-router";
import { FileDown } from "lucide-react";
import {
  exportUrl,
  imagesKey,
  removeImage,
  useImageHistory,
  useImageInspect,
  type ImageInspect,
} from "../../api/images";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { JsonView } from "../../components/JsonView";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Button, Card, DetailHeader, ErrorBanner, Facts, buttonClass, table } from "../../components/ui";
import { formatBytes, formatDate, shortId } from "../../format";

const TAB_IDS = ["info", "history", "inspect"] as const;
const TABS = [
  { id: "info", label: "Info" },
  { id: "history", label: "History" },
  { id: "inspect", label: "Inspect" },
] as const;

function Mono({ items }: { items: string[] | null | undefined }) {
  if (!items || items.length === 0) return <>—</>;
  return (
    <ul className="space-y-0.5 font-mono text-code">
      {items.map((i) => (
        <li key={i} className="break-all">
          {i}
        </li>
      ))}
    </ul>
  );
}

function argv(a: string[] | null | undefined): string {
  return a && a.length > 0 ? JSON.stringify(a) : "";
}

function Info({ img, onUntag }: { img: ImageInspect; onUntag: (tag: string) => void }) {
  const c = img.Config ?? {};
  const tags = img.RepoTags ?? [];
  const labels = Object.entries(c.Labels ?? {}).map(([k, v]) => `${k}=${v}`);
  const mono = "font-mono text-code break-all";
  return (
    <div className="grid items-start gap-4 xl:grid-cols-2">
      <Card title="Image">
        <Facts
          rows={[
            ["ID", <span className={mono}>{img.Id}</span>],
            [
              "Tags",
              tags.length === 0 ? (
                ""
              ) : (
                <ul className="space-y-1">
                  {tags.map((t) => (
                    <li key={t} className="flex flex-wrap items-center gap-2">
                      <span className={mono}>{t}</span>
                      {tags.length > 1 && (
                        <Button variant="ghost" className="h-6 px-1.5 text-xs" aria-label={`Untag ${t}`} onClick={() => onUntag(t)}>
                          Untag
                        </Button>
                      )}
                    </li>
                  ))}
                </ul>
              ),
            ],
            ["Digests", <Mono items={img.RepoDigests} />],
            ["Size", img.Size !== undefined ? formatBytes(img.Size) : ""],
            ["Created", formatDate(img.Created)],
            ["Platform", [img.Os, img.Architecture, img.Variant].filter(Boolean).join("/")],
          ]}
        />
      </Card>
      <Card title="Configuration">
        <Facts
          rows={[
            ["Command", argv(c.Cmd) && <span className={mono}>{argv(c.Cmd)}</span>],
            ["Entrypoint", argv(c.Entrypoint) && <span className={mono}>{argv(c.Entrypoint)}</span>],
            ["Working dir", c.WorkingDir && <span className={mono}>{c.WorkingDir}</span>],
            ["User", c.User],
            ["Exposed ports", <Mono items={Object.keys(c.ExposedPorts ?? {})} />],
            ["Volumes", <Mono items={Object.keys(c.Volumes ?? {})} />],
          ]}
        />
      </Card>
      <Card title="Environment">
        {c.Env?.length ? <Mono items={c.Env} /> : <p className="text-sm text-muted">None.</p>}
      </Card>
      <Card title="Labels">
        {labels.length ? <Mono items={labels} /> : <p className="text-sm text-muted">None.</p>}
      </Card>
    </div>
  );
}

function History({ hostId, imageId }: { hostId: string; imageId: string }) {
  const q = useImageHistory(hostId, imageId);
  if (q.error) return <ErrorBanner>{q.error.message}</ErrorBanner>;
  if (!q.data) return <p className="text-sm text-muted">Loading…</p>;
  return (
    <div className={table.wrap}>
      <table className={`${table.table} min-w-[40rem]`}>
        <thead className={table.head}>
          <tr>
            <th className={table.th}>Layer</th>
            <th className={table.th}>Created</th>
            <th className={table.th}>Size</th>
            <th className={table.th}>Created by</th>
          </tr>
        </thead>
        <tbody>
          {q.data.map((h, i) => (
            <tr key={`${h.id}-${i}`} className={`${table.row} align-top`}>
              <td className={`${table.td} font-mono text-code`}>{h.id === "<missing>" ? "—" : shortId(h.id)}</td>
              <td className={`${table.td} whitespace-nowrap text-muted`}>{formatDate(h.created)}</td>
              <td className={`${table.td} whitespace-nowrap tabular-nums`}>{formatBytes(h.size)}</td>
              <td className={`${table.td} font-mono text-code break-all`}>
                {h.createdBy || "—"}
                {h.comment && <div className="text-muted">{h.comment}</div>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Image detail with tabs Info · History · Inspect (M2 plan Task 10). */
export function ImageDetailPage() {
  const { hostId = "", imageId = "" } = useParams();
  const queryClient = useQueryClient();
  const [tab, setTab] = useTabParam(TAB_IDS);
  const inspect = useImageInspect(hostId, imageId);
  const [untag, setUntag] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const list = `/hosts/${encodeURIComponent(hostId)}/images`;

  const untagMutation = useMutation({
    mutationFn: (ref: string) => removeImage(hostId, imageId, { ref }),
    onMutate: () => setError(null),
    onError: (err) => setError(err.message),
    onSettled: () => queryClient.invalidateQueries({ queryKey: imagesKey(hostId) }),
  });

  const img = inspect.data;
  const title = img?.RepoTags?.[0] ?? shortId(imageId);

  return (
    <section className="space-y-4">
      <DetailHeader
        back={{ to: list, label: "Images" }}
        title={<span className="font-mono">{title}</span>}
        subtitle={img ? <span className="font-mono text-code">{shortId(img.Id)}</span> : undefined}
        actions={
          <a href={exportUrl(hostId, imageId)} download className={buttonClass()}>
            <FileDown aria-hidden="true" />
            Export
          </a>
        }
      />

      {inspect.error && <ErrorBanner>{inspect.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}

      <Tabs tabs={TABS} active={tab} onChange={setTab} label="Image sections" idPrefix="image-tab" />
      <TabPanel active={tab} idPrefix="image-tab">
        {tab === "info" && (img ? <Info img={img} onUntag={setUntag} /> : !inspect.error && <p className="text-sm text-muted">Loading…</p>)}
        {tab === "history" && <History hostId={hostId} imageId={imageId} />}
        {tab === "inspect" && img && (
          <Card>
            <JsonView value={img} label="image JSON" />
          </Card>
        )}
      </TabPanel>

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
