import { useId, type ReactNode } from "react";
import { useNetworks } from "../../api/networks";
import { CAPABILITIES } from "../../api/spec";
import { ChevronRight, X } from "lucide-react";
import { FormRow, inputClass } from "../../components/ui";

export function Section({
  title,
  open,
  onToggle,
  summary,
  children,
}: {
  title: string;
  open: boolean;
  onToggle: () => void;
  summary?: string;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section>
      <h3>
        <button
          type="button"
          aria-expanded={open}
          aria-controls={id}
          onClick={onToggle}
          className="flex min-h-12 w-full cursor-pointer items-center justify-between gap-4 px-4 py-2 text-left hover:bg-surface-2 focus-visible:-outline-offset-2 lg:min-h-11"
        >
          <span className="flex items-center gap-2 text-base font-semibold whitespace-nowrap">
            <ChevronRight aria-hidden="true" className={`size-4 text-muted transition-transform ${open ? "rotate-90" : ""}`} />
            {title}
          </span>
          {!open && summary && <span className="min-w-0 truncate text-xs text-muted">{summary}</span>}
        </button>
      </h3>
      {open && (
        <div id={id} className="space-y-4 px-4 pt-1 pb-5 sm:pl-10">
          {children}
        </div>
      )}
    </section>
  );
}

// ---- small inputs -------------------------------------------------------

export function ErrorText({ id, error }: { id?: string; error?: string }) {
  return error ? (
    <p id={id} className="text-xs font-medium text-bad">
      {error}
    </p>
  ) : null;
}

export function TextField({
  label,
  value,
  onChange,
  error,
  hint,
  placeholder,
  mono,
  inputMode,
  className = "",
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  error?: string;
  hint?: string;
  placeholder?: string;
  mono?: boolean;
  inputMode?: "numeric" | "decimal" | "text";
  className?: string;
}) {
  return (
    <FormRow label={label} help={hint} error={error} className={className}>
      {(f) => (
        <input
          {...f}
          className={`${inputClass} w-full ${mono ? "font-mono" : ""}`}
          value={value}
          placeholder={placeholder}
          inputMode={inputMode}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </FormRow>
  );
}

export function Check({ label, checked, onChange, hint }: { label: string; checked: boolean; onChange: (v: boolean) => void; hint?: string }) {
  return (
    <label className="flex items-start gap-2 text-sm">
      <input type="checkbox" className="mt-0.5 accent-[var(--accent)]" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      <span>
        {label}
        {hint && <span className="block text-xs text-muted">{hint}</span>}
      </span>
    </label>
  );
}

export function SelectField({
  label,
  value,
  onChange,
  options,
  error,
  className,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  options: [string, string][];
  error?: string;
  className?: string;
}) {
  return (
    <FormRow label={label} error={error} className={className}>
      {(f) => (
        <select {...f} className={`${inputClass} w-full`} value={value} onChange={(e) => onChange(e.target.value)}>
          {options.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
      )}
    </FormRow>
  );
}

/** Beside a FormRow in a row of fields: the label's height above a button, so that it stands next to the control. */
export const besideField = "mt-6";

/** Capability chips plus an "add" select (accessible multi-select that works on phones). */
export function CapPicker({
  label,
  value,
  onChange,
  errorFor,
  field,
}: {
  label: string;
  value: string[];
  onChange: (v: string[]) => void;
  errorFor: (f: string) => string | undefined;
  field: string;
}) {
  const id = useId();
  const has = new Set(value.map((c) => c.toUpperCase().replace(/^CAP_/, "")));
  const options = ["ALL", ...CAPABILITIES].filter((c) => !has.has(c));
  const errors = value.map((_, i) => errorFor(`${field}[${i}]`)).filter(Boolean);
  return (
    <div role="group" aria-labelledby={id} className="space-y-2">
      <p id={id} className="text-sm font-medium">
        {label}
      </p>
      {value.length > 0 && (
        <ul className="flex flex-wrap gap-1.5">
          {value.map((c, i) => (
            <li
              key={c}
              className={`inline-flex h-10 items-center gap-1 rounded-full pr-1 pl-3 text-xs font-medium lg:h-7 ${
                errorFor(`${field}[${i}]`) ? "bg-bad-bg text-bad" : "bg-idle-bg"
              }`}
            >
              {c}
              <button
                type="button"
                aria-label={`Remove ${c} from ${label}`}
                className="inline-flex size-8 cursor-pointer items-center justify-center rounded-full text-muted hover:bg-surface hover:text-fg lg:size-5"
                onClick={() => onChange(value.filter((_, j) => j !== i))}
              >
                <X aria-hidden="true" className="size-3.5" />
              </button>
            </li>
          ))}
        </ul>
      )}
      <select
        aria-label={`Add to ${label}`}
        className={`${inputClass} w-full sm:w-64`}
        value=""
        onChange={(e) => e.target.value && onChange([...value, e.target.value])}
      >
        <option value="">Add capability…</option>
        {options.map((c) => (
          <option key={c} value={c}>
            {c}
          </option>
        ))}
      </select>
      {errors.map((e) => (
        <ErrorText key={e} error={e} />
      ))}
      <ErrorText error={errorFor(field)} />
    </div>
  );
}

export function NetworkField({
  hostId,
  value,
  onChange,
  error,
}: {
  hostId: string;
  value: string;
  onChange: (v: string) => void;
  error?: string;
}) {
  const nets = useNetworks(hostId);
  const listId = useId();
  const isContainer = value.startsWith("container:");
  if (!nets.data) {
    // Networks list not available (yet): free text with the built-in modes suggested.
    return (
      <FormRow label="Network" help="bridge, host, none, a network name, or container:<name>." error={error}>
        {(f) => (
          <>
            <input {...f} list={listId} className={`${inputClass} w-full font-mono`} value={value} onChange={(e) => onChange(e.target.value)} />
            <datalist id={listId}>
              {["bridge", "host", "none"].map((n) => (
                <option key={n} value={n} />
              ))}
            </datalist>
          </>
        )}
      </FormRow>
    );
  }
  const names = Array.from(new Set(["bridge", "host", "none", ...nets.data.map((n) => n.name)]));
  if (value && !isContainer && !names.includes(value)) names.push(value);
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      <SelectField
        label="Network"
        value={isContainer ? "container:" : value}
        onChange={onChange}
        options={[...names.map((n) => [n, n] as [string, string]), ["container:", "Another container's network…"]]}
        error={error}
      />
      {isContainer && (
        <TextField
          label="Container"
          mono
          value={value.slice("container:".length)}
          onChange={(v) => onChange(`container:${v}`)}
          placeholder="name or ID"
        />
      )}
    </div>
  );
}
