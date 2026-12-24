import {
  estimateHistoryBytes,
  type NumericSetting,
  type ServerSettings,
  type ServerSettingsResponse,
} from "../api/settings";
import { formatBytes } from "../format";

export type Form = Record<NumericSetting, string> & {
  logLevel: string;
  templatesUrl: string;
  fetchPrivateNetworks: boolean;
  metricsEnabled: boolean;
  updatesCheckEnabled: boolean;
  updatesHubThroughEngine: boolean;
  selfUpdateDownload: boolean;
};

export interface FieldDef {
  name: NumericSetting;
  label: string;
  unit: string;
  hint?: string;
}

export const groups: { title: string; description: string; fields: FieldDef[] }[] = [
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
export const templateCacheField: FieldDef = {
  name: "templateCacheMinutes",
  label: "Keep the fetched list for",
  unit: "minutes",
  hint: "0 fetches the list every time.",
};

/** The Metrics card: its number fields (with the history switch and the size estimate around them). */
export const metricsFields: FieldDef[] = [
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
export const imageUpdateFields: FieldDef[] = [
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
export const keepRollbackField: FieldDef = {
  name: "updatesKeepRollbackDays",
  label: "Keep it for",
  unit: "days",
  hint: "After this time the previous version is deleted and Roll back is no longer offered.",
};
/** Days used when the switch is turned on from "delete". */
export const KEEP_ROLLBACK_DEFAULT_DAYS = "7";

/** The BoxShip updates card: its number field. */
export const selfUpdateFields: FieldDef[] = [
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
export const HUB_ENGINE_COST =
  "Each check then counts as a Docker Hub pull (100 per 6 hours without a login, 200 with a free account). Use it only when the server cannot reach Docker Hub.";

/** Example container counts for the size estimate. */
const ESTIMATE_CONTAINERS = 30;

export function sizeEstimate(form: Form): string | null {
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

export function toForm(v: ServerSettings): Form {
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

/** The settings as the API takes them, from a form that passed `check`. */
export function toSettings(form: Form): ServerSettings {
  const numbers = Object.fromEntries(numericFields.map((f) => [f.name, Number(form[f.name])])) as Record<NumericSetting, number>;
  return {
    ...numbers,
    metricsEnabled: form.metricsEnabled,
    updatesCheckEnabled: form.updatesCheckEnabled,
    updatesHubThroughEngine: form.updatesHubThroughEngine,
    selfUpdateDownload: form.selfUpdateDownload,
    logLevel: form.logLevel,
    templatesUrl: form.templatesUrl.trim(),
    fetchPrivateNetworks: form.fetchPrivateNetworks,
  };
}

const otherLabels: Record<Exclude<keyof Form, NumericSetting>, string> = {
  logLevel: "Log level",
  templatesUrl: "Template list address",
  fetchPrivateNetworks: "Allow template and Git addresses on private networks",
  metricsEnabled: "Keep metrics history",
  updatesCheckEnabled: "Check for newer images",
  updatesHubThroughEngine: "Ask Docker Hub through each host's engine",
  selfUpdateDownload: "Download new versions in the background",
};

/** A setting's name as the form shows it. */
export function fieldLabel(k: keyof Form): string {
  return numericFields.find((f) => f.name === k)?.label ?? otherLabels[k as keyof typeof otherLabels];
}

/** Client-side check mirroring the server bounds; returns [field, message] or null. */
export function check(form: Form, data: ServerSettingsResponse): [keyof Form, string] | null {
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
