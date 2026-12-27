import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useLocation, useNavigate, useParams } from "react-router";
import { ApiError } from "../../api/client";
import {
  StackSaveError,
  runStackOp,
  stackApi,
  stackKey,
  stackNameError,
  stacksKey,
  toProgress,
  trackStackOp,
  useStack,
  useStacks,
  type StackOp,
} from "../../api/stacks";
import type { ComposeIssue } from "../../api/types";
import { normalizeContainer } from "../../api/types";
import { ChangedMeanwhile } from "../../components/ChangedMeanwhile";
import { useMounted } from "../../components/useMounted";
import { toast } from "../../toast";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { hunks, lineDiff } from "../../components/lineDiff";
import { ProgressLog, useProgress } from "../../components/ProgressLog";
import { CloudDownload, Play, Rocket, RotateCw, Square, X } from "lucide-react";
import {
  Badge,
  Button,
  ButtonLink,
  Card,
  DetailHeader,
  ErrorBanner,
  Facts,
  FormRow,
  IconButton,
  LineSkeleton,
  Notice,
  Pending,
  SaveBar,
  SkeletonLines,
  When,
  inputClass,
  panelClass,
} from "../../components/ui";
import { isGone } from "../../components/DetailState";
import { hostAwayKind } from "../../components/hostAway";
import { NotFound } from "../../components/LoadFailed";
import { MenuButton, MenuDivider, RowMenu } from "../../components/RowMenu";
import { useHost } from "../../api/hosts";
import { STACK_RUNNING, useActionsBlocked, useLive, useRunningStacks } from "../../api/live";
import { StackUpdateBanner } from "../../components/updates/StackUpdateBanner";
import { useUnsavedGuard } from "../../components/useUnsavedGuard";
import { RunnerBanner } from "./StacksPage";
import { StackExplorer } from "./StackExplorer";
import { ContainerLine, Diagnostics, opButtons, SOURCES, StackFiles, StackStatusBadge, useComposeValidation } from "./shared";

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

/** "Dec 24, 2026, 2:39 AM by admin". */
function Stamp({ iso, by }: { iso: string; by?: string }) {
  return (
    <>
      <When iso={iso} />
      {by && <span className="text-muted"> by {by}</span>}
    </>
  );
}

interface Files {
  compose: string;
  env: string;
}

/** Unsaved text, with the saved version it started from. */
interface Draft extends Files {
  base: Files & { updatedAt: string };
}

/**
 * Navigation state after a new stack was created: deploy right away (Save and
 * deploy), and what was typed while the request ran.
 */
interface EditorState {
  deploy?: boolean;
  draft?: Draft;
}

const sameFiles = (a: Files, b: Files) => a.compose === b.compose && a.env === b.env;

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

/** A failed refresh of a page that still shows its last data. */
function StaleNotice({ children, busy, onRetry }: { children: ReactNode; busy: boolean; onRetry: () => void }) {
  return (
    <div role="status" className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm">
      <p className="min-w-0 flex-1 basis-60 break-words">{children}</p>
      <Button disabled={busy} onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}

/** Someone else saved the stack while its text was being edited: what differs, and a choice. */
function TheirVersion({
  theirs,
  mine,
  by,
  onTheirs,
  onMine,
}: {
  theirs: Files;
  mine: Files;
  by?: string;
  onTheirs: () => void;
  onMine: () => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <ChangedMeanwhile
      theirs="Use their version"
      mine="Keep mine"
      onTheirs={onTheirs}
      onMine={onMine}
      extra={
        <Button aria-expanded={open} onClick={() => setOpen((o) => !o)}>
          {open ? "Hide the differences" : "Show the differences"}
        </Button>
      }
    >
      <p className="font-semibold">{by ? `${by} saved this stack while you were editing` : "This stack was saved while you were editing"}</p>
      <p>Choose which version to go on with. Keep mine replaces theirs when you save.</p>
      {open && (
        <div className="mt-2 space-y-2">
          <FileDiff file="compose.yaml" from={theirs.compose} to={mine.compose} />
          <FileDiff file=".env" from={theirs.env} to={mine.env} />
        </div>
      )}
    </ChangedMeanwhile>
  );
}

const DIFF_LOOK = { same: "text-muted", add: "bg-ok-bg text-ok", del: "bg-bad-bg text-bad" } as const;
const DIFF_SIGN = { same: " ", add: "+", del: "-" } as const;

function FileDiff({ file, from, to }: { file: string; from: string; to: string }) {
  const lines = useMemo(() => hunks(lineDiff(from, to)), [from, to]);
  if (lines.length === 0) return null;
  return (
    <figure className="overflow-hidden rounded-md border border-line bg-surface">
      <figcaption className="border-b border-line px-3 py-1.5 text-xs text-muted">
        <span className="font-mono">{file}</span>: - theirs, + yours
      </figcaption>
      <pre aria-label={`Differences in ${file}`} tabIndex={0} className="max-h-72 overflow-auto py-1 font-mono text-code">
        {lines.map((l, i) => (
          <span key={i} className={`block px-3 ${l ? DIFF_LOOK[l.kind] : "text-muted"}`}>
            {l ? `${DIFF_SIGN[l.kind]} ${l.text}` : "…"}
          </span>
        ))}
      </pre>
    </figure>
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

/** How an operation that ended is called, for whoever left the page meanwhile. */
const OP_DONE: Record<StackOp, string> = { deploy: "Deployed", start: "Started", stop: "Stopped", restart: "Restarted", remove: "Removed" };

function StackEditor() {
  const { hostId = "", name } = useParams();
  const mounted = useMounted();
  const isNew = !name;
  const navigate = useNavigate();
  const location = useLocation();
  const qc = useQueryClient();
  const stack = useStack(hostId, name);
  const list = useStacks(hostId);
  const base = `/hosts/${encodeURIComponent(hostId)}/stacks`;

  const [newName, setNewName] = useState("");
  const [nameTouched, setNameTouched] = useState(false);
  const arrival = useRef(location.state as EditorState | null);
  // A new stack's files, or the unsaved edits of an existing one (with the
  // version they started from, for the optimistic save).
  const [draft, setDraft] = useState<Draft | null>(() =>
    isNew
      ? { compose: NEW_STACK_TEMPLATE, env: "", base: { compose: NEW_STACK_TEMPLATE, env: "", updatedAt: "" } }
      : ((location.state as EditorState | null)?.draft ?? null),
  );
  const latestDraft = useRef(draft);
  useEffect(() => {
    latestDraft.current = draft;
  });
  // The user's text after "Use their version", until it is saved or dropped.
  const [setAside, setSetAside] = useState<Files | null>(null);
  const [saveIssues, setSaveIssues] = useState<ComposeIssue[] | undefined>();
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState<StackOp | "save" | null>(null);
  const [removing, setRemoving] = useState(false);
  const [progress, pushProgress, resetProgress] = useProgress();
  const { host } = useHost(hostId);
  const away = useActionsBlocked(host);
  const serverAway = useLive().state === "offline";
  // The live stream says that an operation runs, not whose. This tab's own one is told apart by
  // `mine`, which outlives its last line: the stream says a moment later that it ended.
  const running = useRunningStacks(hostId).has(name ?? "");
  const [mine, setMine] = useState(false);
  if (mine && !running && busy === null) setMine(false);
  const elsewhere = running && !mine && busy === null;

  // The saved files; refreshes never overwrite unsaved edits.
  const loaded: (Files & { updatedAt: string }) | undefined = stack.data;
  const compose = draft?.compose ?? loaded?.compose ?? "";
  const env = draft?.env ?? loaded?.env ?? "";
  const dirty = !isNew && !!loaded && !!draft && !sameFiles(draft, loaded);
  // Someone else saved other files since this text was started.
  const theirs = dirty && busy !== "save" && !sameFiles(draft.base, loaded) ? loaded : null;
  const edit = (patch: Partial<Files>) =>
    setDraft((d) => {
      const base = d?.base ?? loaded;
      if (!base) return d;
      const next = { compose: patch.compose ?? d?.compose ?? base.compose, env: patch.env ?? d?.env ?? base.env };
      // Back at the saved text: follow the server again.
      return !isNew && sameFiles(next, base) ? null : { ...next, base };
    });
  const setCompose = (v: string) => edit({ compose: v });
  const setEnv = (v: string) => edit({ env: v });

  const validationName = isNew ? (stackNameError(newName) ? "" : newName) : (name ?? "");
  const validation = useComposeValidation(hostId, validationName, compose, env);
  const hasErrors = (validation.result?.errors?.length ?? 0) > 0;
  const nameError = isNew ? stackNameError(newName) : null;
  const runner = list.data?.runner;
  const runnerOff = !!runner && !runner.enabled;

  const guard = useUnsavedGuard(dirty || (isNew && !!draft && !sameFiles(draft, draft.base)), isNew ? "the new stack" : "this stack");

  async function refresh() {
    await Promise.all([
      qc.invalidateQueries({ queryKey: stacksKey(hostId) }),
      name ? qc.invalidateQueries({ queryKey: stackKey(hostId, name) }) : Promise.resolve(),
    ]);
  }

  const pageOf = (stackName: string) => ({ to: `${base}/${encodeURIComponent(stackName)}`, label: "Open" });
  /** Saved after the user had left: said where they are now. Nothing is deployed behind their back. */
  const savedElsewhere = (stackName: string, deploy: boolean) =>
    toast(deploy ? `Saved ${stackName}, but did not deploy it: you had left the page.` : `Saved ${stackName}.`, { link: pageOf(stackName) });

  async function runOp(op: StackOp, opts: { pull?: boolean; volumes?: boolean; force?: boolean } = {}, target = name) {
    if (!target) return;
    setBusy(op);
    setMine(true);
    setError(null);
    setNotice(null);
    resetProgress();
    const tracked = trackStackOp((l) => pushProgress(toProgress(l)));
    try {
      const last = await runStackOp(hostId, target, op, opts, tracked.onLine);
      if (op === "remove") {
        const kept = last.kept ?? [];
        const notice = kept.length ? `Removed ${target}. Kept on the host: ${kept.join(", ")}.` : `Removed ${target}.`;
        // Whoever went on to another page stays there.
        if (!mounted.current) return toast(notice, { link: { to: base, label: "Stacks" } });
        guard.release();
        navigate(base, { state: { notice } });
        return;
      }
      if (!mounted.current) toast(`${OP_DONE[op]} ${target}.`, { link: pageOf(target) });
    } catch (e) {
      if (!mounted.current)
        toast(`Could not ${op} ${target}: ${tracked.failureMessage(e) ?? (e as Error).message}`, { tone: "bad", link: pageOf(target) });
      // Cut off: it may still be running, and then the page says so.
      setMine(false);
      // Null when the output shows the host's error line already.
      setError(tracked.failureMessage(e));
    } finally {
      setBusy(null);
      void refresh();
    }
  }

  // Save (and deploy) of a new stack continues here after the navigation.
  useEffect(() => {
    const from = arrival.current;
    if (!(from?.deploy || from?.draft) || !loaded || !name) return;
    arrival.current = null;
    navigate(location.pathname, { replace: true, state: null });
    if (from.deploy) void runOp("deploy");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loaded, name]);

  async function save(deploy: boolean) {
    if (theirs) return;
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
        const sent = { compose, env };
        const created = await stackApi.create(hostId, { name: newName, ...sent });
        await qc.invalidateQueries({ queryKey: stacksKey(hostId) });
        if (!mounted.current) return savedElsewhere(newName, deploy);
        // Typed while the request ran: it goes along as unsaved text.
        const now = latestDraft.current;
        const draft =
          now && !sameFiles(now, sent)
            ? { compose: now.compose, env: now.env, base: { compose: created.compose, env: created.env, updatedAt: created.updatedAt } }
            : undefined;
        guard.release();
        navigate(`${base}/${encodeURIComponent(newName)}`, { replace: true, state: { deploy, draft } satisfies EditorState });
        return;
      }
      if (!loaded || !name) return;
      const sent = { compose, env };
      const saved = await stackApi.update(hostId, name, { ...sent, updatedAt: loaded.updatedAt });
      qc.setQueryData(stackKey(hostId, name), saved);
      if (!mounted.current) return savedElsewhere(name, deploy);
      // What was typed while the request ran stays, on top of the saved version.
      setDraft((d) => (d && !sameFiles(d, sent) ? { ...d, base: saved } : null));
      setSetAside(null);
      setBusy(null);
      if (deploy) await runOp("deploy");
      else setNotice("Saved. Deploy to apply the changes on the host.");
    } catch (e) {
      if (!mounted.current) toast(`Could not save ${isNew ? newName : name}: ${e instanceof Error ? e.message : "the request failed"}`, { tone: "bad" });
      if (e instanceof StackSaveError && e.issues.length) setSaveIssues(e.issues);
      if (e instanceof ApiError && e.status === 409 && /someone else saved/.test(e.message)) {
        // Fetch their version: the page then shows it next to this text.
        setError("Someone else saved this stack since you opened it. Nothing was overwritten, and your text is still here.");
        void refresh();
      } else {
        setError(e instanceof Error ? e.message : "Saving failed.");
      }
    } finally {
      setBusy((b) => (b === "save" ? null : b));
    }
  }

  // Only without any data: a failed refresh never takes the editor away.
  if (!isNew && stack.error && !stack.data)
    return <NotFound q={stack} kind="stack" back={{ to: base, label: "Stacks" }} all="All stacks" />;

  const s = stack.data;
  const fetched = s && (s.sourceKind === "git" || s.sourceKind === "template") && !s.deployedAt && s.sourceRef;
  const services = s?.services ?? [];
  const opBusy = busy !== null && busy !== "save";
  const showOutput = opBusy || !!progress.log || !!progress.error || !!progress.done;

  // Why the host cannot be asked to do anything with this stack now; "" when it can.
  const gone = !isNew && isGone(stack) && busy === null;
  const blocked = (gone ? "The stack was removed" : "") || away || (elsewhere ? STACK_RUNNING : "") || (runnerOff ? "Stacks are not set up on this host" : "");
  const off = busy !== null || blocked !== "";
  const deployOff = off || dirty;
  // The record alone can be removed while the host is away, not while the server is.
  const recordOnly = runnerOff || (away !== "" && !serverAway);
  const removeOff = busy !== null || serverAway || elsewhere || gone;
  const { inline, more } = opButtons(s?.status);
  const ops: Record<"start" | "stop" | "restart", { label: string; icon: ReactNode }> = {
    start: { label: "Start", icon: <Play aria-hidden="true" fill="currentColor" className="!size-3.5" /> },
    stop: { label: "Stop", icon: <Square aria-hidden="true" fill="currentColor" className="!size-3.5" /> },
    restart: { label: "Restart", icon: <RotateCw aria-hidden="true" /> },
  };
  // One thing to do next stands out: deploy what is saved but not on the host yet.
  const toDeploy = !!s && !dirty && (s.changed || !s.deployedAt);

  return (
    <section className="space-y-4">
      <DetailHeader
        sticky={!isNew}
        back={{ to: base, label: "Stacks" }}
        title={isNew ? "New stack" : name}
        badges={
          s && (
            <>
              {opBusy ? (
                <Pending>{opLabels[busy]}…</Pending>
              ) : gone ? (
                <Badge tone="idle">Removed</Badge>
              ) : elsewhere ? (
                <Pending>Operation running</Pending>
              ) : (
                <StackStatusBadge status={s.status} />
              )}
              {s.changed && !gone && <Badge tone="warn">Changes not deployed</Badge>}
            </>
          )
        }
        subtitle={isNew ? "Write the compose file, then save it or deploy it straight away." : undefined}
        actions={
          s && (
            <>
              <Button
                disabled={deployOff}
                title={blocked || (dirty ? "Save your changes first" : "Pull and redeploy")}
                onClick={() => void runOp("deploy", { pull: true })}
              >
                <CloudDownload aria-hidden="true" />
                <span className="max-sm:sr-only">Pull and redeploy</span>
              </Button>
              {inline.map((op) => (
                <Button key={op} disabled={off} title={blocked || ops[op].label} onClick={() => void runOp(op)}>
                  {ops[op].icon}
                  <span className="max-sm:sr-only">{ops[op].label}</span>
                </Button>
              ))}
              <Button
                variant={toDeploy ? "primary" : "default"}
                disabled={deployOff}
                title={blocked || (dirty ? "Save your changes first" : "Deploy")}
                onClick={() => void runOp("deploy")}
              >
                <Rocket aria-hidden="true" />
                Deploy
              </Button>
              <RowMenu label="More actions" name={name}>
                {more.map((op) => (
                  <MenuButton key={op} disabled={off} onClick={() => void runOp(op)}>
                    {ops[op].label}
                  </MenuButton>
                ))}
                {more.length > 0 && <MenuDivider />}
                <MenuButton danger disabled={removeOff} onClick={() => setRemoving(true)}>
                  Remove
                </MenuButton>
              </RowMenu>
            </>
          )
        }
      />

      {guard.dialog}
      {gone && (
        <div role="alert" className={`flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-sm ${panelClass}`}>
          <span>This stack was removed. {dirty ? "Your text is still here: copy it into a new stack to keep it." : "Below is its last saved version."}</span>
          <ButtonLink to={base}>All stacks</ButtonLink>
        </div>
      )}
      {!isNew && stack.error && !gone && !serverAway && (
        <StaleNotice busy={stack.isFetching} onRetry={() => void stack.refetch()}>
          The stack could not be refreshed: {stack.error.message}. What you see may be out of date
          {dirty ? "; your text is still here" : ""}.
        </StaleNotice>
      )}
      {theirs && (
        <TheirVersion
          theirs={theirs}
          mine={{ compose, env }}
          by={stack.data?.updatedBy}
          onTheirs={() => {
            setSetAside({ compose, env });
            setDraft(null);
            setError(null);
          }}
          onMine={() => {
            setDraft({ compose, env, base: { compose: theirs.compose, env: theirs.env, updatedAt: theirs.updatedAt } });
            setError(null);
          }}
        />
      )}
      {setAside && !dirty && loaded && !sameFiles(setAside, loaded) && (
        <Notice onDismiss={() => setSetAside(null)}>
          You see their version now.{" "}
          <button
            type="button"
            className="cursor-pointer font-semibold underline"
            onClick={() => {
              edit(setAside);
              setSetAside(null);
            }}
          >
            Bring my text back
          </button>
        </Notice>
      )}
      {runner && runnerOff && hostAwayKind(host) === "" && <RunnerBanner runner={runner} />}
      {!isNew && s && !gone && <StackUpdateBanner hostId={hostId} stack={s.name} changed={s.changed} blocked={blocked || (opBusy ? STACK_RUNNING : "")} />}
      {fetched && (
        <p role="status" className={`px-4 py-2.5 text-sm ${panelClass}`}>
          Fetched from <span className="font-mono text-code [overflow-wrap:anywhere]">{s.sourceRef}</span>. Review before deploying.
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
        <Notice onDismiss={() => setNotice(null)}>{notice}</Notice>
      )}

      {showOutput && (
        <Card
          title={opBusy ? `${opLabels[busy]}…` : "Output"}
          actions={
            !opBusy && (
              <IconButton label="Close the output" onClick={resetProgress}>
                <X aria-hidden="true" />
              </IconButton>
            )
          }
        >
          {progress.log || progress.error || progress.done ? (
            <ProgressLog state={progress} doneText="Done." />
          ) : (
            <p className="text-sm text-muted">Waiting for the first output…</p>
          )}
        </Card>
      )}

      <div className={`grid grid-cols-1 items-start gap-4 ${isNew ? "" : "xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)] min-[90rem]:grid-cols-[13.5rem_minmax(0,1fr)_19rem]"}`}>
        {!isNew && name && <StackExplorer hostId={hostId} current={name} />}
        <div className="min-w-0 space-y-4">
          {isNew && (
            <div className={`p-4 ${panelClass}`}>
              <FormRow
                label="Name"
                className="max-w-md"
                help="The compose name of the stack and its folder on the host. It cannot be changed later."
                error={nameTouched && nameError}
              >
                {(f) => (
                  <input
                    {...f}
                    className={`${inputClass} w-full`}
                    value={newName}
                    placeholder="my-app"
                    autoComplete="off"
                    onChange={(e) => setNewName(e.target.value)}
                    onBlur={() => setNameTouched(true)}
                  />
                )}
              </FormRow>
            </div>
          )}
          <section aria-label="Files" className={`overflow-hidden ${panelClass}`}>
            {isNew || loaded ? (
              <StackFiles
                compose={compose}
                env={env}
                onCompose={setCompose}
                onEnv={setEnv}
                validation={validation}
                saveIssues={saveIssues}
                issuesBeside={!isNew}
              />
            ) : (
              <SkeletonLines rows={12} />
            )}
          </section>
          {/* Beside the file, not under the whole page: it is about the file. */}
          <SaveBar show={isNew || dirty || busy === "save"} note={isNew ? "Not saved yet" : "Unsaved changes"}>
            <Button
              disabled={busy !== null || hasErrors || !!theirs || serverAway || gone}
              title={gone ? blocked : serverAway ? away : undefined}
              onClick={() => void save(false)}
            >
              {busy === "save" ? "Saving…" : "Save"}
            </Button>
            <Button
              variant="primary"
              disabled={busy !== null || hasErrors || !!theirs || blocked !== ""}
              title={blocked || undefined}
              onClick={() => void save(true)}
            >
              Save and deploy
            </Button>
          </SaveBar>
        </div>

        {!isNew && (
          <div className="min-w-0 space-y-4">
            <Diagnostics validation={validation} saveIssues={saveIssues} />
            <Card title="Services" flush>
              {!s ? (
                <SkeletonLines rows={3} />
              ) : services.length === 0 ? (
                <p className="px-4 py-3 text-sm text-muted">No services.</p>
              ) : (
                <ul className="divide-y divide-line">
                  {services.map((svc) => {
                    const own = (svc.containers ?? []).map(normalizeContainer);
                    return (
                      <li key={svc.name} className="space-y-2 px-4 py-2.5 text-sm">
                        <p className="flex items-baseline justify-between gap-2 text-xs text-muted">
                          {svc.name}
                          {own.length === 0 && <span>No container</span>}
                        </p>
                        {own.map((c) => (
                          <ContainerLine key={c.id} hostId={hostId} container={c} />
                        ))}
                      </li>
                    );
                  })}
                </ul>
              )}
            </Card>
            <Card title="Details">
              {s ? (
                <Facts
                  known
                  rows={[
                    ["Containers", s.containerCount > 0 && <span className="figures">{`${s.runningCount} of ${s.containerCount} running`}</span>],
                    ["Last deploy", s.deployedAt ? <When iso={s.deployedAt} /> : "Never"],
                    ["Saved", <Stamp iso={s.updatedAt} by={s.updatedBy} />],
                    ["Created", <Stamp iso={s.createdAt} by={s.createdBy} />],
                    [
                      "Source",
                      <>
                        {SOURCES[s.sourceKind] ?? s.sourceKind}
                        {s.sourceRef && s.deployedAt && <span className="block text-xs [overflow-wrap:anywhere] text-muted">{s.sourceRef}</span>}
                      </>,
                    ],
                  ]}
                />
              ) : (
                <div className="space-y-3">
                  <LineSkeleton />
                  <LineSkeleton />
                  <LineSkeleton />
                </div>
              )}
            </Card>
          </div>
        )}
      </div>

      {removing && name && (
        <RemoveDialog
          name={name}
          recordOnly={recordOnly}
          onCancel={() => setRemoving(false)}
          onConfirm={(volumes) => {
            setRemoving(false);
            void runOp("remove", { volumes, force: recordOnly });
          }}
        />
      )}
    </section>
  );
}
