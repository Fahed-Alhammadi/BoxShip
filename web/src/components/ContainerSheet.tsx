import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useParams } from "react-router";
import { Check, Copy, Maximize2, Pause, Play, RotateCw, Square, Trash2, X } from "lucide-react";
import { ApiError, api } from "../api/client";
import { containerPath, inspectKey, useContainerInspect } from "../api/containers";
import { useHost } from "../api/hosts";
import { useActionsBlocked, useStackChanges } from "../api/live";
import { useContainerRows } from "../api/metrics";
import { isSelfContainer, type ContainerAction } from "../api/types";
import { formatBytes } from "../format";
import { toast } from "../toast";
import { InfoTab, InspectTab } from "../pages/containers/ContainerDetailTabs";
import { SELF_REFUSED, actionWords, actionsFor, mergedState } from "../pages/containers/containerState";
import { hostLinkAddress } from "../pages/containers/portLink";
import { formatPercent } from "./charts/scale";
import { ConfirmDialog } from "./ConfirmDialog";
import { ConsolePanel } from "./ConsolePanel";
import { LogsViewer } from "./LogsViewer";
import { ContainerHistory } from "./metrics/ContainerHistory";
import { RenameDialog } from "./RenameDialog";
import { MenuButton, MenuDivider, MenuLink, RowMenu } from "./RowMenu";
import { StatsPanel } from "./StatsPanel";
import { TabPanel, Tabs } from "./Tabs";
import { ContainerUpdateBanner } from "./updates/ContainerUpdateBanner";
import { useDialogFocus } from "./useDialogFocus";
import { useSheet, type SheetTab } from "./useSheet";
import { Badge, Button, EmptyState, ErrorBanner, IconButton, IconLink, NotRefreshed, Pending, Pill, SkeletonLines } from "./ui";

const TABS: { id: SheetTab; label: string }[] = [
  { id: "overview", label: "Overview" },
  { id: "logs", label: "Logs" },
  { id: "stats", label: "Stats" },
  { id: "console", label: "Console" },
  { id: "inspect", label: "Inspect" },
];

/** The container page's name for the same tab. */
const PAGE_TAB: Record<SheetTab, string> = { overview: "", logs: "?tab=logs", stats: "?tab=stats", console: "?tab=console", inspect: "?tab=inspect" };

const stateIcons = { start: Play, stop: Square, restart: RotateCw, pause: Pause, unpause: Play } as const;

/** The container sheet, while the address names a container (useSheet). HostLayout draws it once for all pages of a host. */
export function ContainerSheet() {
  const { hostId = "" } = useParams();
  const { container } = useSheet();
  if (!container || hostId === "") return null;
  return createPortal(<Open key={hostId} hostId={hostId} name={container} />, document.body);
}

/**
 * One container over the page it was opened from: its state, what one does
 * with it, and its overview, logs, stats, console and inspect document. The
 * page below keeps its filters and its place. It is found by its name, so an
 * update that replaces the container does not close it.
 */
function Open({ hostId, name }: { hostId: string; name: string }) {
  const sheet = useSheet();
  const queryClient = useQueryClient();
  const { host } = useHost(hostId);
  const inspect = useContainerInspect(hostId, name);
  const rows = useContainerRows(hostId).data;
  const away = useActionsBlocked(host);
  const [error, setError] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<"kill" | "remove" | null>(null);
  const [renaming, setRenaming] = useState(false);
  const { ref, onKeyDown } = useDialogFocus<HTMLElement>(sheet.close, "[data-sheet-close]");

  // The page below stays where it is.
  useEffect(() => {
    const root = document.documentElement;
    const before = root.style.overflow;
    root.style.overflow = "hidden";
    return () => {
      root.style.overflow = before;
    };
  }, []);

  const c = inspect.data;
  const id = c?.Id ?? name;
  const state = c?.State?.Status ?? "";
  const running = state === "running";
  const self = !!c && isSelfContainer(host, c.Id);
  const look = mergedState(state, c?.State?.Health?.Status ?? "", c?.State?.ExitCode);
  const gone = inspect.error instanceof ApiError && inspect.error.status === 404;
  const page = `/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(id)}`;

  const mutation = useMutation({
    mutationFn: (what: ContainerAction | "remove") =>
      what === "remove" ? api.del(`${containerPath(hostId, id)}?stop=1`) : api.post<void>(`${containerPath(hostId, id)}/${what}`),
    onMutate: () => setError(null),
    onError: (e, what) => setError(`Could not ${actionWords[what].verb} ${name}: ${e.message}`),
    onSuccess: (_d, what) => {
      toast(`${actionWords[what].done} ${name}.`);
      if (what === "remove") sheet.close();
    },
    // The button stays busy until the sheet shows the new state.
    onSettled: (_d, err, what) => {
      void queryClient.invalidateQueries({ queryKey: ["containers", hostId] });
      if (what !== "remove" || err) return queryClient.invalidateQueries({ queryKey: inspectKey(hostId, name) });
    },
  });
  const waiting = mutation.isPending ? actionWords[mutation.variables].doing : null;
  const blocked = mutation.isPending || inspect.error !== null || away !== "";
  // Its stack is at work: it cannot be replaced, renamed or removed meanwhile.
  const held = useStackChanges(hostId)(c?.Config?.Labels?.["com.docker.compose.project"]);
  const use = running && !gone ? (Array.isArray(rows) ? rows : []).find((r) => r.name === name)?.latest : undefined;
  const actions = c && !gone ? actionsFor(state).filter((a) => !(self && SELF_REFUSED.has(a.action))) : [];
  const inline = actions.filter((a) => a.action in stateIcons);
  const more = actions.filter((a) => !(a.action in stateIcons));

  return (
    <div className="fixed inset-0 z-40 flex justify-end sm:p-3">
      <div className="absolute inset-0 bg-backdrop backdrop-blur-sm" onClick={sheet.close} />
      <aside
        ref={ref}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label={`Container ${name}`}
        onKeyDown={(e) => {
          // The console and an open menu have their own use for Escape.
          if (e.key === "Escape" && ((e.target as HTMLElement).closest(".xterm") || ref.current?.querySelector("details[open]"))) return;
          onKeyDown(e);
        }}
        className="animate-sheet relative flex h-full w-full max-w-[46rem] flex-col overflow-hidden float outline-none max-sm:border-0 sm:rounded-xl"
      >
        <header className="space-y-3 border-b border-line px-4 pt-4 pb-3 sm:px-6 sm:pt-5">
          <div className="flex items-start justify-between gap-3">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
                <h2 className="font-wide text-xl font-semibold [overflow-wrap:anywhere]">{name}</h2>
                {gone ? <Badge tone="idle">Removed</Badge> : waiting ? <Pending>{waiting}</Pending> : c && <Badge tone={look.tone}>{look.label}</Badge>}
                {self && <Pill>BoxShip</Pill>}
              </div>
              {c?.Config?.Image && <ImageRef image={c.Config.Image} />}
            </div>
            <div className="flex shrink-0 items-center gap-1">
              {use && (
                <dl className="figures mr-1 hidden items-center gap-3 rounded-full border border-line bg-surface-2 px-3 py-1 text-xs sm:flex">
                  {use.cpu != null && (
                    <div className="flex gap-1.5" title="100 % is one core">
                      <dt className="text-muted">CPU</dt>
                      <dd className="font-semibold">{formatPercent(use.cpu)}</dd>
                    </div>
                  )}
                  {use.memUsed != null && (
                    <div className="flex gap-1.5">
                      <dt className="text-muted">Memory</dt>
                      <dd className="font-semibold">{formatBytes(use.memUsed)}</dd>
                    </div>
                  )}
                </dl>
              )}
              <IconLink to={`${page}${PAGE_TAB[sheet.tab]}`} label="Open the full page">
                <Maximize2 aria-hidden="true" />
              </IconLink>
              <IconButton data-sheet-close="" label="Close" onClick={sheet.close}>
                <X aria-hidden="true" />
              </IconButton>
            </div>
          </div>
          {c && !gone && (
            <div className="flex flex-wrap items-center gap-2">
              {inline.map((a) => {
                const I = stateIcons[a.action as keyof typeof stateIcons];
                return (
                  <Button key={a.action} disabled={blocked} title={away || a.label} onClick={() => mutation.mutate(a.action)}>
                    <I aria-hidden="true" {...(a.action === "restart" || a.action === "pause" ? {} : { fill: "currentColor", className: "!size-3.5" })} />
                    {a.label}
                  </Button>
                );
              })}
              <RowMenu label="More actions" name={name}>
                {more.map((a) => (
                  <MenuButton key={a.action} danger={a.danger} disabled={blocked} onClick={() => (a.action === "kill" ? setConfirm("kill") : mutation.mutate(a.action))}>
                    {a.label}
                  </MenuButton>
                ))}
                {more.length > 0 && <MenuDivider />}
                {!self && held === "" && <MenuLink to={`${page}/edit`}>Edit</MenuLink>}
                <MenuLink to={`${page}/duplicate`}>Duplicate</MenuLink>
                <MenuButton disabled={away !== "" || held !== ""} onClick={() => setRenaming(true)}>
                  Rename
                </MenuButton>
                {/* On a phone there is no room for its button. */}
                {!self && (
                  <div className="flex flex-col sm:hidden">
                    <MenuDivider />
                    <MenuButton danger disabled={blocked || held !== ""} onClick={() => setConfirm("remove")}>
                      Remove
                    </MenuButton>
                  </div>
                )}
              </RowMenu>
              {!self && (
                <Button variant="danger" className="ml-auto max-sm:hidden" disabled={blocked || held !== ""} title={away || held || undefined} onClick={() => setConfirm("remove")}>
                  <Trash2 aria-hidden="true" />
                  Remove
                </Button>
              )}
            </div>
          )}
          {c && !gone && <ContainerUpdateBanner hostId={hostId} containerId={c.Id} containerName={name} isProtected={self} blocked={away} />}
          {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
          {c && !gone && <Tabs tabs={TABS} active={sheet.tab} onChange={sheet.setTab} label="Container sections" idPrefix="sheet-tab" />}
        </header>
        <div data-sheet-body="" className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pb-6 sm:px-6">
          {gone ? (
            <EmptyState title="This container was removed" action={<Button onClick={sheet.close}>Close</Button>}>
              If one with the same name is created, it shows up here.
            </EmptyState>
          ) : !c ? (
            <div className="pt-4">{inspect.error ? <ErrorBanner>{inspect.error.message}</ErrorBanner> : <SkeletonLines rows={8} />}</div>
          ) : (
            <TabPanel active={sheet.tab} idPrefix="sheet-tab">
              {inspect.error && (
                <div className="mb-4">
                  <NotRefreshed error={inspect.error} at={inspect.dataUpdatedAt} />
                </div>
              )}
              {sheet.tab === "overview" && <InfoTab narrow c={c} hostId={hostId} address={hostLinkAddress(host)} />}
              {sheet.tab === "logs" && <LogsViewer inline hostId={hostId} container={{ id: c.Id, name }} />}
              {sheet.tab === "stats" && (
                <div className="space-y-4">
                  <StatsPanel hostId={hostId} containerId={c.Id} running={running} />
                  <ContainerHistory hostId={hostId} name={name} />
                </div>
              )}
              {sheet.tab === "console" && <ConsolePanel key={c.Id} hostId={hostId} containerId={c.Id} running={running} blocked={away} />}
              {sheet.tab === "inspect" && <InspectTab c={c} />}
            </TabPanel>
          )}
        </div>
        {confirm && (
          <ConfirmDialog
            title={confirm === "kill" ? `Kill ${name}?` : `Remove ${name}?`}
            confirmLabel={confirm === "kill" ? "Kill" : "Remove"}
            danger
            onCancel={() => setConfirm(null)}
            onConfirm={() => {
              mutation.mutate(confirm);
              setConfirm(null);
            }}
          >
            <p>
              {confirm === "kill"
                ? "This sends SIGKILL immediately, without a graceful shutdown."
                : "The container is stopped if needed and deleted. Named volumes are kept."}
            </p>
          </ConfirmDialog>
        )}
        {renaming && c && (
          <RenameDialog
            hostId={hostId}
            container={{ id: c.Id, name }}
            onClose={() => setRenaming(false)}
            onRenamed={(next) => {
              void queryClient.invalidateQueries({ queryKey: ["containers", hostId] });
              sheet.rename(next);
            }}
          />
        )}
      </aside>
    </div>
  );
}

function ImageRef({ image }: { image: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <p className="flex items-center gap-1 text-muted">
      <span className="min-w-0 font-mono text-code [overflow-wrap:anywhere]">{image}</span>
      <button
        type="button"
        aria-label={copied ? "Copied" : "Copy the image name"}
        title={copied ? "Copied" : "Copy the image name"}
        onClick={() => {
          // Without a secure connection there is no clipboard: the name can still be selected.
          void navigator.clipboard?.writeText(image).then(() => setCopied(true)).catch(() => {});
        }}
        className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-full hover:bg-idle-bg hover:text-fg"
      >
        {copied ? <Check aria-hidden="true" className="size-3.5 text-ok" /> : <Copy aria-hidden="true" className="size-3.5" />}
      </button>
    </p>
  );
}
