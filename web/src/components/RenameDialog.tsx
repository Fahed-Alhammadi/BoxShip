import { useEffect, useId, useState, type FormEvent } from "react";
import { ApiError } from "../api/client";
import { CONTAINER_NAME_RE, renameContainer } from "../api/containers";
import { Button, FormRow, inputClass } from "./ui";
import { useDialogFocus } from "./useDialogFocus";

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
  const { ref, onKeyDown } = useDialogFocus<HTMLFormElement>(onClose, "input");
  const titleId = useId();

  useEffect(() => {
    ref.current?.querySelector("input")?.select();
  }, [ref]);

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

  return (
    <div className="fixed inset-0 z-50 m-0 flex items-center justify-center bg-backdrop p-4 backdrop-blur-[2px]" onMouseDown={onClose}>
      <form
        ref={ref}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        onSubmit={submit}
        onKeyDown={onKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
        className="w-full max-w-md space-y-4 rounded-xl border border-line bg-surface p-5 shadow-2xl outline-none"
      >
        <h2 id={titleId} className="text-base font-semibold">
          Rename {container.name}
        </h2>
        <FormRow label="New name" error={error && <span role="alert">{error}</span>}>
          {(f) => <input {...f} className={`${inputClass} w-full`} value={name} onChange={(e) => setName(e.target.value)} />}
        </FormRow>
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
