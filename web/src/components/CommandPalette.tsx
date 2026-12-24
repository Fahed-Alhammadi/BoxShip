import { useEffect, useId, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useNavigate } from "react-router";
import { useQueries } from "@tanstack/react-query";
import { Box, CornerDownLeft, Search, Server, X, type LucideProps } from "lucide-react";
import type { ComponentType } from "react";
import { containerListQuery } from "../api/containers";
import { useHosts } from "../api/hosts";
import { useAuth } from "../auth/context";
import { adminGroup, hostGroups, hostSettingsSection } from "./Sidebar";
import { useDialogFocus } from "./useDialogFocus";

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
 * online host by name, image or stack, to a host, or to one of the
 * current host's pages. The current host's containers come first.
 */
export function CommandPalette({ hostId }: { hostId: string | null }) {
  const [open, setOpen] = useState(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey || e.key.toLowerCase() !== "k") return;
      // The compose editor has its own use for some of these keys.
      if (e.defaultPrevented) return;
      // Not on top of another dialog.
      if (!open && document.querySelector('[aria-modal="true"]')) return;
      e.preventDefault();
      setOpen(!open);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open]);

  return (
    <>
      {/* An icon on a phone, a search box from md up. */}
      <button
        type="button"
        aria-label="Search containers and pages"
        onClick={() => setOpen(true)}
className="inline-flex size-11 shrink-0 cursor-pointer items-center justify-center gap-2 rounded-md text-left text-sm text-muted hover:bg-surface-2 hover:text-fg md:h-8 md:w-60 md:min-w-0 md:shrink md:justify-start md:border md:border-control md:bg-surface md:px-2.5 md:hover:border-muted md:hover:bg-surface xl:w-80"
      >
        <Search aria-hidden="true" className="size-[18px] shrink-0 md:size-4" />
        <span className="hidden min-w-0 flex-1 truncate md:block">Search containers and pages</span>
        <kbd aria-hidden="true" className="hidden rounded-sm bg-idle-bg px-1.5 font-sans text-xs leading-5 md:block">
          {isApple() ? "⌘ K" : "Ctrl K"}
        </kbd>
      </button>
      {/* Outside the top bar, whose layer lies under the menu. */}
      {open && createPortal(<PaletteDialog hostId={hostId} onClose={() => setOpen(false)} />, document.body)}
    </>
  );
}

function isApple(): boolean {
  return /Mac|iPhone|iPad/.test(navigator.platform);
}

/** The open search: mounted fresh each time, so it always starts empty. */
function PaletteDialog({ hostId, onClose }: { hostId: string | null; onClose: () => void }) {
  const [text, setText] = useState("");
  const [picked, setPicked] = useState<string | null>(null);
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
        const what = c.composeProject ? `${c.image}, stack ${c.composeProject}` : c.image;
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

  const listId = useId();
  const optionId = (i: number) => `${listId}-${i}`;
  // The chosen entry, by key: a list that refreshes meanwhile must not put
  // another entry under it.
  const at = Math.max(
    0,
    results.findIndex((r) => r.key === picked),
  );
  const { ref, onKeyDown } = useDialogFocus<HTMLDivElement>(onClose, "input");
  const list = useRef<HTMLUListElement>(null);
  function move(by: number) {
    const i = Math.min(Math.max(at + by, 0), results.length - 1);
    if (i < 0) return;
    setPicked(results[i].key);
    list.current?.children[i]?.scrollIntoView?.({ block: "nearest" });
  }

  return (
    <div ref={ref} tabIndex={-1} onKeyDown={onKeyDown} className="fixed inset-0 z-50 outline-none" role="dialog" aria-modal="true" aria-label="Search">
      <div className="absolute inset-0 bg-backdrop" onClick={() => onClose()} />
      <div className="relative mx-auto mt-4 w-[min(40rem,calc(100vw-2rem))] overflow-hidden rounded-lg border border-line-strong bg-surface text-fg shadow-pop sm:mt-[12vh]">
        <div className="flex items-center gap-3 border-b border-line px-4">
          <Search aria-hidden="true" className="size-5 shrink-0 text-muted" />
          <input
            type="search"
            role="combobox"
            aria-label="Search containers and pages"
            aria-autocomplete="list"
            aria-expanded={results.length > 0}
            aria-controls={listId}
            aria-activedescendant={results.length > 0 ? optionId(at) : undefined}
            placeholder="Container name, image, stack, host or page"
            autoComplete="off"
            className="h-13 min-w-0 flex-1 bg-transparent text-base !outline-none placeholder:text-muted"
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setPicked(null);
            }}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                e.preventDefault();
                move(e.key === "ArrowDown" ? 1 : -1);
              } else if (e.key === "Enter") go(results[at]);
            }}
          />
          <button
            type="button"
            aria-label="Close search"
            onClick={onClose}
            className="inline-flex size-11 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted hover:text-fg sm:hidden"
          >
            <X aria-hidden="true" className="size-5" />
          </button>
        </div>
        <ul ref={list} id={listId} role="listbox" aria-label="Results" className="max-h-[50vh] overflow-y-auto py-1">
          {results.map((r, i) => (
            <li
              key={r.key}
              id={optionId(i)}
              role="option"
              aria-selected={i === at}
              onMouseMove={() => i !== at && setPicked(r.key)}
              onClick={() => go(r)}
              className={`flex w-full cursor-pointer items-center gap-3 px-4 py-2 text-left ${i === at ? "bg-accent-soft" : ""}`}
            >
              <r.icon aria-hidden="true" className="size-[18px] shrink-0 text-muted" />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-sm font-semibold">{r.label}</span>
                <span className="block truncate text-xs text-muted">{r.detail}</span>
              </span>
              {i === at && <CornerDownLeft aria-hidden="true" className="size-4 shrink-0 text-muted" />}
            </li>
          ))}
        </ul>
        {results.length === 0 && (
          <p role="status" className="px-4 pt-4 pb-6 text-center text-sm text-muted">
            {loading ? "Loading…" : "Nothing matches."}
          </p>
        )}
      </div>
    </div>
  );
}
