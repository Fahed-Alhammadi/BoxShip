import { useEffect, useMemo, useState } from "react";
import { stackApi } from "../../api/stacks";
import type { ComposeIssue, StackStatus, ValidateResult } from "../../api/types";
import { ComposeEditor, type EditorDiagnostic } from "../../components/ComposeEditor";
import { TabPanel, Tabs } from "../../components/Tabs";
import { Badge, type Tone } from "../../components/ui";

const statusTone: Record<StackStatus, Tone> = { running: "ok", partial: "warn", stopped: "idle", "not-deployed": "idle" };
const statusText: Record<StackStatus, string> = {
  running: "Running",
  partial: "Partly running",
  stopped: "Stopped",
  "not-deployed": "Not deployed",
};

export function StackStatusBadge({ status }: { status: StackStatus }) {
  return <Badge tone={statusTone[status] ?? "idle"}>{statusText[status] ?? status}</Badge>;
}

/** Lock badge on BoxShip's own compose project. */
export function ProtectedBadge() {
  return (
    <span
      title="BoxShip's own project: it cannot be stopped, removed or adopted here"
      className="inline-flex items-center gap-1 rounded-full bg-idle-bg px-2 py-0.5 text-xs font-medium text-idle"
    >
      <svg aria-hidden="true" viewBox="0 0 16 16" className="h-3 w-3" fill="currentColor">
        <path d="M5 7V5a3 3 0 1 1 6 0v2h.5A1.5 1.5 0 0 1 13 8.5v5a1.5 1.5 0 0 1-1.5 1.5h-7A1.5 1.5 0 0 1 3 13.5v-5A1.5 1.5 0 0 1 4.5 7H5Zm1.5 0h3V5a1.5 1.5 0 0 0-3 0v2Z" />
      </svg>
      BoxShip
    </span>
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
  return (
    <div className={`rounded-md border px-3 py-2 text-sm ${tone === "bad" ? "border-bad bg-bad-bg text-bad" : "border-warn bg-warn-bg text-warn"}`}>
      <p className="font-medium">{title}</p>
      <ul className="mt-1 space-y-0.5">
        {issues.map((i, n) => (
          <li key={n}>
            {i.line > 0 && <span className="font-mono text-xs">{i.code === "env" ? ".env " : ""}line {i.line}: </span>}
            {i.message}
          </li>
        ))}
      </ul>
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

  return (
    <div className="space-y-3">
      <Tabs tabs={FILE_TABS} active={tab} onChange={setTab} label="Stack files" idPrefix="stack-file" />
      <TabPanel active={tab} idPrefix="stack-file">
        {tab === "compose" ? (
          <ComposeEditor value={compose} onChange={onCompose} language="yaml" label="compose.yaml" diagnostics={composeMarks} />
        ) : (
          <div className="space-y-2">
            <p className="text-xs text-muted">
              Variables for <span className="font-mono">${"{NAME}"}</span> in compose.yaml. Stored encrypted; put
              passwords here rather than in compose.yaml.
            </p>
            <ComposeEditor value={env} onChange={onEnv} language="env" label=".env" diagnostics={envMarks} minRows={8} />
          </div>
        )}
      </TabPanel>
      <p aria-live="polite" className="text-xs text-muted">
        {validation.checking
          ? "Checking…"
          : validation.error
            ? `Could not check the file: ${validation.error}`
            : validation.result
              ? errors.length === 0
                ? `Valid. Services: ${(validation.result.services ?? []).join(", ") || "none"}.`
                : ""
              : ""}
      </p>
      <IssueList title={errors.length === 1 ? "1 error" : `${errors.length} errors`} issues={errors} tone="bad" />
      <IssueList title={warnings.length === 1 ? "1 warning" : `${warnings.length} warnings`} issues={warnings} tone="warn" />
    </div>
  );
}
