import { useState, type FormEvent } from "react";
import { useMutation } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router";
import {
  createStackFromTemplate,
  envDefaults,
  templateSpec,
  useTemplates,
  type FetchedStackState,
  type TemplateSpecState,
} from "../../api/templates";
import type { Template, TemplateEnvField } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { BackLink, Badge, Button, Card, ErrorBanner, inputClass } from "../../components/ui";
import { TemplateIconTile, TypeBadge } from "./TemplateTile";

const STACK_NAME_RE = /^[a-z0-9][a-z0-9_-]{0,62}$/;

/** A stack name suggested from a title: "WordPress with MariaDB" → "wordpress-with-mariadb". */
export function suggestStackName(title: string): string {
  const s = title
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/^[-_]+|[-_]+$/g, "")
    .slice(0, 63)
    .replace(/[-_]+$/, "");
  return STACK_NAME_RE.test(s) ? s : "app";
}

function EnvInput({
  field,
  value,
  onChange,
}: {
  field: TemplateEnvField;
  value: string;
  onChange: (v: string) => void;
}) {
  const id = `tpl-env-${field.name}`;
  const help = field.description ? `${id}-help` : undefined;
  return (
    <div className="space-y-1">
      <label htmlFor={id} className="block text-xs font-medium text-fg">
        {field.label || field.name} <span className="font-mono font-normal text-muted">{field.name}</span>
      </label>
      {field.select && field.select.length > 0 ? (
        <select
          id={id}
          className={`${inputClass} w-full`}
          value={value}
          aria-describedby={help}
          onChange={(e) => onChange(e.target.value)}
        >
          {field.select.map((o) => (
            <option key={o.value} value={o.value}>
              {o.text}
            </option>
          ))}
        </select>
      ) : (
        <input
          id={id}
          className={`${inputClass} w-full`}
          value={value}
          aria-describedby={help}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => onChange(e.target.value.replace(/[\r\n]/g, ""))}
        />
      )}
      {field.description && (
        <p id={help} className="text-xs whitespace-pre-line text-muted">
          {field.description}
        </p>
      )}
    </div>
  );
}

/** One fact row; warn rows are settings that give the container power over the host. */
type Fact = [label: string, value: string, warn?: boolean];

function factRows(template: Template): Fact[] {
  const rows: Fact[] = [];
  if (template.containerSpec) {
    const s = template.containerSpec;
    rows.push(["Image", s.image]);
    const ports = (s.ports ?? []).map(
      (p) => `${p.hostPort ? `${p.hostIp ? p.hostIp + ":" : ""}${p.hostPort}` : "random"} → ${p.containerPort}/${p.protocol || "tcp"}`,
    );
    if (ports.length) rows.push(["Ports", ports.join(", ")]);
    const mounts = (s.mounts ?? []).map((m) => {
      const from = m.type === "bind" ? `host folder ${m.source}` : m.type === "tmpfs" ? "memory" : m.source || "new volume";
      return `${from} → ${m.target}${m.readOnly ? " (read-only)" : ""}`;
    });
    if (mounts.length) rows.push(["Storage", mounts.join(", "), (s.mounts ?? []).some((m) => m.type === "bind")]);
    if (s.network === "host") rows.push(["Network", "host: shares the host's network, every port is open on the host", true]);
    else if (s.network.startsWith("container:"))
      rows.push(["Network", `${s.network}: shares that container's network`, true]);
    if (s.privileged) rows.push(["Privileged", "Yes: full access to the host", true]);
    if ((s.capAdd ?? []).length) rows.push(["Capabilities", (s.capAdd ?? []).join(", "), true]);
    if ((s.devices ?? []).length) rows.push(["Devices", (s.devices ?? []).map((d) => d.hostPath).join(", "), true]);
  }
  if (template.repository) {
    const r = template.repository;
    rows.push(["Repository", r.url + (r.ref ? ` (${r.ref})` : "")]);
    rows.push(["Compose file", r.stackfile]);
  }
  if (template.platform) rows.push(["Platform", template.platform]);
  return rows;
}

function TemplateFacts({ rows }: { rows: Fact[] }) {
  return (
    <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1.5 text-sm">
      {rows.map(([k, v, warn]) => (
        <div key={k} className="contents">
          <dt className={warn ? "font-medium text-warn" : "text-muted"}>
            {warn && <span aria-hidden="true">⚠ </span>}
            {k}
          </dt>
          <dd className={`min-w-0 font-mono text-code leading-5 break-words ${warn ? "text-warn" : ""}`}>
            {v}
            {warn && <span className="sr-only"> (gives the container access to the host)</span>}
          </dd>
        </div>
      ))}
    </dl>
  );
}

function TemplateDetail({ hostId, template }: { hostId: string; template: Template }) {
  const navigate = useNavigate();
  const [values, setValues] = useState<Record<string, string>>(() => envDefaults(template.env));
  const [naming, setNaming] = useState(false);
  const [name, setName] = useState(() => suggestStackName(template.title));
  const [nameError, setNameError] = useState<string | null>(null);
  const host = `/hosts/${encodeURIComponent(hostId)}`;
  const fields = (template.env ?? []).filter((f) => !f.preset);

  const create = useMutation({
    mutationFn: () => createStackFromTemplate(hostId, template.id, { name, env: values }),
    onSuccess: (stack) => {
      const state: FetchedStackState = { fetchedFrom: stack.sourceRef || template.repository?.url || "" };
      void navigate(`${host}/stacks/${encodeURIComponent(stack.name)}`, { state });
    },
  });

  function submitForm(e: FormEvent) {
    e.preventDefault();
    if (template.type !== "container") {
      setNaming(true);
      return;
    }
    const state: TemplateSpecState = { templateSpec: templateSpec(template, values), templateTitle: template.title };
    void navigate(`${host}/containers/new`, { state });
  }

  function submitStack() {
    if (!STACK_NAME_RE.test(name)) {
      setNameError("Use 1-63 lower-case letters, digits, '_' and '-', starting with a letter or digit.");
      return;
    }
    setNameError(null);
    create.mutate();
  }

  const facts = factRows(template);

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start gap-4 rounded-lg border border-line bg-surface p-5 shadow-xs">
        <TemplateIconTile template={template} size="lg" />
        <div className="min-w-0 flex-1 space-y-1.5">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-lg font-semibold tracking-tight">{template.title}</h3>
            <TypeBadge template={template} />
            {template.administratorOnly && <Badge tone="idle">Admins only</Badge>}
          </div>
          {template.categories && template.categories.length > 0 && (
            <p className="text-xs text-muted">{template.categories.join(" · ")}</p>
          )}
          {template.description && <p className="max-w-prose text-sm whitespace-pre-line">{template.description}</p>}
        </div>
      </div>

      {template.note && (
        <div role="note" className="rounded-md border border-line bg-surface-2 px-3 py-2 text-sm whitespace-pre-line">
          {template.note}
        </div>
      )}

      <div className={`grid items-start gap-5 ${facts.length > 0 ? "lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]" : ""}`}>
        <Card title={fields.length > 0 ? "Settings" : "Ready to go"} className="min-w-0">
          <form onSubmit={submitForm} className="space-y-4" noValidate>
            {fields.length === 0 && <p className="text-sm text-muted">This template has no settings to fill in.</p>}
            {fields.length > 0 && (
              <div className="grid gap-3 sm:grid-cols-2">
                {fields.map((f) => (
                  <EnvInput
                    key={f.name}
                    field={f}
                    value={values[f.name] ?? ""}
                    onChange={(v) => setValues((old) => ({ ...old, [f.name]: v }))}
                  />
                ))}
              </div>
            )}
            <div className="flex flex-wrap items-center gap-3 border-t border-line pt-4">
              {template.type === "container" ? (
                <>
                  <Button type="submit" variant="primary">
                    Deploy as container
                  </Button>
                  <span className="text-xs text-muted">Opens the create form, filled in, to review first.</span>
                </>
              ) : (
                <>
                  <Button type="submit" variant="primary">
                    Create stack
                  </Button>
                  <span className="text-xs text-muted">
                    Fetches the compose file once and saves the stack. Nothing runs until you deploy it.
                  </span>
                </>
              )}
            </div>
          </form>
        </Card>

        {facts.length > 0 && (
          <Card title="Details" className="min-w-0">
            <TemplateFacts rows={facts} />
          </Card>
        )}
      </div>

      {naming && (
        <ConfirmDialog
          title="Create stack"
          confirmLabel={create.isPending ? "Creating…" : "Create stack"}
          onConfirm={submitStack}
          onCancel={() => {
            if (!create.isPending) setNaming(false);
          }}
        >
          <label className="block space-y-1">
            <span className="text-xs font-medium text-fg">Stack name</span>
            <input
              className={`${inputClass} w-full font-mono`}
              value={name}
              aria-invalid={!!nameError}
              aria-describedby={nameError ? "tpl-stack-name-error" : undefined}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  submitStack();
                }
              }}
            />
          </label>
          {nameError && (
            <p id="tpl-stack-name-error" className="text-xs text-bad">
              {nameError}
            </p>
          )}
          <p>The stack opens in the editor so you can review the compose file before deploying it.</p>
          {create.error && <ErrorBanner>{create.error.message}</ErrorBanner>}
        </ConfirmDialog>
      )}
    </div>
  );
}

/** One app template: details, settings, and Deploy as container or Create stack. */
export function TemplateDetailPage() {
  const { hostId = "", templateId = "" } = useParams();
  const list = useTemplates();
  const template = list.data?.templates?.find((t) => t.id === templateId);
  const base = `/hosts/${encodeURIComponent(hostId)}/templates`;

  return (
    <section className="mx-auto max-w-5xl space-y-4">
      <div className="space-y-1">
        <BackLink to={base}>App templates</BackLink>
        <h2 className="sr-only">App template</h2>
      </div>
      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {list.isPending && <p className="text-sm text-muted">Loading…</p>}
      {list.isSuccess && !template && <ErrorBanner>This template is not in the catalogue (any more).</ErrorBanner>}
      {template && <TemplateDetail key={template.id} hostId={hostId} template={template} />}
    </section>
  );
}
