import { useMemo } from "react";
import { useContainerList } from "../api/containers";
import type { Container } from "../api/types";
import { isOutdated, useUpdateIndex, type UpdateIndex } from "../api/updates";
import { Yard, boxState, type YardBox } from "./Yard";

/** The boxes of a container list: state from the list, updates from the update index. */
export function yardBoxes(list: Container[], updates: UpdateIndex): YardBox[] {
  return list.map((c) => ({
    id: c.id,
    name: c.name,
    project: c.composeProject,
    state: boxState(c, isOutdated(updates.byContainer.get(c.id))),
  }));
}

/** A host's yard, loading its own containers (hosts list, host overview). */
export function HostYard({ hostId, mini = false }: { hostId: string; mini?: boolean }) {
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const updates = useUpdateIndex(hostId);
  const boxes = useMemo(() => yardBoxes(list.data ?? [], updates), [list.data, updates]);
  if (boxes.length === 0) return null;
  return <Yard boxes={boxes} hostId={hostId} mini={mini} />;
}
