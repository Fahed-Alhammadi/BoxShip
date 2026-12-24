import { useContext, useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { matchesTemplate, refreshTemplates, templateCategories, templatesKey, useTemplates } from "../../api/templates";
import { AuthContext } from "../../auth/context";
import { LayoutTemplate, RefreshCw } from "lucide-react";
import { useLive } from "../../api/live";
import { HostAwayContext } from "../../components/hostAway";
import { LoadFailed } from "../../components/LoadFailed";
import {
  Button,
  EmptyState,
  ErrorBanner,
  FilterSelect,
  NotRefreshed,
  PageHeader,
  panelClass,
  Pill,
  SearchField,
  Segmented,
  Skeleton,
} from "../../components/ui";
import { TemplateIconTile, TypeBadge } from "./TemplateTile";

type TypeFilter = "all" | "container" | "stack";

const TYPE_OPTIONS = [
  { id: "all", label: "All" },
  { id: "container", label: "Containers" },
  { id: "stack", label: "Stacks" },
] as const satisfies readonly { id: TypeFilter; label: string }[];

const grid = "grid auto-rows-fr gap-4 sm:grid-cols-2 xl:grid-cols-3 3xl:grid-cols-4";

/** The app-template catalogue for a host: search, category and type filters, cards. */
export function TemplatesPage() {
  const { hostId = "" } = useParams();
  const auth = useContext(AuthContext);
  const isAdmin = auth?.state.status === "authenticated" && auth.state.user.isAdmin;
  const qc = useQueryClient();
  const list = useTemplates();
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState("all");
  const [type, setType] = useState<TypeFilter>("all");
  const refresh = useMutation({
    mutationFn: refreshTemplates,
    onSuccess: (data) => qc.setQueryData(templatesKey, data),
  });

  const all = useMemo(() => list.data?.templates ?? [], [list.data]);
  const categories = useMemo(() => templateCategories(all), [all]);
  const needle = search.trim().toLowerCase();
  const shown = all.filter(
    (t) =>
      matchesTemplate(t, needle) &&
      (type === "all" || t.type === type) &&
      (category === "all" || (t.categories ?? []).some((c) => c.toLowerCase() === category)),
  );
  const base = `/hosts/${encodeURIComponent(hostId)}/templates`;
  const source = list.data?.source;

  const { state } = useLive();
  const none = list.isSuccess && shown.length === 0;

  return (
    <section className="space-y-4">
      <PageHeader
        title="Templates"
        description="Ready-made setups. You review each one before anything runs."
        actions={
          isAdmin &&
          source?.url && (
            <Button onClick={() => refresh.mutate()} disabled={refresh.isPending || state === "offline"}>
              <RefreshCw aria-hidden="true" className={refresh.isPending ? "animate-spin motion-reduce:animate-none" : undefined} />
              {refresh.isPending ? "Refreshing…" : "Refresh list"}
            </Button>
          )
        }
      />

      {list.data ? (
        <NotRefreshed error={list.error} at={list.dataUpdatedAt} />
      ) : (
        list.error && (
          <HostAwayContext value="">
            <div className={panelClass}>
              <LoadFailed q={list} what="templates" />
            </div>
          </HostAwayContext>
        )
      )}
      {refresh.error && <ErrorBanner onDismiss={() => refresh.reset()}>{refresh.error.message}</ErrorBanner>}
      {isAdmin && source?.url.includes("?") && (
        <div role="note" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
          The template list address has a query string. If it carries a token, it is stored in plain text in the server
          settings and every administrator can see it: give the token read access to the list only, or use a list that
          needs no secret. Users see only the host.
        </div>
      )}
      {source?.error && (
        <div role="note" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
          {source.error}
          {isAdmin ? " Check the address in Settings → Server." : " Showing the templates that could be loaded."}
        </div>
      )}

      {!(list.error && !list.data) && (
        <div className="flex flex-wrap items-center gap-2">
          <SearchField label="Search templates" placeholder="Search apps…" value={search} onChange={setSearch} />
          <Segmented label="Filter by type" options={TYPE_OPTIONS} value={type} onChange={setType} />
          {categories.length > 0 && (
            <FilterSelect
              label="Filter by category"
              options={[{ id: "all", label: "All categories" }, ...categories.map((c) => ({ id: c.toLowerCase(), label: c }))]}
              value={category}
              onChange={setCategory}
            />
          )}
        </div>
      )}

      {list.isPending && (
        <div role="status" className={grid}>
          <span className="sr-only">Loading…</span>
          {Array.from({ length: 12 }, (_, i) => (
            <div key={i} className={`${panelClass} h-[7.25rem] space-y-4 p-4`}>
              <Skeleton className="h-4 w-1/2" />
              <Skeleton className="h-3 w-full" />
              <Skeleton className="h-3 w-3/4" />
            </div>
          ))}
        </div>
      )}
      {shown.length > 0 && (
        <ul className={grid}>
          {shown.map((t) => (
            <li key={t.id} className="min-w-0">
              <Link
                to={`${base}/${encodeURIComponent(t.id)}`}
                className={`flex h-full flex-col gap-2.5 p-4 transition-colors hover:border-accent/60 hover:bg-surface-2/60 ${panelClass}`}
              >
                <span className="flex min-w-0 items-center gap-3">
                  <TemplateIconTile template={t} />
                  <span className="min-w-0 flex-1 truncate font-medium text-fg" title={t.title}>
                    {t.title}
                  </span>
                  <span className="flex shrink-0 flex-wrap justify-end gap-1">
                    {t.administratorOnly && <Pill>Admins only</Pill>}
                    <TypeBadge template={t} />
                  </span>
                </span>
                <span className="line-clamp-2 min-h-10 text-sm text-muted" title={t.description}>
                  {t.description}
                </span>
              </Link>
            </li>
          ))}
        </ul>
      )}
      {none && (
        <section className={panelClass}>
          <EmptyState icon={<LayoutTemplate />}>No templates match.</EmptyState>
        </section>
      )}
      {list.data && (
        <p className="px-1 text-xs text-muted">
          {list.data.source.url
            ? `Built-in templates and the list at ${list.data.source.url}.`
            : "Built-in templates."}
          {list.data.skipped > 0 &&
            ` ${list.data.skipped} template${list.data.skipped === 1 ? " was" : "s were"} skipped (invalid or Swarm only).`}
        </p>
      )}
    </section>
  );
}
