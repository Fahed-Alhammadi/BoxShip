import { useState } from "react";
import { send } from "../api/client";
import { useVolumeFiles, volumeFileContentPath, type BrowseEntry } from "../api/volumes";
import { formatBytes, formatDate } from "../format";
import { CornerLeftUp, Download, Eye, File, FileQuestion, FileSymlink, Folder } from "lucide-react";
import { Button, ErrorBanner, IconButton, table, iconButtonClass } from "./ui";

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

  async function openPreview(e: BrowseEntry) {
    const p = join(path, e.name);
    setPreview({ path: p, state: "loading" });
    try {
      const res = await send("GET", volumeFileContentPath(hostId, volume, p));
      const text = decodeText(await res.arrayBuffer());
      setPreview(text === null ? { path: p, state: "binary" } : { path: p, state: "text", text });
    } catch (err) {
      setPreview({ path: p, state: "error", message: err instanceof Error ? err.message : String(err) });
    }
  }

  const parts = path ? path.split("/") : [];
  const downloadHref = (p: string) => `/api${volumeFileContentPath(hostId, volume, p)}`;

  return (
    <div className="space-y-3">
      <nav aria-label="Folder" className="flex flex-wrap items-center gap-1 rounded-md border border-line bg-surface-2 px-3 py-1.5 font-mono text-code">
        <button
          type="button"
          className="cursor-pointer font-medium hover:text-accent aria-[current=page]:text-fg"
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
              <button
                type="button"
                className="cursor-pointer break-all hover:text-accent"
                aria-current={last ? "page" : undefined}
                onClick={() => onNavigate(to)}
              >
                {seg}
              </button>
            </span>
          );
        })}
      </nav>

      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {q.isLoading && <p className="text-sm text-muted">Reading the volume…</p>}
      {q.data?.truncated && (
        <p role="status" className="text-sm text-warn">
          This folder has more entries than can be shown; only the first {q.data.entries.length} are listed.
        </p>
      )}

      {q.data && (
        <div className={table.wrap}>
          <table className={`${table.table} min-w-[36rem]`}>
            <thead className={table.head}>
              <tr>
                <th className={table.th}>Name</th>
                <th className={table.th}>Size</th>
                <th className={table.th}>Mode</th>
                <th className={table.th}>Modified</th>
                <th className={`${table.th} text-right`}>Actions</th>
              </tr>
            </thead>
            <tbody>
              {path && (
                <tr className={table.row}>
                  <td className={table.td} colSpan={5}>
                    <button
                      type="button"
                      className="inline-flex cursor-pointer items-center gap-2 text-muted hover:text-accent"
                      onClick={() => onNavigate(parts.slice(0, -1).join("/"))}
                    >
                      <CornerLeftUp aria-hidden="true" className="size-4" />
                      .. (up one folder)
                    </button>
                  </td>
                </tr>
              )}
              {q.data.entries.map((e) => {
                const p = join(path, e.name);
                return (
                  <tr key={e.name} className={table.row}>
                    <td className={`${table.td} break-all`}>
                      <span className="flex items-center gap-2">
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
                          <button type="button" className="cursor-pointer font-medium hover:text-accent" onClick={() => onNavigate(p)}>
                            {e.name}/
                          </button>
                        ) : (
                          <span>{e.name}</span>
                        )}
                        {e.type === "symlink" && (
                          <span className="font-mono text-code text-muted">→ {e.target || "?"}</span>
                        )}
                      </span>
                    </td>
                    <td className={`${table.td} whitespace-nowrap tabular-nums`}>{e.type === "file" ? formatBytes(e.size) : "—"}</td>
                    <td className={`${table.td} font-mono text-code`}>{e.mode || "—"}</td>
                    <td className={`${table.td} whitespace-nowrap text-muted`}>{formatDate(e.modTime)}</td>
                    <td className={`${table.td} py-1.5`}>
                      {e.type === "file" && !e.unreadableName && (
                        <div className="flex items-center justify-end gap-0.5">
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
              {q.data.entries.length === 0 && (
                <tr>
                  <td colSpan={5} className="px-3 py-6 text-center text-muted">
                    This folder is empty.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      )}

      {preview && (
        <section aria-label={`Preview of ${preview.path}`} className="space-y-3 rounded-lg border border-line bg-surface p-4 shadow-xs">
          <div className="flex items-center justify-between gap-2">
            <h3 className="truncate font-mono text-code font-medium">{preview.path}</h3>
            <Button onClick={() => setPreview(null)}>Close</Button>
          </div>
          {preview.state === "loading" && <p className="text-sm text-muted">Loading…</p>}
          {preview.state === "error" && <ErrorBanner>{preview.message}</ErrorBanner>}
          {preview.state === "binary" && (
            <p className="text-sm text-muted">This is not a text file. Download it to open it.</p>
          )}
          {preview.state === "text" && (
            <pre className="max-h-[60vh] overflow-auto rounded-md border border-line bg-bg p-3 font-mono text-code whitespace-pre-wrap">
              {preview.text}
            </pre>
          )}
        </section>
      )}
    </div>
  );
}
