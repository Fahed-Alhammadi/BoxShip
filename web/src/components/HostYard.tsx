import { useMemo } from "react";
import { useContainerList } from "../api/containers";
import { useHost } from "../api/hosts";
import { isSelfContainer, type Container, type Host } from "../api/types";
import { isOutdated, useUpdateIndex, type UpdateIndex } from "../api/updates";
import { Yard, boxState, type YardBox } from "./Yard";

/** The boxes of a container list: state from the list, updates from the update index. */
export function yardBoxes(list: Container[], updates: UpdateIndex, host: Host | undefined): YardBox[] {
  return list.map((c) => ({
    id: c.id,
    name: c.name,
    project: c.composeProject,
    state: boxState(c, isOutdated(updates.byContainer.get(c.id))),
    self: isSelfContainer(host, c.id),
  }));
}

/** A host's yard, loading its own containers (hosts list, host overview). */
export function HostYard({ hostId, mini = false }: { hostId: string; mini?: boolean }) {
  const { host } = useHost(hostId);
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const updates = useUpdateIndex(hostId);
  const boxes = useMemo(() => yardBoxes(list.data ?? [], updates, host), [list.data, updates, host]);
  if (boxes.length === 0) return null;
  return <Yard boxes={boxes} hostId={hostId} mini={mini} />;
}
