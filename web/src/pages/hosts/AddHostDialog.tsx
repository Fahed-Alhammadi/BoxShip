import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router";
import { ApiError } from "../../api/client";
import { useHosts } from "../../api/hosts";
import { addHost, hostNameError, type AddedHost } from "../../api/hostsAdmin";
import { AgentSnippet } from "../../components/AgentSnippet";
import { HostStatusBadge, hostStatusDetail } from "../../components/HostStatusBadge";
import { Button, inputClass } from "../../components/ui";

/** How often the dialog asks whether the new agent is connected. */
export const WAIT_POLL_MS = 3000;

/** A modal frame: Escape and a click outside close it; focus returns to the opener. */
export function Modal({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const titleId = useId();
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    return () => previous?.focus?.();
  }, []);
  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.stopPropagation();
      onClose();
    }
  }
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-backdrop p-4 backdrop-blur-[2px]" onMouseDown={onClose}>
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        onKeyDown={onKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
        className="max-h-[90vh] w-full max-w-2xl space-y-3 overflow-y-auto rounded-xl border border-line bg-surface p-5 shadow-2xl"
      >
        <h2 id={titleId} className="text-base font-semibold">
          {title}
        </h2>
        {children}
      </div>
    </div>
  );
}

/** Shows whether the host's agent has connected yet (polls the host list). */
export function WaitForAgent({ hostId }: { hostId: string }) {
  const { data } = useHosts(WAIT_POLL_MS);
  const host = data?.find((h) => h.id === hostId);
  if (host?.status === "online" || host?.status === "unreachable") {
    return (
      <div role="status" className="flex flex-wrap items-center gap-2 text-sm">
        <HostStatusBadge status={host.status} />
        <span>Connected.</span>
        <Link to={`/hosts/${encodeURIComponent(hostId)}`} className="font-medium text-accent hover:underline">
          Open {host.name}
        </Link>
      </div>
    );
  }
  return (
    <div role="status" className="flex flex-wrap items-center gap-2 text-sm text-muted">
      <span aria-hidden="true" className="inline-block size-2 animate-pulse rounded-full bg-accent" />
      <span>Waiting for the agent…</span>
      {host?.status === "refused" && <span className="text-bad">{hostStatusDetail(host)}</span>}
    </div>
  );
}

/** Add a host: its name, then the agent snippet, then wait for the agent. */
export function AddHostDialog({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [added, setAdded] = useState<AddedHost | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const errorId = useId();

  useEffect(() => input.current?.focus(), []);

  async function submit(e: FormEvent) {
    e.preventDefault();
    const err = hostNameError(name);
    if (err) return setError(err);
    setBusy(true);
    setError(null);
    try {
      const res = await addHost(name);
      setAdded(res);
      await qc.invalidateQueries({ queryKey: ["hosts"] });
    } catch (ex) {
      if (ex instanceof ApiError && ex.status === 409) setError(`A host named "${name.trim()}" already exists.`);
      else setError(ex instanceof Error ? ex.message : "Adding the host failed.");
    } finally {
      setBusy(false);
    }
  }

  if (added) {
    return (
      <Modal title={`Add ${added.host.name}`} onClose={onClose}>
        <AgentSnippet image={added.image} joinToken={added.joinToken} expiresAt={added.expiresAt} />
        <WaitForAgent hostId={added.host.id} />
        <div className="flex justify-end">
          <Button onClick={onClose}>Close</Button>
        </div>
      </Modal>
    );
  }

  return (
    <Modal title="Add host" onClose={onClose}>
      <form onSubmit={submit} className="space-y-3">
        <p className="text-sm text-muted">
          A host is managed by a small agent that connects out to this server; the host needs no open ports.
        </p>
        <label className="flex flex-col gap-1 text-sm">
          <span className="text-xs font-medium">Name</span>
          <input
            ref={input}
            className={inputClass}
            value={name}
            placeholder="nas"
            aria-invalid={error ? true : undefined}
            aria-describedby={error ? errorId : undefined}
            onChange={(e) => setName(e.target.value)}
          />
        </label>
        {error && (
          <p id={errorId} role="alert" className="text-sm text-bad">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" disabled={busy}>
            Add host
          </Button>
        </div>
      </form>
    </Modal>
  );
}
