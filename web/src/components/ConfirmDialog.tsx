import { useId, type ReactNode } from "react";
import { Button } from "./ui";
import { useDialogFocus } from "./useDialogFocus";

interface Props {
  title: string;
  confirmLabel: string;
  cancelLabel?: string;
  danger?: boolean;
  /** The confirmed request is running, or something is not filled in yet: Confirm waits, Cancel and Escape still work. */
  busy?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
  children?: ReactNode;
}

/** Modal confirmation: focus moves in, Tab is trapped, Escape cancels, focus returns on close. */
export function ConfirmDialog({ title, confirmLabel, cancelLabel = "Cancel", danger, busy = false, onConfirm, onCancel, children }: Props) {
  const { ref, onKeyDown } = useDialogFocus<HTMLDivElement>(onCancel);
  const titleId = useId();

  return (
    <div className="fixed inset-0 z-50 m-0 flex items-center justify-center bg-backdrop p-4 backdrop-blur-[2px]" onMouseDown={onCancel}>
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        aria-labelledby={titleId}
        onKeyDown={onKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
        className="w-full max-w-md rounded-xl border border-line bg-surface p-5 shadow-2xl outline-none"
      >
        <h2 id={titleId} className="text-base font-semibold">
          {title}
        </h2>
        <div className="mt-2 space-y-2 text-sm text-muted">{children}</div>
        <div className="mt-5 flex justify-end gap-2">
          <Button onClick={onCancel}>{cancelLabel}</Button>
          <Button variant={danger ? "destructive" : "primary"} disabled={busy} onClick={onConfirm}>
            {confirmLabel}
          </Button>
        </div>
      </div>
    </div>
  );
}
