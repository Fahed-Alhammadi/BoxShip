import { useState, type FormEvent, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useLocation, useNavigate, useParams } from "react-router";
import { ApiError } from "../../api/client";
import {
  COMPOSE_PROJECT_LABEL,
  createContainer,
  duplicateSpec,
  emptySpec,
  normalizeSpec,
  parseEnvFile,
  recreateContainer,
  specKey,
  useContainerSpec,
  validateSpec,
  type ContainerSpec,
  type CreateResult,
  type FieldError,
  type MountType,
  type PullPolicy,
  type RawContainerSpec,
} from "../../api/spec";
import { NotFound } from "../../components/LoadFailed";
import { GpuSection, gpuSummary } from "../../components/GpuSection";
import { KeyValueEditor } from "../../components/KeyValueEditor";
import { ListEditor } from "../../components/ListEditor";
import { Info, Plus, TriangleAlert, X } from "lucide-react";
import {
  Button,
  ButtonLink,
  DetailHeader,
  ErrorBanner,
  FormRow,
  IconButton,
  LineSkeleton,
  SkeletonLines,
  inputClass,
  panelClass,
  stickyBar,
} from "../../components/ui";
import { useUnsavedGuard } from "../../components/useUnsavedGuard";
import { useContainerList } from "../../api/containers";
import { useHost } from "../../api/hosts";
import { useActionsBlocked, useStackChanges } from "../../api/live";
import { toast } from "../../toast";
import { useMounted } from "../../components/useMounted";
import { type Form, envRows, toForm, toSpec, type SectionId, defaultOpen, sectionOf } from "./containerForm";
import { Section, ErrorText, TextField, Check, SelectField, CapPicker, NetworkField, besideField } from "./ContainerFormFields";

export type ContainerFormMode = "create" | "edit" | "duplicate";

const titles: Record<ContainerFormMode, string> = {
  create: "Create container",
  edit: "Edit container",
  duplicate: "Duplicate container",
};

/** Something to know before the form is sent. */
function Note({ tone = "info", children }: { tone?: "info" | "warn"; children: ReactNode }) {
  const Icon = tone === "warn" ? TriangleAlert : Info;
  return (
    <div
      role="note"
      className={`flex items-start gap-2.5 rounded-md border px-3 py-2 text-sm ${tone === "warn" ? "border-warn/40 bg-warn-bg text-warn" : "border-line bg-surface"}`}
    >
      <Icon aria-hidden="true" className={`mt-0.5 size-4 shrink-0 ${tone === "warn" ? "" : "text-accent"}`} />
      <div className="min-w-0 flex-1 [overflow-wrap:anywhere]">{children}</div>
    </div>
  );
}

const count = (n: number, noun: string) => (n === 0 ? "none" : `${n} ${noun}${n === 1 ? "" : "s"}`);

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
  const mounted = useMounted();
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

  // What the user changed, to ask before it is lost. While the request runs nothing is lost by leaving.
  const [atFirst] = useState(() => JSON.stringify([form, pull, start]));
  const dirty = !done && (JSON.stringify([form, pull, start]) !== atFirst || !!envPaste);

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
      const page = `${containersPath}/${encodeURIComponent(res.id)}`;
      if (!mounted.current) {
        // It took a while and the user went on: say it there, and leave them where they are.
        const what = `${mode === "edit" ? "Recreated" : "Created"} ${form.name || "the container"}`;
        toast(res.warnings.length ? `${what}, with warnings: ${res.warnings.join(" · ")}` : `${what}.`, {
          link: { to: page, label: "Open" },
        });
      } else if (res.warnings.length) setDone(res);
      // Back must not lead to the form of a container that is not there any more.
      else navigate(page, { replace: mode === "edit" });
    },
    onError: (err) => {
      if (!mounted.current) toast(`Could not ${mode === "edit" ? "recreate" : "create"} ${form.name || "the container"}: ${err.message}`, { tone: "bad" });
      else if (err instanceof ApiError && err.field === "force") setNeedsForce(true);
      else if (err instanceof ApiError && err.field) showError({ field: err.field, message: err.message });
    },
  });

  const guard = useUnsavedGuard(dirty && !mutation.isPending, mode === "edit" ? "this container" : "the new container");
  // An update or a compose run replaces a container by a new one of the same name: this form is then about one that is gone.
  const [openedAt] = useState(() => Date.now());
  const others = useContainerList(hostId, { enabled: mode === "edit" });
  const gone =
    mode === "edit" &&
    !mutation.isPending &&
    !mutation.isSuccess &&
    others.dataUpdatedAt >= openedAt &&
    !!others.data &&
    !others.data.some((c) => c.id.startsWith(containerId) || c.name === containerId);
  const successor = gone ? others.data?.find((c) => c.name === initial.name)?.id : undefined;
  const away = useActionsBlocked(useHost(hostId).host);
  const stackBusy = useStackChanges(hostId)(composeProject);
  const blocked = gone ? "This container was replaced or removed" : away || stackBusy;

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
      <div className={`space-y-3 p-4 ${panelClass}`}>
        <p role="status" className="text-sm text-ok">
          {mode === "edit" ? "Container recreated." : "Container created."}
        </p>
        <ul className="list-disc space-y-1 pl-5 text-sm text-warn">
          {done.warnings.map((w) => (
            <li key={w}>{w}</li>
          ))}
        </ul>
        <ButtonLink variant="primary" replace={mode === "edit"} to={`${containersPath}/${encodeURIComponent(done.id)}`}>
          Open container
        </ButtonLink>
      </div>
    );
  }

  return (
    <form onSubmit={submit} className="space-y-4" noValidate>
      {composeProject && (
        <Note tone="warn">
          This container belongs to the stack <strong>{composeProject}</strong>. Compose will replace it on its next{" "}
          <code className="font-mono text-code">up</code>; change the compose file too to keep this edit.
        </Note>
      )}
      {mode === "edit" && initial.mounts.length === 0 && (
        <Note tone="warn">This container has no volumes or bind mounts: everything it stored inside itself is lost when it is recreated.</Note>
      )}
      {notices.length > 0 && (
        <Note>
          {notices.length === 1 ? (
            notices[0]
          ) : (
            <ul className="space-y-0.5">
              {notices.map((n) => (
                <li key={n}>{n}</li>
              ))}
            </ul>
          )}
        </Note>
      )}
      {mode === "edit" && (
        <p className="max-w-prose text-sm text-muted">
          Saving recreates the container: the old one is stopped and kept until the new one runs, then removed. Volumes
          and bind mounts stay; files the container wrote anywhere else are lost. If anything fails, the old container is
          put back.
        </p>
      )}
      {gone && (
        <div role="alert" className="flex flex-wrap items-center justify-between gap-3 rounded-md border border-warn/40 bg-warn-bg px-3 py-2.5 text-sm">
          <span className="min-w-0 flex-1 basis-72">
            {successor
              ? `${initial.name} was replaced by a new container while you were editing. What you typed is still below, but it cannot be saved here.`
              : `${initial.name} was removed while you were editing. What you typed is still below, but it cannot be saved here.`}
          </span>
          {successor && <ButtonLink to={`${containersPath}/${encodeURIComponent(successor)}/edit`}>Edit the new container</ButtonLink>}
        </div>
      )}
      {generalError && <ErrorBanner>{generalError}</ErrorBanner>}
      {needsForce && (
        <div className={`p-4 ${panelClass}`}>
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

      <div className={`divide-y divide-line overflow-hidden ${panelClass}`}>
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
                <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] items-start gap-2 sm:grid-cols-[minmax(0,1fr)_7rem_7rem_6rem_auto]">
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
                  <IconButton label={`Remove port ${i + 1}`} tone="danger" className={`${besideField} max-sm:col-start-3 max-sm:row-start-1`} onClick={() => removeRow("ports", i)}>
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
          summary={count(form.mounts.length, "mount")}
        >
          {form.mounts.map((m, i) => {
            const f = `mounts[${i}]`;
            return (
              <div key={i} role="group" aria-label={`Mount ${i + 1}`} className="space-y-2 max-sm:rounded-md max-sm:border max-sm:border-line max-sm:p-3 sm:border-b sm:border-line sm:pb-4">
                <div className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-2 max-sm:[&>:nth-child(n+2)]:col-span-2 sm:grid-cols-[8rem_minmax(0,1fr)_minmax(0,1fr)_auto]">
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
                  <IconButton label={`Remove mount ${i + 1}`} tone="danger" className={`${besideField} max-sm:!col-span-1 max-sm:!col-start-2 max-sm:row-start-1`} onClick={() => removeRow("mounts", i)}>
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
          summary={count(form.env.length, "variable")}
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
              <FormRow label=".env contents">
                {(f) => (
                  <textarea
                    {...f}
                    className={`${inputClass} h-32 w-full py-2 font-mono`}
                    value={envPaste}
                    placeholder={"# comments are skipped\nexport NAME=value\nQUOTED=\"two words\""}
                    onChange={(e) => setEnvPaste(e.target.value)}
                  />
                )}
              </FormRow>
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
          summary={count(form.labels.length, "label")}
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
            <ErrorBanner>
              A privileged container has full access to the host: all devices and every capability. Use it only for images you
              trust completely.
            </ErrorBanner>
          )}
          <CapPicker label="Add capabilities" field="capAdd" value={form.capAdd} onChange={(v) => set("capAdd", v)} errorFor={errorFor} />
          <CapPicker label="Drop capabilities" field="capDrop" value={form.capDrop} onChange={(v) => set("capDrop", v)} errorFor={errorFor} />
          <div className="space-y-2">
            <p className="text-sm font-medium">Devices</p>
            {form.devices.map((d, i) => {
              const f = `devices[${i}]`;
              return (
                <div key={i} role="group" aria-label={`Device ${i + 1}`} className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-2 max-sm:[&>:nth-child(n+2)]:col-span-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_6rem_auto]">
                  <TextField label="Host device" mono value={d.hostPath} placeholder="/dev/fuse" onChange={(v) => updateRow("devices", i, { hostPath: v })} error={errorFor(`${f}.hostPath`)} />
                  <TextField label="Container path" mono value={d.containerPath} placeholder="same" onChange={(v) => updateRow("devices", i, { containerPath: v })} error={errorFor(`${f}.containerPath`)} />
                  <TextField label="Permissions" mono value={d.perms} placeholder="rwm" onChange={(v) => updateRow("devices", i, { perms: v })} error={errorFor(`${f}.perms`)} />
                  <IconButton label={`Remove device ${i + 1}`} tone="danger" className={`${besideField} max-sm:!col-span-1 max-sm:!col-start-2 max-sm:row-start-1`} onClick={() => removeRow("devices", i)}>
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

      </div>

      <div data-savebar="" className={stickyBar}>
        <span className="mr-auto text-sm text-muted max-sm:sr-only">{dirty && mode === "edit" ? "Unsaved changes" : ""}</span>
        <ButtonLink to={containersPath}>Cancel</ButtonLink>
        <Button type="submit" variant="primary" disabled={mutation.isPending || blocked !== ""} title={blocked || undefined}>
          {mutation.isPending ? (mode === "edit" ? "Recreating…" : "Creating…") : submitLabel}
        </Button>
      </div>
      {guard.dialog}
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
  } else if (q.error && !q.data) {
    // With data there is a form, and what was typed in it stays.
    return <NotFound q={q} kind="container" back={{ to: containersPath, label: "Containers" }} all="All containers" />;
  } else if (!q.data) {
    body = (
      <div className={panelClass}>
        <SkeletonLines rows={8} />
      </div>
    );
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
        subtitle={needsSpec ? (q.data?.name ?? (q.error ? undefined : <LineSkeleton className="w-32" />)) : undefined}
      />
      {body}
    </section>
  );
}
