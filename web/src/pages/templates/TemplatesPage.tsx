import { useContext, useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { matchesTemplate, refreshTemplates, templateCategories, templatesKey, useTemplates } from "../../api/templates";
import { AuthContext } from "../../auth/context";
import { Badge, Button, ErrorBanner, inputClass } from "../../components/ui";
import { MonogramTile, TypeBadge } from "./TemplateTile";

type TypeFilter = "all" | "container" | "stack";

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
      className={`cursor-pointer rounded-full border px-2.5 py-0.5 text-xs font-medium ${
        active ? "border-transparent bg-accent text-accent-fg" : "border-line bg-surface text-fg hover:bg-idle-bg"
      }`}
    >
      {label}
    </button>
  );

  return (
    <section className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-base font-semibold">App templates</h2>
          {isAdmin && source?.url && (
            <Button onClick={() => refresh.mutate()} disabled={refresh.isPending}>
              {refresh.isPending ? "Refreshing…" : "Refresh list"}
            </Button>
          )}
        </div>
        <input
          type="search"
          aria-label="Search templates"
          placeholder="Search apps…"
          className={`${inputClass} w-64 max-w-full`}
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
      </div>

      <p className="text-sm text-muted">
        Start an app from a ready-made setup. Containers open the create form to review; stacks are saved for you to review
        before deploying.
      </p>

      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {refresh.error && <ErrorBanner onDismiss={() => refresh.reset()}>{refresh.error.message}</ErrorBanner>}
      {isAdmin && source?.url.includes("?") && (
        <div role="note" className="rounded-md border border-warn bg-warn-bg px-3 py-2 text-sm text-warn">
          The template list address has a query string. If it carries a token, it is stored in plain text in the server
          settings and every administrator can see it: give the token read access to the list only, or use a list that
          needs no secret. Users see only the host.
        </div>
      )}
      {source?.error && (
        <div role="note" className="rounded-md border border-warn bg-warn-bg px-3 py-2 text-sm text-warn">
          {source.error}
          {isAdmin ? " Check the address in Settings → Server." : " Showing the templates that could be loaded."}
        </div>
      )}

      <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Filter by type">
        {chip("All", type === "all", () => setType("all"))}
        {chip("Containers", type === "container", () => setType("container"))}
        {chip("Stacks", type === "stack", () => setType("stack"))}
      </div>
      {categories.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Filter by category">
          {categories.map((c) =>
            chip(c, category?.toLowerCase() === c.toLowerCase(), () => setCategory(category === c ? null : c)),
          )}
        </div>
      )}

      {list.isPending && <p className="text-sm text-muted">Loading…</p>}
      <ul className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
        {shown.map((t) => (
          <li key={t.id}>
            <Link
              to={`${base}/${encodeURIComponent(t.id)}`}
              className="flex h-full gap-3 rounded-lg border border-line bg-surface p-3 hover:border-accent"
            >
              <MonogramTile title={t.title} />
              <span className="min-w-0 flex-1 space-y-1">
                <span className="flex flex-wrap items-center gap-1.5">
                  <span className="font-medium text-fg">{t.title}</span>
                  <TypeBadge template={t} />
                  {t.administratorOnly && <Badge tone="idle">Admins only</Badge>}
                </span>
                <span className="line-clamp-2 block text-sm text-muted">{t.description}</span>
              </span>
            </Link>
          </li>
        ))}
      </ul>
      {list.isSuccess && shown.length === 0 && <p className="py-6 text-center text-sm text-muted">No templates match.</p>}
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
