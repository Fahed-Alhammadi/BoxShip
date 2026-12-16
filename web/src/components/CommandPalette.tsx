import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router";
import { useQueries } from "@tanstack/react-query";
import { Box, CornerDownLeft, Search, Server, type LucideProps } from "lucide-react";
import type { ComponentType } from "react";
import { containerListQuery } from "../api/containers";
import { useHosts } from "../api/hosts";
import { useAuth } from "../auth/context";
import { adminGroup, hostGroups, hostSettingsSection } from "./Sidebar";

interface Entry {
  key: string;
  label: string;
  detail: string;
  to: string;
  icon: ComponentType<LucideProps>;
}

const MAX_RESULTS = 12;
/** Hosts whose containers one search loads at most. */
const MAX_HOSTS = 24;

/**
 * The search in the top bar (also Ctrl+K / ⌘K): jump to a container on any
 * online host by name, image or project, to a host, or to one of the
 * current host's pages. The current host's containers come first.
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
        className="hidden h-9 w-56 min-w-0 cursor-pointer items-center gap-2.5 rounded-md border border-line bg-surface px-3 text-left text-sm text-muted hover:border-line-strong disabled:cursor-default md:flex xl:w-72"
      >
        <Search aria-hidden="true" className="size-4 shrink-0" />
        <span className="min-w-0 flex-1 truncate">Search containers and pages</span>
        <kbd aria-hidden="true" className="rounded-sm border border-line px-1.5 font-sans text-xs">
          Ctrl K
        </kbd>
      </button>
      {open && <PaletteDialog hostId={hostId} onClose={() => setOpen(false)} />}
    </>
  );
}

/** The open search: mounted fresh each time, so it always starts empty. */
function PaletteDialog({ hostId, onClose }: { hostId: string | null; onClose: () => void }) {
  const [text, setText] = useState("");
  const [at, setAt] = useState(0);
  const navigate = useNavigate();
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const hosts = useHosts().data;
  // The current host first, then the other online ones.
  const searched = useMemo(() => {
    const online = (Array.isArray(hosts) ? hosts : []).filter((h) => h.status === "online" || h.id === hostId);
    return [...online.filter((h) => h.id === hostId), ...online.filter((h) => h.id !== hostId)].slice(0, MAX_HOSTS);
  }, [hosts, hostId]);
  const lists = useQueries({ queries: searched.map((h) => containerListQuery(h.id)) });
  const loading = lists.some((l) => l.isPending);
  // A stable value for the memo below: the lists themselves are new objects on every render.
  const loaded = lists.map((l) => l.dataUpdatedAt).join(",");

  const results = useMemo(() => {
    const base = hostId ? `/hosts/${encodeURIComponent(hostId)}` : "";
    const groups = hostId
      ? [...hostGroups, { label: "Host", items: [hostSettingsSection] }, adminGroup]
      : [{ label: "Deployment", items: hostGroups.flatMap((g) => g.items.filter((i) => i.global)) }, adminGroup];
    const pages: Entry[] = groups.flatMap((g) =>
      g.items
        .filter((i) => isAdmin || !i.adminOnly)
        .map((i) => ({
          key: `p:${i.to}`,
          label: i.label,
          detail: g.label,
          to: i.global ? i.to : i.to ? `${base}/${i.to}` : base,
          icon: i.icon,
        })),
    );
    const boxes: Entry[] = searched.flatMap((h, n) =>
      (lists[n]?.data ?? []).map((c) => {
        const what = c.composeProject ? `${c.image}, project ${c.composeProject}` : c.image;
        return {
          key: `c:${h.id}:${c.id}`,
          label: c.name,
          detail: h.id === hostId ? what : `${what}, on ${h.name}`,
          to: `/hosts/${encodeURIComponent(h.id)}/containers/${encodeURIComponent(c.id)}`,
          icon: Box,
        };
      }),
    );
    const others: Entry[] = (Array.isArray(hosts) ? hosts : [])
      .filter((h) => h.id !== hostId)
      .map((h) => ({ key: `h:${h.id}`, label: h.name, detail: "Host", to: `/hosts/${encodeURIComponent(h.id)}`, icon: Server }));
    const needle = text.trim().toLowerCase();
    const all = [...boxes, ...pages, ...others];
    return (
      needle ? all.filter((e) => `${e.label} ${e.detail}`.toLowerCase().includes(needle)) : [...pages, ...others, ...boxes]
    ).slice(0, MAX_RESULTS);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- lists is covered by loaded
  }, [hostId, isAdmin, hosts, searched, loaded, text]);

  const go = (e: Entry | undefined) => {
    if (!e) return;
    onClose();
    void navigate(e.to);
  };

  return (
    <div className="fixed inset-0 z-50" role="dialog" aria-modal="true" aria-label="Search">
          <div className="absolute inset-0 bg-backdrop" onClick={() => onClose()} />
          <div className="relative mx-auto mt-[12vh] w-[min(40rem,calc(100vw-2rem))] overflow-hidden rounded-lg border border-line-strong bg-surface-2 text-fg shadow-pop">
            <div className="flex items-center gap-3 border-b border-line px-4">
              <Search aria-hidden="true" className="size-5 shrink-0 text-muted" />
              <input
                autoFocus
                type="search"
                aria-label="Search containers and pages"
                placeholder="Container name, image, project, host or page"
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
                  {loading ? "Loading…" : "Nothing matches."}
                </li>
              )}
            </ul>
          </div>
    </div>
  );
}
