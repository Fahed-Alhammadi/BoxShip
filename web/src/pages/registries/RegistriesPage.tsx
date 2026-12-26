import { useState } from "react";
import { Link } from "react-router";
import { ChevronRight, KeyRound, Library, Plus } from "lucide-react";
import { kindLabel, useRegistries } from "../../api/registries";
import type { Registry } from "../../api/types";
import { ListHead } from "../../components/ListHead";
import { SettingsHeader, settingsPage } from "../../components/SettingsList";
import { LoadFailed, useLoadFailed } from "../../components/LoadFailed";
import { TableFrame } from "../../components/TableFrame";
import { Toolbar } from "../../components/Toolbar";
import { Badge, ButtonLink, IconLink, NotRefreshed, panelClass, SearchField, SortTh, sortRows, table, TableMessage, useSort } from "../../components/ui";
import { useAdminId } from "../users/shared";

function RegistryRow({ r, isAdmin }: { r: Registry; isAdmin: boolean }) {
  const to = `/settings/registries/${r.id}`;
  return (
    <tr className={table.row}>
      <td className={table.td} data-line="1" data-grow="">
        {isAdmin ? (
          <Link to={to} className={`${table.name} [overflow-wrap:anywhere]`}>
            {r.name}
          </Link>
        ) : (
          <span className="font-medium [overflow-wrap:anywhere]">{r.name}</span>
        )}
      </td>
      <td className={`${table.td} text-muted`}>{kindLabel(r.kind)}</td>
      <td className={`${table.td} font-mono text-code [overflow-wrap:anywhere] in-data-stacked:text-xs`} data-line="2">
        {r.address}
      </td>
      <td className={`${table.td} [overflow-wrap:anywhere] text-muted`} data-line="2" data-grow="">
        {r.username}
      </td>
      <td className={`${table.td} whitespace-nowrap in-data-stacked:mr-3`} data-line="2">
        {r.shared ? <Badge tone="ok">Shared</Badge> : <span className="text-xs text-muted">Not shared</span>}
      </td>
      {isAdmin && (
        <td className="h-10 w-12 py-1 pr-2 pl-1 text-right" data-line="1">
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
  const [sort, onSort] = useSort<"name" | "kind" | "address" | "user">();
  const needle = search.trim().toLowerCase();
  const list = sortRows(
    all.filter((r) => !needle || [r.name, r.address, r.username, kindLabel(r.kind)].some((f) => f.toLowerCase().includes(needle))),
    sort,
    { name: (r) => r.name, kind: (r) => kindLabel(r.kind), address: (r) => r.address, user: (r) => r.username },
  );
  const cols = isAdmin ? 6 : 5;
  const failed = useLoadFailed(registries);

  return (
    <section className={settingsPage.wide}>
      <SettingsHeader
        title="Registries"
        description={
          isAdmin
            ? "Saved logins for pulls, builds and stack deploys. Each is sent only to the host doing that operation."
            : "Logins an administrator shared with all users. Pulls, builds and stack deploys from these registries use them."
        }
      />
      {registries.data !== undefined && <NotRefreshed error={registries.error} at={registries.dataUpdatedAt} />}
      <section className={panelClass} aria-label="Saved logins">
        <ListHead
          as="h2"
          icon={Library}
          title="Saved logins"
          actions={
            isAdmin && (
              <ButtonLink to="/settings/registries/new" variant="primary">
                <Plus aria-hidden="true" />
                Add registry
              </ButtonLink>
            )
          }
        />
        {failed ? (
          <LoadFailed q={registries} what="registries" />
        ) : (
          <>
            {all.length > 0 && (
              <Toolbar end={list.length < all.length && <span className="figures text-xs text-muted">{`${list.length} of ${all.length} shown`}</span>}>
                <SearchField label="Search registries" placeholder="Search name, address, user…" value={search} onChange={setSearch} />
              </Toolbar>
            )}
            <TableFrame stackBelow={740}>
              <table aria-label="Registries" className={table.table}>
                <thead className={table.head}>
                  <tr>
                    <SortTh label="Name" k="name" sort={sort} onSort={onSort} />
                    <SortTh label="Kind" k="kind" sort={sort} onSort={onSort} />
                    <SortTh label="Address" k="address" sort={sort} onSort={onSort} />
                    <SortTh label="User" k="user" sort={sort} onSort={onSort} />
                    <th className={table.th}>Sharing</th>
                    {isAdmin && (
                      <th className={table.th}>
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
            </TableFrame>
          </>
        )}
      </section>
      {!isAdmin && <p className="text-sm text-muted">Need another registry? Ask an administrator to add it.</p>}
    </section>
  );
}
