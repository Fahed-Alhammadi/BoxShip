import { Fragment, useEffect, useId, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useNavigate } from "react-router";
import { useQueries } from "@tanstack/react-query";
import { Box, CornerDownLeft, Moon, Plus, Search, Server, Sun, X, type LucideProps } from "lucide-react";
import type { ComponentType } from "react";
import { containerListQuery } from "../api/containers";
import { useHosts } from "../api/hosts";
import { useUpdatesSummary } from "../api/updates";
import { useAuth } from "../auth/context";
import { useTheme } from "../theme";
import { hostStatusLabel } from "./HostStatusBadge";
import { adminGroup, hostSections, hostSettingsSection, hostsSection } from "./Sidebar";
import { Squircle } from "./Squircle";
import { AccentPill } from "./updates/shared";
import { useDialogFocus } from "./useDialogFocus";

type Kind = "host" | "container" | "page" | "action";

interface Entry {
  key: string;
  kind: Kind;
  label: string;
  detail: string;
  /** Where it leads; an action runs instead. */
  to?: string;
  run?: () => void;
  icon: ComponentType<LucideProps>;
  /** Updates that wait there. */
  updates?: number;
}

const KINDS: { id: Kind | "all"; label: string }[] = [
  { id: "all", label: "All" },
  { id: "host", label: "Hosts" },
  { id: "container", label: "Containers" },
  { id: "page", label: "Pages" },
  { id: "action", label: "Actions" },
];
const HEADINGS: Record<Kind, string> = { host: "Hosts", container: "Containers", page: "Pages", action: "Actions" };
/** The groups in the order they show: a host's name counts more than a container that merely runs on it. */
const ORDER: Kind[] = ["host", "container", "page", "action"];

/** How well an entry fits: its whole name, the start of it, a part of it, or only its small line. 0 = not at all. */
export function fit(e: { label: string; detail: string }, needle: string): number {
  if (!needle) return 1;
  const name = e.label.toLowerCase();
  if (name === needle) return 4;
  if (name.startsWith(needle)) return 3;
  if (name.includes(needle)) return 2;
  return e.detail.toLowerCase().includes(needle) ? 1 : 0;
}

const MAX_RESULTS = 14;
/** While nothing is typed or a name is common, one kind must not push the others out. */
const MAX_PER_KIND = 8;
/** Hosts whose containers one search loads at most. */
const MAX_HOSTS = 24;

/**
 * The search in the top bar (also Ctrl+K / ⌘K): jump to a container on any
 * online host by name, image or stack, to a host, to one of the current
 * host's pages, or do one of a few things. A name that fits counts more than
 * a small line that does; the current host's containers come first.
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
        title="Search"
        onClick={() => setOpen(true)}
className="inline-flex size-10 shrink-0 cursor-pointer items-center justify-center gap-2 rounded-full text-left text-sm text-muted hover:bg-surface-2 hover:text-fg md:h-8 md:w-60 md:min-w-0 md:shrink md:justify-start md:border md:border-control md:bg-surface md:px-3 md:hover:border-muted md:hover:bg-solid xl:w-80"
      >
        <Search aria-hidden="true" className="size-[18px] shrink-0 md:size-4" />
        <span className="min-w-0 flex-1 truncate max-md:sr-only">Search containers and pages</span>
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
  const [kind, setKind] = useState<Kind | "all">("all");
  const [theme, toggleTheme] = useTheme();
  const updates = useUpdatesSummary().data;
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
    const admin = { label: adminGroup.label, items: [hostsSection, ...adminGroup.items] };
    const menus = hostId ? [{ label: "Host", items: [...hostSections, hostSettingsSection] }, admin] : [admin];
    const pages: Entry[] = menus.flatMap((g) =>
      g.items
        .filter((i) => isAdmin || !i.adminOnly)
        .map((i) => ({
          key: `p:${i.to}`,
          kind: "page" as const,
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
          kind: "container" as const,
          label: c.name,
          detail: h.id === hostId ? what : `${what}, on ${h.name}`,
          // Over the list of its host: the sheet has the same, and the way to the whole page.
          to: `/hosts/${encodeURIComponent(h.id)}/containers?inspect=${encodeURIComponent(c.name)}`,
          icon: Box,
        };
      }),
    );
    const places: Entry[] = (Array.isArray(hosts) ? hosts : []).map((h) => ({
      key: `h:${h.id}`,
      kind: "host",
      label: h.name,
      detail: h.status === "online" && h.engine ? `Docker ${h.engine.version}, ${h.engine.os}/${h.engine.arch}` : hostStatusLabel(h.status),
      to: `/hosts/${encodeURIComponent(h.id)}`,
      icon: Server,
      updates: updates?.hosts?.find((u) => u.hostId === h.id)?.available,
    }));
    const actions: Entry[] = [
      { key: "a:theme", kind: "action", label: theme === "dark" ? "Use the light theme" : "Use the dark theme", detail: "Appearance, theme", icon: theme === "dark" ? Sun : Moon, run: toggleTheme },
      ...(hostId
        ? [
            { key: "a:container", kind: "action" as const, label: "Create a container", detail: "On this host", icon: Plus, to: `${base}/containers/new` },
            { key: "a:stack", kind: "action" as const, label: "Create a stack", detail: "On this host", icon: Plus, to: `${base}/stacks/_new` },
          ]
        : []),
    ];
    const needle = text.trim().toLowerCase();
    const scored = [...places, ...boxes, ...pages, ...actions]
      .map((e) => ({ e, score: fit(e, needle) }))
      .filter((x) => x.score > 0 && (kind === "all" || x.e.kind === kind));
    const most = kind === "all" ? MAX_PER_KIND : MAX_RESULTS;
    // Best first within a kind (the current host's containers before others); the kinds by their best entry.
    const groups = ORDER.map((k) => scored.filter((x) => x.e.kind === k).sort((a, b) => b.score - a.score).slice(0, most)).filter((g) => g.length > 0);
    if (needle) groups.sort((a, b) => b[0].score - a[0].score);
    return groups.flat().map((x) => x.e).slice(0, MAX_RESULTS);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- lists is covered by loaded
  }, [hostId, isAdmin, hosts, searched, loaded, text, kind, theme, updates]);

  const go = (e: Entry | undefined) => {
    if (!e) return;
    onClose();
    if (e.run) e.run();
    else if (e.to) void navigate(e.to);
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
    list.current?.querySelectorAll('[role="option"]')[i]?.scrollIntoView?.({ block: "nearest" });
  }

  return (
    <div ref={ref} tabIndex={-1} onKeyDown={onKeyDown} className="fixed inset-0 z-50 outline-none" role="dialog" aria-modal="true" aria-label="Search">
      <div className="absolute inset-0 bg-backdrop backdrop-blur-md" onClick={() => onClose()} />
      <div className="animate-pop relative mx-auto mt-4 w-[min(42rem,calc(100vw-1.5rem))] overflow-hidden rounded-xl float text-fg sm:mt-[11vh]">
        <div className="flex items-center gap-3 border-b border-line px-4">
          <Search aria-hidden="true" className="size-5 shrink-0 text-accent" />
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
        <div role="group" aria-label="Show" className="flex gap-1 overflow-x-auto border-b border-line px-3 py-2">
          {KINDS.map((k) => (
            <button
              key={k.id}
              type="button"
              aria-pressed={kind === k.id}
              onClick={() => {
                setKind(k.id);
                setPicked(null);
              }}
              className={`h-9 shrink-0 cursor-pointer rounded-full px-3.5 text-xs font-semibold transition-colors lg:h-7 ${kind === k.id ? "bg-primary text-primary-fg" : "text-muted hover:bg-surface-2 hover:text-fg"}`}
            >
              {k.label}
            </button>
          ))}
        </div>
        <ul ref={list} id={listId} role="listbox" aria-label="Results" className="max-h-[50vh] overflow-y-auto overscroll-contain p-1.5">
          {results.map((r, i) => (
            <Fragment key={r.key}>
              {(i === 0 || results[i - 1].kind !== r.kind) && (
                <li role="presentation" className="px-3 pt-2 pb-1 text-xs font-medium text-muted">
                  {HEADINGS[r.kind]}
                </li>
              )}
              <li
                id={optionId(i)}
                role="option"
                aria-selected={i === at}
                onMouseMove={() => i !== at && setPicked(r.key)}
                onClick={() => go(r)}
                className={`flex w-full cursor-pointer items-center gap-3 rounded-md px-3 py-1.5 text-left ${i === at ? "bg-accent-soft" : ""}`}
              >
                <Squircle icon={r.icon} size="sm" />
                <span className="min-w-0 flex-1">
                  <span className="flex min-w-0 items-center gap-2">
                    <span className="truncate text-sm font-semibold">{r.label}</span>
                    {!!r.updates && <AccentPill>{r.updates === 1 ? "1 update" : `${r.updates} updates`}</AccentPill>}
                  </span>
                  <span className="block truncate text-xs text-muted">{r.detail}</span>
                </span>
                {i === at && <CornerDownLeft aria-hidden="true" className="size-4 shrink-0 text-accent" />}
              </li>
            </Fragment>
          ))}
        </ul>
        {results.length === 0 && (
          <p role="status" className="px-4 pt-4 pb-6 text-center text-sm text-muted">
            {loading ? "Loading…" : "Nothing matches."}
          </p>
        )}
        <div aria-hidden="true" className="flex items-center gap-4 border-t border-line px-4 py-2 text-xs text-muted max-sm:hidden">
          {[
            ["↑↓", "Move"],
            ["↵", "Open"],
            ["Esc", "Close"],
          ].map(([key, what]) => (
            <span key={key} className="flex items-center gap-1.5">
              <kbd className="rounded-md border border-line-strong bg-solid px-1.5 font-sans leading-5 text-fg">{key}</kbd>
              {what}
            </span>
          ))}
          <span className="figures ml-auto">{results.length === 1 ? "1 result" : `${results.length} results`}</span>
        </div>
      </div>
    </div>
  );
}
