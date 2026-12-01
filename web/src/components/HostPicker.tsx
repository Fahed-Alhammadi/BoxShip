import { useId } from "react";
import type { Host } from "../api/types";

export const SELF_HOST_WARNING =
  "Access to this host also gives control over BoxShip itself (its container and data).";

/**
 * True for the host BoxShip's server runs on: the local host, and any
 * host that is the same Docker engine (its protected containers include the
 * server's container, or it is marked as the same engine as the local host).
 * Docker access there is root on that machine, which includes the server's
 * container and data even when the server does not run in a container.
 */
export function runsBoxShip(host: Host, all: readonly Host[]): boolean {
  if (host.id === "local") return true;
  const serverContainer = all.find((h) => h.id === "local")?.selfContainerId;
  if (serverContainer && host.protectedContainerIds?.includes(serverContainer)) return true;
  return !!host.sameEngineAs?.includes("local");
}

interface Props {
  hosts: readonly Host[];
  selected: readonly string[];
  onChange: (ids: string[]) => void;
  /** Accessible name of the group. */
  label: string;
  disabled?: boolean;
}

/** Checkbox list of hosts, with a warning next to hosts that run BoxShip. */
export function HostPicker({ hosts, selected, onChange, label, disabled }: Props) {
  const baseId = useId();
  if (hosts.length === 0) return <p className="text-sm text-muted">No hosts yet.</p>;

  const toggle = (id: string, on: boolean) => {
    const next = on ? [...selected, id] : selected.filter((s) => s !== id);
    // Keep the hosts list order so the request is stable.
    onChange(hosts.map((h) => h.id).filter((h) => next.includes(h)));
  };

  return (
    <fieldset aria-label={label} className="divide-y divide-line overflow-hidden rounded-xl border border-line bg-surface">
      {hosts.map((h) => {
        const id = `${baseId}-${h.id}`;
        const warn = runsBoxShip(h, hosts);
        const checked = selected.includes(h.id);
        return (
          <div key={h.id} className="px-4 py-3">
            <label htmlFor={id} className="flex cursor-pointer items-center gap-3">
              <input
                id={id}
                type="checkbox"
                className="h-4 w-4"
                style={{ accentColor: "var(--accent)" }}
                checked={checked}
                disabled={disabled}
                aria-describedby={warn ? `${id}-warn` : undefined}
                onChange={(e) => toggle(h.id, e.target.checked)}
              />
              <span className="font-medium break-all">{h.name}</span>
              {h.kind === "local" && <span className="text-xs text-muted">this server</span>}
            </label>
            {warn && (
              <p id={`${id}-warn`} className={`mt-1 ml-7 text-xs ${checked ? "text-warn" : "text-muted"}`}>
                <span aria-hidden="true">⚠ </span>
                {SELF_HOST_WARNING}
              </p>
            )}
          </div>
        );
      })}
    </fieldset>
  );
}
