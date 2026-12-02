import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { shortVolumeName, useVolume, volumeApi, volumesKey } from "../../api/volumes";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { FileBrowser } from "../../components/FileBrowser";
import { JsonView } from "../../components/JsonView";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Trash2 } from "lucide-react";
import { Badge, Button, Card, DetailHeader, ErrorBanner, Facts } from "../../components/ui";
import { formatDate } from "../../format";

const TABS = [
  { id: "info", label: "Info" },
  { id: "files", label: "Files" },
  { id: "inspect", label: "Inspect" },
] as const;
type TabId = (typeof TABS)[number]["id"];

function MapList({ map }: { map: Record<string, string> | null | undefined }) {
  const entries = Object.entries(map ?? {}).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return <p className="text-sm text-muted">None.</p>;
  return <Facts rows={entries.map(([k, v]) => [k, <span className="font-mono text-code break-all">{v}</span>])} />;
}

/** Volume detail with tabs Info · Files · Inspect; folder in ?path= (M2 plan Tasks 14-15). */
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

  const remove = useMutation({
    mutationFn: () => volumeApi.remove(hostId, name),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: volumesKey(hostId) });
      navigate(list);
    },
    onError: (e) => setError(e.message),
  });

  function navigatePath(p: string) {
    setParams((prev) => {
      const n = new URLSearchParams(prev);
      if (p) n.set("path", p);
      else n.delete("path");
      return n;
    });
  }

  const v = q.data;
  return (
    <section className="space-y-4">
      <DetailHeader
        back={{ to: list, label: "Volumes" }}
        title={
          <span className="font-mono" title={name}>
            {v ? shortVolumeName(v) : name}
          </span>
        }
        badges={
          v && (
            <>
              {v.usedBy.length > 0 ? <Badge tone="ok">In use</Badge> : <Badge tone="idle">Unused</Badge>}
              {v.anonymous && <Badge tone="idle">Anonymous</Badge>}
            </>
          )
        }
        subtitle={v && <span className="font-mono text-code">{v.driver}</span>}
        actions={
          v && (
            <Button variant="danger" onClick={() => setRemoving(true)} disabled={remove.isPending}>
              <Trash2 aria-hidden="true" />
              Remove
            </Button>
          )
        }
      />
      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {v && (
        <>
          <Tabs tabs={TABS} active={tab} onChange={setTab} label="Volume sections" />
          <TabPanel active={tab}>
            {tab === "info" && (
              <div className="grid items-start gap-4 xl:grid-cols-2">
                <Card title="Volume">
                  <Facts
                    rows={[
                      ["Name", <span className="font-mono text-code break-all">{v.name}</span>],
                      ["Driver", v.driver],
                      ["Scope", v.scope],
                      ["Mount point", <span className="font-mono text-code break-all">{v.mountpoint}</span>],
                      ["Created", formatDate(v.created)],
                    ]}
                  />
                </Card>
                <Card title="Used by">
                  {v.usedBy.length === 0 ? (
                    <p className="text-sm text-muted">No container uses this volume.</p>
                  ) : (
                    <ul className="space-y-1 text-sm">
                      {v.usedBy.map((c) => (
                        <li key={c}>
                          <Link to={`${containers}/${encodeURIComponent(c)}`} className="font-medium text-accent hover:underline">
                            {c}
                          </Link>
                        </li>
                      ))}
                    </ul>
                  )}
                </Card>
                <Card title="Driver options">
                  <MapList map={v.options} />
                </Card>
                <Card title="Labels">
                  <MapList map={v.labels} />
                </Card>
              </div>
            )}
            {tab === "files" && (
              <div className="space-y-3">
                <p className="text-xs text-muted">Read-only. Files are read by a short-lived, locked-down helper container.</p>
                <FileBrowser hostId={hostId} volume={name} path={path} onNavigate={navigatePath} />
              </div>
            )}
            {tab === "inspect" && (
              <Card>
                <JsonView value={v.raw} label="Volume inspect" />
              </Card>
            )}
          </TabPanel>
        </>
      )}
      {removing && v && (
        <ConfirmDialog
          title={`Remove volume ${shortVolumeName(v)}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setRemoving(false)}
          onConfirm={() => {
            setRemoving(false);
            remove.mutate();
          }}
        >
          <p>Its data is deleted for good.</p>
          {v.usedBy.length > 0 && <p>In use by {v.usedBy.join(", ")}: the engine refuses until those containers are removed.</p>}
        </ConfirmDialog>
      )}
    </section>
  );
}
