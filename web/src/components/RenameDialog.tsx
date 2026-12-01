import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { ApiError } from "../api/client";
import { CONTAINER_NAME_RE, renameContainer } from "../api/containers";
import { Button, inputClass } from "./ui";

interface Props {
  hostId: string;
  container: { id: string; name: string };
  onClose: () => void;
  /** Called with the new name after the server accepted it. */
  onRenamed: (name: string) => void;
}

/** Client-side check of a new container name; null when valid. */
export function nameError(name: string): string | null {
  if (!name) return "Enter a name.";
  if (!CONTAINER_NAME_RE.test(name))
    return "Use letters, digits, '_', '.' and '-' (at most 128), starting with a letter or digit.";
  return null;
}

/** Modal to rename a container. Escape or Cancel closes it; focus returns to the opener. */
export function RenameDialog({ hostId, container, onClose, onRenamed }: Props) {
  const [name, setName] = useState(container.name);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const titleId = useId();
  const errorId = useId();

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    input.current?.select();
    return () => previous?.focus?.();
  }, []);

  async function submit(e: FormEvent) {
    e.preventDefault();
    const trimmed = name.trim().replace(/^\//, "");
    const err = nameError(trimmed);
    if (err) return setError(err);
    if (trimmed === container.name) return onClose();
    setBusy(true);
    setError(null);
    try {
      await renameContainer(hostId, container.id, trimmed);
      onRenamed(trimmed);
      onClose();
    } catch (ex) {
      if (ex instanceof ApiError && ex.status === 409) setError(`The name "${trimmed}" is already in use.`);
      else setError(ex instanceof Error ? ex.message : "Rename failed.");
      setBusy(false);
    }
  }

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.stopPropagation();
      onClose();
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-backdrop p-4 backdrop-blur-[2px]" onMouseDown={onClose}>
      <form
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        onSubmit={submit}
        onKeyDown={onKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
        className="w-full max-w-md space-y-3 rounded-xl border border-line bg-surface p-5 shadow-2xl"
      >
        <h2 id={titleId} className="text-base font-semibold">
          Rename {container.name}
        </h2>
        <label className="flex flex-col gap-1 text-sm">
          <span className="font-medium">New name</span>
          <input
            ref={input}
            className={`${inputClass} font-mono`}
            value={name}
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
            Rename
          </Button>
        </div>
      </form>
    </div>
  );
}
