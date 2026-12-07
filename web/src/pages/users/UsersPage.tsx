import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router";
import { ChevronRight, Plus, UsersRound, Users } from "lucide-react";
import { teamsKey, useTeams, type Team } from "../../api/teams";
import { displayName } from "../../api/types";
import { usersKey, useUsers, type AdminUser } from "../../api/users";
import { Avatar } from "../../components/Avatar";
import { SettingsHeader, settingsPage } from "../../components/SettingsList";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Badge, Button, ErrorBanner, FilterSelect, SearchField, table, IconLink, TableMessage } from "../../components/ui";
import { CreateTeamDialog } from "./CreateTeamDialog";
import { CreateUserDialog } from "./CreateUserDialog";
import { AdminOnlyNote, useAdminId } from "./shared";

const TABS = [
  { id: "users", label: "Users" },
  { id: "teams", label: "Teams" },
] as const;
type TabId = (typeof TABS)[number]["id"];

function plural(n: number, one: string, many = one + "s"): string {
  return `${n} ${n === 1 ? one : many}`;
}

function UserRow({ user, teams, self }: { user: AdminUser; teams: Map<number, string>; self: boolean }) {
  const teamNames = user.teamIds.map((id) => teams.get(id)).filter(Boolean);
  const access = user.isAdmin ? "Every host" : plural(user.hostIds.length, "host") + " directly";
  const to = `/settings/users/${user.id}`;
  const name = displayName(user);
  // Under the name: the username (when a full name is shown above it) and the email address.
  const details = [name !== user.username ? user.username : "", user.email].filter(Boolean);
  return (
    <tr className={table.row}>
      <td className={table.td}>
        <div className="flex min-w-52 items-center gap-3">
          <Avatar name={name} size={28} />
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-x-2">
              <Link to={to} className="font-medium [overflow-wrap:anywhere] hover:text-accent hover:underline">
                {name}
              </Link>
              {self && <span className="text-xs text-muted">(you)</span>}
            </div>
            {details.length > 0 && <div className="text-xs [overflow-wrap:anywhere] text-muted">{details.join(" · ")}</div>}
          </div>
        </div>
      </td>
      <td className={table.td}>
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge tone={user.isAdmin ? "ok" : "idle"}>{user.isAdmin ? "Administrator" : "User"}</Badge>
          {user.twoFactorEnabled && <Badge tone="ok">2FA</Badge>}
          {user.mustChangePassword && <Badge tone="warn">Password change pending</Badge>}
        </div>
      </td>
      <td className={`${table.td} text-muted`}>
        {access}
        {teamNames.length > 0 && ` · ${teamNames.join(", ")}`}
      </td>
      <td className={`${table.td} text-right`}>
        <IconLink to={to} label={`Open ${user.username}`}>
          <ChevronRight aria-hidden="true" />
        </IconLink>
      </td>
    </tr>
  );
}

function UsersTab({ selfId }: { selfId: number }) {
  const users = useUsers();
  const teams = useTeams();
  const [query, setQuery] = useState("");
  const [adding, setAdding] = useState(false);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const teamNames = new Map((teams.data ?? []).map((t) => [t.id, t.name]));
  const q = query.trim().toLowerCase();
  const [role, setRole] = useState<"all" | "admins" | "users" | "no2fa">("all");
  const all = users.data ?? [];
  const list = all.filter(
    (u) =>
      (role === "all" || (role === "admins" ? u.isAdmin : role === "users" ? !u.isAdmin : !u.twoFactorEnabled)) &&
      (!q ||
      [u.username, displayName(u), u.email].some((s) => s.toLowerCase().includes(q)) ||
        u.teamIds.some((id) => teamNames.get(id)?.toLowerCase().includes(q))),
  );

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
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
        </div>
        <Button variant="primary" onClick={() => setAdding(true)}>
          <Plus aria-hidden="true" />
          Add user
        </Button>
      </div>
      {users.error && <ErrorBanner>{users.error.message}</ErrorBanner>}
      <div className={table.wrap}>
        <table className={`${table.table} min-w-[40rem]`}>
          <thead className={table.head}>
            <tr>
              <th className={table.th}>User</th>
              <th className={table.th}>Role</th>
              <th className={table.th}>Host access</th>
              <th className={`${table.th} text-right`}>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {list.map((u) => (
              <UserRow key={u.id} user={u} teams={teamNames} self={u.id === selfId} />
            ))}
            {users.isPending && !users.error && <TableMessage cols={4} loading />}
            {users.data && list.length === 0 && <TableMessage cols={4} icon={<Users />}>No users match "{query}".</TableMessage>}
          </tbody>
        </table>
      </div>
      {adding && (
        <CreateUserDialog
          onClose={() => setAdding(false)}
          onCreated={(u) => {
            void queryClient.invalidateQueries({ queryKey: usersKey });
            setAdding(false);
            void navigate(`/settings/users/${u.id}`);
          }}
        />
      )}
    </div>
  );
}

function TeamRow({ team }: { team: Team }) {
  const to = `/settings/teams/${team.id}`;
  return (
    <tr className={table.row}>
      <td className={table.td}>
        <div className="flex items-center gap-3">
          <span
            aria-hidden="true"
            className="flex size-7 shrink-0 items-center justify-center rounded-md bg-accent/10 text-accent"
          >
            <UsersRound className="size-4" />
          </span>
          <Link to={to} className="font-medium break-all hover:text-accent hover:underline">
            {team.name}
          </Link>
        </div>
      </td>
      <td className={`${table.td} text-muted`}>
        {plural(team.memberIds.length, "member")} · {plural(team.hostIds.length, "host")}
      </td>
      <td className={`${table.td} text-right`}>
        <IconLink to={to} label={`Open ${team.name}`}>
          <ChevronRight aria-hidden="true" />
        </IconLink>
      </td>
    </tr>
  );
}

function TeamsTab() {
  const teams = useTeams();
  const [adding, setAdding] = useState(false);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-muted">Members of a team may use the hosts granted to the team.</p>
        <Button variant="primary" onClick={() => setAdding(true)}>
          <Plus aria-hidden="true" />
          Add team
        </Button>
      </div>
      {teams.error && <ErrorBanner>{teams.error.message}</ErrorBanner>}
      <div className={table.wrap}>
        <table className={`${table.table} min-w-[32rem]`}>
          <thead className={table.head}>
            <tr>
              <th className={table.th}>Team</th>
              <th className={table.th}>Members and hosts</th>
              <th className={`${table.th} text-right`}>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {teams.data?.map((t) => (
              <TeamRow key={t.id} team={t} />
            ))}
            {teams.isPending && !teams.error && <TableMessage cols={3} loading />}
            {teams.data && teams.data.length === 0 && <TableMessage cols={3} icon={<Users />}>No teams yet.</TableMessage>}
          </tbody>
        </table>
      </div>
      {adding && (
        <CreateTeamDialog
          onClose={() => setAdding(false)}
          onCreated={(t) => {
            void queryClient.invalidateQueries({ queryKey: teamsKey });
            setAdding(false);
            void navigate(`/settings/teams/${t.id}`);
          }}
        />
      )}
    </div>
  );
}

/** Settings → Users and teams (admin): tabs Users · Teams. */
export function UsersPage() {
  const selfId = useAdminId();
  const [tab, setTab] = useTabParam<TabId>(TABS.map((t) => t.id));

  return (
    <section className={settingsPage.wide}>
      <SettingsHeader title="Users and teams" description="Accounts, roles and host access" />
      {selfId === null ? (
        <AdminOnlyNote />
      ) : (
        <div>
          <Tabs tabs={TABS} active={tab} onChange={setTab} label="Users and teams" idPrefix="users" />
          <TabPanel active={tab} idPrefix="users">
            {tab === "users" ? <UsersTab selfId={selfId} /> : <TeamsTab />}
          </TabPanel>
        </div>
      )}
    </section>
  );
}
