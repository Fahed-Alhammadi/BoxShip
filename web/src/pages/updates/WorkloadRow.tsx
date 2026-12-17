import { useId } from "react";
import { Link } from "react-router";
import { ChevronDown, Eye, EyeOff, RefreshCw, Undo2 } from "lucide-react";
import { displayRef, isOutdated, shortDigest } from "../../api/updates";
import type { UpdateJob, UpdateTarget } from "../../api/types";
import { Badge, Button, IconButton, Switch, table, When, WrappingRef } from "../../components/ui";
import { AccentPill, KeptUntil, StatusChip } from "../../components/updates/shared";
import { verdictLook, jobVerdict } from "../../components/updates/jobOutcome";
import { formatDate } from "../../format";
import { changeText, isOwnWorkload, isReviewable, type Unit, unitLabel, unitTarget, type Workload } from "./updateUnits";
import { ResourceIcon } from "../../components/ResourceIcon";

/** A change the page asks about first (rollback, automatic on) or runs at once. */
export type Action =
  | { kind: "rollback"; unit: Unit; target: UpdateTarget }
  | { kind: "ignore"; target: UpdateTarget }
  | { kind: "unignore"; target: UpdateTarget }
  | { kind: "auto"; unit: Unit; enabled: boolean; pending: boolean };

export interface RowProps {
  workload: Workload;
  hostId: string;
  isAdmin: boolean;
  /** Updates and rollbacks may start (host online, no job running). */
  canAct: boolean;
  offline: boolean;
  /** Something else is busy (an ignore, an automatic switch): the small actions wait. */
  busy: boolean;
  /** The image ref being checked on its own, if any. */
  checkingRef?: string;
  /** A whole-host check runs: per-image checks wait. */
  hostChecking: boolean;
  /** Formatted time of the next scheduled check. */
  nextRun?: string;
  /** The newest automatic job that ran this workload, if any. */
  lastAuto?: UpdateJob;
  expanded: boolean;
  onToggle: () => void;
  onReview: (w: Workload) => void;
  onAction: (a: Action) => void;
  onCheckImage: (imageRef: string) => void;
}

/** The workload's Change cell: what changed, never by colour alone. */
function ChangeChip({ w }: { w: Workload }) {
  const text = changeText(w);
  switch (w.state) {
    case "update":
      return <AccentPill>{text}</AccentPill>;
    case "error":
      return <Badge tone="warn">{text}</Badge>;
    case "current":
      return <Badge tone="ok">{text}</Badge>;
    default:
      return <Badge tone="idle">{text}</Badge>;
  }
}

/** The Automatic switch for administrators; On or Off for everyone else. */
function AutoControl({ w, isAdmin, busy, onAction }: Pick<RowProps, "isAdmin" | "busy" | "onAction"> & { w: Workload }) {
  const checkable = w.targets.some((t) => t.status !== "not-checkable");
  if (isOwnWorkload(w) || !checkable) return <span className="text-muted">—</span>;
  if (!isAdmin) return w.unit.auto ? <Badge tone="idle">On</Badge> : <span className="text-muted">Off</span>;
  return (
    <Switch
      checked={w.unit.auto}
      disabled={busy}
      aria-label={`Update ${unitLabel(w.unit)} automatically`}
      onChange={(e) =>
        onAction({ kind: "auto", unit: w.unit, enabled: e.target.checked, pending: w.state === "update" && !w.unit.autoFailedAt })
      }
    />
  );
}

/** Policy, last result and next run of an automatic workload. */
function Automation({ w, nextRun, lastAuto }: { w: Workload; nextRun?: string; lastAuto?: UpdateJob }) {
  if (!w.unit.auto || isOwnWorkload(w)) return null;
  const waiting = w.state === "update";
  const last = lastAuto ? verdictLook[jobVerdict(lastAuto)] : undefined;
  return (
    <div className="mt-1.5 max-w-[26rem] space-y-0.5 text-xs text-muted">
      {waiting && !w.unit.autoFailedAt && (
        <p>Updates automatically at the next scheduled check{nextRun ? ` (${nextRun})` : ""}.</p>
      )}
      {waiting && w.unit.autoFailedAt && (
        <p className="text-warn">
          The automatic update to this version failed on {formatDate(w.unit.autoFailedAt)} and was rolled back. It is tried
          again with the next version; you can also update by hand.
        </p>
      )}
      {last && lastAuto && (
        <p>
          Last automatic update: {last.label} ({formatDate(lastAuto.endedAt ?? lastAuto.startedAt)}).
        </p>
      )}
    </div>
  );
}

/** One image of the workload in the disclosure: ref, digests, check result and its buttons. */
function ImageDetails({
  w,
  svcName,
  container,
  containerId,
  target,
  first,
  props,
}: {
  w: Workload;
  svcName: string;
  container: string;
  containerId: string;
  target: UpdateTarget;
  /** The first line of this image in the workload: its buttons go here only. */
  first: boolean;
  props: RowProps;
}) {
  const ref = displayRef(target.imageRef);
  const changed = !!target.remoteDigest && target.remoteDigest !== target.localDigest;
  const checking = props.checkingRef === target.imageRef;
  const base = `/hosts/${encodeURIComponent(props.hostId)}`;
  return (
    <li className="grid gap-x-6 gap-y-1 py-2.5 sm:grid-cols-[minmax(8rem,12rem)_1fr_auto] sm:items-start">
      <div className="min-w-0">
        {w.unit.kind === "stack" && <p className="font-medium text-fg">{svcName}</p>}
        <Link to={`${base}/containers/${encodeURIComponent(containerId)}`} className="text-xs text-accent hover:underline">
          {container}
        </Link>
      </div>
      <div className="min-w-0 space-y-0.5">
        <p className="font-mono text-code text-fg [overflow-wrap:anywhere]" title={target.imageRef}>
          <WrappingRef text={ref} />
        </p>
        <p className="font-mono text-code text-muted tabular-nums">
          {changed ? (
            <span title={`${target.localDigest ?? ""} → ${target.remoteDigest}`}>
              {shortDigest(target.localDigest) || "—"} <span aria-label="to">→</span>{" "}
              <span className="text-fg">{shortDigest(target.remoteDigest)}</span>
            </span>
          ) : (
            <span title={target.localDigest || target.imageId}>{shortDigest(target.localDigest) || shortDigest(target.imageId)}</span>
          )}
        </p>
        <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted">
          <StatusChip status={target.status} label={target.status === "pulled" ? "Update (downloaded)" : undefined} />
          <span>
            Checked <When iso={target.checkedAt} />
            {target.source && ` · ${target.source === "hub" ? "Docker Hub" : "host engine"}`}
          </span>
        </div>
        {target.reason && (target.status === "error" || target.status === "not-checkable") && (
          <p className={`text-xs ${target.status === "error" ? "text-warn" : "text-muted"}`}>{target.reason}</p>
        )}
        {target.status === "error" && target.lastOkAt && (
          <p className="text-xs text-muted">Last good check {formatDate(target.lastOkAt)}</p>
        )}
      </div>
      {first && (
        <div className="flex items-center gap-1 sm:justify-end">
          <IconButton
            disabled={props.offline || !!props.checkingRef || props.hostChecking}
            label={checking ? `Checking ${ref}…` : `Check ${ref} now`}
            onClick={() => props.onCheckImage(target.imageRef)}
          >
            <RefreshCw aria-hidden="true" className={checking ? "animate-spin motion-reduce:animate-none" : undefined} />
          </IconButton>
          {isOutdated(target) && target.remoteDigest && (
            <IconButton
              disabled={props.busy}
              label={`Ignore this version of ${ref}`}
              onClick={() => props.onAction({ kind: "ignore", target })}
            >
              <EyeOff aria-hidden="true" />
            </IconButton>
          )}
          {target.status === "ignored" && (
            <IconButton
              disabled={props.busy}
              label={`Show updates of ${ref} again`}
              onClick={() => props.onAction({ kind: "unignore", target })}
            >
              <Eye aria-hidden="true" />
            </IconButton>
          )}
        </div>
      )}
    </li>
  );
}

/**
 * One workload: a standalone container or a BoxShip stack. The row says
 * what changed and offers Review; the disclosure holds the images, their
 * digests and check results, Ignore, the per-image check and Roll back.
 * Below sm the row stacks: workload, status and one labelled action.
 */
export function WorkloadRow(props: RowProps) {
  const { workload: w, hostId, isAdmin, canAct, expanded, onToggle, onReview, onAction } = props;
  const detailsId = useId();
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const to = w.unit.kind === "stack" ? `${base}/stacks/${encodeURIComponent(w.unit.name)}` : `${base}/containers/${encodeURIComponent(w.unit.id)}`;
  const own = isOwnWorkload(w);
  const rollback = w.targets.find((t) => t.rollback);
  const n = w.services.length;
  const toggleText = w.unit.kind === "stack" ? `${expanded ? "Hide" : "Show"} services (${n})` : expanded ? "Hide details" : "Show details";
  const seen = new Set<UpdateTarget>();
  const under =
    w.unit.kind === "stack"
      ? `Stack · ${n} ${n === 1 ? "service" : "services"}`
      : displayRef(w.services[0]?.target.imageRef ?? w.targets[0]?.imageRef ?? "");

  return (
    <tbody className="border-b border-line last:border-0">
      <tr
        data-workload={w.key}
        className="hover:bg-surface-2/60 max-sm:grid max-sm:grid-cols-[minmax(0,1fr)_auto] max-sm:gap-x-3 max-sm:px-4 max-sm:py-3"
      >
        <th scope="row" className={`${table.td} text-left font-normal max-sm:contents`}>
          <div className="flex flex-wrap items-center gap-x-2 max-sm:col-start-1 max-sm:row-start-1">
            <ResourceIcon kind={w.unit.kind === "stack" ? "stack" : "container"} size="sm" className="mr-0.5" />
            <Link to={to} className={table.name}>
              {unitTarget(w.unit)}
            </Link>
            {own && <Badge tone="idle">BoxShip</Badge>}
          </div>
          <p className="mt-0.5 truncate text-xs text-muted max-sm:col-start-1 max-sm:row-start-2 sm:max-w-[22rem]" title={under}>
            {under}
          </p>
          <button
            type="button"
            aria-expanded={expanded}
            aria-controls={detailsId}
            aria-label={`${toggleText} of ${unitLabel(w.unit)}`}
            onClick={onToggle}
            className="mt-1 inline-flex cursor-pointer items-center gap-1 justify-self-start rounded-sm text-xs font-medium text-accent hover:underline max-sm:col-start-1 max-sm:row-start-4 max-sm:min-h-10"
          >
            <ChevronDown aria-hidden="true" className={`size-3.5 transition-transform motion-reduce:transition-none ${expanded ? "rotate-180" : ""}`} />
            {toggleText}
          </button>
        </th>
        <td className={`${table.td} max-sm:col-start-1 max-sm:row-start-3 max-sm:p-0 max-sm:pt-1.5`}>
          <ChangeChip w={w} />
          {w.state === "error" && w.targets.find((t) => t.status === "error")?.reason && (
            <p className="mt-1 max-w-[20rem] text-xs text-warn">{w.targets.find((t) => t.status === "error")?.reason}</p>
          )}
          <Automation w={w} nextRun={props.nextRun} lastAuto={props.lastAuto} />
        </td>
        <td className={`${table.td} max-sm:hidden`}>
          <AutoControl w={w} isAdmin={isAdmin} busy={props.busy} onAction={onAction} />
        </td>
        <td className={`${table.td} text-right max-sm:col-start-2 max-sm:row-span-4 max-sm:row-start-1 max-sm:self-center max-sm:p-0`}>
          {isReviewable(w) ? (
            <Button disabled={!canAct} aria-label={`Review ${unitLabel(w.unit)}`} onClick={() => onReview(w)}>
              Review
            </Button>
          ) : own && w.state === "update" ? (
            isAdmin ? (
              <Link to="/settings/updates" className="text-sm font-medium whitespace-nowrap text-accent hover:underline">
                BoxShip maintenance
              </Link>
            ) : (
              <span className="text-xs text-muted">Administrators</span>
            )
          ) : (
            <span className="text-muted">
              <span aria-hidden="true">—</span>
              <span className="sr-only">No action</span>
            </span>
          )}
        </td>
      </tr>
      <tr id={detailsId} hidden={!expanded} className="bg-surface-2/40">
        {expanded && (
          <td colSpan={4} className="px-5 pt-1 pb-3 max-sm:block max-sm:px-4">
            <ul aria-label={`Images of ${unitLabel(w.unit)}`} className="divide-y divide-line">
              {w.services.map((s) => {
                const first = !seen.has(s.target);
                seen.add(s.target);
                return (
                  <ImageDetails
                    key={`${s.containerId}:${s.target.imageId}`}
                    w={w}
                    svcName={s.service}
                    container={s.container}
                    containerId={s.containerId}
                    target={s.target}
                    first={first}
                    props={props}
                  />
                );
              })}
            </ul>
            {rollback?.rollback && !own && (
              <div className="mt-2 flex flex-wrap items-center justify-between gap-2 rounded-md border border-line px-3 py-2 text-xs text-muted">
                <span>
                  Updated {formatDate(rollback.rollback.at)}. <KeptUntil expires={rollback.rollback.expires} />
                </span>
                <Button
                  disabled={!canAct}
                  aria-label={`Roll back ${unitLabel(w.unit)}`}
                  onClick={() => onAction({ kind: "rollback", unit: w.unit, target: rollback })}
                >
                  <Undo2 aria-hidden="true" />
                  Roll back
                </Button>
              </div>
            )}
            {!own && (
              <div className="mt-2 flex items-center gap-3 text-sm sm:hidden">
                <span className="text-muted">Automatic</span>
                <AutoControl w={w} isAdmin={isAdmin} busy={props.busy} onAction={onAction} />
              </div>
            )}
            {own && (
              <p className="mt-2 text-xs text-muted">
                BoxShip's own container updates from Settings → BoxShip maintenance, not from this list.
              </p>
            )}
          </td>
        )}
      </tr>
    </tbody>
  );
}
