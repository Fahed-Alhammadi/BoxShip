import { Plus, X } from "lucide-react";
import { Button, IconButton, inputClass } from "./ui";

export interface KeyValue {
  key: string;
  value: string;
}

/** Rows from a record, sorted by key. */
export function fromRecord(rec: Record<string, string> | null | undefined): KeyValue[] {
  return Object.entries(rec ?? {})
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([key, value]) => ({ key, value }));
}

/** A record from rows; rows with an empty key are skipped, later keys win. */
export function toRecord(rows: KeyValue[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const r of rows) if (r.key.trim()) out[r.key.trim()] = r.value;
  return out;
}

interface Props {
  /** Accessible name of the list, e.g. "Labels"; rows are "Labels key 1". */
  label: string;
  value: KeyValue[];
  onChange: (rows: KeyValue[]) => void;
  keyPlaceholder?: string;
  valuePlaceholder?: string;
  addLabel?: string;
  /** Error per row index, shown under that row. */
  errors?: Record<number, string>;
  /** Separator shown between key and value, "=" by default. */
  separator?: string;
}

/** Editable list of key/value pairs (labels, env, build args, driver options). */
export function KeyValueEditor({
  label,
  value,
  onChange,
  keyPlaceholder = "key",
  valuePlaceholder = "value",
  addLabel = "Add",
  errors,
  separator = "=",
}: Props) {
  const update = (i: number, patch: Partial<KeyValue>) =>
    onChange(value.map((r, j) => (j === i ? { ...r, ...patch } : r)));

  return (
    <div role="group" aria-label={label} className="space-y-2">
      {value.map((row, i) => (
        <div key={i} className="space-y-1">
          <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 max-sm:rounded-md max-sm:border max-sm:border-line max-sm:p-2 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,2fr)_auto]">
            <input
              aria-label={`${label} key ${i + 1}`}
              placeholder={keyPlaceholder}
              className={`${inputClass} w-full min-w-0 font-mono`}
              value={row.key}
              aria-invalid={errors?.[i] ? true : undefined}
              onChange={(e) => update(i, { key: e.target.value })}
            />
            <span aria-hidden="true" className="text-muted max-sm:hidden">
              {separator}
            </span>
            <input
              aria-label={`${label} value ${i + 1}`}
              placeholder={valuePlaceholder}
              className={`${inputClass} w-full min-w-0 font-mono max-sm:col-start-1`}
              value={row.value}
              onChange={(e) => update(i, { value: e.target.value })}
            />
            <IconButton
              label={`Remove ${label} row ${i + 1}`}
              tone="danger"
              className="max-sm:col-start-2 max-sm:row-start-1"
              onClick={() => onChange(value.filter((_, j) => j !== i))}
            >
              <X aria-hidden="true" />
            </IconButton>
          </div>
          {errors?.[i] && <p className="text-xs text-bad">{errors[i]}</p>}
        </div>
      ))}
      <div>
        <Button onClick={() => onChange([...value, { key: "", value: "" }])}>
          <Plus aria-hidden="true" />
          {addLabel}
        </Button>
      </div>
    </div>
  );
}
