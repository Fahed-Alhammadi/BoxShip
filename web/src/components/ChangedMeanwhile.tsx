import type { ReactNode } from "react";
import { TriangleAlert } from "lucide-react";
import { Button } from "./ui";

/**
 * "This changed while you were editing", with a choice. Nothing is replaced
 * until the user picks one.
 */
export function ChangedMeanwhile({
  children,
  theirs = "Use the new values",
  mine = "Keep mine",
  onTheirs,
  onMine,
  extra,
}: {
  children: ReactNode;
  theirs?: string;
  mine?: string;
  onTheirs: () => void;
  onMine: () => void;
  extra?: ReactNode;
}) {
  return (
    <div role="alert" className="space-y-2.5 rounded-md border border-warn/40 bg-warn-bg px-3 py-2.5 text-sm">
      <div className="flex items-start gap-2.5">
        <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warn" />
        <div className="min-w-0 flex-1 break-words">{children}</div>
      </div>
      <div className="flex flex-wrap gap-2 pl-6.5">
        {extra}
        <Button onClick={onTheirs}>{theirs}</Button>
        <Button onClick={onMine}>{mine}</Button>
      </div>
    </div>
  );
}

/** The same for a settings form: names the fields that changed on the server. */
export function FieldsChanged({ fields, onTheirs, onMine }: { fields: readonly string[]; onTheirs: () => void; onMine: () => void }) {
  if (fields.length === 0) return null;
  return (
    <ChangedMeanwhile onTheirs={onTheirs} onMine={onMine}>
      <p className="font-semibold">Changed by someone else while you were editing</p>
      <p>{fields.join(", ")}. Choose which values to keep before you save.</p>
    </ChangedMeanwhile>
  );
}
