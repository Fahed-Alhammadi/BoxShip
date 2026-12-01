import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { imagesKey, pullImage, trackStream } from "../api/images";
import { registryFor, useRegistries } from "../api/registries";
import { ProgressLog, useProgress } from "./ProgressLog";
import { Button, ErrorBanner, inputClass } from "./ui";

const FOCUSABLE = 'button:not([disabled]), input:not([disabled]), select, textarea, [href], [tabindex]:not([tabindex="-1"])';

/**
 * Modal frame for the image dialogs (pull, import): focus moves in, Tab is
 * trapped, Escape closes, focus returns on close.
 */
export function DialogFrame({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const titleId = useId();

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    ref.current?.querySelector<HTMLElement>(FOCUSABLE)?.focus();
    return () => previous?.focus?.();
  }, []);

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key !== "Tab") return;
    const items = ref.current?.querySelectorAll<HTMLElement>(FOCUSABLE);
    if (!items || items.length === 0) return;
    const first = items[0];
    const last = items[items.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-backdrop p-4 backdrop-blur-[2px]">
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        onKeyDown={onKeyDown}
        className="max-h-[90vh] w-full max-w-2xl overflow-y-auto rounded-xl border border-line bg-surface p-5 shadow-2xl"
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
        <label className="block space-y-1 text-sm">
          <span className="font-medium">Image reference</span>
          <input
            className={`${inputClass} w-full font-mono`}
            placeholder="nginx:latest or ghcr.io/owner/app:1.0"
            value={ref}
            onChange={(e) => setRef(e.target.value)}
            disabled={running}
            autoComplete="off"
            spellCheck={false}
          />
        </label>
        <p className="text-xs text-muted">Without a tag, “latest” is pulled.</p>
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
