import { useId, type ReactNode } from "react";
import { useNetworks } from "../../api/networks";
import { CAPABILITIES } from "../../api/spec";
import { ChevronDown, ChevronRight } from "lucide-react";
import { inputClass } from "../../components/ui";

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
    <section className="rounded-lg border border-line bg-surface">
      <h3>
        <button
          type="button"
          aria-expanded={open}
          aria-controls={id}
          onClick={onToggle}
          className="flex w-full cursor-pointer items-center justify-between gap-3 rounded-lg px-4 py-3 text-left hover:bg-surface-2 focus-visible:ring-2 focus-visible:ring-accent/25 focus-visible:outline-none"
        >
          <span className="flex items-center gap-2 text-sm font-semibold">
            {open ? (
              <ChevronDown aria-hidden="true" className="size-4 text-muted" />
            ) : (
              <ChevronRight aria-hidden="true" className="size-4 text-muted" />
            )}
            {title}
          </span>
          {!open && summary && <span className="min-w-0 truncate text-xs text-muted">{summary}</span>}
        </button>
      </h3>
      {open && (
        <div id={id} className="space-y-4 border-t border-line px-4 pt-4 pb-5">
          {children}
        </div>
      )}
    </section>
  );
}

// ---- small inputs -------------------------------------------------------

export function ErrorText({ id, error }: { id?: string; error?: string }) {
  return error ? (
    <p id={id} className="text-xs text-bad">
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
  const id = useId();
  return (
    <div className={`space-y-1 ${className}`}>
      <label htmlFor={id} className="block text-sm font-medium">
        {label}
      </label>
      <input
        id={id}
        className={`${inputClass} w-full ${mono ? "font-mono" : ""}`}
        value={value}
        placeholder={placeholder}
        inputMode={inputMode}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? `${id}-err` : hint ? `${id}-hint` : undefined}
        onChange={(e) => onChange(e.target.value)}
      />
      {hint && !error && (
        <p id={`${id}-hint`} className="text-xs text-muted">
          {hint}
        </p>
      )}
      <ErrorText id={`${id}-err`} error={error} />
    </div>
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
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  options: [string, string][];
  error?: string;
}) {
  const id = useId();
  return (
    <div className="space-y-1">
      <label htmlFor={id} className="block text-sm font-medium">
        {label}
      </label>
      <select
        id={id}
        className={`${inputClass} w-full`}
        value={value}
        aria-invalid={error ? true : undefined}
        onChange={(e) => onChange(e.target.value)}
      >
        {options.map(([v, l]) => (
          <option key={v} value={v}>
            {l}
          </option>
        ))}
      </select>
      <ErrorText error={error} />
    </div>
  );
}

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
              className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 font-mono text-code ${
                errorFor(`${field}[${i}]`) ? "border-bad text-bad" : "border-line"
              }`}
            >
              {c}
              <button
                type="button"
                aria-label={`Remove ${c} from ${label}`}
                className="cursor-pointer text-muted hover:text-fg"
                onClick={() => onChange(value.filter((_, j) => j !== i))}
              >
                ×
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
  const id = useId();
  const listId = useId();
  const isContainer = value.startsWith("container:");
  if (!nets.data) {
    // Networks list not available (yet): free text with the built-in modes suggested.
    return (
      <div className="space-y-1">
        <label htmlFor={id} className="block text-sm font-medium">
          Network
        </label>
        <input
          id={id}
          list={listId}
          className={`${inputClass} w-full font-mono`}
          value={value}
          aria-invalid={error ? true : undefined}
          onChange={(e) => onChange(e.target.value)}
        />
        <datalist id={listId}>
          {["bridge", "host", "none"].map((n) => (
            <option key={n} value={n} />
          ))}
        </datalist>
        <p className="text-xs text-muted">bridge, host, none, a network name, or container:&lt;name&gt;.</p>
        <ErrorText error={error} />
      </div>
    );
  }
  const names = Array.from(new Set(["bridge", "host", "none", ...nets.data.map((n) => n.name)]));
  if (value && !isContainer && !names.includes(value)) names.push(value);
  return (
    <div className="space-y-2">
      <div className="space-y-1">
        <label htmlFor={id} className="block text-sm font-medium">
          Network
        </label>
        <select
          id={id}
          className={`${inputClass} w-full`}
          value={isContainer ? "container:" : value}
          aria-invalid={error ? true : undefined}
          onChange={(e) => onChange(e.target.value)}
        >
          {names.map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
          <option value="container:">Another container's network…</option>
        </select>
      </div>
      {isContainer && (
        <TextField
          label="Container"
          mono
          value={value.slice("container:".length)}
          onChange={(v) => onChange(`container:${v}`)}
          placeholder="name or ID"
        />
      )}
      <ErrorText error={error} />
    </div>
  );
}
