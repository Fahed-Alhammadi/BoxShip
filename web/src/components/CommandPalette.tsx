import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router";
import { Box, CornerDownLeft, Search, type LucideProps } from "lucide-react";
import type { ComponentType } from "react";
import { useContainerList } from "../api/containers";
import { useAuth } from "../auth/context";
import { hostGroups } from "./Sidebar";

interface Entry {
  key: string;
  label: string;
  detail: string;
  to: string;
  icon: ComponentType<LucideProps>;
}

const MAX_RESULTS = 12;

/**
 * The search in the top bar (also Ctrl+K / ⌘K): jump to a container of the
 * current host by name, image or project, or to one of the host's pages.
 */
export function CommandPalette({ hostId }: { hostId: string | null }) {
  const [open, setOpen] = useState(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((o) => !o);
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        disabled={!hostId}
        className="hidden h-10 min-w-0 flex-1 cursor-pointer items-center gap-2.5 rounded-md bg-white/10 px-3 text-left text-sm text-nav-muted hover:bg-white/15 disabled:cursor-default md:flex md:max-w-md"
      >
        <Search aria-hidden="true" className="size-4 shrink-0" />
        <span className="min-w-0 flex-1 truncate">Search containers and pages</span>
        <kbd aria-hidden="true" className="rounded-sm border border-nav-line px-1.5 font-sans text-xs">
          Ctrl K
        </kbd>
      </button>
      {open && hostId && <PaletteDialog hostId={hostId} onClose={() => setOpen(false)} />}
    </>
  );
}

/** The open search: mounted fresh each time, so it always starts empty. */
function PaletteDialog({ hostId, onClose }: { hostId: string; onClose: () => void }) {
  const [text, setText] = useState("");
  const [at, setAt] = useState(0);
  const navigate = useNavigate();
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const containers = useContainerList(hostId);

  const results = useMemo(() => {
    const base = `/hosts/${encodeURIComponent(hostId)}`;
    const pages: Entry[] = hostGroups.flatMap((g) =>
      g.items
        .filter((i) => isAdmin || !i.adminOnly)
        .map((i) => ({
          key: `p:${i.to}`,
          label: i.label,
          detail: g.label,
          to: i.to ? `${base}/${i.to}` : base,
          icon: i.icon,
        })),
    );
    const boxes: Entry[] = (containers.data ?? []).map((c) => ({
      key: `c:${c.id}`,
      label: c.name,
      detail: c.composeProject ? `${c.image}, project ${c.composeProject}` : c.image,
      to: `${base}/containers/${encodeURIComponent(c.id)}`,
      icon: Box,
    }));
    const needle = text.trim().toLowerCase();
    const all = [...boxes, ...pages];
    return (
      needle ? all.filter((e) => `${e.label} ${e.detail}`.toLowerCase().includes(needle)) : [...pages, ...boxes]
    ).slice(0, MAX_RESULTS);
  }, [hostId, isAdmin, containers.data, text]);

  const go = (e: Entry | undefined) => {
    if (!e) return;
    onClose();
    void navigate(e.to);
  };

  return (
    <div className="fixed inset-0 z-50" role="dialog" aria-modal="true" aria-label="Search">
          <div className="absolute inset-0 bg-backdrop" onClick={() => onClose()} />
          <div className="relative mx-auto mt-[12vh] w-[min(40rem,calc(100vw-2rem))] overflow-hidden rounded-md border border-line-strong bg-surface text-fg shadow-2xl">
            <div className="flex items-center gap-3 border-b border-line px-4">
              <Search aria-hidden="true" className="size-5 shrink-0 text-muted" />
              <input
                autoFocus
                type="search"
                aria-label="Search containers and pages"
                placeholder="Container name, image, project or page"
                className="h-13 min-w-0 flex-1 bg-transparent text-base outline-none placeholder:text-muted"
                value={text}
                onChange={(e) => {
                  setText(e.target.value);
                  setAt(0);
                }}
                onKeyDown={(e) => {
                  if (e.key === "Escape") onClose();
                  else if (e.key === "ArrowDown") {
                    e.preventDefault();
                    setAt((i) => Math.min(i + 1, results.length - 1));
                  } else if (e.key === "ArrowUp") {
                    e.preventDefault();
                    setAt((i) => Math.max(i - 1, 0));
                  } else if (e.key === "Enter") go(results[at]);
                }}
              />
            </div>
            <ul role="listbox" aria-label="Results" className="max-h-[50vh] overflow-y-auto py-1">
              {results.map((r, i) => (
                <li key={r.key} role="option" aria-selected={i === at}>
                  <button
                    type="button"
                    onMouseEnter={() => setAt(i)}
                    onClick={() => go(r)}
                    className={`flex w-full cursor-pointer items-center gap-3 px-4 py-2 text-left ${i === at ? "bg-accent-soft" : ""}`}
                  >
                    <r.icon aria-hidden="true" className="size-[18px] shrink-0 text-muted" />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-sm font-semibold">{r.label}</span>
                      <span className="block truncate text-xs text-muted">{r.detail}</span>
                    </span>
                    {i === at && <CornerDownLeft aria-hidden="true" className="size-4 shrink-0 text-muted" />}
                  </button>
                </li>
              ))}
              {results.length === 0 && (
                <li className="px-4 py-6 text-center text-sm text-muted">
                  {containers.isPending ? "Loading…" : "Nothing on this host matches."}
                </li>
              )}
            </ul>
          </div>
    </div>
  );
}
