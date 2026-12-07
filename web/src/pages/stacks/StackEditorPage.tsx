import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useNavigate, useParams } from "react-router";
import { ApiError } from "../../api/client";
import {
  StackSaveError,
  runStackOp,
  stackApi,
  stackKey,
  stackNameError,
  stacksKey,
  toProgress,
  useStack,
  useStacks,
  type StackOp,
} from "../../api/stacks";
import type { ComposeIssue, Stack } from "../../api/types";
import { normalizeContainer } from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { ProgressLog, useProgress } from "../../components/ProgressLog";
import { CloudDownload, Play, RotateCw, Square, Trash2 } from "lucide-react";
import { Badge, Button, Card, DetailHeader, ErrorBanner, Facts, inputClass, Loading } from "../../components/ui";
import { StackUpdateBanner } from "../../components/updates/StackUpdateBanner";
import { formatDate, sentenceCase } from "../../format";
import { RunnerBanner } from "./StacksPage";
import { StackFiles, StackStatusBadge, useComposeValidation } from "./shared";

const NEW_STACK_TEMPLATE = `services:
  app:
    image: nginx:1.27
    restart: unless-stopped
    ports:
      - "8080:80"
`;

const opLabels: Record<StackOp, string> = {
  deploy: "Deploying",
  stop: "Stopping",
  start: "Starting",
  restart: "Restarting",
  remove: "Removing",
};

/** Navigation state: deploy right after the page opens (Save and deploy of a new stack). */
interface EditorState {
  deploy?: boolean;
}

function RemoveDialog({
  name,
  recordOnly,
  onCancel,
  onConfirm,
}: {
  name: string;
  recordOnly: boolean;
  onCancel: () => void;
  onConfirm: (volumes: boolean) => void;
}) {
  const [volumes, setVolumes] = useState(false);
  if (recordOnly) {
    return (
      <ConfirmDialog title={`Remove ${name}?`} confirmLabel="Remove record" danger onCancel={onCancel} onConfirm={() => onConfirm(false)}>
        <p>
          This host cannot run stacks right now, so only the stack's record here is removed. Its containers and files on
          the host stay as they are and show up as an external stack later.
        </p>
      </ConfirmDialog>
    );
  }
  return (
    <ConfirmDialog title={`Remove ${name}?`} confirmLabel="Remove stack" danger onCancel={onCancel} onConfirm={() => onConfirm(volumes)}>
      <p>
        Runs <span className="font-mono">docker compose down</span>, then deletes the stack's compose.yaml and .env on
        the host and its record here.
      </p>
      <p>Data folders inside the stack's folder on the host are kept; the result lists them.</p>
      <label className="flex items-start gap-2 text-fg">
        <input type="checkbox" className="mt-1" checked={volumes} onChange={(e) => setVolumes(e.target.checked)} />
        <span>
          Also remove the stack's <strong>named volumes</strong>. Their data is deleted for good.
        </span>
      </label>
    </ConfirmDialog>
  );
}

/**
 * One page for a new stack (route stacks/_new) and an existing one
 * (stacks/:name): the files with live validation, save, deploy and the
 * stack's operations with their output.
 */
export function StackEditorPage() {
  const { hostId = "", name } = useParams();
  // A fresh editor per stack (and after "new" becomes a saved stack).
  return <StackEditor key={`${hostId}/${name ?? ""}`} />;
}

function StackEditor() {
  const { hostId = "", name } = useParams();
  const isNew = !name;
  const navigate = useNavigate();
  const location = useLocation();
  const qc = useQueryClient();
  const stack = useStack(hostId, name);
  const list = useStacks(hostId);
  const base = `/hosts/${encodeURIComponent(hostId)}/stacks`;

  const [newName, setNewName] = useState("");
  const [nameTouched, setNameTouched] = useState(false);
  // A new stack's files, or the unsaved edits of an existing one (with the
  // version they started from, for the optimistic save).
  const [draft, setDraft] = useState<{ compose: string; env: string; base: string } | null>(
    isNew ? { compose: NEW_STACK_TEMPLATE, env: "", base: "" } : null,
  );
  const [saveIssues, setSaveIssues] = useState<ComposeIssue[] | undefined>();
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState<StackOp | "save" | null>(null);
  const [removing, setRemoving] = useState(false);
  const [progress, pushProgress, resetProgress] = useProgress();
  const autoDeploy = useRef((location.state as EditorState | null)?.deploy === true);

  // The saved files; refreshes never overwrite unsaved edits.
  const loaded: Pick<Stack, "compose" | "env" | "updatedAt"> | undefined = stack.data;
  const compose = draft?.compose ?? loaded?.compose ?? "";
  const env = draft?.env ?? loaded?.env ?? "";
  const dirty = !isNew && !!loaded && !!draft && (draft.compose !== loaded.compose || draft.env !== loaded.env);
  const edit = (patch: { compose?: string; env?: string }) =>
    setDraft((d) => ({
      compose: patch.compose ?? d?.compose ?? loaded?.compose ?? "",
      env: patch.env ?? d?.env ?? loaded?.env ?? "",
      base: d?.base ?? loaded?.updatedAt ?? "",
    }));
  const setCompose = (v: string) => edit({ compose: v });
  const setEnv = (v: string) => edit({ env: v });

  const validationName = isNew ? (stackNameError(newName) ? "" : newName) : (name ?? "");
  const validation = useComposeValidation(hostId, validationName, compose, env);
  const hasErrors = (validation.result?.errors?.length ?? 0) > 0;
  const nameError = isNew ? stackNameError(newName) : null;
  const runner = list.data?.runner;
  const runnerOff = !!runner && !runner.enabled;

  async function refresh() {
    await Promise.all([
      qc.invalidateQueries({ queryKey: stacksKey(hostId) }),
      name ? qc.invalidateQueries({ queryKey: stackKey(hostId, name) }) : Promise.resolve(),
    ]);
  }

  async function runOp(op: StackOp, opts: { pull?: boolean; volumes?: boolean; force?: boolean } = {}, target = name) {
    if (!target) return;
    setBusy(op);
    setError(null);
    setNotice(null);
    resetProgress();
    try {
      const last = await runStackOp(hostId, target, op, opts, (l) => pushProgress(toProgress(l)));
      if (op === "remove") {
        const kept = last.kept ?? [];
        navigate(base, {
          state: {
            notice: kept.length
              ? `Removed ${target}. Kept on the host: ${kept.join(", ")}.`
              : `Removed ${target}.`,
          },
        });
        return;
      }
    } catch (e) {
      if (e instanceof ApiError) setError(e.message);
      // StackOpError: the log shows the error line.
    } finally {
      setBusy(null);
      void refresh();
    }
  }

  // Save and deploy of a new stack continues here after the navigation.
  useEffect(() => {
    if (!autoDeploy.current || !loaded || !name) return;
    autoDeploy.current = false;
    navigate(location.pathname, { replace: true, state: null });
    void runOp("deploy");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loaded, name]);

  async function save(deploy: boolean) {
    setError(null);
    setNotice(null);
    setSaveIssues(undefined);
    if (isNew) {
      setNameTouched(true);
      if (nameError) return;
    }
    setBusy("save");
    try {
      if (isNew) {
        await stackApi.create(hostId, { name: newName, compose, env });
        await qc.invalidateQueries({ queryKey: stacksKey(hostId) });
        navigate(`${base}/${encodeURIComponent(newName)}`, { replace: true, state: { deploy } satisfies EditorState });
        return;
      }
      if (!loaded || !name) return;
      const saved = await stackApi.update(hostId, name, { compose, env, updatedAt: draft?.base || loaded.updatedAt });
      qc.setQueryData(stackKey(hostId, name), saved);
      setDraft(null);
      setBusy(null);
      if (deploy) await runOp("deploy");
      else setNotice("Saved. Deploy to apply the changes on the host.");
    } catch (e) {
      if (e instanceof StackSaveError && e.issues.length) setSaveIssues(e.issues);
      if (e instanceof ApiError && e.status === 409 && /someone else saved/.test(e.message)) {
        setError("Someone else saved this stack since you opened it. Reload the page to see their version (copy your changes first).");
      } else {
        setError(e instanceof Error ? e.message : "Saving failed.");
      }
    } finally {
      setBusy((b) => (b === "save" ? null : b));
    }
  }

  if (!isNew && stack.error) {
    return (
      <section className="space-y-4">
        <DetailHeader back={{ to: base, label: "Stacks" }} title={name} />
        <ErrorBanner>{stack.error.message}</ErrorBanner>
        <Link to={base} className="text-sm text-accent hover:underline">
          Back to stacks
        </Link>
      </section>
    );
  }

  const s = stack.data;
  const disabled = busy !== null;
  const fetched = s && (s.sourceKind === "git" || s.sourceKind === "template") && !s.deployedAt && s.sourceRef;

  const services = s?.services ?? [];
  const showOutput = (busy && busy !== "save") || !!progress.log || !!progress.error || !!progress.done;
  const side = !isNew && !!s;

  return (
    <section className="space-y-5">
      <DetailHeader
        back={{ to: base, label: "Stacks" }}
        title={isNew ? "New stack" : name}
        badges={
          <>
            {s && <StackStatusBadge status={s.status} />}
            {s?.changed && <Badge tone="warn">Changes not deployed</Badge>}
            {dirty && <Badge tone="idle">Unsaved changes</Badge>}
          </>
        }
        subtitle={isNew ? "Write the compose file, then save it or deploy it straight away." : undefined}
        actions={
          !isNew && (
            <>
              <Button disabled={disabled || dirty || runnerOff} onClick={() => void runOp("deploy", { pull: true })}>
                <CloudDownload aria-hidden="true" />
                Pull and redeploy
              </Button>
              <Button disabled={disabled || runnerOff} onClick={() => void runOp("stop")}>
                <Square aria-hidden="true" fill="currentColor" className="!size-3.5" />
                Stop
              </Button>
              <Button disabled={disabled || runnerOff} onClick={() => void runOp("start")}>
                <Play aria-hidden="true" fill="currentColor" className="!size-3.5" />
                Start
              </Button>
              <Button disabled={disabled || runnerOff} onClick={() => void runOp("restart")}>
                <RotateCw aria-hidden="true" />
                Restart
              </Button>
              <Button variant="danger" disabled={disabled} onClick={() => setRemoving(true)}>
                <Trash2 aria-hidden="true" />
                Remove
              </Button>
            </>
          )
        }
      />

      {runner && runnerOff && <RunnerBanner runner={runner} />}
      {!isNew && s && <StackUpdateBanner hostId={hostId} stack={s.name} changed={s.changed} />}
      {fetched && (
        <p role="status" className="rounded-md border border-line bg-surface-2 px-3 py-2 text-sm">
          Fetched from <span className="font-mono break-all">{s.sourceRef}</span>. Review before deploying.
        </p>
      )}
      {s?.lastError && (
        <details className="rounded-md border border-bad/40 bg-bad-bg px-3 py-2 text-sm text-bad">
          <summary className="cursor-pointer font-medium">The last deploy failed</summary>
          <pre className="mt-2 max-h-60 overflow-auto font-mono text-code whitespace-pre-wrap">{s.lastError}</pre>
        </details>
      )}
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {notice && (
        <p role="status" className="text-sm text-muted">
          {notice}
        </p>
      )}

      <div className={`grid grid-cols-1 items-start gap-5 ${side ? "xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]" : ""}`}>
        <div className="grid min-w-0 grid-cols-1 gap-5">
          <Card
            title="Files"
            actions={
              <>
                <Button variant={isNew ? "default" : "primary"} disabled={disabled || hasErrors || (!isNew && !dirty)} onClick={() => void save(false)}>
                  {busy === "save" ? "Saving…" : "Save"}
                </Button>
                <Button
                  variant="primary"
                  disabled={disabled || hasErrors || runnerOff}
                  onClick={() => void (dirty || isNew ? save(true) : runOp("deploy"))}
                >
                  {isNew || dirty ? "Save and deploy" : "Deploy"}
                </Button>
              </>
            }
          >
            <div className="space-y-4">
              {isNew && (
                <div className="space-y-1">
                  <label className="block max-w-sm space-y-1">
                    <span className="text-xs font-medium">Name</span>
                    <input
                      className={`${inputClass} w-full font-mono`}
                      value={newName}
                      placeholder="my-app"
                      autoComplete="off"
                      aria-invalid={nameTouched && !!nameError}
                      aria-describedby="stack-name-help"
                      onChange={(e) => setNewName(e.target.value)}
                      onBlur={() => setNameTouched(true)}
                    />
                  </label>
                  <p id="stack-name-help" className={`text-xs ${nameTouched && nameError ? "text-bad" : "text-muted"}`}>
                    {nameTouched && nameError
                      ? nameError
                      : "The compose project name and the stack's folder on the host. It cannot be changed later."}
                  </p>
                </div>
              )}
              {(isNew || loaded) && (
                <StackFiles
                  compose={compose}
                  env={env}
                  onCompose={setCompose}
                  onEnv={setEnv}
                  validation={validation}
                  saveIssues={saveIssues}
                />
              )}
              {!isNew && !loaded && <Loading />}
            </div>
          </Card>

          {showOutput && (
            <Card title={busy && busy !== "save" ? `${opLabels[busy]}…` : "Output"}>
              <ProgressLog state={progress} doneText="Done." />
            </Card>
          )}
        </div>

        {side && s && (
          <div className="grid min-w-0 grid-cols-1 gap-5">
            <Card title="Details">
              <Facts
                rows={[
                  [
                    "Source",
                    <>
                      {{ editor: "Written here", template: "Template", git: "Git", adopted: "Adopted" }[s.sourceKind] ?? s.sourceKind}
                      {s.sourceRef && s.deployedAt && <span className="block text-xs break-all text-muted">{s.sourceRef}</span>}
                    </>,
                  ],
                  ["Created", `${formatDate(s.createdAt)}${s.createdBy ? ` by ${s.createdBy}` : ""}`],
                  ["Saved", `${formatDate(s.updatedAt)}${s.updatedBy ? ` by ${s.updatedBy}` : ""}`],
                  ["Last deploy", s.deployedAt ? formatDate(s.deployedAt) : "Never"],
                  ["Services", <span className="tabular-nums">{s.serviceCount}</span>],
                  ...(s.containerCount > 0
                    ? ([["Containers", <span className="tabular-nums">{`${s.runningCount}/${s.containerCount} running`}</span>]] as [string, ReactNode][])
                    : []),
                ]}
              />
            </Card>
            {services.length > 0 && (
              <Card title="Services" flush>
                <ul className="divide-y divide-line border-t border-line text-sm">
                  {services.map((svc) => (
                    <li key={svc.name} className="space-y-1.5 px-4 py-2.5">
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-medium">{svc.name}</span>
                        {(svc.containers ?? []).length === 0 && <span className="text-xs text-muted">no container</span>}
                      </div>
                      {(svc.containers ?? []).length > 0 && (
                        <ul className="space-y-1">
                          {(svc.containers ?? []).map(normalizeContainer).map((c) => (
                            <li key={c.id} className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                              <Link
                                to={`/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(c.id)}`}
                                className="font-mono text-code text-accent hover:underline"
                              >
                                {c.name}
                              </Link>
                              <Badge tone={c.state === "running" ? "ok" : "idle"}>{sentenceCase(c.state)}</Badge>
                              <span className="w-full font-mono text-code break-all text-muted">{c.image}</span>
                            </li>
                          ))}
                        </ul>
                      )}
                    </li>
                  ))}
                </ul>
              </Card>
            )}
          </div>
        )}
      </div>

      {removing && name && (
        <RemoveDialog
          name={name}
          recordOnly={runnerOff}
          onCancel={() => setRemoving(false)}
          onConfirm={(volumes) => {
            setRemoving(false);
            void runOp("remove", { volumes, force: runnerOff });
          }}
        />
      )}
    </section>
  );
}
