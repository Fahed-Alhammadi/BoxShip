import { Link } from "react-router";
import { kindLabel, useRegistries } from "../../api/registries";
import type { Registry, RegistryKind } from "../../api/types";
import { Badge, ErrorBanner } from "../../components/ui";
import { PageHeader, useAdminId } from "../users/shared";

const KIND_TILE: Record<RegistryKind, { text: string; className: string }> = {
  dockerhub: { text: "Hub", className: "bg-[#015ad0] text-white" },
  ghcr: { text: "GH", className: "bg-[#09224a] text-white" },
  v2: { text: "v2", className: "bg-idle-bg text-fg" },
};

/** The kind's tile (text only: no logos are loaded from third parties). */
export function KindTile({ kind }: { kind: RegistryKind | string }) {
  const tile = KIND_TILE[kind as RegistryKind] ?? KIND_TILE.v2;
  return (
    <span
      aria-hidden="true"
      className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-md text-xs font-semibold ${tile.className}`}
    >
      {tile.text}
    </span>
  );
}

function RegistryRowContent({ r }: { r: Registry }) {
  return (
    <>
      <KindTile kind={r.kind} />
      <span className="flex min-w-0 flex-1 flex-col gap-1">
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-medium break-all">{r.name}</span>
          {r.shared && <Badge tone="ok">Shared</Badge>}
        </span>
        <span className="text-xs break-all text-muted">
          {kindLabel(r.kind)} · {r.address} · {r.username}
        </span>
      </span>
    </>
  );
}

/**
 * Settings → Registries. Admins see every saved login and manage them;
 * users see the shared ones, read-only.
 */
export function RegistriesPage() {
  const adminId = useAdminId();
  const isAdmin = adminId !== null;
  const registries = useRegistries();
  const list = Array.isArray(registries.data) ? registries.data : [];

  return (
    <section className="mx-auto max-w-2xl space-y-4">
      <PageHeader title="Registries" />
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm text-muted">
          {isAdmin
            ? "Saved logins for pulls, builds and stack deploys. Each is sent only to the host doing that operation."
            : "Logins an administrator shared with all users. Pulls, builds and stack deploys from these registries use them."}
        </p>
        {isAdmin && (
          <Link
            to="/settings/registries/new"
            className="inline-flex items-center rounded-md border border-transparent bg-accent px-2.5 py-1 text-xs font-medium text-accent-fg hover:opacity-90"
          >
            Add registry
          </Link>
        )}
      </div>
      {registries.error && (
        <ErrorBanner>{registries.error.message}</ErrorBanner>
      )}
      {registries.isPending && !registries.error && (
        <p className="text-muted">Loading…</p>
      )}
      {registries.isSuccess && list.length === 0 && (
        <p className="text-sm text-muted">
          {isAdmin
            ? "No registries yet. Pulls are anonymous until you add one."
            : "No shared registries."}
        </p>
      )}
      {list.length > 0 && (
        <ul
          aria-label="Registries"
          className="divide-y divide-line overflow-hidden rounded-xl border border-line bg-surface"
        >
          {list.map((r) => (
            <li key={r.id}>
              {isAdmin ? (
                <Link
                  to={`/settings/registries/${r.id}`}
                  className="flex items-center gap-3 px-4 py-3 hover:bg-idle-bg"
                >
                  <RegistryRowContent r={r} />
                  <span aria-hidden="true" className="text-muted">
                    ›
                  </span>
                </Link>
              ) : (
                <div className="flex items-center gap-3 px-4 py-3">
                  <RegistryRowContent r={r} />
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {!isAdmin && (
        <p className="text-sm text-muted">
          Need another registry? Ask an administrator to add it.
        </p>
      )}
    </section>
  );
}
