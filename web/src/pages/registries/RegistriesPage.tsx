import { useState } from "react";
import { Link } from "react-router";
import { ChevronRight, Plus, KeyRound } from "lucide-react";
import { kindLabel, useRegistries } from "../../api/registries";
import type { Registry, RegistryKind } from "../../api/types";
import { SettingsHeader, settingsPage } from "../../components/SettingsList";
import { Badge, ButtonLink, ErrorBanner, table, IconLink, SearchField, SortTh, sortRows, useSort, TableMessage } from "../../components/ui";
import { useAdminId } from "../users/shared";

const KIND_TILE: Record<RegistryKind, { text: string; className: string }> = {
  dockerhub: { text: "Hub", className: "bg-[#015ad0] text-white" },
  ghcr: { text: "GH", className: "bg-nav-bg text-white" },
  v2: { text: "v2", className: "bg-idle-bg text-fg" },
};

/** The kind's tile (text only: no logos are loaded from third parties). */
export function KindTile({ kind, size = "md" }: { kind: RegistryKind | string; size?: "sm" | "md" }) {
  const tile = KIND_TILE[kind as RegistryKind] ?? KIND_TILE.v2;
  const box = size === "sm" ? "size-7 text-[11px]" : "size-9 text-xs";
  return (
    <span
      aria-hidden="true"
      className={`flex shrink-0 items-center justify-center rounded-md font-semibold ${box} ${tile.className}`}
    >
      {tile.text}
    </span>
  );
}

function RegistryRow({ r, isAdmin }: { r: Registry; isAdmin: boolean }) {
  const to = `/settings/registries/${r.id}`;
  return (
    <tr className={table.row}>
      <td className={table.td}>
        <div className="flex items-center gap-3">
          <KindTile kind={r.kind} size="sm" />
          <span className="flex min-w-0 flex-col">
            {isAdmin ? (
              <Link to={to} className="font-medium break-all hover:text-accent hover:underline">
                {r.name}
              </Link>
            ) : (
              <span className="font-medium break-all">{r.name}</span>
            )}
            <span className="text-xs text-muted">{kindLabel(r.kind)}</span>
          </span>
        </div>
      </td>
      <td className={`${table.td} font-mono text-code break-all text-muted`}>
        {r.address} · {r.username}
      </td>
      <td className={table.td}>{r.shared ? <Badge tone="ok">Shared</Badge> : <span className="text-muted">—</span>}</td>
      {isAdmin && (
        <td className={`${table.td} text-right`}>
          <IconLink to={to} label={`Edit ${r.name}`}>
            <ChevronRight aria-hidden="true" />
          </IconLink>
        </td>
      )}
    </tr>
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
  const all = Array.isArray(registries.data) ? registries.data : [];
  const [search, setSearch] = useState("");
  const [sort, onSort] = useSort<"name" | "address">();
  const needle = search.trim().toLowerCase();
  const list = sortRows(
    all.filter((r) => !needle || [r.name, r.address, r.username, kindLabel(r.kind)].some((f) => f.toLowerCase().includes(needle))),
    sort,
    { name: (r) => r.name, address: (r) => r.address },
  );
  const cols = isAdmin ? 4 : 3;

  return (
    <section className={settingsPage.wide}>
      <SettingsHeader
        title="Registries"
        description={
          isAdmin
            ? "Saved logins for pulls, builds and stack deploys. Each is sent only to the host doing that operation."
            : "Logins an administrator shared with all users. Pulls, builds and stack deploys from these registries use them."
        }
        actions={
          isAdmin && (
            <ButtonLink to="/settings/registries/new" variant="primary">
              <Plus aria-hidden="true" />
              Add registry
            </ButtonLink>
          )
        }
      />
      {registries.error && <ErrorBanner>{registries.error.message}</ErrorBanner>}
      {all.length > 0 && (
        <SearchField label="Search registries" placeholder="Search name, address, user…" value={search} onChange={setSearch} />
      )}
      <div className={table.wrap}>
        <table aria-label="Registries" className={`${table.table} min-w-[36rem]`}>
          <thead className={table.head}>
            <tr>
              <SortTh label="Name" k="name" sort={sort} onSort={onSort} />
              <SortTh label="Address and user" k="address" sort={sort} onSort={onSort} />
              <th className={table.th}>Sharing</th>
              {isAdmin && (
                <th className={`${table.th} text-right`}>
                  <span className="sr-only">Actions</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody>
            {list.map((r) => (
              <RegistryRow key={r.id} r={r} isAdmin={isAdmin} />
            ))}
            {registries.isPending && !registries.error && (
              <TableMessage cols={cols} loading />
            )}
            {registries.isSuccess && all.length === 0 && (
              <TableMessage cols={cols} icon={<KeyRound />}>
                {isAdmin ? "No registries yet. Pulls are anonymous until you add one." : "No shared registries."}
              </TableMessage>
            )}
            {all.length > 0 && list.length === 0 && <TableMessage cols={cols}>No registry matches the search.</TableMessage>}
          </tbody>
        </table>
      </div>
      {!isAdmin && <p className="text-sm text-muted">Need another registry? Ask an administrator to add it.</p>}
    </section>
  );
}
