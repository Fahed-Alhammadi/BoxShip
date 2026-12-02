import { useEffect, useId, useState, type FormEvent } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError } from "../api/client";
import {
  deleteMetricsHistory,
  estimateHistoryBytes,
  saveServerSettings,
  serverSettingsKey,
  useServerSettings,
  type NumericSetting,
  type ServerSettings,
  type ServerSettingsResponse,
} from "../api/settings";
import { useAuth } from "../auth/context";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { FormSection, SettingsHeader } from "../components/SettingsList";
import { Button, ErrorBanner, inputClass, stickyBar } from "../components/ui";
import { formatBytes } from "../format";

type Form = Record<NumericSetting, string> & {
  logLevel: string;
  templatesUrl: string;
  fetchPrivateNetworks: boolean;
  metricsEnabled: boolean;
  updatesCheckEnabled: boolean;
  updatesHubThroughEngine: boolean;
  selfUpdateDownload: boolean;
};

interface FieldDef {
  name: NumericSetting;
  label: string;
  unit: string;
  hint?: string;
}

const groups: { title: string; description: string; fields: FieldDef[] }[] = [
  {
    title: "Sign-in",
    description: "Session length and the limit on failed sign-ins.",
    fields: [
      { name: "sessionTtlHours", label: "Session length", unit: "hours", hint: "Applies to new sign-ins and the next activity of current ones." },
      { name: "loginMaxFailures", label: "Failed sign-ins allowed", unit: "attempts" },
      { name: "loginWindowMinutes", label: "Failed sign-in window", unit: "minutes" },
    ],
  },
  {
    title: "Limits",
    description: "Largest uploads and downloads, and idle consoles.",
    fields: [
      { name: "uploadLimitMb", label: "Upload size (build context, image import)", unit: "MB" },
      { name: "volumeDownloadLimitMb", label: "Volume file download size", unit: "MB" },
      { name: "consoleIdleMinutes", label: "Console idle timeout", unit: "minutes", hint: "0 keeps idle consoles open." },
    ],
  },
  {
    title: "Hosts",
    description: "Adding hosts that run the agent.",
    fields: [
      {
        name: "agentJoinTokenHours",
        label: "Join token valid for",
        unit: "hours",
        hint: "How long a new host's join token works before the agent must connect.",
      },
    ],
  },
  {
    title: "Stacks",
    description: "Compose operations and stack file sizes.",
    fields: [
      {
        name: "stackDeployTimeoutMinutes",
        label: "Stack operation timeout",
        unit: "minutes",
        hint: "Longest a deploy, pull, stop or removal may run.",
      },
      {
        name: "stackFileLimitKb",
        label: "Stack file size",
        unit: "KiB",
        hint: "For compose.yaml and .env each, and for files read to adopt a stack or fetched from Git.",
      },
    ],
  },
];

/** The App templates card: its number field (with the URL and switch rendered next to it). */
const templateCacheField: FieldDef = {
  name: "templateCacheMinutes",
  label: "Keep the fetched list for",
  unit: "minutes",
  hint: "0 fetches the list every time.",
};

/** The Metrics card: its number fields (with the history switch and the size estimate around them). */
const metricsFields: FieldDef[] = [
  { name: "metricsIntervalSeconds", label: "Sample every", unit: "seconds", hint: "One history point per host and container." },
  { name: "metricsRetentionHours", label: "Keep history for", unit: "hours" },
  {
    name: "metricsMaxContainersPerHost",
    label: "Containers per host",
    unit: "containers",
    hint: "Running containers sampled per host. 0 keeps host metrics only.",
  },
  { name: "metricsLiveSeconds", label: "Live view refresh", unit: "seconds" },
  {
    name: "metricsDiskMinutes",
    label: "Check disk space every",
    unit: "minutes",
    hint: "Runs a short-lived helper container on each host. 0 turns it off.",
  },
];

/** The Image updates card: its number fields (with the two switches around them). */
const imageUpdateFields: FieldDef[] = [
  { name: "updatesCheckHours", label: "Check every", unit: "hours" },
  {
    name: "updatesHealthSeconds",
    label: "Wait for an updated container",
    unit: "seconds",
    hint: "Wait this long for an updated container to run or be healthy; otherwise the old one is restored.",
  },
  {
    name: "updatesStableSeconds",
    label: "Running time without a health check",
    unit: "seconds",
    hint: "Without a health check, it must keep running this long.",
  },
];

/** Shown under the "keep the previous version" switch while it is on. */
const keepRollbackField: FieldDef = {
  name: "updatesKeepRollbackDays",
  label: "Keep it for",
  unit: "days",
  hint: "After this time the previous version is deleted and Roll back is no longer offered.",
};
/** Days used when the switch is turned on from "delete". */
const KEEP_ROLLBACK_DEFAULT_DAYS = "7";

/** The BoxShip updates card: its number field. */
const selfUpdateFields: FieldDef[] = [
  {
    name: "selfUpdateHealthSeconds",
    label: "Wait for the new version",
    unit: "seconds",
    hint: "If the new BoxShip is not healthy in time, the current one is restored.",
  },
];

const numericFields: FieldDef[] = [
  ...groups.flatMap((g) => g.fields),
  templateCacheField,
  ...metricsFields,
  ...imageUpdateFields,
  keepRollbackField,
  ...selfUpdateFields,
];

/** Shown under the Docker Hub switch when it is on: what it costs. */
const HUB_ENGINE_COST =
  "Each check then counts as a Docker Hub pull (100 per 6 hours without a login, 200 with a free account). Use it only when the server cannot reach Docker Hub.";

/** Example container counts for the size estimate. */
const ESTIMATE_CONTAINERS = 30;

function sizeEstimate(form: Form): string | null {
  const interval = Number(form.metricsIntervalSeconds);
  const hours = Number(form.metricsRetentionHours);
  const cap = Number(form.metricsMaxContainersPerHost);
  if (![interval, hours, cap].every((n) => Number.isInteger(n) && n >= 0) || interval === 0 || hours === 0) return null;
  const typical = estimateHistoryBytes(interval, hours, Math.min(cap, ESTIMATE_CONTAINERS));
  const full = estimateHistoryBytes(interval, hours, cap);
  if (cap <= ESTIMATE_CONTAINERS) {
    return `Estimated database size: about ${formatBytes(full)} per host with ${cap} containers.`;
  }
  return `Estimated database size: about ${formatBytes(typical)} per host with ${ESTIMATE_CONTAINERS} containers, up to ${formatBytes(full)} with ${cap}.`;
}

function toForm(v: ServerSettings): Form {
  return {
    sessionTtlHours: String(v.sessionTtlHours),
    loginMaxFailures: String(v.loginMaxFailures),
    loginWindowMinutes: String(v.loginWindowMinutes),
    uploadLimitMb: String(v.uploadLimitMb),
    volumeDownloadLimitMb: String(v.volumeDownloadLimitMb),
    consoleIdleMinutes: String(v.consoleIdleMinutes),
    agentJoinTokenHours: String(v.agentJoinTokenHours),
    stackDeployTimeoutMinutes: String(v.stackDeployTimeoutMinutes),
    stackFileLimitKb: String(v.stackFileLimitKb),
    templateCacheMinutes: String(v.templateCacheMinutes),
    metricsIntervalSeconds: String(v.metricsIntervalSeconds),
    metricsRetentionHours: String(v.metricsRetentionHours),
    metricsMaxContainersPerHost: String(v.metricsMaxContainersPerHost),
    metricsLiveSeconds: String(v.metricsLiveSeconds),
    metricsDiskMinutes: String(v.metricsDiskMinutes),
    updatesCheckHours: String(v.updatesCheckHours),
    updatesHealthSeconds: String(v.updatesHealthSeconds),
    updatesStableSeconds: String(v.updatesStableSeconds),
    updatesKeepRollbackDays: String(v.updatesKeepRollbackDays),
    selfUpdateHealthSeconds: String(v.selfUpdateHealthSeconds),
    logLevel: v.logLevel,
    templatesUrl: v.templatesUrl,
    fetchPrivateNetworks: v.fetchPrivateNetworks,
    metricsEnabled: v.metricsEnabled,
    updatesCheckEnabled: v.updatesCheckEnabled,
    updatesHubThroughEngine: v.updatesHubThroughEngine,
    selfUpdateDownload: v.selfUpdateDownload,
  };
}

function sameForm(a: Form, b: Form): boolean {
  return (Object.keys(a) as (keyof Form)[]).every((k) => a[k] === b[k]);
}

/** Client-side check mirroring the server bounds; returns [field, message] or null. */
function check(form: Form, data: ServerSettingsResponse): [keyof Form, string] | null {
  for (const f of numericFields) {
    const [min, max] = data.bounds[f.name];
    const raw = form[f.name].trim();
    const n = Number(raw);
    if (raw === "" || !Number.isInteger(n) || n < min || n > max) return [f.name, `must be between ${min} and ${max}`];
  }
  const url = form.templatesUrl.trim();
  if (url !== "" && (!url.startsWith("https://") || /\s/.test(url) || url.length > 2048)) {
    return ["templatesUrl", "must be empty or an https:// address"];
  }
  return null;
}

function NumberField({
  def,
  value,
  bounds,
  error,
  onChange,
}: {
  def: FieldDef;
  value: string;
  bounds: [number, number];
  error?: string;
  onChange: (v: string) => void;
}) {
  const id = useId();
  return (
    <div className="space-y-1">
      <label htmlFor={id} className="block text-sm font-medium">
        {def.label}
      </label>
      <div className="flex items-center gap-2">
        <input
          id={id}
          type="number"
          inputMode="numeric"
          min={bounds[0]}
          max={bounds[1]}
          step={1}
          className={`${inputClass} w-32`}
          value={value}
          aria-invalid={error ? true : undefined}
          aria-describedby={`${id}-hint`}
          onChange={(e) => onChange(e.target.value)}
        />
        <span className="text-sm text-muted">{def.unit}</span>
      </div>
      <p id={`${id}-hint`} className="text-xs text-muted">
        {bounds[0]}–{bounds[1]} {def.unit}.{def.hint ? ` ${def.hint}` : ""}
      </p>
      {error && <p className="text-xs text-bad">{error}</p>}
    </div>
  );
}

function SettingsForm({ data }: { data: ServerSettingsResponse }) {
  const queryClient = useQueryClient();
  const saved = toForm(data.values);
  const [form, setForm] = useState<Form>(saved);
  const [fieldError, setFieldError] = useState<{ field: string; message: string } | null>(null);
  const [toast, setToast] = useState(false);
  const levelId = useId();
  const urlId = useId();
  const privateId = useId();
  const metricsId = useId();
  const updatesId = useId();
  const hubId = useId();
  const downloadId = useId();
  const keepId = useId();
  const keepPrevious = form.updatesKeepRollbackDays.trim() !== "0";
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleted, setDeleted] = useState(false);

  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(() => setToast(false), 3000);
    return () => clearTimeout(t);
  }, [toast]);

  const mutation = useMutation({
    mutationFn: saveServerSettings,
    onSuccess: (res) => {
      queryClient.setQueryData(serverSettingsKey, res);
      setForm(toForm(res.values));
      setToast(true);
    },
    onError: (err) => {
      if (err instanceof ApiError && err.field) setFieldError({ field: err.field, message: err.message });
    },
  });

  const deleteHistory = useMutation({
    mutationFn: deleteMetricsHistory,
    onSuccess: () => {
      setDeleted(true);
      void queryClient.invalidateQueries({ queryKey: ["metrics"] });
    },
  });

  const set = (k: keyof Form, v: string | boolean) => {
    setForm((f) => ({ ...f, [k]: v }));
    setFieldError(null);
  };

  function submit(e: FormEvent) {
    e.preventDefault();
    const bad = check(form, data);
    if (bad) {
      setFieldError({ field: bad[0], message: bad[1] });
      return;
    }
    const v: ServerSettings = {
      sessionTtlHours: Number(form.sessionTtlHours),
      loginMaxFailures: Number(form.loginMaxFailures),
      loginWindowMinutes: Number(form.loginWindowMinutes),
      uploadLimitMb: Number(form.uploadLimitMb),
      volumeDownloadLimitMb: Number(form.volumeDownloadLimitMb),
      consoleIdleMinutes: Number(form.consoleIdleMinutes),
      agentJoinTokenHours: Number(form.agentJoinTokenHours),
      stackDeployTimeoutMinutes: Number(form.stackDeployTimeoutMinutes),
      stackFileLimitKb: Number(form.stackFileLimitKb),
      templateCacheMinutes: Number(form.templateCacheMinutes),
      metricsEnabled: form.metricsEnabled,
      metricsIntervalSeconds: Number(form.metricsIntervalSeconds),
      metricsRetentionHours: Number(form.metricsRetentionHours),
      metricsMaxContainersPerHost: Number(form.metricsMaxContainersPerHost),
      metricsLiveSeconds: Number(form.metricsLiveSeconds),
      metricsDiskMinutes: Number(form.metricsDiskMinutes),
      updatesCheckEnabled: form.updatesCheckEnabled,
      updatesCheckHours: Number(form.updatesCheckHours),
      updatesHubThroughEngine: form.updatesHubThroughEngine,
      updatesHealthSeconds: Number(form.updatesHealthSeconds),
      updatesStableSeconds: Number(form.updatesStableSeconds),
      updatesKeepRollbackDays: Number(form.updatesKeepRollbackDays),
      selfUpdateDownload: form.selfUpdateDownload,
      selfUpdateHealthSeconds: Number(form.selfUpdateHealthSeconds),
      logLevel: form.logLevel,
      templatesUrl: form.templatesUrl.trim(),
      fetchPrivateNetworks: form.fetchPrivateNetworks,
    };
    mutation.mutate(v);
  }

  const errorFor = (k: string) => (fieldError?.field === k ? fieldError.message : undefined);
  const generalError = mutation.error && !(mutation.error instanceof ApiError && mutation.error.field) ? mutation.error.message : null;

  return (
    <form onSubmit={submit} className="space-y-4" noValidate>
      {generalError && <ErrorBanner>{generalError}</ErrorBanner>}
      {groups.map((g) => (
        <FormSection key={g.title} title={g.title} description={g.description} columns>
          {g.fields.map((f) => (
            <NumberField
              key={f.name}
              def={f}
              value={form[f.name]}
              bounds={data.bounds[f.name]}
              error={errorFor(f.name)}
              onChange={(v) => set(f.name, v)}
            />
          ))}
        </FormSection>
      ))}
      <FormSection title="App templates" description="An extra template list and how long it is kept." columns>
        <div className="space-y-1">
          <label htmlFor={urlId} className="block text-sm font-medium">
            Template list address
          </label>
          <input
            id={urlId}
            type="url"
            inputMode="url"
            placeholder="https://example.com/templates.json"
            className={`${inputClass} w-full`}
            value={form.templatesUrl}
            aria-invalid={errorFor("templatesUrl") ? true : undefined}
            aria-describedby={`${urlId}-hint`}
            onChange={(e) => set("templatesUrl", e.target.value)}
          />
          <p id={`${urlId}-hint`} className="text-xs text-muted">
            A v2/v3 app-template JSON list, added to the built-in templates. Leave empty for the built-in list only.
          </p>
          {errorFor("templatesUrl") && <p className="text-xs text-bad">{errorFor("templatesUrl")}</p>}
        </div>
        <NumberField
          def={templateCacheField}
          value={form.templateCacheMinutes}
          bounds={data.bounds.templateCacheMinutes}
          error={errorFor("templateCacheMinutes")}
          onChange={(v) => set("templateCacheMinutes", v)}
        />
        <div className="space-y-1">
          <label htmlFor={privateId} className="flex cursor-pointer items-center gap-2 text-sm font-medium">
            <input
              id={privateId}
              type="checkbox"
              className="size-4 cursor-pointer accent-accent"
              checked={form.fetchPrivateNetworks}
              aria-describedby={`${privateId}-hint`}
              onChange={(e) => set("fetchPrivateNetworks", e.target.checked)}
            />
            Allow template and Git addresses on private networks
          </label>
          <p id={`${privateId}-hint`} className="pl-6 text-xs text-muted">
            For a template list or Git server on your own network (10.x, 172.16–31.x, 192.168.x). Local and link-local
            addresses stay blocked.
          </p>
        </div>
      </FormSection>
      <FormSection title="Metrics" description="History for the host and container dashboards." columns>
        <div className="space-y-1">
          <label htmlFor={metricsId} className="flex cursor-pointer items-center gap-2 text-sm font-medium">
            <input
              id={metricsId}
              type="checkbox"
              className="size-4 cursor-pointer accent-accent"
              checked={form.metricsEnabled}
              aria-describedby={`${metricsId}-hint`}
              onChange={(e) => set("metricsEnabled", e.target.checked)}
            />
            Keep metrics history
          </label>
          <p id={`${metricsId}-hint`} className="pl-6 text-xs text-muted">
            Stores host and container CPU, memory, network and disk use for the dashboards. Live views work either way.
          </p>
        </div>
        {metricsFields.map((f) => (
          <NumberField
            key={f.name}
            def={f}
            value={form[f.name]}
            bounds={data.bounds[f.name]}
            error={errorFor(f.name)}
            onChange={(v) => set(f.name, v)}
          />
        ))}
        {sizeEstimate(form) && (
          <p className="rounded-md border border-line bg-surface-2 px-3 py-2 text-xs text-muted">{sizeEstimate(form)}</p>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="danger"
            disabled={deleteHistory.isPending}
            onClick={() => {
              setDeleted(false);
              setConfirmDelete(true);
            }}
          >
            Delete history
          </Button>
          {deleted && (
            <span role="status" className="text-sm text-ok">
              History deleted.
            </span>
          )}
        </div>
        {deleteHistory.error && <ErrorBanner>{deleteHistory.error.message}</ErrorBanner>}
        {confirmDelete && (
          <ConfirmDialog
            title="Delete all metrics history?"
            confirmLabel="Delete history"
            danger
            onCancel={() => setConfirmDelete(false)}
            onConfirm={() => {
              setConfirmDelete(false);
              deleteHistory.mutate();
            }}
          >
            Stored metrics of every host and container are removed. New samples start with the next interval.
          </ConfirmDialog>
        )}
      </FormSection>
      <FormSection title="Image updates" description="How container images are checked for newer versions and updated." columns>
        <div className="space-y-1">
          <label htmlFor={updatesId} className="flex cursor-pointer items-center gap-2 text-sm font-medium">
            <input
              id={updatesId}
              type="checkbox"
              className="size-4 cursor-pointer accent-accent"
              checked={form.updatesCheckEnabled}
              aria-describedby={`${updatesId}-hint`}
              onChange={(e) => set("updatesCheckEnabled", e.target.checked)}
            />
            Check for newer images
          </label>
          <p id={`${updatesId}-hint`} className="pl-6 text-xs text-muted">
            Compares each running container&apos;s image with its registry. Containers and stacks set to Automatic on a
            host&apos;s Updates page are updated right after a check; everything else waits for a click.
          </p>
        </div>
        {imageUpdateFields.map((f) => (
          <NumberField
            key={f.name}
            def={f}
            value={form[f.name]}
            bounds={data.bounds[f.name]}
            error={errorFor(f.name)}
            onChange={(v) => set(f.name, v)}
          />
        ))}
        <div className="space-y-2">
          <div className="space-y-1">
            <label htmlFor={keepId} className="flex cursor-pointer items-center gap-2 text-sm font-medium">
              <input
                id={keepId}
                type="checkbox"
                className="size-4 cursor-pointer accent-accent"
                checked={keepPrevious}
                aria-describedby={`${keepId}-hint`}
                onChange={(e) => set("updatesKeepRollbackDays", e.target.checked ? KEEP_ROLLBACK_DEFAULT_DAYS : "0")}
              />
              Keep the previous version after an update
            </label>
            <p id={`${keepId}-hint`} className="pl-6 text-xs text-muted">
              {keepPrevious
                ? "The old image stays on the host so you can roll back with one click."
                : "The old image is deleted right after a successful update. Rolling back later is not possible."}
            </p>
          </div>
          {keepPrevious && (
            <div className="pl-6">
              <NumberField
                def={keepRollbackField}
                value={form.updatesKeepRollbackDays}
                bounds={[1, data.bounds.updatesKeepRollbackDays[1]]}
                error={errorFor("updatesKeepRollbackDays")}
                onChange={(v) => set("updatesKeepRollbackDays", v)}
              />
            </div>
          )}
        </div>
        <div className="space-y-1">
          <label htmlFor={hubId} className="flex cursor-pointer items-center gap-2 text-sm font-medium">
            <input
              id={hubId}
              type="checkbox"
              className="size-4 cursor-pointer accent-accent"
              checked={form.updatesHubThroughEngine}
              aria-describedby={`${hubId}-hint`}
              onChange={(e) => set("updatesHubThroughEngine", e.target.checked)}
            />
            Ask Docker Hub through each host&apos;s engine
          </label>
          <p id={`${hubId}-hint`} className="pl-6 text-xs text-muted">
            By default the server asks Docker Hub itself with requests that do not count as pulls.
          </p>
          {form.updatesHubThroughEngine && (
            <p role="note" className="ml-6 rounded-md bg-warn-bg px-2 py-1 text-xs text-warn">
              {HUB_ENGINE_COST}
            </p>
          )}
        </div>
      </FormSection>
      <FormSection title="BoxShip updates" description="New versions of this server and its agents." columns>
        <div className="space-y-1">
          <label htmlFor={downloadId} className="flex cursor-pointer items-center gap-2 text-sm font-medium">
            <input
              id={downloadId}
              type="checkbox"
              className="size-4 cursor-pointer accent-accent"
              checked={form.selfUpdateDownload}
              aria-describedby={`${downloadId}-hint`}
              onChange={(e) => set("selfUpdateDownload", e.target.checked)}
            />
            Download new versions in the background
          </label>
          <p id={`${downloadId}-hint`} className="pl-6 text-xs text-muted">
            Nothing changes until you choose Update in Settings → BoxShip updates.
          </p>
        </div>
        {selfUpdateFields.map((f) => (
          <NumberField
            key={f.name}
            def={f}
            value={form[f.name]}
            bounds={data.bounds[f.name]}
            error={errorFor(f.name)}
            onChange={(v) => set(f.name, v)}
          />
        ))}
      </FormSection>
      <FormSection title="Logging" description="How much the server writes to its log." columns>
        <div className="space-y-1">
        <label htmlFor={levelId} className="block text-sm font-medium">
          Log level
        </label>
        <select
          id={levelId}
          className={`${inputClass} w-40`}
          value={form.logLevel}
          onChange={(e) => set("logLevel", e.target.value)}
        >
          {data.logLevels.map((l) => (
            <option key={l} value={l}>
              {l}
            </option>
          ))}
        </select>
        <p className="text-xs text-muted">Changes the server log output immediately.</p>
        {errorFor("logLevel") && <p className="text-xs text-bad">{errorFor("logLevel")}</p>}
        </div>
      </FormSection>
      <div className={stickyBar}>
        {toast ? (
          <span role="status" className="text-sm text-ok">
            Settings saved.
          </span>
        ) : (
          !sameForm(form, saved) && <span className="text-sm text-muted">Unsaved changes</span>
        )}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Button
            onClick={() => {
              setForm(toForm(data.defaults));
              setFieldError(null);
            }}
          >
            Reset to defaults
          </Button>
          <Button type="submit" variant="primary" disabled={sameForm(form, saved) || mutation.isPending}>
            {mutation.isPending ? "Saving…" : "Save"}
          </Button>
        </div>
      </div>
    </form>
  );
}

export function ServerSettingsPage() {
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const q = useServerSettings(isAdmin);

  return (
    <section className="mx-auto max-w-4xl space-y-4">
      <SettingsHeader
        title="Server"
        description="Applied right away, without a restart."
      />
      {!isAdmin ? (
        <p className="text-sm text-muted">Only administrators can change server settings.</p>
      ) : (
        <>
          {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
          {q.isPending && !q.error && <p className="text-muted">Loading…</p>}
          {q.data && <SettingsForm data={q.data} />}
        </>
      )}
    </section>
  );
}
