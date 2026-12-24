import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { DatabaseBackup as BackupIcon, Download, Trash2 } from "lucide-react";
import { backupDownloadUrl, backupsKey, deleteBackup, useBackups, type DatabaseBackup } from "../../api/updates";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { FormSection } from "../../components/SettingsList";
import { TableFrame } from "../../components/TableFrame";
import { ErrorBanner, IconButton, iconButtonClass, table, TableMessage, When } from "../../components/ui";
import { formatBytes } from "../../format";

/**
 * Settings → Maintenance: the database copies made before server
 * updates, to download or delete. Restoring one is done on the server
 * (docs/guide.md, "Backups"): BoxShip cannot swap its own database while
 * it runs.
 */
export function DatabaseBackups() {
  const queryClient = useQueryClient();
  const q = useBackups(true);
  const [confirm, setConfirm] = useState<DatabaseBackup | null>(null);
  const del = useMutation({
    mutationFn: (name: string) => deleteBackup(name),
    onSettled: () => queryClient.invalidateQueries({ queryKey: backupsKey }),
  });
  const backups = q.data?.backups ?? [];
  const folder = q.data?.folder || "/data/backups";

  return (
    <FormSection
      flush
      title="Database backups"
      description={
        <>
          A copy of the database made before a server update; the newest 3 are kept in{" "}
          <code className="font-mono text-code">{folder}</code>. A backup holds password hashes and encrypted
          secrets, so keep downloaded copies safe.
        </>
      }
    >
      {(q.error || del.error) && (
        <div className="p-4 pb-0">
          <ErrorBanner onDismiss={del.error ? () => del.reset() : undefined}>
            {(del.error ?? q.error)?.message}
          </ErrorBanner>
        </div>
      )}
      <TableFrame stackBelow={640}>
        <table className={table.table}>
          <caption className="sr-only">Database backups</caption>
          <thead className={table.head}>
            <tr>
              <th scope="col" className={table.th}>
                Backup
              </th>
              <th scope="col" className={table.th}>
                Made
              </th>
              <th scope="col" className={`${table.th} text-right`}>
                Size
              </th>
              <th scope="col" className={table.th}>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {q.isPending ? (
              <TableMessage cols={4} loading />
            ) : backups.length === 0 ? (
              <TableMessage cols={4} icon={<BackupIcon />}>
                No backups yet. One is made before each server update you start with backup on.
              </TableMessage>
            ) : (
              backups.map((b) => (
                <tr key={b.name} className={table.row}>
                  <td className={`${table.td} font-mono text-code [overflow-wrap:anywhere]`} data-line="1" data-grow="">{b.name}</td>
                  <td className={`${table.td} text-muted`} data-line="2">
                    <When iso={b.createdAt} />
                  </td>
                  <td className={`${table.td} figures text-right whitespace-nowrap`} data-line="2">{formatBytes(b.size)}</td>
                  <td className="h-10 py-1 pr-2 pl-1 text-right whitespace-nowrap" data-line="1">
                    <div className="inline-flex gap-1">
                      <a
                        href={backupDownloadUrl(b.name)}
                        download={b.name}
                        aria-label={`Download ${b.name}`}
                        title="Download"
                        className={iconButtonClass()}
                      >
                        <Download aria-hidden="true" className="size-4" />
                      </a>
                      <IconButton
                        label={`Delete ${b.name}`}
                        tone="danger"
                        disabled={del.isPending}
                        onClick={() => setConfirm(b)}
                      >
                        <Trash2 aria-hidden="true" className="size-4" />
                      </IconButton>
                    </div>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </TableFrame>
      {confirm && (
        <ConfirmDialog
          title="Delete this backup?"
          confirmLabel="Delete backup"
          danger
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            del.mutate(confirm.name);
            setConfirm(null);
          }}
        >
          <p className="font-mono text-code text-fg [overflow-wrap:anywhere]">{confirm.name}</p>
          <p>The file is removed from the server and cannot be brought back.</p>
        </ConfirmDialog>
      )}
    </FormSection>
  );
}
