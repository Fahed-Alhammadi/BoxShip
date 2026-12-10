import { useEffect, useId, useState, type FormEvent, type ReactNode } from "react";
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
import { SettingRow, SettingsGroup, SettingsHeader, groupAnchor, settingsPage } from "../components/SettingsList";
import { Button, ErrorBanner, Switch, inputClass, stickyBar, Loading } from "../components/ui";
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
    description: "Session length, how long a sign-in lasts at most, and the limit on failed sign-ins.",
    fields: [
      { name: "sessionTtlHours", label: "Session length", unit: "hours", hint: "Applies to new sign-ins and the next activity of current ones." },
      { name: "sessionMaxDays", label: "Sign in again after", unit: "days", hint: "However often a session is used, it ends this long after signing in." },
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
    sessionMaxDays: String(v.sessionMaxDays),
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
  nested,
  onChange,
}: {
  def: FieldDef;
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
function SwitchField({
  label,
  hint,
  checked,
  onChange,
  children,
}: {
  label: string;
  hint: ReactNode;
  checked: boolean;
  onChange: (on: boolean) => void;
  children?: ReactNode;
}) {
  const id = useId();
  return (
    <SettingRow
      label={label}
      htmlFor={id}
      hintId={`${id}-hint`}
      hint={hint}
      control={<Switch id={id} checked={checked} aria-describedby={`${id}-hint`} onChange={(e) => onChange(e.target.checked)} />}
    >
      {children}
    </SettingRow>
  );
}

/** Group titles in page order, for the "On this page" list. */
const GROUP_TITLES = [...groups.map((g) => g.title), "App templates", "Metrics", "Image updates", "BoxShip updates", "Logging"];


function SettingsForm({ data }: { data: ServerSettingsResponse }) {
  const queryClient = useQueryClient();
  const saved = toForm(data.values);
  const [form, setForm] = useState<Form>(saved);
  const [fieldError, setFieldError] = useState<{ field: string; message: string } | null>(null);
  const [toast, setToast] = useState(false);
  const levelId = useId();
  const urlId = useId();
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
      sessionMaxDays: Number(form.sessionMaxDays),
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

  const num = (f: FieldDef, nested = false) => (
    <NumberField
      key={f.name}
      def={f}
      value={form[f.name]}
      bounds={f.name === "updatesKeepRollbackDays" ? [1, data.bounds[f.name][1]] : data.bounds[f.name]}
      error={errorFor(f.name)}
      nested={nested}
      onChange={(v) => set(f.name, v)}
    />
  );

  return (
    <form onSubmit={submit} className="space-y-8" noValidate>
      {generalError && <ErrorBanner>{generalError}</ErrorBanner>}
      {groups.map((g) => (
        <SettingsGroup key={g.title} title={g.title} description={g.description}>
          {g.fields.map((f) => num(f))}
        </SettingsGroup>
      ))}
      <SettingsGroup title="App templates" description="An extra template list and how long it is kept.">
        <SettingRow
          wide
          label="Template list address"
          htmlFor={urlId}
          hintId={`${urlId}-hint`}
          hint="A v2/v3 app-template JSON list, added to the built-in templates. Leave empty for the built-in list only."
          error={errorFor("templatesUrl")}
          control={
            <input
              id={urlId}
              type="url"
              inputMode="url"
              placeholder="https://example.com/templates.json"
              className={`${inputClass} w-full font-mono text-code`}
              value={form.templatesUrl}
              aria-invalid={errorFor("templatesUrl") ? true : undefined}
              aria-describedby={`${urlId}-hint`}
              onChange={(e) => set("templatesUrl", e.target.value)}
            />
          }
        />
        {num(templateCacheField)}
        <SwitchField
          label="Allow template and Git addresses on private networks"
          hint="For a template list or Git server on your own network (10.x, 172.16–31.x, 192.168.x). Local and link-local addresses stay blocked."
          checked={form.fetchPrivateNetworks}
          onChange={(on) => set("fetchPrivateNetworks", on)}
        />
      </SettingsGroup>
      <SettingsGroup title="Metrics" description="History for the host and container dashboards.">
        <SwitchField
          label="Keep metrics history"
          hint="Stores host and container CPU, memory, network and disk use for the dashboards. Live views work either way."
          checked={form.metricsEnabled}
          onChange={(on) => set("metricsEnabled", on)}
        />
        {metricsFields.map((f) => num(f))}
        <SettingRow
          label="Stored history"
          hint={sizeEstimate(form) ?? "Stored metrics of every host and container."}
          control={
            <div className="flex flex-wrap items-center gap-2">
              {deleted && (
                <span role="status" className="text-sm text-ok">
                  History deleted.
                </span>
              )}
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
            </div>
          }
        >
          {deleteHistory.error && <ErrorBanner>{deleteHistory.error.message}</ErrorBanner>}
        </SettingRow>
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
      </SettingsGroup>
      <SettingsGroup title="Image updates" description="How container images are checked for newer versions and updated.">
        <SwitchField
          label="Check for newer images"
          hint="Compares each running container's image with its registry. Containers and stacks set to Automatic on a host's Updates page are updated right after a check; everything else waits for a click."
          checked={form.updatesCheckEnabled}
          onChange={(on) => set("updatesCheckEnabled", on)}
        />
        {imageUpdateFields.map((f) => num(f))}
        <SwitchField
          label="Keep the previous version after an update"
          hint={
            keepPrevious
              ? "The old image stays on the host so you can roll back with one click."
              : "The old image is deleted right after a successful update. Rolling back later is not possible."
          }
          checked={keepPrevious}
          onChange={(on) => set("updatesKeepRollbackDays", on ? KEEP_ROLLBACK_DEFAULT_DAYS : "0")}
        />
        {keepPrevious && num(keepRollbackField, true)}
        <SwitchField
          label="Ask Docker Hub through each host's engine"
          hint="By default the server asks Docker Hub itself with requests that do not count as pulls."
          checked={form.updatesHubThroughEngine}
          onChange={(on) => set("updatesHubThroughEngine", on)}
        >
          {form.updatesHubThroughEngine && (
            <p role="note" className="mt-2 rounded-md bg-warn-bg px-3 py-2 text-xs text-warn">
              {HUB_ENGINE_COST}
            </p>
          )}
        </SwitchField>
      </SettingsGroup>
      <SettingsGroup title="BoxShip updates" description="New versions of this server and its agents.">
        <SwitchField
          label="Download new versions in the background"
          hint="Nothing changes until you choose Update in Settings → BoxShip updates."
          checked={form.selfUpdateDownload}
          onChange={(on) => set("selfUpdateDownload", on)}
        />
        {selfUpdateFields.map((f) => num(f))}
      </SettingsGroup>
      <SettingsGroup title="Logging" description="How much the server writes to its log.">
        <SettingRow
          label="Log level"
          htmlFor={levelId}
          hint="Changes the server log output immediately."
          error={errorFor("logLevel")}
          control={
            <select
              id={levelId}
              className={`${inputClass} w-40 cursor-pointer`}
              value={form.logLevel}
              onChange={(e) => set("logLevel", e.target.value)}
            >
              {data.logLevels.map((l) => (
                <option key={l} value={l}>
                  {l}
                </option>
              ))}
            </select>
          }
        />
      </SettingsGroup>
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
    <section className={settingsPage.wide}>
      <SettingsHeader
        title="Server"
        description="Applied right away, without a restart."
      />
      {!isAdmin ? (
        <p className="text-sm text-muted">Only administrators can change server settings.</p>
      ) : (
        <div className="lg:grid lg:grid-cols-[11rem_minmax(0,1fr)] lg:gap-10">
          <nav aria-label="On this page" className="hidden lg:block">
            <ul className="sticky top-22 space-y-0.5 border-l border-line text-sm">
              {GROUP_TITLES.map((t) => (
                <li key={t}>
                  <a
                    href={`#${groupAnchor(t)}`}
                    className="-ml-px block border-l border-transparent py-1 pl-3 text-muted hover:border-line-strong hover:text-fg"
                  >
                    {t}
                  </a>
                </li>
              ))}
            </ul>
          </nav>
          <div className="min-w-0 space-y-4">
            {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
            {q.isPending && !q.error && <Loading />}
            {q.data && <SettingsForm data={q.data} />}
          </div>
        </div>
      )}
    </section>
  );
}
