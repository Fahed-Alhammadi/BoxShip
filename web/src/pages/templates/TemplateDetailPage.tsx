import { useState, type FormEvent } from "react";
import { useMutation } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router";
import { useHost } from "../../api/hosts";
import { useActionsBlocked } from "../../api/live";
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
import { NotFound } from "../../components/LoadFailed";
import { Button, Card, DetailHeader, ErrorBanner, FormRow, inputClass, panelClass, Pill, SkeletonLines } from "../../components/ui";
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
  return (
    <FormRow
      label={
        <>
          {field.label || field.name} <span className="font-mono text-xs font-normal text-muted">{field.name}</span>
        </>
      }
      help={field.description && <span className="whitespace-pre-line">{field.description}</span>}
    >
      {(f) =>
        field.select && field.select.length > 0 ? (
          <select {...f} className={`${inputClass} w-full`} value={value} onChange={(e) => onChange(e.target.value)}>
            {field.select.map((o) => (
              <option key={o.value} value={o.value}>
                {o.text}
              </option>
            ))}
          </select>
        ) : (
          <input
            {...f}
            className={`${inputClass} w-full`}
            value={value}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => onChange(e.target.value.replace(/[\r\n]/g, ""))}
          />
        )
      }
    </FormRow>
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
  const away = useActionsBlocked(useHost(hostId).host);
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
    if (create.isPending) return;
    if (!STACK_NAME_RE.test(name)) {
      setNameError("Use 1-63 lower-case letters, digits, '_' and '-', starting with a letter or digit.");
      return;
    }
    setNameError(null);
    create.mutate();
  }

  const facts = factRows(template);

  return (
    <>
      <DetailHeader
        back={{ to: `${host}/templates`, label: "Templates" }}
        title={
          <span className="flex items-center gap-3">
            <TemplateIconTile template={template} />
            {template.title}
          </span>
        }
        badges={
          <span className="flex gap-1.5">
            <TypeBadge template={template} />
            {template.administratorOnly && <Pill>Admins only</Pill>}
          </span>
        }
      />
      {(template.description || !!template.categories?.length) && (
        <div className="max-w-prose space-y-1">
          {template.description && <p className="text-sm whitespace-pre-line">{template.description}</p>}
          {template.categories && template.categories.length > 0 && <p className="text-xs text-muted">{template.categories.join(" · ")}</p>}
        </div>
      )}

      {template.note && (
        <div role="note" className="max-w-5xl rounded-md border border-line bg-surface px-3 py-2 text-sm whitespace-pre-line [overflow-wrap:anywhere]">
          {template.note}
        </div>
      )}

      <div className={`grid grid-cols-1 items-start gap-4 ${facts.length > 0 ? "lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]" : ""}`}>
        <Card title={fields.length > 0 ? "Settings" : "Ready to go"} className="min-w-0">
          <form onSubmit={submitForm} className="space-y-5" noValidate>
            {fields.length === 0 && <p className="text-sm text-muted">This template has no settings to fill in.</p>}
            {fields.length > 0 && (
              <div className="grid gap-x-4 gap-y-4 sm:grid-cols-2">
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
                  <Button type="submit" variant="primary" disabled={away !== ""} title={away || undefined}>
                    Deploy as container
                  </Button>
                  <span className="text-xs text-muted">Opens the create form, filled in, to review first.</span>
                </>
              ) : (
                <>
                  <Button type="submit" variant="primary" disabled={away !== ""} title={away || undefined}>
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
          busy={create.isPending}
          onConfirm={submitStack}
          onCancel={() => {
            if (!create.isPending) setNaming(false);
          }}
        >
          <label className="block space-y-1">
            <span className="block text-sm font-medium text-fg">Stack name</span>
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
    </>
  );
}

/** One app template: details, settings, and Deploy as container or Create stack. */
export function TemplateDetailPage() {
  const { hostId = "", templateId = "" } = useParams();
  const list = useTemplates();
  const template = list.data?.templates?.find((t) => t.id === templateId);
  const base = `/hosts/${encodeURIComponent(hostId)}/templates`;

  if (list.isSuccess && !template) return <NotFound kind="template" back={{ to: base, label: "Templates" }} all="All templates" />;
  if (list.error && !list.data) return <NotFound q={list} kind="template" back={{ to: base, label: "Templates" }} all="All templates" />;

  return (
    <section className="max-w-5xl space-y-4">
      {!template && <DetailHeader back={{ to: base, label: "Templates" }} title="App template" />}
      {list.isPending && <SkeletonLines className={panelClass} />}
      {template && <TemplateDetail key={template.id} hostId={hostId} template={template} />}
    </section>
  );
}
