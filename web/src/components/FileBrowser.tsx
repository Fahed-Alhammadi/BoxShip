import { useEffect, useRef, useState } from "react";
import { send } from "../api/client";
import { useVolumeFiles, volumeFileContentPath, type BrowseEntry } from "../api/volumes";
import { formatBytes } from "../format";
import { CornerLeftUp, Download, Eye, File, FileQuestion, FileSymlink, Folder, FolderOpen, RefreshCw } from "lucide-react";
import { TableFrame } from "./TableFrame";
import { Button, ErrorBanner, IconButton, NotRefreshed, panelClass, table, iconButtonClass, Loading, TableMessage, When } from "./ui";

/** Files up to this size can be previewed as text. */
export const PREVIEW_MAX_BYTES = 256 * 1024;

const UNREADABLE_NAME_HINT = "the name is not valid UTF-8, so it cannot be opened here";

interface Props {
  hostId: string;
  volume: string;
  /** Folder shown, relative to the volume root ("" = root). */
  path: string;
  onNavigate: (path: string) => void;
}

/** One step of the folder path. */
const crumb =
  "min-h-10 cursor-pointer rounded-sm px-0.5 text-left text-muted [overflow-wrap:anywhere] hover:text-accent aria-[current=page]:font-medium aria-[current=page]:text-fg lg:min-h-0";

function join(dir: string, name: string) {
  return dir ? `${dir}/${name}` : name;
}

type Preview =
  | { path: string; state: "loading" }
  | { path: string; state: "text"; text: string }
  | { path: string; state: "binary" }
  | { path: string; state: "error"; message: string };

/** Decodes bytes as UTF-8 text, or null when they are not text. */
export function decodeText(buf: ArrayBuffer): string | null {
  const bytes = new Uint8Array(buf);
  if (bytes.includes(0)) return null;
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    return null;
  }
}

function TypeIcon({ e }: { e: BrowseEntry }) {
  const I = e.type === "dir" ? Folder : e.type === "symlink" ? FileSymlink : e.type === "file" ? File : FileQuestion;
  return <I aria-hidden="true" className={`size-4 shrink-0 ${e.type === "dir" ? "text-accent" : "text-muted"}`} />;
}

/** Read-only browser for one volume folder, with text preview and downloads. */
export function FileBrowser({ hostId, volume, path, onNavigate }: Props) {
  const q = useVolumeFiles(hostId, volume, path);
  const [opened, setPreview] = useState<Preview | null>(null);
  // A preview belongs to the folder it was opened in.
  const preview = opened && opened.path === join(path, opened.path.split("/").pop() ?? "") ? opened : null;

  // Only the file asked for last may show: a slower earlier answer is dropped.
  const request = useRef<AbortController | null>(null);
  useEffect(() => () => request.current?.abort(), []);

  function closePreview() {
    request.current?.abort();
    setPreview(null);
  }

  async function openPreview(e: BrowseEntry) {
    const p = join(path, e.name);
    request.current?.abort();
    const ctrl = new AbortController();
    request.current = ctrl;
    setPreview({ path: p, state: "loading" });
    try {
      const res = await send("GET", volumeFileContentPath(hostId, volume, p), { signal: ctrl.signal });
      const text = decodeText(await res.arrayBuffer());
      if (ctrl.signal.aborted) return;
      setPreview(text === null ? { path: p, state: "binary" } : { path: p, state: "text", text });
    } catch (err) {
      if (ctrl.signal.aborted) return;
      setPreview({ path: p, state: "error", message: err instanceof Error ? err.message : String(err) });
    }
  }

  const parts = path ? path.split("/") : [];
  const downloadHref = (p: string) => `/api${volumeFileContentPath(hostId, volume, p)}`;

  return (
    <div className="space-y-4">
      {q.error && (q.data ? <NotRefreshed error={q.error} at={q.dataUpdatedAt} /> : <ErrorBanner>{q.error.message}</ErrorBanner>)}
      {q.data?.truncated && (
        <p role="status" className="text-sm text-warn">
          This folder has more entries than can be shown; only the first {q.data.entries.length} are listed.
        </p>
      )}

      <section aria-label="Files" className={panelClass}>
        <nav aria-label="Folder" className="flex min-h-11 flex-wrap items-center gap-x-1 border-b border-line px-4 py-1 font-mono text-code">
          <button
            type="button"
            className={crumb}
            aria-current={parts.length === 0 ? "page" : undefined}
            onClick={() => onNavigate("")}
          >
            {volume}
          </button>
          {parts.map((seg, i) => {
            const to = parts.slice(0, i + 1).join("/");
            const last = i === parts.length - 1;
            return (
              <span key={to} className="flex items-center gap-1">
                <span aria-hidden="true" className="text-muted">
                  /
                </span>
                <button type="button" className={crumb} aria-current={last ? "page" : undefined} onClick={() => onNavigate(to)}>
                  {seg}
                </button>
              </span>
            );
          })}
          {/* Each read starts a helper container on the host, so the folder is read again only when asked. */}
          <IconButton label="Refresh" className="-mr-2 ml-auto" disabled={q.isFetching} onClick={() => void q.refetch()}>
            <RefreshCw aria-hidden="true" className={q.isFetching ? "animate-spin motion-reduce:animate-none" : undefined} />
          </IconButton>
        </nav>

        {(q.data || !q.error) && (
          <TableFrame stackBelow={720}>
            <table className={table.table}>
              <thead className={table.head}>
                <tr>
                  <th className={table.th}>Name</th>
                  <th className={`${table.th} text-right`}>Size</th>
                  <th className={table.th}>Mode</th>
                  <th className={table.th}>Modified</th>
                  <th className={table.th}>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {path && (
                  <tr className={table.row}>
                    <td className={table.td} colSpan={5}>
                      <button
                        type="button"
                        className="inline-flex min-h-10 cursor-pointer items-center gap-2.5 text-muted hover:text-accent lg:min-h-0"
                        onClick={() => onNavigate(parts.slice(0, -1).join("/"))}
                      >
                        <CornerLeftUp aria-hidden="true" className="size-4" />
                        .. (up one folder)
                      </button>
                    </td>
                  </tr>
                )}
                {!q.data && <TableMessage cols={5} loading />}
                {q.data?.entries.map((e) => {
                  const p = join(path, e.name);
                  return (
                    <tr key={e.name} className={table.row}>
                      <td className={`${table.td} w-full [overflow-wrap:anywhere]`} data-line="1" data-grow="">
                        <span className="flex items-center gap-2.5">
                          <TypeIcon e={e} />
                          {e.unreadableName ? (
                            <span
                              className="text-muted italic"
                              title={UNREADABLE_NAME_HINT}
                              aria-label={`${e.name} (cannot be opened: ${UNREADABLE_NAME_HINT})`}
                            >
                              {e.name}
                              {e.type === "dir" ? "/" : ""}
                            </span>
                          ) : e.type === "dir" ? (
                            <button
                              type="button"
                              className={`-my-2 min-h-10 cursor-pointer text-left lg:my-0 lg:min-h-0 ${table.name}`}
                              onClick={() => onNavigate(p)}
                            >
                              {e.name}/
                            </button>
                          ) : (
                            <span>{e.name}</span>
                          )}
                          {e.type === "symlink" && <span className="font-mono text-code text-muted">→ {e.target || "?"}</span>}
                        </span>
                      </td>
                      <td className={`${table.td} figures text-right whitespace-nowrap in-data-stacked:min-w-14 in-data-stacked:text-left`} data-line="2">
                        {e.type === "file" ? formatBytes(e.size) : "—"}
                      </td>
                      <td className={`${table.td} font-mono text-xs whitespace-nowrap text-muted`}>{e.mode || "—"}</td>
                      <td className={`${table.td} whitespace-nowrap text-muted`} data-line="2" data-grow="">
                        <When iso={e.modTime} />
                      </td>
                      <td className="h-10 py-1 pr-2 pl-1" data-line="1">
                        {e.type === "file" && !e.unreadableName && (
                          <div className="flex items-center justify-end">
                            {e.size <= PREVIEW_MAX_BYTES && (
                              <IconButton label={`Preview ${e.name}`} onClick={() => void openPreview(e)}>
                                <Eye aria-hidden="true" />
                              </IconButton>
                            )}
                            <a
                              href={downloadHref(p)}
                              download={e.name}
                              aria-label={`Download ${e.name}`}
                              title="Download"
                              className={iconButtonClass()}
                            >
                              <Download aria-hidden="true" className="size-4" />
                            </a>
                          </div>
                        )}
                      </td>
                    </tr>
                  );
                })}
                {q.data?.entries.length === 0 && (
                  <TableMessage cols={5} icon={<FolderOpen />}>
                    This folder is empty.
                  </TableMessage>
                )}
              </tbody>
            </table>
          </TableFrame>
        )}
      </section>

      {preview && (
        <section aria-label={`Preview of ${preview.path}`} className={panelClass}>
          <div className="flex min-h-11 items-center justify-between gap-2 border-b border-line px-4 py-1.5">
            <h3 className="min-w-0 truncate font-mono text-code font-medium" title={preview.path}>
              {preview.path}
            </h3>
            <Button onClick={closePreview}>Close</Button>
          </div>
          {preview.state === "loading" && <Loading className="p-4" />}
          {preview.state === "error" && (
            <div className="p-4">
              <ErrorBanner>{preview.message}</ErrorBanner>
            </div>
          )}
          {preview.state === "binary" && (
            <p className="p-4 text-sm text-muted">This is not a text file. Download it to open it.</p>
          )}
          {preview.state === "text" && (
            <pre
              tabIndex={0}
              className="max-h-[60vh] overflow-auto rounded-b-lg bg-bg p-4 font-mono text-code whitespace-pre-wrap focus-visible:-outline-offset-2"
            >
              {preview.text}
            </pre>
          )}
        </section>
      )}
    </div>
  );
}
