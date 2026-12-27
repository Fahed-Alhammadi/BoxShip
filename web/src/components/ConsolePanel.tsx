import { lazy, Suspense, useCallback, useState } from "react";
import { execPath } from "../api/containers";
import { ListEditor } from "./ListEditor";
import type { ConsoleState } from "./Terminal";
import { Plug, SquareTerminal, Unplug } from "lucide-react";
import { Badge, Button, EmptyState, ErrorBanner, Loading, inputClass, panelClass } from "./ui";
import { useFillHeight } from "./useFillHeight";

// xterm (~300 KB) is only downloaded when a console opens.
const Terminal = lazy(() => import("./Terminal"));

const SHELLS = ["/bin/sh", "/bin/bash", "/bin/ash"] as const;
const CUSTOM = "custom";
const USER_RE = /^[A-Za-z0-9_.-]{1,64}(:[A-Za-z0-9_.-]{1,64})?$/;
const MAX_ARGS = 16;
const MAX_ARG_BYTES = 256;

/** Client-side copy of the server's argv rule; the server checks again. */
export function argvError(argv: string[]): string | null {
  if (argv.length === 0 || argv.length > MAX_ARGS) return `Use 1 to ${MAX_ARGS} arguments.`;
  for (const a of argv) {
    if (a === "" || new TextEncoder().encode(a).length > MAX_ARG_BYTES || a.includes("\0"))
      return `Each argument must be 1 to ${MAX_ARG_BYTES} bytes.`;
  }
  return null;
}

interface Props {
  hostId: string;
  containerId: string;
  running: boolean;
  /** Why a new console cannot be opened now (the host or the server is away), or "". */
  blocked?: string;
}

/** Console tab: a bar with the command and the user, and the terminal below it. */
export function ConsolePanel({ hostId, containerId, running, blocked = "" }: Props) {
  const [shell, setShell] = useState<string>(SHELLS[0]);
  const [custom, setCustom] = useState<string[]>([""]);
  const [user, setUser] = useState("");
  const [session, setSession] = useState(0); // >0 while connected; bumps remount the terminal
  const [state, setState] = useState<ConsoleState | null>(null);
  const fill = useFillHeight<HTMLElement>();
  const [formError, setFormError] = useState<string | null>(null);

  // Nothing runs in a stopped container, also when the socket has not closed yet.
  if (!running && (state?.phase === "connecting" || state?.phase === "open")) setState({ phase: "closed" });

  const argv = shell === CUSTOM ? custom : [shell];
  const connected = session > 0;
  const live = connected && (state?.phase === "connecting" || state?.phase === "open");

  function connect() {
    const err = argvError(argv);
    if (err) return setFormError(err);
    if (user && !USER_RE.test(user)) return setFormError("User must be a name, uid or name:group.");
    setFormError(null);
    setState(null);
    setSession((n) => n + 1);
  }

  // Captured per connection: the terminal reads it once when it mounts.
  const cmd = argv.join("\u0000");
  const path = useCallback(
    (cols: number, rows: number) => execPath(hostId, containerId, { cmd: cmd.split("\u0000"), user, cols, rows }),
    [hostId, containerId, cmd, user],
  );

  // What the console showed last stays on the page after its container stopped. A new one needs a click.
  if (!running && !connected) {
    return (
      <div className={panelClass}>
        <EmptyState icon={<SquareTerminal />}>The console is available while the container is running.</EmptyState>
      </div>
    );
  }

  const notFound = state?.phase === "error" && /not found|no such file/i.test(state.message ?? "");
  // The engine usually reports a missing or non-executable command inside
  // the stream and ends the process with 127 (not found) or 126 (cannot run).
  const notRunnable = state?.phase === "exited" && (state.code === 126 || state.code === 127);
  const message = formError || state?.phase === "error" || notRunnable;

  return (
    <section ref={fill} aria-label="Console" className={`flex min-h-96 flex-col overflow-hidden ${panelClass}`}>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-line px-3 py-2 sm:px-4">
        <label className="flex items-center gap-2 text-sm max-sm:w-full">
          <span className="max-sm:w-28 max-sm:shrink-0">Command</span>
          <select className={`${inputClass} max-sm:w-full`} value={shell} disabled={live} onChange={(e) => setShell(e.target.value)}>
            {SHELLS.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
            <option value={CUSTOM}>Custom…</option>
          </select>
        </label>
        <label className="flex items-center gap-2 text-sm max-sm:w-full">
          <span className="max-sm:w-28 max-sm:shrink-0">User (optional)</span>
          <input
            className={`${inputClass} w-40 max-sm:w-full`}
            placeholder="root or 1000:1000"
            value={user}
            disabled={live}
            onChange={(e) => setUser(e.target.value.trim())}
          />
        </label>
        {live ? (
          <Button
            variant="danger"
            onClick={() => {
              setSession(0);
              setState(null);
            }}
          >
            <Unplug aria-hidden="true" />
            Disconnect
          </Button>
        ) : (
          <Button variant="primary" disabled={blocked !== "" || !running} title={blocked || (running ? undefined : "The console needs a running container")} onClick={connect}>
            <Plug aria-hidden="true" />
            {connected ? "Reconnect" : "Connect"}
          </Button>
        )}
        {state && (
          <span role="status" className="ml-auto text-xs text-muted">
            {!running && "The container stopped. "}
            {state.phase === "connecting" && "Connecting…"}
            {state.phase === "open" && <Badge tone="ok">Connected</Badge>}
            {state.phase === "exited" && `Exited with code ${state.code ?? "?"}`}
            {state.phase === "closed" && "Disconnected"}
            {state.phase === "error" && <Badge tone="bad">Failed</Badge>}
          </span>
        )}
      </div>
      {shell === CUSTOM && !live && (
        <div className="space-y-2 border-b border-line px-4 py-3">
          <p className="text-xs text-muted">One argument per field. Nothing is run through a shell.</p>
          <div className="max-w-xl">
            <ListEditor label="Command argument" value={custom} onChange={setCustom} addLabel="Add argument" />
          </div>
        </div>
      )}
      {message && (
        <div className="space-y-2 border-b border-line px-4 py-3">
          {formError && <ErrorBanner onDismiss={() => setFormError(null)}>{formError}</ErrorBanner>}
          {state?.phase === "error" && (
            <ErrorBanner>
              {state.message}
              {notFound && " Try another shell, such as /bin/bash or /bin/ash."}
            </ErrorBanner>
          )}
          {notRunnable && (
            <ErrorBanner>
              The command could not be run (exit code {state?.code}): it may not exist in this container. Try another shell,
              such as /bin/sh, /bin/bash or /bin/ash.
            </ErrorBanner>
          )}
        </div>
      )}
      {connected ? (
        <Suspense fallback={<Loading label="Loading terminal…" className="p-4" />}>
          <Terminal key={session} path={path} onState={setState} />
        </Suspense>
      ) : (
        <div className="flex flex-1 items-center justify-center bg-term">
          <EmptyState icon={<SquareTerminal />} title="No console open">
            Pick a command and connect. It runs inside the container.
          </EmptyState>
        </div>
      )}
    </section>
  );
}
