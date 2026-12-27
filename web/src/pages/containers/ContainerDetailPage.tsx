import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useLocation, useNavigate, useParams } from "react-router";
import { retryDelay } from "../../api/backoff";
import { ApiError, api } from "../../api/client";
import { containerPath, inspectKey, inspectQuery, useContainerInspect, useContainerList } from "../../api/containers";
import { useHost } from "../../api/hosts";
import { useActionsBlocked, useStackChanges } from "../../api/live";
import { useContainerRows } from "../../api/metrics";
import { hostLinkAddress } from "./portLink";
import { isSelfContainer, type ContainerAction } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { ConsolePanel } from "../../components/ConsolePanel";
import { LogsViewer } from "../../components/LogsViewer";
import { NotFound } from "../../components/LoadFailed";
import { KEEP_SCROLL } from "../../components/useScrollReset";
import { RenameDialog } from "../../components/RenameDialog";
import { StatsPanel } from "../../components/StatsPanel";
import { ContainerHistory } from "../../components/metrics/ContainerHistory";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Copy, Pause, Pencil, Play, RotateCw, Square, SquareTerminal, TextCursorInput } from "lucide-react";
import { ContainerUpdateBanner } from "../../components/updates/ContainerUpdateBanner";
import { MenuButton, MenuDivider, MenuLink, RowMenu } from "../../components/RowMenu";
import {
  Badge,
  Button,
  ButtonLink,
  DetailHeader,
  ErrorBanner,
  LineSkeleton,
  Loading,
  Skeleton,
  SkeletonLines,
  panelClass,
  NotRefreshed,
  Pending,
  Pill,
} from "../../components/ui";
import { formatPercent } from "../../components/charts/scale";
import { SettingRow } from "../../components/SettingsList";
import { StatStrip } from "../../components/StatStrip";
import { formatBytes } from "../../format";
import { toast } from "../../toast";
import { useMounted } from "../../components/useMounted";
import { SELF_REFUSED, actionWords, actionsFor, mergedState } from "./containerState";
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

/** On a phone the header's buttons are their symbols: it stays in view, so it must be low. */
const onPhone = "max-sm:sr-only";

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
  const away = useActionsBlocked(host);
  const stackBusy = useStackChanges(hostId);
  const rows = useContainerRows(hostId).data;
  const mounted = useMounted();

  const list = `/hosts/${encodeURIComponent(hostId)}/containers`;
  const c = inspect.data;
  const name = c?.Name?.replace(/^\//, "") || id;
  const state = c?.State?.Status ?? "";
  const running = state === "running";
  const self = !!c && isSelfContainer(host, c.Id);
  const page = `${list}/${encodeURIComponent(id)}`;
  const look = mergedState(state, c?.State?.Health?.Status ?? "", c?.State?.ExitCode);

  const mutation = useMutation({
    // With the ID it was for: the page may show another container by the time it ends.
    mutationFn: (req: { what: ContainerAction | "remove"; id: string; name: string }) =>
      req.what === "remove"
        ? api.del(`${containerPath(hostId, req.id)}?stop=1`)
        : api.post<void>(`${containerPath(hostId, req.id)}/${req.what}`),
    onMutate: () => setActionError(null),
    onError: (err, req) => {
      const message = `Could not ${actionWords[req.what].verb} ${req.name}: ${err.message}`;
      if (mounted.current && req.id === id) setActionError(message);
      else toast(message, { tone: "bad" });
    },
    onSuccess: (_d, req) => {
      toast(`${actionWords[req.what].done} ${req.name}.`);
      // Only from this page: whoever went on to another one stays there.
      if (req.what === "remove" && mounted.current && req.id === id) navigate(list, { replace: true });
    },
    // The button stays busy until the page shows the new state.
    onSettled: (_d, err, req) => {
      void queryClient.invalidateQueries({ queryKey: ["containers", hostId] });
      if (req.what !== "remove" || err) return queryClient.invalidateQueries({ queryKey: inspectKey(hostId, req.id) });
    },
  });
  const act = (what: ContainerAction | "remove") => mutation.mutate({ what, id, name });
  const busy = mutation.isPending && mutation.variables.id === id;
  const waiting = busy ? actionWords[mutation.variables.what].doing : null;

  // An update or a compose run replaces a container by a new one of the same
  // name: the page then follows it, or says that the container is gone.
  const gone = !!c && inspect.error instanceof ApiError && inspect.error.status === 404;
  const others = useContainerList(hostId, { enabled: gone, refetchInterval: 5_000 });
  const wantedName = name.replace(/-bs-old-[0-9a-f]+$/, "");
  // A list from before the container went may still lack the new one.
  const searching = gone && (others.data === undefined || others.dataUpdatedAt < inspect.errorUpdatedAt) && !others.error;
  const next = gone && !busy ? others.data?.find((x) => x.name === wantedName && x.id !== c.Id)?.id : undefined;
  const [followTry, setFollowTry] = useState(0);
  useEffect(() => {
    if (!next) return;
    let stop = false;
    let retry: ReturnType<typeof setTimeout> | undefined;
    // Loaded first, so the page (and an update's dialog on it) stays in place.
    void queryClient
      .fetchQuery(inspectQuery(hostId, next))
      .then(() => {
        if (stop) return;
        setConfirm(null);
        setRenaming(false);
        setActionError(null);
        navigate(`${list}/${encodeURIComponent(next)}${loc.search}`, { replace: true, state: KEEP_SCROLL });
      })
      .catch(() => {
        // Gone again already: the list says so at its next refresh. Anything else may pass.
        if (!stop) retry = setTimeout(() => setFollowTry((n) => n + 1), retryDelay(followTry));
      });
    return () => {
      stop = true;
      clearTimeout(retry);
    };
  }, [next, followTry, hostId, list, loc.search, navigate, queryClient]);

  if (inspect.isPending) {
    return (
      <section className="space-y-4">
        <DetailHeader sticky back={{ to: list, label: "Containers" }} title={<Skeleton className="my-1.5 h-5 w-44" />} subtitle={<LineSkeleton />} />
        <div className={panelClass}>
          <SkeletonLines rows={8} />
        </div>
      </section>
    );
  }
  if (inspect.error && !c) {
    return <NotFound q={inspect} kind="container" back={{ to: list, label: "Containers" }} all="All containers" />;
  }
  if (!c) return null;

  // Without the engine's word on the state now, nothing is offered that acts on it.
  const unread = inspect.error !== null || away !== "";
  const blocked = busy || unread;
  // Its stack is at work: it cannot be replaced, renamed or removed meanwhile.
  const held = stackBusy(c.Config?.Labels?.["com.docker.compose.project"]);
  // The last stored sample, as in the Containers list.
  const use = running && !gone ? (Array.isArray(rows) ? rows : []).find((r) => r.name === name)?.latest : undefined;
  const figures = use
    ? [
        { label: "CPU", value: use.cpu != null ? formatPercent(use.cpu) : null, detail: "100 % is one core" },
        { label: "Memory", value: use.memUsed != null ? formatBytes(use.memUsed) : null, detail: use.memLimit ? `of ${formatBytes(use.memLimit)}` : "" },
      ].filter((f) => f.value !== null)
    : [];
  const actions = actionsFor(state).filter((a) => !(self && SELF_REFUSED.has(a.action)));
  const inline = actions.filter((a) => a.action in stateIcons);
  const more = actions.filter((a) => !(a.action in stateIcons));

  return (
    <section className="space-y-4">
      <DetailHeader
        sticky
        figures={figures.map((f) => ({ label: f.label, value: f.value }))}
        back={{ to: list, label: "Containers" }}
        title={name}
        badges={
          <>
            {gone ? (
              <Badge tone="idle">{next ? "Replaced" : "Removed"}</Badge>
            ) : waiting ? (
              <Pending>{waiting}</Pending>
            ) : (
              <Badge tone={look.tone}>{look.label}</Badge>
            )}
            {self && <Pill>BoxShip</Pill>}
          </>
        }
        subtitle={
          <span className="font-mono text-code">{c.Config?.Image}</span>
        }
        actions={
          !gone && (
            <>
              {inline.map((a) => {
                const I = stateIcons[a.action as keyof typeof stateIcons];
                return (
                  <Button key={a.action} disabled={blocked} title={away || a.label} onClick={() => act(a.action)}>
                    <I
                      aria-hidden="true"
                      // Filled stop/start glyphs, as in the container list.
                      {...(a.action === "restart" || a.action === "pause" ? {} : { fill: "currentColor", className: "!size-3.5" })}
                    />
                    <span className={onPhone}>{a.label}</span>
                  </Button>
                );
              })}
              <Button disabled={!running || unread} title={away || (running ? "Console" : "The console needs a running container")} onClick={() => setTab("console")}>
                <SquareTerminal aria-hidden="true" />
                <span className={onPhone}>Console</span>
              </Button>
              {!self && (
                <ButtonLink to={`${page}/edit`}>
                  <Pencil aria-hidden="true" />
                  <span className={onPhone}>Edit</span>
                </ButtonLink>
              )}
              <RowMenu label="More actions" name={name}>
                {more.map((a) => (
                  <MenuButton
                    key={a.action}
                    danger={a.danger}
                    disabled={blocked}
                    onClick={() => (a.action === "kill" ? setConfirm("kill") : act(a.action))}
                  >
                    {a.label}
                  </MenuButton>
                ))}
                <MenuButton disabled={away !== "" || held !== ""} onClick={() => setRenaming(true)}>Rename</MenuButton>
                <MenuLink to={`${page}/duplicate`}>Duplicate</MenuLink>
                {!self && (
                  <>
                    <MenuDivider />
                    <MenuButton danger disabled={blocked || held !== ""} onClick={() => setConfirm("remove")}>
                      Remove
                    </MenuButton>
                  </>
                )}
              </RowMenu>
            </>
          )
        }
      />

      {actionError && <ErrorBanner onDismiss={() => setActionError(null)}>{actionError}</ErrorBanner>}
      {!gone && <NotRefreshed error={inspect.error} at={inspect.dataUpdatedAt} />}
      {gone &&
        (searching || next ? (
          <Loading label={next ? "This container was replaced. Opening the new one…" : "This container is gone. Looking for a new one with its name…"} />
        ) : (
          <div role="alert" className="flex flex-wrap items-center justify-between gap-3 rounded-lg glass px-5 py-4 text-sm">
            <span>This container was removed. If one with the same name is created, this page opens it.</span>
            <ButtonLink to={list}>All containers</ButtonLink>
          </div>
        ))}
      <ContainerUpdateBanner hostId={hostId} containerId={c.Id} containerName={name} isProtected={self} blocked={gone ? "" : away} />
      {self && !gone && (
        <p className="text-xs text-muted">
          This is the container BoxShip runs in: stop, kill, pause, remove and edit are not offered.
        </p>
      )}

      {!gone && (
        <div>
          <Tabs tabs={TABS} active={tab} onChange={setTab} label="Container sections" idPrefix="container-tab" />
          <TabPanel active={tab} idPrefix="container-tab">
            {tab === "info" && (
              <div className="space-y-4">
                {/* The header has no room for them on a small screen. */}
                {figures.length > 0 && (
                  <div className="md:hidden">
                    <StatStrip label="Resource use" stats={figures} />
                  </div>
                )}
                <InfoTab c={c} hostId={hostId} address={hostLinkAddress(host)} onLogs={() => setTab("logs")} />
              </div>
            )}
            {tab === "logs" && <LogsViewer inline hostId={hostId} container={{ id: c.Id, name }} />}
            {tab === "console" && (
              <ConsolePanel hostId={hostId} containerId={c.Id} running={running} blocked={away} />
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
              <section aria-labelledby="container-settings" className={`max-w-4xl divide-y divide-line ${panelClass}`}>
                <div className="px-4 py-3">
                  <h3 id="container-settings" className="text-base font-semibold">
                    Configuration
                  </h3>
                  <p className="max-w-prose text-sm text-muted">
                    A container's image, ports, mounts, environment and limits are fixed when it is created.
                  </p>
                </div>
                {self ? (
                  <p className="px-4 py-3 text-sm text-muted">This is the container BoxShip runs in, so it cannot be edited from here.</p>
                ) : (
                  <>
                    <SettingRow
                      label="Edit"
                      hint="BoxShip creates a new container with the new configuration and removes this one. Data in volumes and bind mounts is kept, anything written inside the container itself is lost."
                      control={
                        <ButtonLink to={`${page}/edit`} variant="primary">
                          <Pencil aria-hidden="true" />
                          Edit configuration
                        </ButtonLink>
                      }
                    />
                    <SettingRow
                      label="Duplicate"
                      hint="Opens the form with this configuration filled in, to create a second container."
                      control={
                        <ButtonLink to={`${page}/duplicate`}>
                          <Copy aria-hidden="true" />
                          Duplicate
                        </ButtonLink>
                      }
                    />
                    <SettingRow
                      label="Rename"
                      hint="Renaming does not recreate the container."
                      control={
                        <Button disabled={away !== "" || held !== ""} title={away || held || undefined} onClick={() => setRenaming(true)}>
                          <TextCursorInput aria-hidden="true" />
                          Rename
                        </Button>
                      }
                    />
                  </>
                )}
              </section>
            )}
          </TabPanel>
        </div>
      )}

      {confirm === "kill" && !gone && (
        <ConfirmDialog
          title={`Kill ${name}?`}
          confirmLabel="Kill"
          danger
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            act("kill");
            setConfirm(null);
          }}
        >
          <p>This sends SIGKILL immediately, without a graceful shutdown.</p>
        </ConfirmDialog>
      )}
      {confirm === "remove" && !gone && (
        <ConfirmDialog
          title={`Remove ${name}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            act("remove");
            setConfirm(null);
          }}
        >
          <p>The container is stopped if needed and deleted. Named volumes are kept.</p>
        </ConfirmDialog>
      )}
      {renaming && !gone && (
        <RenameDialog
          hostId={hostId}
          container={{ id: c.Id, name }}
          onClose={() => setRenaming(false)}
          onRenamed={() => {
            void queryClient.invalidateQueries({ queryKey: ["containers", hostId] });
            // The URL may hold the old name: move to the ID, which does not change.
            if (id !== c.Id) navigate(`${list}/${encodeURIComponent(c.Id)}${loc.search}`, { replace: true, state: KEEP_SCROLL });
            else void queryClient.invalidateQueries({ queryKey: inspectKey(hostId, id) });
          }}
        />
      )}
    </section>
  );
}
