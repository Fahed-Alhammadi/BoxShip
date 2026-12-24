import { useId, type ReactNode } from "react";
import { SettingRow } from "../components/SettingsList";
import { Switch, inputClass } from "../components/ui";
import type { FieldDef } from "./serverSettingsForm";

export function NumberField({
  def,
  value,
  bounds,
  error,
  nested,
  onChange,
}: {
  def: Pick<FieldDef, "label" | "unit" | "hint">;
  value: string;
  bounds: [number, number];
  error?: string;
  nested?: boolean;
  onChange: (v: string) => void;
}) {
  const id = useId();
  return (
    <SettingRow
      label={def.label}
      htmlFor={id}
      hintId={`${id}-hint`}
      hint={
        <>
          {def.hint ? `${def.hint} ` : ""}
          {bounds[0]}–{bounds[1]} {def.unit}.
        </>
      }
      error={error}
      nested={nested}
      control={
        <div className="flex items-center gap-2">
          <input
            id={id}
            type="number"
            inputMode="numeric"
            min={bounds[0]}
            max={bounds[1]}
            step={1}
            className={`${inputClass} w-24 text-right tabular-nums ${error ? "border-bad" : ""}`}
            value={value}
            aria-invalid={error ? true : undefined}
            aria-describedby={`${id}-hint`}
            onChange={(e) => onChange(e.target.value)}
          />
          <span className="w-20 text-sm text-muted">{def.unit}</span>
        </div>
      }
    />
  );
}

/** An on/off setting: the name and help on the left, the switch on the right. */
export function SwitchField({
  label,
  hint,
  checked,
  onChange,
  children,
}: {
  label: string;
  hint?: ReactNode;
  checked: boolean;
  onChange: (on: boolean) => void;
  children?: ReactNode;
}) {
  const id = useId();
  return (
    <SettingRow
      inline
      label={label}
      htmlFor={id}
      hintId={`${id}-hint`}
      hint={hint}
      control={<Switch id={id} checked={checked} aria-describedby={hint ? `${id}-hint` : undefined} onChange={(e) => onChange(e.target.checked)} />}
    >
      {children}
    </SettingRow>
  );
}
