import { useState, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { shortVolumeName, useVolume, volumeApi, volumesKey } from "../../api/volumes";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { FileBrowser } from "../../components/FileBrowser";
import { JsonView } from "../../components/JsonView";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Badge, Button, ErrorBanner } from "../../components/ui";
import { formatDate } from "../../format";

const TABS = [
  { id: "info", label: "Info" },
  { id: "files", label: "Files" },
  { id: "inspect", label: "Inspect" },
] as const;
type TabId = (typeof TABS)[number]["id"];

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v || "—"}</dd>
        </div>
      ))}
    </dl>
  );
}

function Card({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-2 rounded-lg border border-line bg-surface p-4">
      <h3 className="text-sm font-semibold">{title}</h3>
      {children}
    </section>
  );
}

function MapList({ map }: { map: Record<string, string> | null | undefined }) {
  const entries = Object.entries(map ?? {}).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return <p className="text-sm text-muted">None.</p>;
  return <Facts rows={entries.map(([k, v]) => [k, <span className="font-mono text-xs break-all">{v}</span>])} />;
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
    <section className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Link to={list} className="text-sm text-muted hover:text-accent">
            Volumes ›
          </Link>
          <h2 className="font-mono text-sm font-semibold break-all" title={name}>
            {v ? shortVolumeName(v) : name}
          </h2>
          {v?.anonymous && <Badge tone="idle">Anonymous</Badge>}
          {v && (v.usedBy.length > 0 ? <Badge tone="ok">In use</Badge> : <Badge tone="idle">Unused</Badge>)}
        </div>
        {v && (
          <Button variant="danger" onClick={() => setRemoving(true)} disabled={remove.isPending}>
            Remove
          </Button>
        )}
      </div>
      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {v && (
        <>
          <Tabs tabs={TABS} active={tab} onChange={setTab} label="Volume sections" />
          <TabPanel active={tab}>
            {tab === "info" && (
              <div className="grid gap-3 lg:grid-cols-2">
                <Card title="Volume">
                  <Facts
                    rows={[
                      ["Name", <span className="font-mono text-xs break-all">{v.name}</span>],
                      ["Driver", v.driver],
                      ["Scope", v.scope],
                      ["Mount point", <span className="font-mono text-xs break-all">{v.mountpoint}</span>],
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
                          <Link to={`${containers}/${encodeURIComponent(c)}`} className="hover:text-accent">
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
              <div className="space-y-2">
                <p className="text-xs text-muted">Read-only. Files are read by a short-lived, locked-down helper container.</p>
                <FileBrowser hostId={hostId} volume={name} path={path} onNavigate={navigatePath} />
              </div>
            )}
            {tab === "inspect" && <JsonView value={v.raw} label="Volume inspect" />}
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
