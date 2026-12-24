// App templates API: queries and calls for /api/templates… and creating a
// stack from a template (Milestone 4, area B4). Types: types.ts.
import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { hostPath } from "./hosts";
import { useLivePoll } from "./live";
import { emptySpec, normalizeSpec, type ContainerSpec } from "./spec";
import type { Stack, Template, TemplateEnvField, TemplatesResponse } from "./types";

export const templatesKey = ["templates"] as const;

/** The catalogue (built-in list plus the admin's list), as the user may see it. */
export function useTemplates() {
  return useQuery({
    queryKey: templatesKey,
    queryFn: () => api.get<TemplatesResponse>("/templates"),
    staleTime: 60_000,
    refetchInterval: useLivePoll(60_000, false),
  });
}

/** Admins: fetch the admin list again now. Answers like GET /templates. */
export function refreshTemplates() {
  return api.post<TemplatesResponse>("/templates/refresh");
}

/** Saves (never deploys) a stack from a stack template; the server fetches its compose file once. */
export function createStackFromTemplate(
  hostId: string,
  templateId: string,
  body: { name: string; env: Record<string, string> },
) {
  return api.post<Stack>(`${hostPath(hostId)}/templates/${encodeURIComponent(templateId)}/stack`, body);
}

/** Initial form values: each variable's default (presets are not shown, the server uses the template's value). */
export function envDefaults(fields: TemplateEnvField[] | null): Record<string, string> {
  const out: Record<string, string> = {};
  for (const f of fields ?? []) if (!f.preset) out[f.name] = f.default;
  return out;
}

/**
 * The container create form's spec for a container template, with the
 * user's variable values in place of the defaults (presets keep theirs).
 */
export function templateSpec(t: Template, values: Record<string, string>): ContainerSpec {
  const spec = t.containerSpec ? normalizeSpec(t.containerSpec) : emptySpec();
  const fields = new Map((t.env ?? []).map((f) => [f.name, f]));
  const env = spec.env.map((line) => {
    const name = line.slice(0, line.indexOf("="));
    const f = fields.get(name);
    if (!f || f.preset || !(name in values)) return line;
    return `${name}=${values[name]}`;
  });
  return { ...spec, env };
}

/** Lower-case search over title, description and categories. */
export function matchesTemplate(t: Template, needle: string): boolean {
  if (!needle) return true;
  return [t.title, t.description, ...(t.categories ?? [])].some((s) => s.toLowerCase().includes(needle));
}

/** Every category in the list, sorted, without duplicates (case-insensitive). */
export function templateCategories(ts: Template[]): string[] {
  const seen = new Map<string, string>();
  for (const t of ts) for (const c of t.categories ?? []) if (!seen.has(c.toLowerCase())) seen.set(c.toLowerCase(), c);
  return [...seen.values()].sort((a, b) => a.localeCompare(b));
}

/** Location state the create form reads to prefill a template (ContainerFormPage). */
export interface TemplateSpecState {
  templateSpec: ContainerSpec;
  templateTitle?: string;
}

/** Location state the stack editor may read to show where the file came from. */
export interface FetchedStackState {
  fetchedFrom: string;
}
