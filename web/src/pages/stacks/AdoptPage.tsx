import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router";
import { ApiError } from "../../api/client";
import { StackSaveError, runStackOp, stackApi, stacksKey, toProgress } from "../../api/stacks";
import type { AdoptPreview, ComposeIssue } from "../../api/types";
import { ProgressLog, useProgress } from "../../components/ProgressLog";
import { Badge, Button, ErrorBanner, type Tone } from "../../components/ui";
import { StackFiles, useComposeValidation } from "./shared";

const sourceInfo: Record<AdoptPreview["source"], { tone: Tone; label: string; text: string }> = {
  host: { tone: "ok", label: "Read from the host", text: "The project's compose file, with relative paths made absolute." },
  merged: {
    tone: "warn",
    label: "Merged",
    text: "The project uses several compose files; they were merged into one.",
  },
  reconstructed: {
    tone: "warn",
    label: "Reconstructed",
    text: "The compose file could not be read, so it was rebuilt from the running containers. Check it carefully.",
  },
};

/** Turn an external compose project into a BoxShip stack: review, then adopt and deploy. */
export function AdoptPage() {
  const { hostId = "", project = "" } = useParams();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const base = `/hosts/${encodeURIComponent(hostId)}/stacks`;
  // The preview reads files on the host; it changes nothing, so it is a query.
  const preview = useQuery({
    queryKey: ["stacks", hostId, "adopt-preview", project],
    queryFn: () => stackApi.adoptPreview(hostId, project),
    staleTime: Infinity,
    gcTime: 0,
  });
  // The user's edits; until then the preview's files.
  const [editedCompose, setCompose] = useState<string | null>(null);
  const [editedEnv, setEnv] = useState<string | null>(null);
  const compose = editedCompose ?? preview.data?.compose ?? null;
  const env = editedEnv ?? preview.data?.env ?? "";
  const [saveIssues, setSaveIssues] = useState<ComposeIssue[] | undefined>();
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [created, setCreated] = useState(false);
  const [progress, pushProgress] = useProgress();

  const validation = useComposeValidation(hostId, project, compose ?? "", env);
  const hasErrors = (validation.result?.errors?.length ?? 0) > 0;

  async function adopt() {
    if (compose === null) return;
    setBusy(true);
    setError(null);
    setSaveIssues(undefined);
    try {
      await stackApi.create(hostId, { name: project, compose, env, adopt: true });
    } catch (e) {
      if (e instanceof StackSaveError && e.issues.length) setSaveIssues(e.issues);
      setError(e instanceof Error ? e.message : "Adopting failed.");
      setBusy(false);
      return;
    }
    setCreated(true);
    void qc.invalidateQueries({ queryKey: stacksKey(hostId) });
    try {
      await runStackOp(hostId, project, "deploy", {}, (l) => pushProgress(toProgress(l)));
      navigate(`${base}/${encodeURIComponent(project)}`, { replace: true });
    } catch (e) {
      // The stack exists now; the log shows why the deploy failed.
      if (e instanceof ApiError) setError(e.message);
      setBusy(false);
    }
  }

  const p = preview.data;
  const info = p ? sourceInfo[p.source] : null;

  return (
    <section className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <Link to={`${base}/external/${encodeURIComponent(project)}`} className="text-sm text-muted hover:text-fg">
          {project}
        </Link>
        <span aria-hidden="true" className="text-muted">
          /
        </span>
        <h2 className="text-base font-semibold">Adopt {project}</h2>
        {info && <Badge tone={info.tone}>{info.label}</Badge>}
      </div>

      {preview.isPending && <p className="text-sm text-muted">Reading the project's files on the host…</p>}
      {preview.error && <ErrorBanner>{preview.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}

      {p && info && (
        <>
          <p className="text-sm text-muted">{info.text}</p>
          {(p.unreadable ?? []).length > 0 && (
            <div className="rounded-md border border-warn bg-warn-bg px-3 py-2 text-sm text-warn">
              <p className="font-medium">Could not read</p>
              <ul className="mt-1 list-disc pl-5 font-mono text-xs break-all">
                {(p.unreadable ?? []).map((u) => (
                  <li key={u}>{u}</li>
                ))}
              </ul>
            </div>
          )}
          {(p.warnings ?? []).length > 0 && (
            <ul className="space-y-1 rounded-md border border-line bg-bg px-3 py-2 text-sm">
              {(p.warnings ?? []).map((w, i) => (
                <li key={i}>
                  {w.line > 0 && <span className="font-mono text-xs">line {w.line}: </span>}
                  {w.message}
                </li>
              ))}
            </ul>
          )}
          {compose !== null && (
            <StackFiles
              compose={compose}
              env={env}
              onCompose={setCompose}
              onEnv={setEnv}
              validation={validation}
              saveIssues={saveIssues}
            />
          )}
          <p className="text-sm text-muted">
            The stack keeps the name {project}, so compose matches the running containers by project name. Some may be
            recreated if their settings differ from this file.
          </p>
          <div className="flex flex-wrap gap-2">
            {created && !busy ? (
              <Link
                to={`${base}/${encodeURIComponent(project)}`}
                className="inline-flex items-center rounded-md border border-transparent bg-accent px-2.5 py-1 text-xs font-medium text-accent-fg hover:opacity-90"
              >
                Open the stack
              </Link>
            ) : (
              <Button variant="primary" disabled={busy || hasErrors || compose === null} onClick={() => void adopt()}>
                {busy ? "Adopting…" : "Adopt and deploy"}
              </Button>
            )}
            <Link to={`${base}/external/${encodeURIComponent(project)}`} className="text-sm text-muted hover:underline">
              Cancel
            </Link>
          </div>
        </>
      )}

      {(progress.log || progress.error || progress.done) && <ProgressLog state={progress} doneText="Adopted and deployed." />}
    </section>
  );
}
