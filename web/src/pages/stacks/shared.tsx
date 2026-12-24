import { useEffect, useMemo, useState } from "react";
import { stackApi } from "../../api/stacks";
import type { ComposeIssue, Container, StackStatus, ValidateResult } from "../../api/types";
import { ComposeEditor, type EditorDiagnostic } from "../../components/ComposeEditor";
import { Tabs } from "../../components/Tabs";
import { CircleAlert, Lock, TriangleAlert } from "lucide-react";
import { Link } from "react-router";
import { Badge, Pill, table, type Tone } from "../../components/ui";
import { sentenceCase } from "../../format";
import { stateTone } from "../containers/containerState";

const statusTone: Record<StackStatus, Tone> = { running: "ok", partial: "warn", stopped: "idle", "not-deployed": "idle", unknown: "idle" };
const statusText: Record<StackStatus, string> = {
  running: "Running",
  partial: "Partly running",
  stopped: "Stopped",
  "not-deployed": "Not deployed",
  unknown: "Unknown",
};

export function StackStatusBadge({ status }: { status: StackStatus }) {
  return <Badge tone={statusTone[status] ?? "idle"}>{statusText[status] ?? status}</Badge>;
}

export type PlainOp = "start" | "stop" | "restart";

/**
 * Which operations have a button, by what the stack is doing now; the others
 * are in the menu. No Start while everything runs. A stopped stack keeps Stop
 * in the menu: a container that restarts again and again counts as not running.
 */
export function opButtons(status: StackStatus | undefined): { inline: PlainOp[]; more: PlainOp[] } {
  switch (status) {
    case "running":
      return { inline: ["stop", "restart"], more: [] };
    case "partial":
      return { inline: ["start", "stop", "restart"], more: [] };
    case "stopped":
      return { inline: ["start"], more: ["stop", "restart"] };
    default:
      return { inline: [], more: ["start", "stop", "restart"] };
  }
}

/** Where a stack's compose file came from. */
export const SOURCES: Record<string, string> = { editor: "Written here", template: "Template", git: "Git", adopted: "Adopted" };

/** Lock badge on BoxShip's own stack. */
export function ProtectedBadge() {
  return (
    <span title="BoxShip's own stack: it cannot be stopped, removed or adopted here" className="inline-flex">
      <Pill>
        <Lock aria-hidden="true" />
        BoxShip
      </Pill>
    </span>
  );
}

/** What runs in a stack, on its page: each container with its state and image. */
export function ContainerLine({ hostId, container: c }: { hostId: string; container: Container }) {
  return (
    <div className="min-w-0">
      <div className="flex flex-wrap items-center justify-between gap-x-3">
        <Link to={`/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(c.id)}`} className={table.name}>
          {c.name}
        </Link>
        <Badge tone={stateTone(c.state)}>{sentenceCase(c.state)}</Badge>
      </div>
      <p className="truncate font-mono text-xs text-muted" title={c.image}>
        {c.image}
      </p>
    </div>
  );
}

export interface Validation {
  result: ValidateResult | null;
  /** The check is running (or waiting for typing to pause). */
  checking: boolean;
  error: string | null;
}

/** Validation delay after the last keystroke. */
export const VALIDATE_DEBOUNCE_MS = 600;

/**
 * Validates the files on the server, debounced; a newer edit aborts the
 * request in flight.
 */
export function useComposeValidation(hostId: string, name: string, compose: string, env: string): Validation {
  const key = JSON.stringify([hostId, name, compose, env]);
  const [state, setState] = useState<{ key: string; result: ValidateResult | null; error: string | null }>({
    key: "",
    result: null,
    error: null,
  });
  const empty = !compose.trim();
  useEffect(() => {
    if (empty) return;
    const ctrl = new AbortController();
    const timer = setTimeout(() => {
      stackApi
        .validate(hostId, { name, compose, env }, ctrl.signal)
        .then((result) => setState({ key, result, error: null }))
        .catch((e: unknown) => {
          if (e instanceof DOMException && e.name === "AbortError") return;
          setState({ key, result: null, error: e instanceof Error ? e.message : "validation failed" });
        });
    }, VALIDATE_DEBOUNCE_MS);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
    // key covers hostId, name, compose and env.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, empty]);
  if (empty) return { result: null, checking: false, error: null };
  // Until the answer for the current text arrives, the last one stays shown.
  const current = state.key === key;
  return { result: state.result, checking: !current, error: current ? state.error : null };
}

function toDiagnostics(issues: ComposeIssue[] | null | undefined, severity: EditorDiagnostic["severity"]): EditorDiagnostic[] {
  return (issues ?? []).map((i) => ({ line: i.line, column: i.column, message: i.message, severity }));
}

type FileTab = "compose" | "env";
const FILE_TABS = [
  { id: "compose", label: "compose.yaml" },
  { id: "env", label: ".env" },
] as const;

function IssueList({ title, issues, tone }: { title: string; issues: ComposeIssue[]; tone: "bad" | "warn" }) {
  if (issues.length === 0) return null;
  const Icon = tone === "bad" ? CircleAlert : TriangleAlert;
  return (
    <div className="flex items-start gap-2.5 border-t border-line px-4 py-3 text-sm">
      <Icon aria-hidden="true" className={`mt-0.5 size-4 shrink-0 ${tone === "bad" ? "text-bad" : "text-warn"}`} />
      <div className="min-w-0">
        <p className={`font-medium ${tone === "bad" ? "text-bad" : "text-warn"}`}>{title}</p>
        <ul className="mt-1 space-y-1">
          {issues.map((i, n) => (
            <li key={n} className="[overflow-wrap:anywhere]">
              {i.line > 0 && <span className="font-mono text-code text-muted">{i.code === "env" ? ".env " : ""}line {i.line}: </span>}
              {i.message}
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}

interface FilesProps {
  compose: string;
  env: string;
  onCompose: (v: string) => void;
  onEnv: (v: string) => void;
  validation: Validation;
  /** Errors from a refused save (shown until the next validation). */
  saveIssues?: ComposeIssue[];
}

/** compose.yaml and .env editors with the server's errors and warnings. */
export function StackFiles({ compose, env, onCompose, onEnv, validation, saveIssues }: FilesProps) {
  const [tab, setTab] = useState<FileTab>("compose");
  const { errors, warnings, composeMarks, envMarks } = useMemo(() => {
    const errors = validation.result?.errors ?? saveIssues ?? [];
    const warnings = validation.result?.warnings ?? [];
    return {
      errors,
      warnings,
      composeMarks: [
        ...toDiagnostics(
          errors.filter((i) => i.code !== "env"),
          "error",
        ),
        ...toDiagnostics(warnings, "warning"),
      ],
      envMarks: toDiagnostics(
        errors.filter((i) => i.code === "env"),
        "error",
      ),
    };
  }, [validation.result, saveIssues]);

  const status = validation.checking
    ? "Checking…"
    : validation.error
      ? `Could not check the file: ${validation.error}`
      : validation.result && errors.length === 0
        ? `Valid. Services: ${(validation.result.services ?? []).join(", ") || "none"}.`
        : "";

  return (
    <div>
      <div className="px-4">
        <Tabs tabs={FILE_TABS} active={tab} onChange={setTab} label="Stack files" idPrefix="stack-file" />
      </div>
      {/* Not a TabPanel: the editor runs from edge to edge, right under the tabs. */}
      <div role="tabpanel" id="stack-file-panel" aria-labelledby={`stack-file-${tab}`}>
        {tab === "compose" ? (
          <ComposeEditor value={compose} onChange={onCompose} language="yaml" label="compose.yaml" diagnostics={composeMarks} />
        ) : (
          <>
            <p className="border-b border-line px-4 py-2 text-xs text-muted">
              Variables for <span className="font-mono">${"{NAME}"}</span> in compose.yaml. Stored encrypted; put
              passwords here rather than in compose.yaml.
            </p>
            <ComposeEditor value={env} onChange={onEnv} language="env" label=".env" diagnostics={envMarks} />
          </>
        )}
      </div>
      <p aria-live="polite" className="flex min-h-9 items-center border-t border-line px-4 py-2 text-xs text-muted empty:hidden">
        {status}
      </p>
      <IssueList title={errors.length === 1 ? "1 error" : `${errors.length} errors`} issues={errors} tone="bad" />
      <IssueList title={warnings.length === 1 ? "1 warning" : `${warnings.length} warnings`} issues={warnings} tone="warn" />
    </div>
  );
}
