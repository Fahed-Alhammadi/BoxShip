import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router";
import { ApiError } from "../../api/client";
import {
  displayRef,
  forgetContainerRollback,
  ignoreUpdate,
  isOutdated,
  rollbackContainer,
  shortDigest,
  updateContainer,
  updatesKey,
  useUpdateIndex,
} from "../../api/updates";
import type { UpdateJobStarted, UpdateTarget } from "../../api/types";
import { formatDate } from "../../format";
import { ConfirmDialog } from "../ConfirmDialog";
import { Button, ErrorBanner } from "../ui";
import { UpdateBanner } from "./UpdateBanner";
import { actionError, KeptUntil } from "./shared";
import { UpdateJobDialog } from "./UpdateJobDialog";

type Confirm = "update" | "rollback" | "forget" | null;


/** "nginx:1.27 (running 0123…, registry 4567…)". */
function UpdateText({ t }: { t: UpdateTarget }) {
  return (
    <span>
      {t.status === "pulled" ? (
        <>
          A newer image for <span className="font-mono">{displayRef(t.imageRef)}</span> is already on this host. Update to
          use it.
        </>
      ) : (
        <>
          A newer image is available for <span className="font-mono">{displayRef(t.imageRef)}</span>.
        </>
      )}
      {t.remoteDigest && (
        <span className="ml-1 font-mono text-code text-muted max-sm:hidden">
          ({shortDigest(t.localDigest) || "?"} → {shortDigest(t.remoteDigest)})
        </span>
      )}
    </span>
  );
}

/**
 * Container detail: "A newer image is available" with Update, or "Updated
 * <time>: Roll back" while a rollback is kept. A protected (BoxShip)
 * container links to Settings → Maintenance instead.
 */
export function ContainerUpdateBanner({
  hostId,
  containerId,
  containerName,
  isProtected,
  blocked = "",
}: {
  hostId: string;
  containerId: string;
  containerName: string;
  isProtected: boolean;
  /** Why nothing can be changed now (the host or the server is away), or "". */
  blocked?: string;
}) {
  const index = useUpdateIndex(hostId);
  const queryClient = useQueryClient();
  const [confirm, setConfirm] = useState<Confirm>(null);
  const [needsForce, setNeedsForce] = useState(false);
  const [jobId, setJobId] = useState<string | null>(null);
  const t = index.byContainer.get(containerId);

  const refresh = () => queryClient.invalidateQueries({ queryKey: updatesKey });
  const mutation = useMutation({
    mutationFn: async (a: { kind: "update"; force: boolean } | { kind: "rollback" } | { kind: "forget" } | { kind: "ignore" }) => {
      if (!t) return null;
      switch (a.kind) {
        case "update":
          return updateContainer(hostId, containerId, { digest: t.remoteDigest ?? "", ...(a.force ? { force: true } : {}) });
        case "rollback":
          return rollbackContainer(hostId, containerId);
        case "forget":
          await forgetContainerRollback(hostId, containerId);
          return null;
        case "ignore":
          await ignoreUpdate(hostId, { imageRef: t.imageRef, digest: t.remoteDigest ?? "" });
          return null;
      }
    },
    onSuccess: (res: UpdateJobStarted | null) => {
      setNeedsForce(false);
      if (res?.jobId) setJobId(res.jobId);
      else void refresh();
    },
    onError: (err) => {
      if (err instanceof ApiError && err.field === "force") setNeedsForce(true);
    },
  });

  const dialog = jobId && <UpdateJobDialog jobId={jobId} onClose={() => setJobId(null)} />;
  if (!t) return dialog || null;
  const outdated = isOutdated(t);

  if (isProtected) {
    if (!outdated) return null;
    return (
      <UpdateBanner look="new">
          A newer BoxShip image is available. BoxShip updates itself from{" "}
          <Link to="/settings/updates" className="font-medium text-accent hover:underline">
            Settings → Maintenance
          </Link>{" "}
          (administrators).
      </UpdateBanner>
    );
  }

  const rb = t.rollback;
  if (!outdated && !rb) return dialog || null;
  const busy = mutation.isPending || blocked !== "";
  const why = blocked || undefined;
  const err = mutation.error && !(mutation.error instanceof ApiError && mutation.error.field === "force") ? mutation.error : null;

  return (
    <div className="space-y-2">
      {outdated && (
        <UpdateBanner
          look="new"
          actions={
            <>
              <Button variant="primary" disabled={busy} title={why} onClick={() => setConfirm("update")}>
                Update
              </Button>
              {t.remoteDigest && (
                <Button disabled={busy} title={why} onClick={() => mutation.mutate({ kind: "ignore" })}>
                  Ignore this version
                </Button>
              )}
            </>
          }
        >
          <UpdateText t={t} />
        </UpdateBanner>
      )}
      {rb && (
        <UpdateBanner
          look="done"
          actions={
            <>
              <Button disabled={busy} title={why} onClick={() => setConfirm("rollback")}>
                Roll back
              </Button>
              <Button disabled={busy} title={why} onClick={() => setConfirm("forget")}>
                Keep this version
              </Button>
            </>
          }
        >
          Updated {formatDate(rb.at)}. <KeptUntil expires={rb.expires} />
        </UpdateBanner>
      )}
      {needsForce && (
        <UpdateBanner
          look="warn"
          actions={
            <Button disabled={busy} title={why} onClick={() => mutation.mutate({ kind: "update", force: true })}>
              Update anyway
            </Button>
          }
        >
          {mutation.error?.message} Updating recreates it; the containers that depend on it lose their link until restarted.
        </UpdateBanner>
      )}
      {err && <ErrorBanner onDismiss={() => mutation.reset()}>{actionError(err)}</ErrorBanner>}

      {confirm === "update" && (
        <ConfirmDialog
          title={`Update ${containerName}?`}
          confirmLabel="Update"
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            setConfirm(null);
            mutation.mutate({ kind: "update", force: false });
          }}
        >
          <p>
            BoxShip pulls <span className="font-mono">{displayRef(t.imageRef)}</span>
            {t.remoteDigest && <> ({shortDigest(t.remoteDigest)})</>} and recreates {containerName} with the same
            configuration.
          </p>
          <p>
            The current container stays until the new one runs. If it does not start or become healthy, the update is rolled
            back automatically. Data in volumes is kept as it is and is never rolled back.
          </p>
        </ConfirmDialog>
      )}
      {confirm === "rollback" && rb && (
        <ConfirmDialog
          title={`Roll back ${containerName}?`}
          confirmLabel="Roll back"
          danger
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            setConfirm(null);
            mutation.mutate({ kind: "rollback" });
          }}
        >
          <p>
            {containerName} is recreated with the previous image ({shortDigest(rb.oldImageId)}) and the same configuration.
            Data in volumes is not rolled back.
          </p>
          <p>The rolled-back version is then ignored, so it is not offered as an update again.</p>
        </ConfirmDialog>
      )}
      {confirm === "forget" && rb && (
        <ConfirmDialog
          title="Keep this version?"
          confirmLabel="Remove the previous image"
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            setConfirm(null);
            mutation.mutate({ kind: "forget" });
          }}
        >
          <p>The previous image ({shortDigest(rb.oldImageId)}) is untagged and this update can no longer be rolled back.</p>
        </ConfirmDialog>
      )}
      {dialog}
    </div>
  );
}
