import { Link } from "react-router";
import { isOutdated } from "../../api/updates";
import type { UpdateTarget } from "../../api/types";
import { ArrowUpCircle, Undo2 } from "lucide-react";
import { Badge, Button, Switch } from "../../components/ui";
import { formatDate } from "../../format";
import { type Unit, unitLabel } from "./updateUnits";

export type Action =
  | { kind: "update"; unit: Unit; target: UpdateTarget }
  | { kind: "rollback"; unit: Unit; target: UpdateTarget }
  | { kind: "ignore"; target: UpdateTarget }
  | { kind: "unignore"; target: UpdateTarget }
  | { kind: "auto"; unit: Unit; enabled: boolean }
  | { kind: "all" };

type UnitProps = {
  unit: Unit;
  hostId: string;
  target: UpdateTarget;
  canAct: boolean;
  isAdmin: boolean;
  autoBusy: boolean;
  onAction: (a: Action) => void;
  /** Turn automatic updates of the unit on (asks first) or off. */
  onAuto: (unit: Unit, enabled: boolean) => void;
};

/** BoxShip's own container: never updated or set to automatic from this list. */
const isOwn = (u: Unit) => u.kind === "container" && u.isProtected;

/** "Used by": the container or stack, with what it belongs to under its name. */
export function UnitName({ unit, hostId, target }: Pick<UnitProps, "unit" | "hostId" | "target">) {
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const to =
    unit.kind === "stack" ? `${base}/stacks/${encodeURIComponent(unit.name)}` : `${base}/containers/${encodeURIComponent(unit.id)}`;
  const under = unit.kind === "stack" ? `stack · ${unit.services.join(", ")}` : unit.stack;
  return (
    <>
      <div className="flex items-center gap-x-2 whitespace-nowrap">
        <Link to={to} className="font-medium text-accent hover:underline">
          {unit.kind === "stack" ? unit.name : unit.name.replace(/^\//, "")}
        </Link>
        {isOwn(unit) && <Badge tone="idle">BoxShip</Badge>}
      </div>
      {under && <div className="mt-0.5 text-xs text-muted">{under}</div>}
      {unit.auto && !unit.autoFailedAt && isOutdated(target) && !isOwn(unit) && (
        <p className="mt-1 max-w-[22rem] text-xs text-muted">Updates automatically at the next scheduled check.</p>
      )}
      {unit.auto && unit.autoFailedAt && isOutdated(target) && !isOwn(unit) && target.status !== "not-checkable" && (
        <p className="mt-1 max-w-[22rem] text-xs text-warn">
          The automatic update to this version failed on {formatDate(unit.autoFailedAt)} and was rolled back. It is tried
          again with the next version; you can also update by hand.
        </p>
      )}
    </>
  );
}

/** "Automatic": the switch for administrators, On for everyone else. */
export function UnitAuto({ unit, target, isAdmin, autoBusy, onAuto }: Pick<UnitProps, "unit" | "target" | "isAdmin" | "autoBusy" | "onAuto">) {
  if (isOwn(unit) || target.status === "not-checkable") return <span className="text-muted">—</span>;
  if (!isAdmin) return unit.auto ? <Badge tone="idle">On</Badge> : <span className="text-muted">Off</span>;
  return (
    <Switch
      checked={unit.auto}
      disabled={autoBusy}
      aria-label={`Update ${unitLabel(unit)} automatically`}
      onChange={(e) => onAuto(unit, e.target.checked)}
    />
  );
}

/** The unit's own buttons: Update and Roll back. */
export function UnitButtons({ unit, target, canAct, onAction }: Pick<UnitProps, "unit" | "target" | "canAct" | "onAction">) {
  if (isOwn(unit)) return null;
  return (
    <>
      {isOutdated(target) && (
        <Button disabled={!canAct} aria-label={`Update ${unitLabel(unit)}`} onClick={() => onAction({ kind: "update", unit, target })}>
          <ArrowUpCircle aria-hidden="true" />
          Update
        </Button>
      )}
      {target.rollback && (
        <Button disabled={!canAct} aria-label={`Roll back ${unitLabel(unit)}`} onClick={() => onAction({ kind: "rollback", unit, target })}>
          <Undo2 aria-hidden="true" />
          Roll back
        </Button>
      )}
    </>
  );
}
