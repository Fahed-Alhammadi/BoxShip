import { useState, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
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
import { Button, ErrorBanner } from "../../components/ui";
import { formatBytes, formatDate, shortId } from "../../format";

const TAB_IDS = ["info", "history", "inspect"] as const;
const TABS = [
  { id: "info", label: "Info" },
  { id: "history", label: "History" },
  { id: "inspect", label: "Inspect" },
] as const;

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="contents">
      <dt className="text-muted">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  );
}

function Mono({ items }: { items: string[] | null | undefined }) {
  if (!items || items.length === 0) return <>—</>;
  return (
    <ul className="space-y-0.5 font-mono text-xs">
      {items.map((i) => (
        <li key={i} className="break-all">
          {i}
        </li>
      ))}
    </ul>
  );
}

function argv(a: string[] | null | undefined): string {
  return a && a.length > 0 ? JSON.stringify(a) : "—";
}

function Info({ img, onUntag }: { img: ImageInspect; onUntag: (tag: string) => void }) {
  const c = img.Config ?? {};
  const tags = img.RepoTags ?? [];
  const labels = Object.entries(c.Labels ?? {}).map(([k, v]) => `${k}=${v}`);
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 text-sm">
      <Row label="ID">
        <span className="font-mono text-xs break-all">{img.Id}</span>
      </Row>
      <Row label="Tags">
        {tags.length === 0 ? (
          "—"
        ) : (
          <ul className="space-y-1">
            {tags.map((t) => (
              <li key={t} className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-xs break-all">{t}</span>
                {tags.length > 1 && (
                  <Button aria-label={`Untag ${t}`} onClick={() => onUntag(t)}>
                    Untag
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </Row>
      <Row label="Digests">
        <Mono items={img.RepoDigests} />
      </Row>
      <Row label="Size">{img.Size !== undefined ? formatBytes(img.Size) : "—"}</Row>
      <Row label="Created">{formatDate(img.Created)}</Row>
      <Row label="Platform">
        {[img.Os, img.Architecture, img.Variant].filter(Boolean).join("/") || "—"}
      </Row>
      <Row label="Command">
        <span className="font-mono text-xs break-all">{argv(c.Cmd)}</span>
      </Row>
      <Row label="Entrypoint">
        <span className="font-mono text-xs break-all">{argv(c.Entrypoint)}</span>
      </Row>
      <Row label="Working dir">{c.WorkingDir || "—"}</Row>
      <Row label="User">{c.User || "—"}</Row>
      <Row label="Exposed ports">
        <Mono items={Object.keys(c.ExposedPorts ?? {})} />
      </Row>
      <Row label="Volumes">
        <Mono items={Object.keys(c.Volumes ?? {})} />
      </Row>
      <Row label="Environment">
        <Mono items={c.Env} />
      </Row>
      <Row label="Labels">
        <Mono items={labels} />
      </Row>
    </dl>
  );
}

function History({ hostId, imageId }: { hostId: string; imageId: string }) {
  const q = useImageHistory(hostId, imageId);
  if (q.error) return <ErrorBanner>{q.error.message}</ErrorBanner>;
  if (!q.data) return <p className="text-sm text-muted">Loading…</p>;
  return (
    <div className="overflow-x-auto rounded-lg border border-line">
      <table className="w-full min-w-[40rem] text-left text-sm">
        <thead className="border-b border-line text-xs text-muted uppercase">
          <tr>
            <th className="px-3 py-2 font-medium">Layer</th>
            <th className="px-3 py-2 font-medium">Created</th>
            <th className="px-3 py-2 font-medium">Size</th>
            <th className="px-3 py-2 font-medium">Created by</th>
          </tr>
        </thead>
        <tbody>
          {q.data.map((h, i) => (
            <tr key={`${h.id}-${i}`} className="border-b border-line align-top last:border-0">
              <td className="px-3 py-2 font-mono text-xs">{h.id === "<missing>" ? "—" : shortId(h.id)}</td>
              <td className="px-3 py-2 whitespace-nowrap text-muted">{formatDate(h.created)}</td>
              <td className="px-3 py-2 tabular-nums">{formatBytes(h.size)}</td>
              <td className="px-3 py-2 font-mono text-xs break-all">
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
    <section className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <Link to={list} className="text-xs text-muted hover:text-accent">
            ← Images
          </Link>
          <h2 className="font-mono text-base font-semibold break-all">{title}</h2>
        </div>
        <a
          href={exportUrl(hostId, imageId)}
          download
          className="inline-flex items-center rounded-md border border-line bg-surface px-2.5 py-1 text-xs font-medium hover:bg-idle-bg"
        >
          Export
        </a>
      </div>

      {inspect.error && <ErrorBanner>{inspect.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}

      <div className="rounded-lg border border-line bg-surface p-4">
        <Tabs tabs={TABS} active={tab} onChange={setTab} label="Image sections" idPrefix="image-tab" />
        <TabPanel active={tab} idPrefix="image-tab">
          {tab === "info" && (img ? <Info img={img} onUntag={setUntag} /> : !inspect.error && <p className="text-sm text-muted">Loading…</p>)}
          {tab === "history" && <History hostId={hostId} imageId={imageId} />}
          {tab === "inspect" && img && <JsonView value={img} label="image JSON" />}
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
