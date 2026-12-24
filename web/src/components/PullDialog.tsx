import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { imagesKey, pullImage, trackStream } from "../api/images";
import { registryFor, useRegistries } from "../api/registries";
import { ProgressLog, useProgress } from "./ProgressLog";
import { Button, ErrorBanner, FormRow, inputClass } from "./ui";
import { useDialogFocus } from "./useDialogFocus";

/** The look of a file field: its button like every other button. */
export const fileInputClass =
  "block w-full cursor-pointer text-sm text-muted file:mr-3 file:h-10 file:cursor-pointer file:rounded-md file:border file:border-solid file:border-control file:bg-surface file:px-3 file:text-sm file:font-medium file:text-fg hover:file:bg-surface-2 disabled:cursor-not-allowed lg:file:h-8";

/**
 * Modal frame for the image dialogs (pull, import): focus moves in, Tab is
 * trapped, Escape closes, focus returns on close.
 */
export function DialogFrame({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const { ref, onKeyDown } = useDialogFocus<HTMLDivElement>(onClose);
  const titleId = useId();

  return (
    <div className="fixed inset-0 z-50 m-0 flex items-center justify-center bg-backdrop p-4 backdrop-blur-[2px]">
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        aria-labelledby={titleId}
        onKeyDown={onKeyDown}
        className="max-h-[90vh] w-full max-w-2xl overflow-y-auto rounded-xl border border-line bg-surface p-5 shadow-2xl outline-none"
      >
        <h2 id={titleId} className="mb-3 text-base font-semibold">
          {title}
        </h2>
        {children}
      </div>
    </div>
  );
}

/** Pull an image by reference, with per-layer progress. */
export function PullDialog({ hostId, onClose }: { hostId: string; onClose: () => void }) {
  const queryClient = useQueryClient();
  const [ref, setRef] = useState("");
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [progress, push, reset] = useProgress();
  const abort = useRef<AbortController | null>(null);
  // The registries this user may use (admins: all; users: shared), so the
  // dialog can say which saved login the pull will use.
  const registries = useRegistries();
  const login = registryFor(ref, registries.data);

  useEffect(() => () => abort.current?.abort(), []);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!ref.trim() || running) return;
    reset();
    setError(null);
    setRunning(true);
    abort.current = new AbortController();
    const stream = trackStream(push);
    try {
      await pullImage(hostId, ref.trim(), stream.onLine, abort.current.signal);
    } catch (err) {
      setError(stream.failureMessage(err));
    } finally {
      setRunning(false);
      void queryClient.invalidateQueries({ queryKey: imagesKey(hostId) });
    }
  }

  return (
    <DialogFrame title="Pull an image" onClose={onClose}>
      <form onSubmit={submit} className="space-y-3">
        <FormRow label="Image reference" help="Without a tag, “latest” is pulled.">
          {(f) => (
            <input
              {...f}
              className={`${inputClass} w-full font-mono`}
              placeholder="nginx:latest or ghcr.io/owner/app:1.0"
              value={ref}
              onChange={(e) => setRef(e.target.value)}
              disabled={running}
              autoComplete="off"
              spellCheck={false}
            />
          )}
        </FormRow>
        {login && (
          <p className="text-xs text-muted" aria-live="polite">
            Signs in to {login.address} as <span className="font-medium text-fg break-all">{login.username}</span>
          </p>
        )}
        {error && <ErrorBanner>{error}</ErrorBanner>}
        <ProgressLog state={progress} doneText="Pulled." />
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{progress.done ? "Close" : "Cancel"}</Button>
          <Button type="submit" variant="primary" disabled={running || !ref.trim()}>
            {running ? "Pulling…" : "Pull"}
          </Button>
        </div>
      </form>
    </DialogFrame>
  );
}
