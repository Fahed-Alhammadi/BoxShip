import { useContext, useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { matchesTemplate, refreshTemplates, templateCategories, templatesKey, useTemplates } from "../../api/templates";
import { AuthContext } from "../../auth/context";
import { RefreshCw } from "lucide-react";
import { Badge, Button, ErrorBanner, PageHeader, SearchField, Segmented } from "../../components/ui";
import { TemplateIconTile, TypeBadge } from "./TemplateTile";

type TypeFilter = "all" | "container" | "stack";

const TYPE_OPTIONS = [
  { id: "all", label: "All" },
  { id: "container", label: "Containers" },
  { id: "stack", label: "Stacks" },
] as const satisfies readonly { id: TypeFilter; label: string }[];

/** The app-template catalogue for a host: search, category and type filters, cards. */
export function TemplatesPage() {
  const { hostId = "" } = useParams();
  const auth = useContext(AuthContext);
  const isAdmin = auth?.state.status === "authenticated" && auth.state.user.isAdmin;
  const qc = useQueryClient();
  const list = useTemplates();
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState<string | null>(null);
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
      (!category || (t.categories ?? []).some((c) => c.toLowerCase() === category.toLowerCase())),
  );
  const base = `/hosts/${encodeURIComponent(hostId)}/templates`;
  const source = list.data?.source;

  const chip = (label: string, active: boolean, onClick: () => void) => (
    <button
      key={label}
      type="button"
      aria-pressed={active}
      onClick={onClick}
      className={`h-7 cursor-pointer rounded-md border px-2.5 text-xs font-medium transition-colors ${
        active ? "border-accent/40 bg-accent/10 text-accent" : "border-line bg-surface text-muted hover:border-line-strong hover:text-fg"
      }`}
    >
      {label}
    </button>
  );

  return (
    <section className="space-y-4">
      <PageHeader
        title="App templates"
        description="Start an app from a ready-made setup. Containers open the create form to review; stacks are saved for you to review before deploying."
        actions={
          isAdmin &&
          source?.url && (
            <Button onClick={() => refresh.mutate()} disabled={refresh.isPending}>
              <RefreshCw aria-hidden="true" />
              {refresh.isPending ? "Refreshing…" : "Refresh list"}
            </Button>
          )
        }
      />

      <div className="flex flex-wrap items-center gap-3">
        <SearchField label="Search templates" placeholder="Search apps…" value={search} onChange={setSearch} />
        <Segmented
          label="Filter by type"
          options={TYPE_OPTIONS}
          value={type}
          onChange={setType}
        />
      </div>
      {categories.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Filter by category">
          {categories.map((c) =>
            chip(c, category?.toLowerCase() === c.toLowerCase(), () => setCategory(category === c ? null : c)),
          )}
        </div>
      )}

      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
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

      {list.isPending && <p className="text-sm text-muted">Loading…</p>}
      <ul className="grid auto-rows-fr gap-3 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
        {shown.map((t) => (
          <li key={t.id} className="min-w-0">
            <Link
              to={`${base}/${encodeURIComponent(t.id)}`}
              className="flex h-full flex-col gap-3 rounded-lg border border-line bg-surface p-4 shadow-xs transition-colors hover:border-accent/50 hover:bg-surface-2"
            >
              <span className="flex min-w-0 items-start gap-3">
                <TemplateIconTile template={t} />
                <span className="min-w-0 flex-1 space-y-1">
                  <span className="block truncate font-medium text-fg">{t.title}</span>
                  <span className="flex flex-wrap items-center gap-1.5">
                    <TypeBadge template={t} />
                    {t.administratorOnly && <Badge tone="idle">Admins only</Badge>}
                  </span>
                </span>
              </span>
              <span className="line-clamp-2 min-h-10 text-sm text-muted">{t.description}</span>
            </Link>
          </li>
        ))}
      </ul>
      {list.isSuccess && shown.length === 0 && (
        <p className="rounded-lg border border-dashed border-line-strong py-10 text-center text-sm text-muted">No templates match.</p>
      )}
      {list.data && (
        <p className="text-xs text-muted">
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
