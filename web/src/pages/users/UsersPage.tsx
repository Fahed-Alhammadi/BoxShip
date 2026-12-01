import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router";
import { teamsKey, useTeams, type Team } from "../../api/teams";
import { usersKey, useUsers, type AdminUser } from "../../api/users";
import { Avatar } from "../../components/Avatar";
import { TabPanel, Tabs, useTabParam } from "../../components/Tabs";
import { Badge, Button, ErrorBanner, inputClass } from "../../components/ui";
import { CreateTeamDialog } from "./CreateTeamDialog";
import { CreateUserDialog } from "./CreateUserDialog";
import { AdminOnlyNote, PageHeader, useAdminId } from "./shared";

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
  return (
    <li>
      <Link to={`/settings/users/${user.id}`} className="flex items-center gap-3 px-4 py-3 hover:bg-idle-bg">
        <Avatar name={user.username} size={36} />
        <span className="flex min-w-0 flex-1 flex-col gap-1">
          <span className="flex flex-wrap items-center gap-2">
            <span className="font-medium break-all">{user.username}</span>
            {self && <span className="text-xs text-muted">(you)</span>}
            <Badge tone={user.isAdmin ? "ok" : "idle"}>{user.isAdmin ? "Administrator" : "User"}</Badge>
            {user.twoFactorEnabled && <Badge tone="ok">2FA</Badge>}
            {user.mustChangePassword && <Badge tone="warn">Password change pending</Badge>}
          </span>
          <span className="text-xs text-muted">
            {access}
            {teamNames.length > 0 && ` · ${teamNames.join(", ")}`}
          </span>
        </span>
        <span aria-hidden="true" className="text-muted">
          ›
        </span>
      </Link>
    </li>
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
  const list = (users.data ?? []).filter(
    (u) => !q || u.username.toLowerCase().includes(q) || u.teamIds.some((id) => teamNames.get(id)?.toLowerCase().includes(q)),
  );

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <input
          type="search"
          aria-label="Search users"
          placeholder="Search users or teams"
          className={`${inputClass} min-w-0 flex-1`}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <Button variant="primary" onClick={() => setAdding(true)}>
          Add user
        </Button>
      </div>
      {users.error && <ErrorBanner>{users.error.message}</ErrorBanner>}
      {users.isPending && !users.error && <p className="text-muted">Loading…</p>}
      {users.data && list.length === 0 && <p className="text-sm text-muted">No users match "{query}".</p>}
      {list.length > 0 && (
        <ul className="divide-y divide-line overflow-hidden rounded-xl border border-line bg-surface">
          {list.map((u) => (
            <UserRow key={u.id} user={u} teams={teamNames} self={u.id === selfId} />
          ))}
        </ul>
      )}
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
  return (
    <li>
      <Link to={`/settings/teams/${team.id}`} className="flex items-center gap-3 px-4 py-3 hover:bg-idle-bg">
        <span
          aria-hidden="true"
          className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md bg-accent text-accent-fg"
        >
          ⚇
        </span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="font-medium break-all">{team.name}</span>
          <span className="text-xs text-muted">
            {plural(team.memberIds.length, "member")} · {plural(team.hostIds.length, "host")}
          </span>
        </span>
        <span aria-hidden="true" className="text-muted">
          ›
        </span>
      </Link>
    </li>
  );
}

function TeamsTab() {
  const teams = useTeams();
  const [adding, setAdding] = useState(false);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-2">
        <p className="text-sm text-muted">Members of a team may use the hosts granted to the team.</p>
        <Button variant="primary" onClick={() => setAdding(true)}>
          Add team
        </Button>
      </div>
      {teams.error && <ErrorBanner>{teams.error.message}</ErrorBanner>}
      {teams.isPending && !teams.error && <p className="text-muted">Loading…</p>}
      {teams.data && teams.data.length === 0 && <p className="text-sm text-muted">No teams yet.</p>}
      {teams.data && teams.data.length > 0 && (
        <ul className="divide-y divide-line overflow-hidden rounded-xl border border-line bg-surface">
          {teams.data.map((t) => (
            <TeamRow key={t.id} team={t} />
          ))}
        </ul>
      )}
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
    <section className="mx-auto max-w-2xl space-y-4">
      <PageHeader title="Users and teams" />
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
