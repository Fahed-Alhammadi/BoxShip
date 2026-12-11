import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useNavigate, useParams } from "react-router";
import { api } from "../../api/client";
import { containerPath, inspectKey, useContainerInspect } from "../../api/containers";
import { useHost } from "../../api/hosts";
import { hostLinkAddress } from "./portLink";
import { isSelfContainer, type ContainerAction } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { ConsolePanel } from "../../components/ConsolePanel";
import { LogsViewer } from "../../components/LogsViewer";
import { RenameDialog } from "../../components/RenameDialog";
import { StatsPanel } from "../../components/StatsPanel";
import { ContainerHistory } from "../../components/metrics/ContainerHistory";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Copy, Pause, Pencil, Play, RotateCw, Square, SquareTerminal, TextCursorInput } from "lucide-react";
import { ContainerUpdateBanner } from "../../components/updates/ContainerUpdateBanner";
import { MenuButton, MenuDivider, MenuLink, RowMenu } from "../../components/RowMenu";
import {
  Badge,
  BackLink,
  Button,
  ButtonLink,
  Card,
  DetailHeader,
  ErrorBanner,
  Loading,
  When,
  type Tone,
} from "../../components/ui";
import { sentenceCase } from "../../format";
import { SELF_REFUSED, actionsFor, stateTone } from "./containerState";
import { InspectTab, InfoTab, ProcessesTab } from "./ContainerDetailTabs";

const TABS = [
  { id: "info", label: "Overview" },
  { id: "logs", label: "Logs" },
  { id: "stats", label: "Stats" },
  { id: "console", label: "Console" },
  { id: "processes", label: "Processes" },
  { id: "inspect", label: "Inspect" },
  { id: "settings", label: "Settings" },
] as const;
type TabId = (typeof TABS)[number]["id"];
const TAB_IDS = TABS.map((t) => t.id);

/** State actions shown as header buttons; the rest go in the "More actions" menu. */
const stateIcons = { start: Play, stop: Square, restart: RotateCw, pause: Pause, unpause: Play } as const;

const healthTone: Record<string, Tone> = { healthy: "ok", unhealthy: "bad", starting: "warn" };

/** Container detail: header actions and tabs Overview · Logs · Stats · Console · Processes · Inspect · Settings (tab in `?tab=`). */
export function ContainerDetailPage() {
  const { hostId = "", id = "" } = useParams();
  const navigate = useNavigate();
  const loc = useLocation();
  const queryClient = useQueryClient();
  const { host } = useHost(hostId);
  const [tab, setTab] = useTabParam<TabId>(TAB_IDS);
  const inspect = useContainerInspect(hostId, id);
  const [actionError, setActionError] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<"kill" | "remove" | null>(null);
  const [renaming, setRenaming] = useState(false);

  const list = `/hosts/${encodeURIComponent(hostId)}/containers`;
  const c = inspect.data;
  const name = c?.Name?.replace(/^\//, "") || id;
  const state = c?.State?.Status ?? "";
  const running = state === "running";
  const self = !!c && isSelfContainer(host, c.Id);
  const page = `${list}/${encodeURIComponent(id)}`;
  const health = c?.State?.Health?.Status && c.State.Health.Status !== "none" ? c.State.Health.Status : "";
  const project = c?.Config?.Labels?.["com.docker.compose.project"] ?? "";

  const mutation = useMutation({
    mutationFn: (req: { action: ContainerAction } | { remove: true }) =>
      "action" in req
        ? api.post<void>(`${containerPath(hostId, id)}/${req.action}`)
        : api.del(`${containerPath(hostId, id)}?stop=1`),
    onMutate: () => setActionError(null),
    onError: (err) => setActionError(err.message),
    onSuccess: (_d, req) => {
      if ("remove" in req) navigate(list, { replace: true });
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: inspectKey(hostId, id) });
      void queryClient.invalidateQueries({ queryKey: ["containers", hostId] });
    },
  });

  if (inspect.isPending) return <Loading />;
  if (inspect.error && !c) {
    return (
      <div className="space-y-3">
        <BackLink to={list}>Containers</BackLink>
        <ErrorBanner>{inspect.error.message}</ErrorBanner>
      </div>
    );
  }
  if (!c) return null;

  const actions = actionsFor(state).filter((a) => !(self && SELF_REFUSED.has(a.action)));
  const inline = actions.filter((a) => a.action in stateIcons);
  const more = actions.filter((a) => !(a.action in stateIcons));

  return (
    <section className="space-y-4">
      <DetailHeader
        back={{ to: list, label: "Containers" }}
        title={name}
        badges={
          <>
            <Badge tone={stateTone(state)}>{sentenceCase(state || "unknown")}</Badge>
            {health && <Badge tone={healthTone[health] ?? "idle"}>{health === "starting" ? "Health check starting" : sentenceCase(health)}</Badge>}
            {self && <Badge tone="idle">BoxShip</Badge>}
          </>
        }
        subtitle={
          <>
            <span className="font-mono text-code">{c.Config?.Image}</span>
            <span className="mt-1 flex flex-wrap items-center gap-x-4 gap-y-1">
              <span>
                Host{" "}
                <Link to={`/hosts/${encodeURIComponent(hostId)}`} className="font-medium text-fg hover:text-accent hover:underline">
                  {host?.name ?? hostId}
                </Link>
              </span>
              {project && <span>Stack {project}</span>}
              {running && c.State?.StartedAt && (
                <span>
                  Up since <When iso={c.State.StartedAt} />
                </span>
              )}
            </span>
          </>
        }
        actions={
          <>
            {inline.map((a) => {
              const I = stateIcons[a.action as keyof typeof stateIcons];
              return (
                <Button key={a.action} disabled={mutation.isPending} onClick={() => mutation.mutate({ action: a.action })}>
                  <I
                    aria-hidden="true"
                    // Filled stop/start glyphs, as in the container list.
                    {...(a.action === "restart" || a.action === "pause" ? {} : { fill: "currentColor", className: "!size-3.5" })}
                  />
                  {a.label}
                </Button>
              );
            })}
            <Button disabled={!running} title={running ? undefined : "The console needs a running container"} onClick={() => setTab("console")}>
              <SquareTerminal aria-hidden="true" />
              Console
            </Button>
            {!self && (
              <ButtonLink to={`${page}/edit`}>
                <Pencil aria-hidden="true" />
                Edit
              </ButtonLink>
            )}
            <RowMenu label="More actions">
              {more.map((a) => (
                <MenuButton
                  key={a.action}
                  danger={a.danger}
                  disabled={mutation.isPending}
                  onClick={() => (a.action === "kill" ? setConfirm("kill") : mutation.mutate({ action: a.action }))}
                >
                  {a.label}
                </MenuButton>
              ))}
              <MenuButton onClick={() => setRenaming(true)}>Rename</MenuButton>
              <MenuLink to={`${page}/duplicate`}>Duplicate</MenuLink>
              {!self && (
                <>
                  <MenuDivider />
                  <MenuButton danger disabled={mutation.isPending} onClick={() => setConfirm("remove")}>
                    Remove
                  </MenuButton>
                </>
              )}
            </RowMenu>
          </>
        }
      />

      {actionError && <ErrorBanner onDismiss={() => setActionError(null)}>{actionError}</ErrorBanner>}
      <ContainerUpdateBanner hostId={hostId} containerId={c.Id} containerName={name} isProtected={self} />
      {self && (
        <p className="text-xs text-muted">
          This is the container BoxShip runs in: stop, kill, pause, remove and edit are not offered.
        </p>
      )}

      <Tabs tabs={TABS} active={tab} onChange={setTab} label="Container sections" idPrefix="container-tab" />
      <TabPanel active={tab} idPrefix="container-tab">
        {tab === "info" && <InfoTab c={c} hostId={hostId} name={name} address={hostLinkAddress(host)} />}
        {tab === "logs" && <LogsViewer inline hostId={hostId} container={{ id: c.Id, name }} />}
        {tab === "console" && (
          <Card>
            <ConsolePanel hostId={hostId} containerId={c.Id} running={running} />
          </Card>
        )}
        {tab === "stats" && (
          <div className="space-y-4">
            <StatsPanel hostId={hostId} containerId={c.Id} running={running} />
            <ContainerHistory hostId={hostId} name={name} />
          </div>
        )}
        {tab === "processes" && <ProcessesTab hostId={hostId} id={c.Id} running={running} />}
        {tab === "inspect" && <InspectTab c={c} />}
        {tab === "settings" && (
          <Card title="Configuration">
            <div className="max-w-2xl space-y-3 text-sm">
              <p>
                A container's image, ports, mounts, environment and limits are fixed when it is created. Editing them makes BoxShip
                create a new container with the new configuration and remove this one; data in volumes and bind mounts is kept,
                anything written inside the container itself is lost.
              </p>
              {self ? (
                <p className="text-muted">This is the container BoxShip runs in, so it cannot be edited from here.</p>
              ) : (
                <div className="flex flex-wrap gap-2">
                  <ButtonLink to={`${page}/edit`} variant="primary">
                    <Pencil aria-hidden="true" />
                    Edit configuration
                  </ButtonLink>
                  <ButtonLink to={`${page}/duplicate`}>
                    <Copy aria-hidden="true" />
                    Duplicate
                  </ButtonLink>
                  <Button onClick={() => setRenaming(true)}>
                    <TextCursorInput aria-hidden="true" />
                    Rename
                  </Button>
                </div>
              )}
              <p className="text-muted">Renaming does not recreate the container.</p>
            </div>
          </Card>
        )}
      </TabPanel>

      {confirm === "kill" && (
        <ConfirmDialog
          title={`Kill ${name}?`}
          confirmLabel="Kill"
          danger
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            mutation.mutate({ action: "kill" });
            setConfirm(null);
          }}
        >
          <p>This sends SIGKILL immediately, without a graceful shutdown.</p>
        </ConfirmDialog>
      )}
      {confirm === "remove" && (
        <ConfirmDialog
          title={`Remove ${name}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            mutation.mutate({ remove: true });
            setConfirm(null);
          }}
        >
          <p>The container is stopped if needed and deleted. Named volumes are kept.</p>
        </ConfirmDialog>
      )}
      {renaming && (
        <RenameDialog
          hostId={hostId}
          container={{ id: c.Id, name }}
          onClose={() => setRenaming(false)}
          onRenamed={() => {
            void queryClient.invalidateQueries({ queryKey: ["containers", hostId] });
            // The URL may hold the old name: move to the ID, which does not change.
            if (id !== c.Id) navigate(`${list}/${encodeURIComponent(c.Id)}${loc.search}`, { replace: true });
            else void queryClient.invalidateQueries({ queryKey: inspectKey(hostId, id) });
          }}
        />
      )}
    </section>
  );
}
