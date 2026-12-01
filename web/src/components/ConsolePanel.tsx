import { lazy, Suspense, useCallback, useState } from "react";
import { execPath } from "../api/containers";
import { ListEditor } from "./ListEditor";
import type { ConsoleState } from "./Terminal";
import { Plug, Unplug } from "lucide-react";
import { Button, ErrorBanner, inputClass } from "./ui";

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
}

/** Console tab: pick a command and user, then connect a terminal. */
export function ConsolePanel({ hostId, containerId, running }: Props) {
  const [shell, setShell] = useState<string>(SHELLS[0]);
  const [custom, setCustom] = useState<string[]>([""]);
  const [user, setUser] = useState("");
  const [session, setSession] = useState(0); // >0 while connected; bumps remount the terminal
  const [state, setState] = useState<ConsoleState | null>(null);
  const [formError, setFormError] = useState<string | null>(null);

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

  if (!running) {
    return <p className="text-sm text-muted">The console is available while the container is running.</p>;
  }

  const notFound = state?.phase === "error" && /not found|no such file/i.test(state.message ?? "");
  // The engine usually reports a missing or non-executable command inside
  // the stream and ends the process with 127 (not found) or 126 (cannot run).
  const notRunnable = state?.phase === "exited" && (state.code === 126 || state.code === 127);

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-end gap-3">
        <label className="flex flex-col gap-1.5 text-sm">
          <span className="font-medium">Command</span>
          <select className={inputClass} value={shell} disabled={live} onChange={(e) => setShell(e.target.value)}>
            {SHELLS.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
            <option value={CUSTOM}>Custom…</option>
          </select>
        </label>
        <label className="flex flex-col gap-1.5 text-sm">
          <span className="font-medium">User (optional)</span>
          <input
            className={`${inputClass} w-40`}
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
          <Button variant="primary" onClick={connect}>
            <Plug aria-hidden="true" />
            {connected ? "Reconnect" : "Connect"}
          </Button>
        )}
        {state && (
          <span role="status" className="text-xs text-muted">
            {state.phase === "connecting" && "Connecting…"}
            {state.phase === "open" && "Connected"}
            {state.phase === "exited" && `Exited with code ${state.code ?? "?"}`}
            {state.phase === "closed" && "Disconnected"}
            {state.phase === "error" && "Failed"}
          </span>
        )}
      </div>
      {shell === CUSTOM && !live && (
        <div className="max-w-xl space-y-1.5">
          <p className="text-xs text-muted">One argument per field. Nothing is run through a shell.</p>
          <ListEditor label="Command argument" value={custom} onChange={setCustom} addLabel="Add argument" />
        </div>
      )}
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
      {connected && (
        <Suspense fallback={<p className="text-sm text-muted">Loading terminal…</p>}>
          <Terminal key={session} path={path} onState={setState} />
        </Suspense>
      )}
    </div>
  );
}
