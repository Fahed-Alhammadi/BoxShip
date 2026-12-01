import { useEffect, useRef, useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { imagesKey, importImages, trackStream } from "../api/images";
import { formatBytes } from "../format";
import { DialogFrame } from "./PullDialog";
import { ProgressLog, useProgress } from "./ProgressLog";
import { Button, ErrorBanner } from "./ui";

/** Import images from a `docker save` archive (.tar or .tar.gz). */
export function ImportDialog({ hostId, onClose }: { hostId: string; onClose: () => void }) {
  const queryClient = useQueryClient();
  const [file, setFile] = useState<File | null>(null);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [progress, push, reset] = useProgress();
  const abort = useRef<AbortController | null>(null);

  useEffect(() => () => abort.current?.abort(), []);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!file || running) return;
    reset();
    setError(null);
    setRunning(true);
    abort.current = new AbortController();
    const stream = trackStream(push);
    try {
      await importImages(hostId, file, stream.onLine, abort.current.signal);
    } catch (err) {
      setError(stream.failureMessage(err));
    } finally {
      setRunning(false);
      void queryClient.invalidateQueries({ queryKey: imagesKey(hostId) });
    }
  }

  return (
    <DialogFrame title="Import images" onClose={onClose}>
      <form onSubmit={submit} className="space-y-3">
        <label className="block space-y-1 text-sm">
          <span className="font-medium">Image archive</span>
          <input
            type="file"
            accept=".tar,.tar.gz,.tgz,application/x-tar,application/gzip"
            className="block w-full text-sm text-muted file:mr-3 file:h-8 file:cursor-pointer file:rounded-md file:border file:border-line-strong file:bg-surface file:px-3 file:text-[13px] file:font-medium file:text-fg file:shadow-xs hover:file:bg-surface-2"
            disabled={running}
            onChange={(e) => setFile(e.target.files?.[0] ?? null)}
          />
        </label>
        <p className="text-xs text-muted">
          A file made by Export or <code className="font-mono">docker save</code>. Tags in the archive are kept.
          {file && <> Selected: {file.name} ({formatBytes(file.size)}).</>}
        </p>
        {error && <ErrorBanner>{error}</ErrorBanner>}
        <ProgressLog state={progress} doneText="Imported." />
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{progress.done ? "Close" : "Cancel"}</Button>
          <Button type="submit" variant="primary" disabled={running || !file}>
            {running ? "Importing…" : "Import"}
          </Button>
        </div>
      </form>
    </DialogFrame>
  );
}
