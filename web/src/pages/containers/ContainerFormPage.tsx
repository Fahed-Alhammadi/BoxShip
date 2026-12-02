import { useId, useState, type FormEvent, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useLocation, useNavigate, useParams } from "react-router";
import { ApiError } from "../../api/client";
import { useNetworks } from "../../api/networks";
import {
  CAPABILITIES,
  COMPOSE_PROJECT_LABEL,
  bytesToMb,
  cpusToNano,
  createContainer,
  duplicateSpec,
  emptySpec,
  mbToBytes,
  normalizeSpec,
  nanoToCpus,
  parseEnvFile,
  recreateContainer,
  specKey,
  useContainerSpec,
  validateSpec,
  type ContainerSpec,
  type CreateResult,
  type DeviceSpec,
  type FieldError,
  type GpuSpec,
  type MountType,
  type PullPolicy,
  type RawContainerSpec,
} from "../../api/spec";
import { GpuSection, gpuSummary } from "../../components/GpuSection";
import { KeyValueEditor, fromRecord, toRecord, type KeyValue } from "../../components/KeyValueEditor";
import { ListEditor } from "../../components/ListEditor";
import { ChevronDown, ChevronRight, Plus, X } from "lucide-react";
import { Button, ButtonLink, DetailHeader, ErrorBanner, IconButton, inputClass, stickyBar } from "../../components/ui";

export type ContainerFormMode = "create" | "edit" | "duplicate";

const titles: Record<ContainerFormMode, string> = {
  create: "Create container",
  edit: "Edit container",
  duplicate: "Duplicate container",
};

// ---- form state (strings for number inputs) -----------------------------

interface PortRow {
  hostIp: string;
  hostPort: string;
  containerPort: string;
  protocol: string;
}

interface MountRow {
  type: MountType;
  source: string;
  target: string;
  readOnly: boolean;
  sizeMb: string;
  /** The loaded size, kept exactly unless sizeMb is edited. */
  origSizeBytes: number;
}

interface Form {
  image: string;
  name: string;
  cmd: string[];
  entrypoint: string[];
  workingDir: string;
  user: string;
  hostname: string;
  tty: boolean;
  openStdin: boolean;
  env: KeyValue[];
  labels: KeyValue[];
  ports: PortRow[];
  mounts: MountRow[];
  network: string;
  aliases: string[];
  ipv4: string;
  restart: string;
  maxRetries: string;
  memoryMb: string;
  memoryReservationMb: string;
  cpus: string;
  cpuShares: string;
  pidsLimit: string;
  capAdd: string[];
  capDrop: string[];
  privileged: boolean;
  devices: DeviceSpec[];
  /** The GPU request, passed through as the GPU section edits it; null = none. */
  gpu: GpuSpec | null;
}

function envRows(env: string[]): KeyValue[] {
  return env.map((e) => {
    const eq = e.indexOf("=");
    return eq < 0 ? { key: e, value: "" } : { key: e.slice(0, eq), value: e.slice(eq + 1) };
  });
}

function toForm(s: ContainerSpec): Form {
  const num = (n: number) => (n ? String(n) : "");
  return {
    image: s.image,
    name: s.name,
    cmd: s.cmd,
    entrypoint: s.entrypoint,
    workingDir: s.workingDir,
    user: s.user,
    hostname: s.hostname,
    tty: s.tty,
    openStdin: s.openStdin,
    env: envRows(s.env),
    labels: fromRecord(s.labels),
    ports: s.ports.map((p) => ({
      hostIp: p.hostIp,
      hostPort: num(p.hostPort),
      containerPort: String(p.containerPort),
      protocol: p.protocol || "tcp",
    })),
    mounts: s.mounts.map((m) => ({
      type: m.type,
      source: m.source,
      target: m.target,
      readOnly: m.readOnly,
      sizeMb: bytesToMb(m.tmpfsSizeBytes),
      origSizeBytes: m.tmpfsSizeBytes,
    })),
    network: s.network || "bridge",
    aliases: s.aliases,
    ipv4: s.ipv4,
    restart: s.restart.name || "no",
    maxRetries: num(s.restart.maxRetries),
    memoryMb: bytesToMb(s.resources.memoryBytes),
    memoryReservationMb: bytesToMb(s.resources.memoryReservationBytes),
    cpus: nanoToCpus(s.resources.nanoCpus),
    cpuShares: num(s.resources.cpuShares),
    pidsLimit: num(s.resources.pidsLimit),
    capAdd: s.capAdd,
    capDrop: s.capDrop,
    privileged: s.privileged,
    devices: s.devices,
    gpu: s.gpu ?? null,
  };
}

/** Whole number from an input; "" → 0, anything else invalid → NaN. */
function int(s: string): number {
  const t = s.trim();
  if (t === "") return 0;
  return /^\d+$/.test(t) ? Number(t) : NaN;
}

/**
 * The spec to send, plus the env row of each spec.env index (blank rows are
 * skipped). Sizes and CPUs shown rounded keep their loaded exact value
 * unless their field was edited.
 */
function toSpec(f: Form, initial: ContainerSpec): { spec: ContainerSpec; envRow: number[] } {
  const exact = (shown: string, orig: number, toShown: (n: number) => string, parse: (s: string) => number) =>
    shown === toShown(orig) ? orig : parse(shown);
  const envRow: number[] = [];
  const env: string[] = [];
  f.env.forEach((r, i) => {
    if (!r.key && !r.value) return;
    envRow.push(i);
    env.push(`${r.key.trim()}=${r.value}`);
  });
  const userNet = !["bridge", "host", "none"].includes(f.network) && !f.network.startsWith("container:");
  return {
    envRow,
    spec: {
      ...emptySpec(),
      image: f.image.trim(),
      name: f.name.trim(),
      cmd: f.cmd,
      entrypoint: f.entrypoint,
      workingDir: f.workingDir.trim(),
      user: f.user.trim(),
      hostname: f.hostname.trim(),
      tty: f.tty,
      openStdin: f.openStdin,
      env,
      labels: toRecord(f.labels),
      ports: f.ports.map((p) => ({
        hostIp: p.hostIp.trim(),
        hostPort: int(p.hostPort),
        containerPort: p.containerPort.trim() === "" ? NaN : int(p.containerPort),
        protocol: p.protocol,
      })),
      mounts: f.mounts.map((m) => ({
        type: m.type,
        source: m.type === "tmpfs" ? "" : m.source.trim(),
        target: m.target.trim(),
        readOnly: m.type === "tmpfs" ? false : m.readOnly,
        tmpfsSizeBytes: m.type === "tmpfs" ? exact(m.sizeMb, m.origSizeBytes, bytesToMb, mbToBytes) : 0,
      })),
      network: f.network.trim(),
      aliases: userNet ? f.aliases.map((a) => a.trim()).filter(Boolean) : [],
      ipv4: userNet ? f.ipv4.trim() : "",
      restart: { name: f.restart, maxRetries: f.restart === "on-failure" ? int(f.maxRetries) : 0 },
      resources: {
        memoryBytes: exact(f.memoryMb, initial.resources.memoryBytes, bytesToMb, mbToBytes),
        memoryReservationBytes: exact(f.memoryReservationMb, initial.resources.memoryReservationBytes, bytesToMb, mbToBytes),
        nanoCpus: exact(f.cpus, initial.resources.nanoCpus, nanoToCpus, cpusToNano),
        cpuShares: int(f.cpuShares),
        pidsLimit: int(f.pidsLimit),
      },
      capAdd: f.capAdd,
      capDrop: f.capDrop,
      privileged: f.privileged,
      devices: f.devices.map((d) => ({
        hostPath: d.hostPath.trim(),
        containerPath: d.containerPath.trim(),
        perms: d.perms.trim(),
      })),
      // Sent only when set, so a container without GPUs sends what it did before Milestone 5.
      ...(f.gpu ? { gpu: f.gpu } : {}),
    },
  };
}

// ---- sections -----------------------------------------------------------

type SectionId =
  | "general"
  | "command"
  | "ports"
  | "mounts"
  | "env"
  | "labels"
  | "network"
  | "restart"
  | "resources"
  | "gpu"
  | "security";

const defaultOpen: SectionId[] = ["general", "ports", "mounts", "env", "network", "restart"];

function sectionOf(field: string): SectionId {
  const head = field.split(/[[.]/)[0];
  const map: Record<string, SectionId> = {
    image: "general",
    name: "general",
    cmd: "command",
    entrypoint: "command",
    workingDir: "command",
    user: "command",
    hostname: "command",
    ports: "ports",
    mounts: "mounts",
    env: "env",
    labels: "labels",
    network: "network",
    aliases: "network",
    ipv4: "network",
    restart: "restart",
    resources: "resources",
    capAdd: "security",
    capDrop: "security",
    privileged: "security",
    devices: "security",
    gpu: "gpu",
  };
  return map[head] ?? "general";
}

function Section({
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
    <section className="rounded-lg border border-line bg-surface shadow-xs">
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

function ErrorText({ id, error }: { id?: string; error?: string }) {
  return error ? (
    <p id={id} className="text-xs text-bad">
      {error}
    </p>
  ) : null;
}

function TextField({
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

function Check({ label, checked, onChange, hint }: { label: string; checked: boolean; onChange: (v: boolean) => void; hint?: string }) {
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

function SelectField({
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
function CapPicker({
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

function NetworkField({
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

// ---- the form ------------------------------------------------------------

interface FormProps {
  mode: ContainerFormMode;
  hostId: string;
  containerId: string;
  initial: ContainerSpec;
  notices: string[];
  /** Sections to open besides the default ones (e.g. risky settings from a template). */
  extraOpen?: SectionId[];
}

function ContainerForm({ mode, hostId, containerId, initial, notices, extraOpen = [] }: FormProps) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [form, setForm] = useState<Form>(() => toForm(initial));
  const [pull, setPull] = useState<PullPolicy>("missing");
  // A copy shares the original's named volumes and folders: not started by default.
  const [start, setStart] = useState(mode !== "duplicate");
  const [force, setForce] = useState(false);
  const [needsForce, setNeedsForce] = useState(false);
  const [open, setOpen] = useState<Set<SectionId>>(
    () => new Set<SectionId>([...defaultOpen, ...extraOpen, ...(initial.gpu ? (["gpu"] as const) : [])]),
  );
  const [fieldError, setFieldError] = useState<FieldError | null>(null);
  const [envRowOf, setEnvRowOf] = useState<number[]>([]);
  const [envPaste, setEnvPaste] = useState<string | null>(null);
  const [envPasteErrors, setEnvPasteErrors] = useState<string[]>([]);
  const [done, setDone] = useState<CreateResult | null>(null);
  const containersPath = `/hosts/${encodeURIComponent(hostId)}/containers`;

  const composeProject = mode === "edit" ? initial.labels[COMPOSE_PROJECT_LABEL] : undefined;

  const showError = (e: FieldError) => {
    setFieldError(e);
    setOpen((o) => new Set(o).add(sectionOf(e.field)));
  };

  const mutation = useMutation({
    mutationFn: (spec: ContainerSpec) =>
      mode === "edit"
        ? recreateContainer(hostId, containerId, { spec, pull, force })
        : createContainer(hostId, { spec, pull, start }),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ["containers", hostId] });
      if (mode === "edit") queryClient.removeQueries({ queryKey: specKey(hostId, containerId) });
      if (res.warnings.length) setDone(res);
      else navigate(`${containersPath}/${encodeURIComponent(res.id)}`);
    },
    onError: (err) => {
      if (err instanceof ApiError && err.field === "force") setNeedsForce(true);
      else if (err instanceof ApiError && err.field) showError({ field: err.field, message: err.message });
    },
  });

  const set = <K extends keyof Form>(k: K, v: Form[K]) => {
    setForm((f) => ({ ...f, [k]: v }));
    setFieldError(null);
  };
  const toggle = (s: SectionId) =>
    setOpen((o) => {
      const n = new Set(o);
      if (n.has(s)) n.delete(s);
      else n.add(s);
      return n;
    });

  const errorFor = (field: string) => (fieldError?.field === field ? fieldError.message : undefined);
  const indexedErrors = (prefix: string, rowOf?: number[]) => {
    const m = fieldError?.field.match(new RegExp(`^${prefix}\\[(\\d+)\\]$`));
    if (!m || !fieldError) return undefined;
    const i = Number(m[1]);
    return { [rowOf ? (rowOf[i] ?? i) : i]: fieldError.message };
  };

  function submit(e: FormEvent) {
    e.preventDefault();
    const { spec, envRow } = toSpec(form, initial);
    setEnvRowOf(envRow);
    const bad = validateSpec(spec);
    if (bad) {
      showError(bad);
      return;
    }
    mutation.mutate(spec);
  }

  function addPastedEnv() {
    const { entries, errors } = parseEnvFile(envPaste ?? "");
    setEnvPasteErrors(errors);
    if (errors.length) return;
    const rows = form.env.filter((r) => r.key || r.value);
    for (const e of envRows(entries)) {
      const i = rows.findIndex((r) => r.key === e.key);
      if (i >= 0) rows[i] = e;
      else rows.push(e);
    }
    set("env", rows);
    setEnvPaste(null);
  }

  const updateRow = <K extends "ports" | "mounts" | "devices">(k: K, i: number, patch: Partial<Form[K][number]>) =>
    set(k, form[k].map((r, j) => (j === i ? { ...r, ...patch } : r)) as Form[K]);
  const removeRow = <K extends "ports" | "mounts" | "devices">(k: K, i: number) =>
    set(k, form[k].filter((_, j) => j !== i) as Form[K]);

  const userNet = !["bridge", "host", "none"].includes(form.network) && !form.network.startsWith("container:");
  const generalError =
    mutation.error && !(mutation.error instanceof ApiError && mutation.error.field && mutation.error.field !== "force")
      ? mutation.error.message
      : null;
  const submitLabel = mode === "edit" ? "Save and recreate" : mode === "duplicate" ? "Create copy" : "Create container";

  if (done) {
    return (
      <div className="space-y-3 rounded-lg border border-line bg-surface p-4 shadow-xs">
        <p role="status" className="text-sm text-ok">
          {mode === "edit" ? "Container recreated." : "Container created."}
        </p>
        <ul className="list-disc space-y-1 pl-5 text-sm text-warn">
          {done.warnings.map((w) => (
            <li key={w}>{w}</li>
          ))}
        </ul>
        <ButtonLink variant="primary" to={`${containersPath}/${encodeURIComponent(done.id)}`}>
          Open container
        </ButtonLink>
      </div>
    );
  }

  return (
    <form onSubmit={submit} className="space-y-4" noValidate>
      {composeProject && (
        <div role="note" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
          This container belongs to the Compose project <strong>{composeProject}</strong>. Compose will replace it on its
          next <code>up</code>; change the Compose file too to keep this edit.
        </div>
      )}
      {mode === "edit" && (
        <p className="text-sm text-muted">
          Saving recreates the container: the old one is stopped and kept until the new one runs, then removed. Volumes
          and bind mounts stay; files the container wrote anywhere else are lost. If anything fails, the old container is
          put back.
        </p>
      )}
      {mode === "edit" && initial.mounts.length === 0 && (
        <div role="note" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
          This container has no volumes or bind mounts: everything it stored inside itself is lost when it is recreated.
        </div>
      )}
      {notices.length > 0 && (
        <div role="note" className="rounded-md border border-line bg-idle-bg px-3 py-2 text-sm">
          <ul className="list-disc space-y-0.5 pl-5">
            {notices.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </div>
      )}
      {generalError && <ErrorBanner>{generalError}</ErrorBanner>}
      {needsForce && (
        <div className="rounded-md border border-line bg-surface p-3 shadow-xs">
          <Check
          label="Recreate anyway"
          hint="The containers named above lose this container's network, volumes or links until you recreate or restart them."
            checked={force}
            onChange={setForce}
          />
        </div>
      )}
      {fieldError && (
        <ErrorBanner onDismiss={() => setFieldError(null)}>
          Check {fieldError.field}: {fieldError.message}
        </ErrorBanner>
      )}

      <Section title="General" open={open.has("general")} onToggle={() => toggle("general")} summary={form.image}>
        <TextField
          label="Image"
          mono
          value={form.image}
          onChange={(v) => set("image", v)}
          placeholder="nginx:1.27"
          error={errorFor("image")}
        />
        <div className="grid gap-4 sm:grid-cols-2">
          <TextField
            label="Name"
            mono
            value={form.name}
            onChange={(v) => set("name", v)}
            placeholder={mode === "edit" ? "" : "random if empty"}
            error={errorFor("name")}
          />
          <SelectField
            label="Pull image"
            value={pull}
            onChange={(v) => setPull(v as PullPolicy)}
            options={[
              ["missing", mode === "edit" ? "If the image changed" : "If missing"],
              ["always", "Always"],
              ["never", "Never"],
            ]}
          />
        </div>
        {mode !== "edit" && <Check label="Start the container after creating it" checked={start} onChange={setStart} />}
      </Section>

      <Section
        title="Command"
        open={open.has("command")}
        onToggle={() => toggle("command")}
        summary={form.cmd.join(" ")}
      >
        <div className="space-y-1">
          <p className="text-sm font-medium">Command</p>
          <p className="text-xs text-muted">One argument per line; empty uses the image's default.</p>
          <ListEditor label="Command" value={form.cmd} onChange={(v) => set("cmd", v)} errors={indexedErrors("cmd")} addLabel="Add argument" />
        </div>
        <div className="space-y-1">
          <p className="text-sm font-medium">Entrypoint</p>
          <ListEditor
            label="Entrypoint"
            value={form.entrypoint}
            onChange={(v) => set("entrypoint", v)}
            errors={indexedErrors("entrypoint")}
            addLabel="Add argument"
          />
        </div>
        <div className="grid gap-4 sm:grid-cols-3">
          <TextField label="Working directory" mono value={form.workingDir} onChange={(v) => set("workingDir", v)} placeholder="/app" error={errorFor("workingDir")} />
          <TextField label="User" mono value={form.user} onChange={(v) => set("user", v)} placeholder="1000:1000" error={errorFor("user")} />
          <TextField label="Hostname" mono value={form.hostname} onChange={(v) => set("hostname", v)} error={errorFor("hostname")} />
        </div>
        <div className="flex flex-wrap gap-x-6 gap-y-2">
          <Check label="TTY" checked={form.tty} onChange={(v) => set("tty", v)} />
          <Check label="Keep stdin open (interactive)" checked={form.openStdin} onChange={(v) => set("openStdin", v)} />
        </div>
      </Section>

      <Section
        title="Ports"
        open={open.has("ports")}
        onToggle={() => toggle("ports")}
        summary={form.ports.length ? `${form.ports.length} published` : "none"}
      >
        {form.ports.map((p, i) => {
          const f = `ports[${i}]`;
          return (
            <div key={i} role="group" aria-label={`Port ${i + 1}`} className="space-y-1">
              <div className="grid grid-cols-2 items-end gap-2 sm:grid-cols-[1fr_7rem_7rem_6rem_auto]">
                <TextField label="Host IP" mono value={p.hostIp} placeholder="all" onChange={(v) => updateRow("ports", i, { hostIp: v })} error={errorFor(`${f}.hostIp`)} />
                <TextField label="Host port" mono inputMode="numeric" value={p.hostPort} placeholder="random" onChange={(v) => updateRow("ports", i, { hostPort: v })} error={errorFor(`${f}.hostPort`)} />
                <TextField label="Container port" mono inputMode="numeric" value={p.containerPort} onChange={(v) => updateRow("ports", i, { containerPort: v })} error={errorFor(`${f}.containerPort`)} />
                <SelectField
                  label="Protocol"
                  value={p.protocol}
                  onChange={(v) => updateRow("ports", i, { protocol: v })}
                  options={[["tcp", "tcp"], ["udp", "udp"], ["sctp", "sctp"]]}
                  error={errorFor(`${f}.protocol`)}
                />
                <IconButton label={`Remove port ${i + 1}`} tone="danger" className="size-8" onClick={() => removeRow("ports", i)}>
                  <X aria-hidden="true" />
                </IconButton>
              </div>
            </div>
          );
        })}
        <ErrorText error={errorFor("ports")} />
        <div>
          <Button onClick={() => set("ports", [...form.ports, { hostIp: "", hostPort: "", containerPort: "", protocol: "tcp" }])}>
            <Plus aria-hidden="true" />
            Add port
          </Button>
        </div>
      </Section>

      <Section
        title="Volumes and mounts"
        open={open.has("mounts")}
        onToggle={() => toggle("mounts")}
        summary={form.mounts.length ? `${form.mounts.length} mounts` : "none"}
      >
        {form.mounts.map((m, i) => {
          const f = `mounts[${i}]`;
          return (
            <div key={i} role="group" aria-label={`Mount ${i + 1}`} className="space-y-2 rounded-md border border-line bg-surface-2 p-3">
              <div className="grid items-end gap-2 sm:grid-cols-[8rem_1fr_1fr_auto]">
                <SelectField
                  label="Type"
                  value={m.type}
                  onChange={(v) => updateRow("mounts", i, { type: v as MountType })}
                  options={[["volume", "Volume"], ["bind", "Host folder"], ["tmpfs", "tmpfs"]]}
                  error={errorFor(`${f}.type`)}
                />
                {m.type === "tmpfs" ? (
                  <TextField label="Size (MB)" mono inputMode="decimal" value={m.sizeMb} placeholder="default" onChange={(v) => updateRow("mounts", i, { sizeMb: v })} error={errorFor(`${f}.tmpfsSizeBytes`)} />
                ) : (
                  <TextField
                    label={m.type === "bind" ? "Host path" : "Volume"}
                    mono
                    value={m.source}
                    placeholder={m.type === "bind" ? "/srv/data" : "empty = new anonymous volume"}
                    onChange={(v) => updateRow("mounts", i, { source: v })}
                    error={errorFor(`${f}.source`)}
                  />
                )}
                <TextField label="Container path" mono value={m.target} placeholder="/data" onChange={(v) => updateRow("mounts", i, { target: v })} error={errorFor(`${f}.target`)} />
                <IconButton label={`Remove mount ${i + 1}`} tone="danger" className="size-8" onClick={() => removeRow("mounts", i)}>
                  <X aria-hidden="true" />
                </IconButton>
              </div>
              {m.type !== "tmpfs" && <Check label="Read-only" checked={m.readOnly} onChange={(v) => updateRow("mounts", i, { readOnly: v })} />}
              <ErrorText error={errorFor(`${f}.readOnly`)} />
            </div>
          );
        })}
        <div>
          <Button
            onClick={() =>
              set("mounts", [...form.mounts, { type: "volume", source: "", target: "", readOnly: false, sizeMb: "", origSizeBytes: 0 }])
            }
          >
            <Plus aria-hidden="true" />
            Add mount
          </Button>
        </div>
      </Section>

      <Section
        title="Environment"
        open={open.has("env")}
        onToggle={() => toggle("env")}
        summary={form.env.length ? `${form.env.length} variables` : "none"}
      >
        <KeyValueEditor
          label="Environment"
          value={form.env}
          onChange={(v) => set("env", v)}
          keyPlaceholder="NAME"
          addLabel="Add variable"
          errors={indexedErrors("env", envRowOf)}
        />
        <ErrorText error={errorFor("env")} />
        {envPaste === null ? (
          <Button onClick={() => setEnvPaste("")}>Paste .env</Button>
        ) : (
          <div className="space-y-2">
            <label className="block space-y-1">
              <span className="block text-sm font-medium">.env contents</span>
              <textarea
                className={`${inputClass} h-32 w-full font-mono`}
                value={envPaste}
                placeholder={"# comments are skipped\nexport NAME=value\nQUOTED=\"two words\""}
                onChange={(e) => setEnvPaste(e.target.value)}
              />
            </label>
            {envPasteErrors.map((e) => (
              <ErrorText key={e} error={e} />
            ))}
            <div className="flex gap-2">
              <Button variant="primary" onClick={addPastedEnv}>
                Add variables
              </Button>
              <Button
                onClick={() => {
                  setEnvPaste(null);
                  setEnvPasteErrors([]);
                }}
              >
                Cancel
              </Button>
            </div>
          </div>
        )}
      </Section>

      <Section
        title="Labels"
        open={open.has("labels")}
        onToggle={() => toggle("labels")}
        summary={form.labels.length ? `${form.labels.length} labels` : "none"}
      >
        <KeyValueEditor label="Labels" value={form.labels} onChange={(v) => set("labels", v)} addLabel="Add label" />
        <ErrorText error={errorFor("labels")} />
      </Section>

      <Section title="Network" open={open.has("network")} onToggle={() => toggle("network")} summary={form.network}>
        <NetworkField hostId={hostId} value={form.network} onChange={(v) => set("network", v)} error={errorFor("network")} />
        {userNet && (
          <>
            <div className="space-y-1">
              <p className="text-sm font-medium">Aliases</p>
              <ListEditor label="Aliases" value={form.aliases} onChange={(v) => set("aliases", v)} errors={indexedErrors("aliases")} addLabel="Add alias" />
              <ErrorText error={errorFor("aliases")} />
            </div>
            <TextField label="Fixed IPv4 address" mono value={form.ipv4} placeholder="automatic" onChange={(v) => set("ipv4", v)} error={errorFor("ipv4")} className="sm:w-64" />
          </>
        )}
      </Section>

      <Section title="Restart policy" open={open.has("restart")} onToggle={() => toggle("restart")} summary={form.restart}>
        <div className="grid gap-4 sm:grid-cols-2">
          <SelectField
            label="Restart"
            value={form.restart}
            onChange={(v) => set("restart", v)}
            options={[
              ["no", "Never"],
              ["always", "Always"],
              ["unless-stopped", "Unless stopped"],
              ["on-failure", "On failure"],
            ]}
            error={errorFor("restart.name")}
          />
          {form.restart === "on-failure" && (
            <TextField label="Maximum retries" inputMode="numeric" value={form.maxRetries} placeholder="unlimited" onChange={(v) => set("maxRetries", v)} error={errorFor("restart.maxRetries")} />
          )}
        </div>
      </Section>

      <Section title="Resources" open={open.has("resources")} onToggle={() => toggle("resources")} summary={form.memoryMb ? `${form.memoryMb} MB` : "no limits"}>
        <div className="grid gap-4 sm:grid-cols-2">
          <TextField label="Memory limit (MB)" inputMode="decimal" value={form.memoryMb} placeholder="no limit" onChange={(v) => set("memoryMb", v)} error={errorFor("resources.memoryBytes")} />
          <TextField label="Memory reservation (MB)" inputMode="decimal" value={form.memoryReservationMb} placeholder="none" onChange={(v) => set("memoryReservationMb", v)} error={errorFor("resources.memoryReservationBytes")} />
          <TextField label="CPUs" inputMode="decimal" value={form.cpus} placeholder="no limit" hint="e.g. 1.5 for one and a half CPUs" onChange={(v) => set("cpus", v)} error={errorFor("resources.nanoCpus")} />
          <TextField label="CPU shares" inputMode="numeric" value={form.cpuShares} placeholder="1024" onChange={(v) => set("cpuShares", v)} error={errorFor("resources.cpuShares")} />
          <TextField label="Process limit" inputMode="numeric" value={form.pidsLimit} placeholder="no limit" onChange={(v) => set("pidsLimit", v)} error={errorFor("resources.pidsLimit")} />
        </div>
      </Section>

      <Section title="GPU" open={open.has("gpu")} onToggle={() => toggle("gpu")} summary={gpuSummary(form.gpu) ?? "none"}>
        <GpuSection
          hostId={hostId}
          value={form.gpu}
          onChange={(v) => set("gpu", v)}
          error={fieldError && sectionOf(fieldError.field) === "gpu" ? fieldError : null}
        />
      </Section>

      <Section title="Security" open={open.has("security")} onToggle={() => toggle("security")} summary={form.privileged ? "privileged" : undefined}>
        <Check label="Privileged" checked={form.privileged} onChange={(v) => set("privileged", v)} />
        {form.privileged && (
          <p role="alert" className="rounded-md border border-bad/40 bg-bad-bg px-3 py-2 text-sm text-bad">
            A privileged container has full access to the host: all devices and every capability. Use it only for images you
            trust completely.
          </p>
        )}
        <CapPicker label="Add capabilities" field="capAdd" value={form.capAdd} onChange={(v) => set("capAdd", v)} errorFor={errorFor} />
        <CapPicker label="Drop capabilities" field="capDrop" value={form.capDrop} onChange={(v) => set("capDrop", v)} errorFor={errorFor} />
        <div className="space-y-2">
          <p className="text-sm font-medium">Devices</p>
          {form.devices.map((d, i) => {
            const f = `devices[${i}]`;
            return (
              <div key={i} role="group" aria-label={`Device ${i + 1}`} className="grid items-end gap-2 sm:grid-cols-[1fr_1fr_6rem_auto]">
                <TextField label="Host device" mono value={d.hostPath} placeholder="/dev/fuse" onChange={(v) => updateRow("devices", i, { hostPath: v })} error={errorFor(`${f}.hostPath`)} />
                <TextField label="Container path" mono value={d.containerPath} placeholder="same" onChange={(v) => updateRow("devices", i, { containerPath: v })} error={errorFor(`${f}.containerPath`)} />
                <TextField label="Permissions" mono value={d.perms} placeholder="rwm" onChange={(v) => updateRow("devices", i, { perms: v })} error={errorFor(`${f}.perms`)} />
                <IconButton label={`Remove device ${i + 1}`} tone="danger" className="size-8" onClick={() => removeRow("devices", i)}>
                  <X aria-hidden="true" />
                </IconButton>
              </div>
            );
          })}
          <div>
            <Button onClick={() => set("devices", [...form.devices, { hostPath: "", containerPath: "", perms: "" }])}>
              <Plus aria-hidden="true" />
              Add device
            </Button>
          </div>
        </div>
      </Section>

      <div className={`${stickyBar} justify-end`}>
        <ButtonLink to={containersPath}>Cancel</ButtonLink>
        <Button type="submit" variant="primary" disabled={mutation.isPending}>
          {mutation.isPending ? (mode === "edit" ? "Recreating…" : "Creating…") : submitLabel}
        </Button>
      </div>
    </form>
  );
}

/**
 * The spec an app template put in the navigation state (location.state
 * .templateSpec, see pages/templates), or null. The user reviews it in the
 * form before creating anything.
 */
function templatePrefill(state: unknown): { spec: ContainerSpec; notice: string; open: SectionId[] } | null {
  if (!state || typeof state !== "object" || !("templateSpec" in state)) return null;
  const raw = (state as { templateSpec?: unknown; templateTitle?: unknown }).templateSpec;
  if (!raw || typeof raw !== "object" || typeof (raw as { image?: unknown }).image !== "string") return null;
  const title = (state as { templateTitle?: unknown }).templateTitle;
  const from = typeof title === "string" && title ? `the app template ${title}` : "an app template";
  const spec = normalizeSpec(raw as RawContainerSpec);
  // Settings that are easy to miss when their section stays closed.
  const open: SectionId[] = [];
  if (spec.privileged || spec.capAdd.length > 0 || spec.capDrop.length > 0 || spec.devices.length > 0) open.push("security");
  if (Object.keys(spec.labels).length > 0) open.push("labels");
  return {
    spec,
    notice: `Prefilled from ${from}. Review every setting, then create the container.`,
    open,
  };
}

/**
 * Create a container from a form, or edit (recreate) / duplicate an existing
 * one: /containers/new, /containers/:id/edit, /containers/:id/duplicate.
 */
export function ContainerFormPage({ mode }: { mode: ContainerFormMode }) {
  const { hostId = "", id = "" } = useParams();
  const location = useLocation();
  const needsSpec = mode !== "create";
  const q = useContainerSpec(hostId, id, needsSpec);
  const containersPath = `/hosts/${encodeURIComponent(hostId)}/containers`;

  let body: ReactNode;
  const fromTemplate = mode === "create" ? templatePrefill(location.state) : null;
  if (fromTemplate) {
    body = (
      <ContainerForm
        mode={mode}
        hostId={hostId}
        containerId=""
        initial={fromTemplate.spec}
        notices={[fromTemplate.notice]}
        extraOpen={fromTemplate.open}
      />
    );
  } else if (!needsSpec) {
    body = <ContainerForm mode={mode} hostId={hostId} containerId="" initial={emptySpec()} notices={[]} />;
  } else if (q.error) {
    body = <ErrorBanner>{q.error.message}</ErrorBanner>;
  } else if (!q.data) {
    body = <p className="text-muted">Loading…</p>;
  } else if (mode === "duplicate") {
    const d = duplicateSpec(q.data);
    body = <ContainerForm mode={mode} hostId={hostId} containerId={id} initial={d.spec} notices={d.notices} />;
  } else {
    body = <ContainerForm mode={mode} hostId={hostId} containerId={id} initial={q.data} notices={[]} />;
  }

  return (
    <section className="max-w-4xl space-y-4">
      <DetailHeader
        back={{ to: containersPath, label: "Containers" }}
        title={titles[mode]}
        subtitle={needsSpec && q.data?.name ? <span className="font-mono text-code">{q.data.name}</span> : undefined}
      />
      {body}
    </section>
  );
}
