import { useId } from "react";
import { Link } from "react-router";
import { ChevronRight, Eye, EyeOff, RefreshCw, Undo2 } from "lucide-react";
import { displayRef, isOutdated, shortDigest } from "../../api/updates";
import type { StackRollback, UpdateJob, UpdateTarget } from "../../api/types";
import { Badge, Button, IconButton, Pill, Switch, table, When, WrappingRef } from "../../components/ui";
import { AccentPill, KeptUntil, StatusChip } from "../../components/updates/shared";
import { verdictLook, jobVerdict } from "../../components/updates/jobOutcome";
import { formatDate } from "../../format";
import { changeText, isOwnWorkload, isReviewable, type Unit, unitLabel, unitTarget, type Workload } from "./updateUnits";
import { ContainerLink } from "../../components/ContainerLink";
import { ImageName } from "../../components/ImageName";

/** A change the page asks about first (rollback, automatic on) or runs at once. */
export type Action =
  /** stack: what goes back, for a BoxShip stack; oldImageId: for a container. */
  | { kind: "rollback"; unit: Unit; stack?: StackRollback; oldImageId?: string }
  | { kind: "ignore"; target: UpdateTarget }
  | { kind: "unignore"; target: UpdateTarget }
  | { kind: "auto"; unit: Unit; enabled: boolean; pending: boolean };

export interface RowProps {
  workload: Workload;
  hostId: string;
  isAdmin: boolean;
  /** Updates and rollbacks may start (host online, no job running). */
  canAct: boolean;
  /** Why nothing can be done now (host or server away), or "". */
  away: string;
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
  /** What Roll back does to this stack, when it is one and an update is kept. */
  stackRollback?: StackRollback;
  /** On the list of what waits: whether the update is ticked, and the way to change it. */
  ticked?: boolean;
  onTick?: () => void;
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
      // "Update" is enough where the row is two lines.
      return (
        <AccentPill>
          <span className={w.unit.kind === "container" ? "in-data-stacked:hidden" : ""}>{text}</span>
          {w.unit.kind === "container" && <span className="hidden in-data-stacked:inline">Update</span>}
        </AccentPill>
      );
    case "error":
      return <Badge tone="warn">{text}</Badge>;
    case "current":
      return <Badge tone="ok">{text}</Badge>;
    default:
      return <Badge tone="idle">{text}</Badge>;
  }
}

/** "55ea349da8d0 → 0ea7046bad8d": what runs now and what is waiting. */
function Digests({ target }: { target: UpdateTarget | undefined }) {
  const from = shortDigest(target?.localDigest);
  const to = shortDigest(target?.remoteDigest);
  if (!from || !to || from === to) return null;
  return (
    <span className="figures block font-mono text-xs leading-5 whitespace-nowrap in-data-stacked:hidden">
      {from} <span aria-label="to">→</span> <span className="font-medium text-fg">{to}</span>
    </span>
  );
}

/** The Automatic switch for administrators; On or Off for everyone else. */
function AutoControl({ w, isAdmin, busy, away, onAction }: Pick<RowProps, "isAdmin" | "busy" | "away" | "onAction"> & { w: Workload }) {
  const checkable = w.targets.some((t) => t.status !== "not-checkable");
  if (isOwnWorkload(w) || !checkable)
    return (
      <span className="text-muted">
        <span aria-hidden="true">—</span>
        <span className="sr-only">Not available</span>
      </span>
    );
  if (!isAdmin) return w.unit.auto ? <Badge tone="idle">On</Badge> : <span className="text-muted">Off</span>;
  return (
    <Switch
      className="align-middle"
      checked={w.unit.auto}
      disabled={busy || away !== ""}
      title={away || undefined}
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
    <div className="mt-1 max-w-[30rem] space-y-0.5 text-xs text-muted">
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
  return (
    <li className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-6 gap-y-1 py-2.5 sm:grid-cols-[minmax(8rem,14rem)_minmax(0,1fr)_auto] sm:items-start">
      <div className="min-w-0 max-sm:col-span-2">
        {w.unit.kind === "stack" && <p className="font-medium text-fg">{svcName}</p>}
        <ContainerLink hostId={props.hostId} id={containerId} name={container} className="text-xs text-accent hover:underline">
          {container}
        </ContainerLink>
      </div>
      <div className="min-w-0 space-y-0.5">
        <p className="font-mono text-code text-fg [overflow-wrap:anywhere]" title={target.imageRef}>
          <WrappingRef text={ref} />
        </p>
        <p className="font-mono text-xs text-muted">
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
            disabled={props.away !== "" || !!props.checkingRef || props.hostChecking}
            label={checking ? `Checking ${ref}…` : `Check ${ref} now`}
            onClick={() => props.onCheckImage(target.imageRef)}
          >
            <RefreshCw aria-hidden="true" className={checking ? "animate-spin motion-reduce:animate-none" : undefined} />
          </IconButton>
          {isOutdated(target) && target.remoteDigest && (
            <IconButton
              disabled={props.busy || props.away !== ""}
              label={`Ignore this version of ${ref}`}
              onClick={() => props.onAction({ kind: "ignore", target })}
            >
              <EyeOff aria-hidden="true" />
            </IconButton>
          )}
          {target.status === "ignored" && (
            <IconButton
              disabled={props.busy || props.away !== ""}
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
 * On a narrow screen the row is two lines, and the disclosure also holds
 * the Automatic switch.
 */
export function WorkloadRow(props: RowProps) {
  const { workload: w, hostId, isAdmin, canAct, away, expanded, onToggle, onReview, onAction } = props;
  const detailsId = useId();
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const isStack = w.unit.kind === "stack";
  const own = isOwnWorkload(w);
  const rollback = isStack ? props.stackRollback : w.targets.find((t) => t.rollback)?.rollback;
  const n = w.services.length;
  const toggleText = isStack ? `${expanded ? "Hide" : "Show"} services (${n})` : expanded ? "Hide details" : "Show details";
  const seen = new Set<UpdateTarget>();
  const image = displayRef(w.services[0]?.target.imageRef ?? w.targets[0]?.imageRef ?? "");
  const reason = w.state === "error" ? w.targets.find((t) => t.status === "error")?.reason : undefined;

  return (
    <tbody className="border-b border-line last:border-0">
      <tr data-workload={w.key} className="hover:bg-surface-2">
        <th scope="row" className={`${table.td} max-w-[24rem] py-1 pl-2 text-left font-normal first:pl-2 in-data-stacked:max-w-none`} data-line="1" data-grow="">
          <div className="flex min-w-0 items-center gap-1">
            <button
              type="button"
              aria-expanded={expanded}
              aria-controls={detailsId}
              aria-label={`${toggleText} of ${unitLabel(w.unit)}`}
              title={toggleText}
              onClick={onToggle}
              className="inline-flex size-10 shrink-0 cursor-pointer items-center justify-center rounded-full text-muted hover:bg-idle-bg hover:text-fg in-data-stacked:-ml-3 lg:size-8"
            >
              <ChevronRight aria-hidden="true" className={`size-4 transition-transform motion-reduce:transition-none ${expanded ? "rotate-90" : ""}`} />
            </button>
            {props.onTick && isReviewable(w) && (
              <label className="-my-2 inline-flex size-10 shrink-0 cursor-pointer items-center justify-center lg:size-8">
                <input type="checkbox" checked={props.ticked ?? false} onChange={props.onTick} aria-label={`Update ${unitLabel(w.unit)}`} />
              </label>
            )}
            {w.unit.kind === "stack" ? (
              <Link to={`${base}/stacks/${encodeURIComponent(w.unit.name)}`} title={w.unit.name} className={`min-w-0 truncate ${table.name}`}>
                {w.unit.name}
              </Link>
            ) : (
              <ContainerLink hostId={hostId} id={w.unit.id} name={unitTarget(w.unit)} title={unitTarget(w.unit)} className={`min-w-0 truncate ${table.name}`}>
                {unitTarget(w.unit)}
              </ContainerLink>
            )}
            {own && (
              <span className="ml-1.5">
                <Pill>BoxShip</Pill>
              </span>
            )}
          </div>
        </th>
        <td
          className={`${table.td} w-full max-w-32 text-muted in-data-stacked:max-w-none`}
          data-line="2"
          data-grow=""
        >
          {/* Under the name on a narrow screen, not under the arrow. */}
          <div className="in-data-stacked:pl-8">
            {isStack ? (
              `Stack, ${n} ${n === 1 ? "service" : "services"}`
            ) : (
              <span className="block font-mono text-xs leading-5" title={image}>
                <ImageName image={image} />
              </span>
            )}
            {!isStack && w.state === "update" && <Digests target={w.targets.find(isOutdated)} />}
          </div>
        </td>
        <td className={`${table.td} in-data-stacked:mr-2`} data-line="2">
          <ChangeChip w={w} />
          {reason && <p className="mt-0.5 max-w-[20rem] text-xs text-warn in-data-stacked:max-w-[11rem]">{reason}</p>}
          <div className="in-data-stacked:hidden">
            <Automation w={w} nextRun={props.nextRun} lastAuto={props.lastAuto} />
          </div>
        </td>
        <td className={table.td}>
          <AutoControl w={w} isAdmin={isAdmin} busy={props.busy} away={away} onAction={onAction} />
        </td>
        <td className="h-10 py-1 pr-4 pl-3 text-right whitespace-nowrap in-data-stacked:pr-2" data-line="1">
          {isReviewable(w) ? (
            <div className="in-data-stacked:pb-1">
              <Button disabled={!canAct} title={away || undefined} aria-label={`Review ${unitLabel(w.unit)}`} onClick={() => onReview(w)}>
                Review
              </Button>
            </div>
          ) : own && w.state === "update" ? (
            isAdmin ? (
              <Link to="/settings/updates" className="inline-flex min-h-8 items-center text-sm text-accent hover:underline">
                Maintenance
              </Link>
            ) : (
              <span className="inline-flex min-h-8 items-center text-xs text-muted">Administrators</span>
            )
          ) : (
            <span className="inline-flex min-h-8 items-center text-muted">
              <span aria-hidden="true">—</span>
              <span className="sr-only">No action</span>
            </span>
          )}
        </td>
      </tr>
      <tr id={detailsId} hidden={!expanded}>
        {expanded && (
          <td colSpan={5} className="border-t border-line bg-bg py-1 pr-4 pl-11 in-data-stacked:pl-4">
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
            {rollback && !own && (
              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line py-2 text-xs text-muted">
                <span>
                  Updated {formatDate(rollback.at)}. <KeptUntil expires={rollback.expires} />
                </span>
                <Button
                  disabled={!canAct}
                  title={away || undefined}
                  aria-label={`Roll back ${unitLabel(w.unit)}`}
                  onClick={() =>
                    onAction({ kind: "rollback", unit: w.unit, ...("services" in rollback ? { stack: rollback } : { oldImageId: rollback.oldImageId }) })
                  }
                >
                  <Undo2 aria-hidden="true" />
                  Roll back
                </Button>
              </div>
            )}
            {!own && (
              <div className="hidden border-t border-line py-2 text-sm in-data-stacked:block">
                <div className="flex min-h-10 items-center justify-between gap-3">
                  <span className="text-muted">Automatic</span>
                  <AutoControl w={w} isAdmin={isAdmin} busy={props.busy} away={away} onAction={onAction} />
                </div>
                <Automation w={w} nextRun={props.nextRun} lastAuto={props.lastAuto} />
              </div>
            )}
            {own && (
              <p className="border-t border-line py-2 text-xs text-muted">
                BoxShip's own container updates from Settings → Maintenance, not from this list.
              </p>
            )}
          </td>
        )}
      </tr>
    </tbody>
  );
}
