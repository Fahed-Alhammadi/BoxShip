import { Plus, X } from "lucide-react";
import { Button, IconButton, inputClass } from "./ui";

interface Props {
  /** Accessible name, e.g. "Command"; items are "Command item 1". */
  label: string;
  value: string[];
  onChange: (items: string[]) => void;
  placeholder?: string;
  addLabel?: string;
  /** Error per item index, shown under that item. */
  errors?: Record<number, string>;
}

/**
 * Editable list of strings, one input per item. Used for argv lists
 * (command, entrypoint), so items are never split on spaces.
 */
export function ListEditor({ label, value, onChange, placeholder, addLabel = "Add", errors }: Props) {
  return (
    <div role="group" aria-label={label} className="space-y-2">
      {value.map((item, i) => (
        <div key={i} className="space-y-1">
          <div className="flex items-center gap-2">
            <input
              aria-label={`${label} item ${i + 1}`}
              placeholder={placeholder}
              className={`${inputClass} min-w-0 flex-1 font-mono`}
              value={item}
              aria-invalid={errors?.[i] ? true : undefined}
              onChange={(e) => onChange(value.map((v, j) => (j === i ? e.target.value : v)))}
            />
            <IconButton
              label={`Remove ${label} item ${i + 1}`}
              tone="danger"
              className="size-8 shrink-0"
              onClick={() => onChange(value.filter((_, j) => j !== i))}
            >
              <X aria-hidden="true" />
            </IconButton>
          </div>
          {errors?.[i] && <p className="text-xs text-bad">{errors[i]}</p>}
        </div>
      ))}
      <div>
        <Button onClick={() => onChange([...value, ""])}>
          <Plus aria-hidden="true" />
          {addLabel}
        </Button>
      </div>
    </div>
  );
}
