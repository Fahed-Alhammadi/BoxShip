import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router";
import { ChevronRight, Plus, Users, UsersRound } from "lucide-react";
import { useHosts } from "../../api/hosts";
import { teamsKey, useTeams, type Team } from "../../api/teams";
import { displayName, type Host } from "../../api/types";
import { usersKey, useUsers, type AdminUser } from "../../api/users";
import { Avatar } from "../../components/Avatar";
import { SettingsHeader, settingsPage } from "../../components/SettingsList";
import { LoadFailed } from "../../components/LoadFailed";
import { TableFrame } from "../../components/TableFrame";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Toolbar } from "../../components/Toolbar";
import { Badge, Button, FilterSelect, IconLink, NotRefreshed, panelClass, SearchField, table, TableMessage } from "../../components/ui";
import { CreateTeamDialog } from "./CreateTeamDialog";
import { CreateUserDialog } from "./CreateUserDialog";
import { AdminOnlyNote, useAdminId } from "./shared";

const TAB_IDS = ["users", "teams"] as const;
type TabId = (typeof TAB_IDS)[number];
type Role = "all" | "admins" | "users" | "no2fa";

/** Two lines per row below this width of the panel. */
const STACK_BELOW = 760;

function plural(n: number, one: string, many = one + "s"): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** Where a user's hosts come from: "Every host", "1 host directly · Family", "Through Family", "No host". */
function accessText(user: AdminUser, teamNames: string[]): string {
  if (user.isAdmin) return "Every host";
  const direct = user.hostIds.length;
  if (direct === 0) return teamNames.length > 0 ? `Through ${teamNames.join(", ")}` : "No host";
  return [plural(direct, "host") + " directly", teamNames.join(", ")].filter(Boolean).join(" · ");
}

/** How the user signs in: the second step or a passkey, or that there is only the password. */
function SignIn({ user }: { user: AdminUser }) {
  const passkey = (user.passkeys ?? 0) > 0;
  return (
    <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
      {user.mustChangePassword && <Badge tone="warn">Password change pending</Badge>}
      {user.twoFactorEnabled && <Badge tone="ok">2FA</Badge>}
      {passkey && <Badge tone="ok">Passkey</Badge>}
      {!user.mustChangePassword && !user.twoFactorEnabled && !passkey && <span className="text-xs text-muted">Password only</span>}
    </span>
  );
}

function UserRow({ user, teams, self }: { user: AdminUser; teams: Map<number, string>; self: boolean }) {
  const teamNames = user.teamIds.map((id) => teams.get(id)).filter((n) => n !== undefined);
  const access = accessText(user, teamNames);
  const to = `/settings/users/${user.id}`;
  const name = displayName(user);
  // Under the name: the username (when a full name is shown above it) and the email address.
  const details = [name !== user.username ? user.username : "", user.email].filter(Boolean);
  return (
    <tr className={table.row}>
      <td className={table.td} data-line="1" data-grow="">
        <div className="flex min-w-0 items-center gap-3">
          <Avatar name={name} size={28} quiet />
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-x-2">
              <Link to={to} className={`${table.name} [overflow-wrap:anywhere]`}>
                {name}
              </Link>
              {self && <span className="text-xs text-muted">(you)</span>}
            </div>
            {details.length > 0 && <div className="text-xs [overflow-wrap:anywhere] text-muted">{details.join(" · ")}</div>}
          </div>
        </div>
      </td>
      <td className={`${table.td} whitespace-nowrap in-data-stacked:ml-10`} data-line="2">
        {user.isAdmin ? <span className="font-medium">Administrator</span> : <span className="text-muted">User</span>}
      </td>
      <td className={table.td} data-line="2">
        <SignIn user={user} />
      </td>
      <td className={`${table.td} text-muted`} data-line="2" data-grow="">
        <div className="in-data-stacked:truncate" title={access}>
          {access}
        </div>
      </td>
      <td className="h-10 py-1 pr-2 pl-1 text-right" data-line="1">
        <IconLink to={to} label={`Open ${user.username}`}>
          <ChevronRight aria-hidden="true" />
        </IconLink>
      </td>
    </tr>
  );
}

function UsersTab({ selfId, users, teams }: { selfId: number; users: ReturnType<typeof useUsers>; teams: ReturnType<typeof useTeams> }) {
  const [query, setQuery] = useState("");
  const [role, setRole] = useState<Role>("all");
  const teamNames = new Map((teams.data ?? []).map((t) => [t.id, t.name]));
  const q = query.trim().toLowerCase();
  const all = users.data ?? [];
  const list = all.filter(
    (u) =>
      (role === "all" || (role === "admins" ? u.isAdmin : role === "users" ? !u.isAdmin : !u.twoFactorEnabled)) &&
      (!q ||
        [u.username, displayName(u), u.email].some((s) => s.toLowerCase().includes(q)) ||
        u.teamIds.some((id) => teamNames.get(id)?.toLowerCase().includes(q))),
  );

  return (
    <div className="space-y-4">
      {users.data && <NotRefreshed error={users.error} at={users.dataUpdatedAt} />}
      <section className={panelClass} aria-label="Users">
        {!users.data && users.error ? (
          <LoadFailed q={users} what="users" />
        ) : (
          <>
            <Toolbar
              end={list.length < all.length && <span className="figures text-xs text-muted">{`${list.length} of ${all.length} shown`}</span>}
            >
              <SearchField label="Search users" placeholder="Search names, emails or teams" value={query} onChange={setQuery} />
              <FilterSelect
                label="Show"
                value={role}
                onChange={setRole}
                options={[
                  { id: "all", label: "All users", count: all.length },
                  { id: "admins", label: "Administrators", count: all.filter((u) => u.isAdmin).length },
                  { id: "users", label: "Users", count: all.filter((u) => !u.isAdmin).length },
                  { id: "no2fa", label: "Without two-factor", count: all.filter((u) => !u.twoFactorEnabled).length },
                ]}
              />
            </Toolbar>
            <TableFrame stackBelow={STACK_BELOW}>
              <table className={table.table}>
                <thead className={table.head}>
                  <tr>
                    <th className={table.th}>User</th>
                    <th className={table.th}>Role</th>
                    <th className={table.th}>Sign-in</th>
                    <th className={table.th}>Host access</th>
                    <th className={table.th}>
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {list.map((u) => (
                    <UserRow key={u.id} user={u} teams={teamNames} self={u.id === selfId} />
                  ))}
                  {users.isPending && !users.error && <TableMessage cols={5} loading />}
                  {users.data && list.length === 0 && (
                    <TableMessage cols={5} icon={<Users />}>
                      {q ? `No users match "${query}".` : "No users here."}
                    </TableMessage>
                  )}
                </tbody>
              </table>
            </TableFrame>
          </>
        )}
      </section>
    </div>
  );
}

/** How many, then who, in one line that gives way: "3 guest, lina, omar". Only the number while the names are on their way. */
function Names({ count, names }: { count: number; names: string[] }) {
  if (count === 0) return <span className="text-muted">None</span>;
  const text = names.join(", ");
  return (
    <span className="flex min-w-0 gap-2" title={text}>
      <span className="figures shrink-0">{count}</span>
      <span className="truncate text-muted">{text}</span>
    </span>
  );
}

function TeamRow({ team, users, hosts }: { team: Team; users?: AdminUser[]; hosts?: Host[] }) {
  const to = `/settings/teams/${team.id}`;
  const members = (users ?? []).filter((u) => team.memberIds.includes(u.id)).map(displayName);
  const granted = (hosts ?? []).filter((h) => team.hostIds.includes(h.id)).map((h) => h.name);
  return (
    <tr className={table.row}>
      <td className={table.td} data-line="1" data-grow="">
        <Link to={to} className={`${table.name} [overflow-wrap:anywhere]`}>
          {team.name}
        </Link>
      </td>
      <td className={`${table.td} w-1/2 max-w-0 in-data-stacked:w-auto in-data-stacked:max-w-[60%]`} data-line="2">
        <span className="sr-only">Members: </span>
        <Names count={team.memberIds.length} names={members} />
      </td>
      <td className={`${table.td} w-1/4 max-w-0 in-data-stacked:max-w-none`} data-line="2" data-grow="">
        <span className="sr-only">Hosts: </span>
        <Names count={team.hostIds.length} names={granted} />
      </td>
      <td className="h-10 w-12 py-1 pr-2 pl-1 text-right" data-line="1">
        <IconLink to={to} label={`Open ${team.name}`}>
          <ChevronRight aria-hidden="true" />
        </IconLink>
      </td>
    </tr>
  );
}

function TeamsTab({ teams, users }: { teams: ReturnType<typeof useTeams>; users?: AdminUser[] }) {
  const hosts = useHosts();
  return (
    <div className="space-y-4">
      <p className="text-sm text-muted">Members of a team may use the hosts granted to the team.</p>
      {teams.data && <NotRefreshed error={teams.error} at={teams.dataUpdatedAt} />}
      <section className={panelClass} aria-label="Teams">
        {!teams.data && teams.error ? (
          <LoadFailed q={teams} what="teams" />
        ) : (
          <TableFrame stackBelow={520}>
            <table className={table.table}>
              <thead className={table.head}>
                <tr>
                  <th className={table.th}>Team</th>
                  <th className={table.th}>Members</th>
                  <th className={table.th}>Hosts</th>
                  <th className={table.th}>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {teams.data?.map((t) => (
                  <TeamRow key={t.id} team={t} users={users} hosts={hosts.data} />
                ))}
                {teams.isPending && !teams.error && <TableMessage cols={4} loading />}
                {teams.data?.length === 0 && (
                  <TableMessage cols={4} icon={<UsersRound />}>
                    No teams yet.
                  </TableMessage>
                )}
              </tbody>
            </table>
          </TableFrame>
        )}
      </section>
    </div>
  );
}

function UsersAndTeams({ selfId }: { selfId: number }) {
  const [tab, setTab] = useTabParam<TabId>(TAB_IDS);
  const users = useUsers();
  const teams = useTeams();
  const [adding, setAdding] = useState<TabId | null>(null);
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  return (
    <>
      <SettingsHeader
        title="Users & teams"
        description="Accounts, roles and host access"
        actions={
          <Button variant="primary" onClick={() => setAdding(tab)}>
            <Plus aria-hidden="true" />
            {tab === "users" ? "Add user" : "Add team"}
          </Button>
        }
      />
      <div>
        <Tabs
          tabs={[
            { id: "users", label: "Users", count: users.data?.length },
            { id: "teams", label: "Teams", count: teams.data?.length },
          ]}
          active={tab}
          onChange={setTab}
          label="Users & teams"
          idPrefix="users"
        />
        <TabPanel active={tab} idPrefix="users">
          {tab === "users" ? <UsersTab selfId={selfId} users={users} teams={teams} /> : <TeamsTab teams={teams} users={users.data} />}
        </TabPanel>
      </div>
      {adding === "users" && (
        <CreateUserDialog
          onClose={() => setAdding(null)}
          onCreated={(u) => {
            void queryClient.invalidateQueries({ queryKey: usersKey });
            setAdding(null);
            void navigate(`/settings/users/${u.id}`);
          }}
        />
      )}
      {adding === "teams" && (
        <CreateTeamDialog
          onClose={() => setAdding(null)}
          onCreated={(t) => {
            void queryClient.invalidateQueries({ queryKey: teamsKey });
            setAdding(null);
            void navigate(`/settings/teams/${t.id}`);
          }}
        />
      )}
    </>
  );
}

/** Settings → Users & teams (admin): tabs Users · Teams. */
export function UsersPage() {
  const selfId = useAdminId();
  return (
    <section className={settingsPage.wide}>
      {selfId === null ? (
        <>
          <SettingsHeader title="Users & teams" description="Accounts, roles and host access" />
          <AdminOnlyNote />
        </>
      ) : (
        <UsersAndTeams selfId={selfId} />
      )}
    </section>
  );
}
