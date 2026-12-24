import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { shortVolumeName, useVolume, volumeApi, volumesKey } from "../../api/volumes";
import { useHost } from "../../api/hosts";
import { useActionsBlocked } from "../../api/live";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { NotFound } from "../../components/LoadFailed";
import { DetailState, isGone } from "../../components/DetailState";
import { FileBrowser } from "../../components/FileBrowser";
import { JsonView } from "../../components/JsonView";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Box, Trash2 } from "lucide-react";
import { useMounted } from "../../components/useMounted";
import { Badge, Button, Card, DetailHeader, ErrorBanner, Facts, panelClass, SkeletonLines, table, When } from "../../components/ui";
import { toast } from "../../toast";

const TABS = [
  { id: "info", label: "Overview" },
  { id: "files", label: "Files" },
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

/** Volume detail with tabs Overview · Files · Inspect; folder in ?path= (M2 plan Tasks 14-15). */
export function VolumeDetailPage() {
  const { hostId = "", name = "" } = useParams();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const q = useVolume(hostId, name);
  const [tab, setTab] = useTabParam<TabId>(TABS.map((t) => t.id));
  const [params, setParams] = useSearchParams();
  const path = params.get("path") ?? "";
  const [removing, setRemoving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const list = `/hosts/${encodeURIComponent(hostId)}/volumes`;
  const containers = `/hosts/${encodeURIComponent(hostId)}/containers`;

  const { host } = useHost(hostId);
  const away = useActionsBlocked(host);
  const mounted = useMounted();

  const remove = useMutation({
    mutationFn: (v: { name: string; shown: string }) => volumeApi.remove(hostId, v.name),
    onMutate: () => setError(null),
    onSuccess: (_d, v) => {
      toast(`Removed the volume ${v.shown}.`);
      if (mounted.current && v.name === name) navigate(list);
      void qc.invalidateQueries({ queryKey: volumesKey(hostId) });
    },
    onError: (e, v) => {
      if (mounted.current && v.name === name) setError(e.message);
      else toast(`Could not remove the volume ${v.shown}: ${e.message}`, { tone: "bad" });
    },
  });

  function navigatePath(p: string) {
    setParams((prev) => {
      const n = new URLSearchParams(prev);
      if (p) n.set("path", p);
      else n.delete("path");
      return n;
    });
  }

  if (q.error && !q.data) return <NotFound q={q} kind="volume" back={{ to: list, label: "Volumes" }} all="All volumes" />;
  const v = q.data;
  const gone = isGone(q);
  const none = v ? [Object.keys(v.options ?? {}).length === 0 && "driver options", Object.keys(v.labels ?? {}).length === 0 && "labels"].filter(Boolean).join(" or ") : "";
  return (
    <section className="space-y-4">
      <DetailHeader
        sticky
        oneAction
        back={{ to: list, label: "Volumes" }}
        title={<span title={name}>{v ? shortVolumeName(v) : name}</span>}
        badges={
          v && (
            <>
              {gone ? (
                <Badge tone="idle">Removed</Badge>
              ) : v.usedBy.length > 0 ? (
                <Badge tone="ok">In use</Badge>
              ) : (
                <Badge tone="idle">Unused</Badge>
              )}
              {v.anonymous && <Badge tone="idle">Anonymous</Badge>}
            </>
          )
        }
        subtitle={v ? `Driver ${v.driver}` : <span className="invisible">Driver</span>}
        actions={
          v &&
          !gone && (
            <Button variant="danger" onClick={() => setRemoving(true)} disabled={remove.isPending || away !== ""} title={away || "Remove"}>
              <Trash2 aria-hidden="true" />
              <span className="max-sm:sr-only">{remove.isPending ? "Removing…" : "Remove"}</span>
            </Button>
          )
        }
      />
      <DetailState q={q} noun="volume" list={list} all="All volumes" />
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {q.isPending && <SkeletonLines className={panelClass} />}
      {v && (
        <div>
          <Tabs tabs={TABS} active={tab} onChange={setTab} label="Volume sections" />
          <TabPanel active={tab}>
            {tab === "info" && (
              <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-2">
                <div className="min-w-0 space-y-4">
                  <Card title="Details">
                    <Facts
                      known
                      rows={[
                        ["Name", <span className={mono}>{v.name}</span>],
                        ["Scope", v.scope],
                        ["Mount point", v.mountpoint && <span className={mono}>{v.mountpoint}</span>],
                        ["Created", v.created && <When iso={v.created} />],
                      ]}
                    />
                  </Card>
                  <MapCard title="Driver options" map={v.options} />
                  <MapCard title="Labels" map={v.labels} />
                  {none && <p className="px-1 text-xs text-muted">This volume has no {none}.</p>}
                </div>
                <Card title="Used by" flush>
                  {v.usedBy.length === 0 ? (
                    <p className="px-4 py-3 text-sm text-muted">No container uses this volume.</p>
                  ) : (
                    <ul className="divide-y divide-line text-sm">
                      {v.usedBy.map((c) => (
                        <li key={c} className="flex min-h-10 items-center gap-2.5 px-4">
                          <Box aria-hidden="true" className="size-4 shrink-0 text-muted" strokeWidth={1.5} />
                          <Link to={`${containers}/${encodeURIComponent(c)}`} className={`min-w-0 truncate ${table.name}`} title={c}>
                            {c}
                          </Link>
                        </li>
                      ))}
                    </ul>
                  )}
                </Card>
              </div>
            )}
            {tab === "files" && (
              <div className="space-y-2">
                <FileBrowser hostId={hostId} volume={name} path={path} onNavigate={navigatePath} />
                <p className="px-1 text-xs text-muted">Read-only. Files are read by a short-lived, locked-down helper container.</p>
              </div>
            )}
            {tab === "inspect" && (
              <Card>
                <JsonView value={v.raw} label="Volume inspect" />
              </Card>
            )}
          </TabPanel>
        </div>
      )}
      {removing && v && !gone && (
        <ConfirmDialog
          title={`Remove volume ${shortVolumeName(v)}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setRemoving(false)}
          onConfirm={() => {
            setRemoving(false);
            remove.mutate({ name, shown: shortVolumeName(v) });
          }}
        >
          <p>Its data is deleted for good.</p>
          {v.usedBy.length > 0 && <p>In use by {v.usedBy.join(", ")}: the engine refuses until those containers are removed.</p>}
        </ConfirmDialog>
      )}
    </section>
  );
}
