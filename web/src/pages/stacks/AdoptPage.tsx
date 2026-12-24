import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router";
import { StackSaveError, adoptPreviewKey, runStackOp, stackApi, stacksKey, toProgress, trackStackOp } from "../../api/stacks";
import type { AdoptPreview, ComposeIssue } from "../../api/types";
import { ProgressLog, useProgress } from "../../components/ProgressLog";
import { Info, TriangleAlert } from "lucide-react";
import {
  Badge,
  Button,
  ButtonLink,
  Card,
  DetailHeader,
  ErrorBanner,
  LineSkeleton,
  SkeletonLines,
  panelClass,
  type Tone,
} from "../../components/ui";
import { useHost } from "../../api/hosts";
import { STACK_RUNNING, useActionsBlocked, useRunningStacks } from "../../api/live";
import { useMounted } from "../../components/useMounted";
import { useUnsavedGuard } from "../../components/useUnsavedGuard";
import { toast } from "../../toast";
import { StackFiles, useComposeValidation } from "./shared";

const sourceInfo: Record<AdoptPreview["source"], { tone: Tone; label: string; text: string }> = {
  host: { tone: "ok", label: "Read from the host", text: "The stack's compose file, with relative paths made absolute." },
  merged: {
    tone: "warn",
    label: "Merged",
    text: "The stack uses several compose files; they were merged into one.",
  },
  reconstructed: {
    tone: "warn",
    label: "Reconstructed",
    text: "The compose file could not be read, so it was rebuilt from the running containers. Check it carefully.",
  },
};

/** Turn an external stack into a BoxShip stack: review, then adopt and deploy. */
export function AdoptPage() {
  const { hostId = "", project = "" } = useParams();
  return <Adopt key={`${hostId}/${project}`} />;
}

function Adopt() {
  const { hostId = "", project = "" } = useParams();
  const mounted = useMounted();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const base = `/hosts/${encodeURIComponent(hostId)}/stacks`;
  // The preview reads files on the host; it changes nothing, so it is a query.
  const preview = useQuery({
    queryKey: adoptPreviewKey(hostId, project),
    queryFn: () => stackApi.adoptPreview(hostId, project),
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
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

  const guard = useUnsavedGuard(!created && (editedCompose !== null || editedEnv !== null), "these files");

  async function adopt() {
    if (compose === null) return;
    setBusy(true);
    setError(null);
    setSaveIssues(undefined);
    try {
      await stackApi.create(hostId, { name: project, compose, env, adopt: true });
    } catch (e) {
      if (!mounted.current) toast(`Could not adopt ${project}: ${e instanceof Error ? e.message : "the request failed"}`, { tone: "bad" });
      if (e instanceof StackSaveError && e.issues.length) setSaveIssues(e.issues);
      setError(e instanceof Error ? e.message : "Adopting failed.");
      setBusy(false);
      return;
    }
    setCreated(true);
    void qc.invalidateQueries({ queryKey: stacksKey(hostId) });
    guard.release();
    const page = `${base}/${encodeURIComponent(project)}`;
    const op = trackStackOp((l) => pushProgress(toProgress(l)));
    try {
      await runStackOp(hostId, project, "deploy", {}, op.onLine);
      // Whoever went on to another page stays there.
      if (mounted.current) navigate(page, { replace: true });
      else toast(`Adopted and deployed ${project}.`, { link: { to: page, label: "Open" } });
    } catch (e) {
      if (!mounted.current)
        toast(`Adopted ${project}, but the deploy failed: ${op.failureMessage(e) ?? (e as Error).message}`, {
          tone: "bad",
          link: { to: page, label: "Open" },
        });
      // The stack exists now; the log shows why the deploy failed.
      setError(op.failureMessage(e));
      setBusy(false);
    }
  }

  const p = preview.data;
  const info = p ? sourceInfo[p.source] : null;

  const projectPage = `${base}/external/${encodeURIComponent(project)}`;

  const away = useActionsBlocked(useHost(hostId).host);
  const operating = useRunningStacks(hostId).has(project);
  const blocked = away || (operating && !busy ? STACK_RUNNING : "");

  return (
    <section className="space-y-4">
      <DetailHeader
        sticky
        back={{ to: projectPage, label: project }}
        title={`Adopt ${project}`}
        badges={info && <Badge tone={info.tone}>{info.label}</Badge>}
        subtitle={info ? info.text : preview.error ? undefined : <LineSkeleton className="w-72" />}
        actions={
          <>
            <ButtonLink to={projectPage}>Cancel</ButtonLink>
            {created && !busy ? (
              <ButtonLink to={`${base}/${encodeURIComponent(project)}`} variant="primary">
                Open the stack
              </ButtonLink>
            ) : (
              <Button
                variant="primary"
                disabled={busy || hasErrors || compose === null || blocked !== ""}
                title={blocked || undefined}
                onClick={() => void adopt()}
              >
                {busy ? "Adopting…" : "Adopt and deploy"}
              </Button>
            )}
          </>
        }
      />

      {guard.dialog}
      {preview.error && <ErrorBanner>{preview.error.message}</ErrorBanner>}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}

      {(progress.log || progress.error || progress.done) && (
        <Card title="Output">
          <ProgressLog state={progress} doneText="Adopted and deployed." />
        </Card>
      )}

      {!preview.error && (
        <p className="max-w-prose text-sm text-muted">
          The stack keeps the name {project}, so compose matches the running containers by project name. Some may be
          recreated if their settings differ from this file.
        </p>
      )}
      {((p?.unreadable ?? []).length > 0 || (p?.warnings ?? []).length > 0) && (
        <div className={`divide-y divide-line text-sm ${panelClass}`}>
          {(p?.unreadable ?? []).length > 0 && (
            <div className="flex items-start gap-2.5 px-4 py-3">
              <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warn" />
              <div className="min-w-0">
                <p className="font-medium text-warn">Could not read</p>
                <ul className="mt-1 font-mono text-code [overflow-wrap:anywhere]">
                  {(p?.unreadable ?? []).map((u) => (
                    <li key={u}>{u}</li>
                  ))}
                </ul>
              </div>
            </div>
          )}
          {(p?.warnings ?? []).length > 0 && (
            <div className="flex items-start gap-2.5 px-4 py-3">
              <Info aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-accent" />
              <ul className="min-w-0 space-y-1 [overflow-wrap:anywhere]">
                {(p?.warnings ?? []).map((w, i) => (
                  <li key={i}>
                    {w.line > 0 && <span className="font-mono text-code text-muted">line {w.line}: </span>}
                    {w.message}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      )}

      {!preview.error && (
        <section aria-label="Files" className={`overflow-hidden ${panelClass}`}>
          {compose === null ? (
            <SkeletonLines rows={12} label="Reading the stack's files on the host…" />
          ) : (
            <StackFiles
              compose={compose}
              env={env}
              onCompose={setCompose}
              onEnv={setEnv}
              validation={validation}
              saveIssues={saveIssues}
            />
          )}
        </section>
      )}
    </section>
  );
}
