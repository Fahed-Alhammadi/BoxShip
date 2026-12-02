import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router";
import { useHosts } from "../../api/hosts";
import { deleteTeam, renameTeam, setTeamHosts, setTeamMembers, teamNameError, teamsKey, useTeams, type Team } from "../../api/teams";
import { displayName } from "../../api/types";
import { usersKey, useUsers, type AdminUser } from "../../api/users";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { HostPicker } from "../../components/HostPicker";
import { SettingsHeader } from "../../components/SettingsList";
import { Button, ErrorBanner } from "../../components/ui";
import {
  AdminOnlyNote,
  errorMessage,
  Field,
  isStaleList,
  Section,
  STALE_LIST_MESSAGE,
  useAdminId,
  useListDraft,
} from "./shared";

const PARENT = { to: "/settings/users?tab=teams", label: "Users and teams" };

/** Rename form, re-seeded whenever the team's name changes (keyed by it). */
function RenameTeamForm({ team, busy, onRename }: { team: Team; busy: boolean; onRename: (name: string) => void }) {
  const [name, setName] = useState(team.name);
  const [error, setError] = useState<string | null>(null);
  function submit(e: FormEvent) {
    e.preventDefault();
    const trimmed = name.trim();
    const bad = teamNameError(trimmed);
    if (bad) return setError(bad);
    if (trimmed !== team.name) onRename(trimmed);
  }
  return (
    <form onSubmit={submit} noValidate>
      <Field
        label="Team name"
        value={name}
        onChange={(v) => {
          setName(v);
          setError(null);
        }}
        error={error}
        trailing={
          <Button type="submit" disabled={busy || name.trim() === team.name}>
            Rename
          </Button>
        }
      />
    </form>
  );
}

function MembersPicker({
  users,
  selected,
  onChange,
  disabled,
  label,
}: {
  users: AdminUser[];
  selected: readonly number[];
  onChange: (ids: number[]) => void;
  disabled?: boolean;
  label: string;
}) {
  if (users.length === 0) return <p className="text-sm text-muted">No users.</p>;
  return (
    <fieldset aria-label={label} className="divide-y divide-line overflow-hidden rounded-lg border border-line">
      {users.map((u) => (
        <label key={u.id} className="flex cursor-pointer items-center gap-3 px-3 py-2.5 hover:bg-surface-2">
          <input
            type="checkbox"
            className="h-4 w-4"
            style={{ accentColor: "var(--accent)" }}
            checked={selected.includes(u.id)}
            disabled={disabled}
            onChange={(e) =>
              onChange(e.target.checked ? [...selected, u.id] : selected.filter((id) => id !== u.id))
            }
          />
          <span className="font-medium break-all">{u.username}</span>
          {displayName(u) !== u.username && <span className="text-sm break-all text-muted">{displayName(u)}</span>}
          {u.isAdmin && <span className="ml-auto text-xs text-muted">Administrator: every host already</span>}
        </label>
      ))}
    </fieldset>
  );
}

function TeamDetail({ team }: { team: Team }) {
  const users = useUsers();
  const hosts = useHosts();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  // Drafts are edits over the current server lists, so a refetch (or another
  // admin's change) shows through and a stale copy is never saved.
  const members = useListDraft(team.memberIds);
  const hostDraft = useListDraft(team.hostIds);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: teamsKey });
    void queryClient.invalidateQueries({ queryKey: usersKey });
  };

  /** Runs fn; on success shows done and calls ok. Reloads either way (a stale save keeps the draft). */
  async function run(fn: () => Promise<unknown>, done: string, ok?: () => void) {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await fn();
      ok?.();
      setNotice(done);
    } catch (err) {
      setError(isStaleList(err) ? STALE_LIST_MESSAGE : errorMessage(err));
    } finally {
      setBusy(false);
      refresh();
    }
  }

  return (
    <>
      {error && <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>}
      {notice && (
        <p role="status" className="rounded-md bg-ok-bg px-3 py-2 text-sm text-ok">
          {notice}
        </p>
      )}

      <Section title="Name">
        <RenameTeamForm key={team.name} team={team} busy={busy} onRename={(name) => void run(() => renameTeam(team, name), "Team renamed.")} />
      </Section>

      <Section title="Members" description="Users in this team.">
        {users.error && <ErrorBanner>{users.error.message}</ErrorBanner>}
        <MembersPicker users={users.data ?? []} selected={members.value} onChange={members.set} disabled={busy} label={`Members of ${team.name}`} />
        <div className="flex justify-end">
          <Button
            variant="primary"
            disabled={busy || !members.changed}
            onClick={() => void run(() => setTeamMembers(team, members.value, team.membersVersion), "Members saved.", members.reset)}
          >
            Save members
          </Button>
        </div>
      </Section>

      <Section title="Hosts" description="Every member may use these hosts, with full control inside them.">
        {hosts.error && <ErrorBanner>{hosts.error.message}</ErrorBanner>}
        <HostPicker hosts={hosts.data ?? []} selected={hostDraft.value} onChange={hostDraft.set} disabled={busy} label={`Hosts of ${team.name}`} />
        <div className="flex justify-end">
          <Button
            variant="primary"
            disabled={busy || !hostDraft.changed}
            onClick={() => void run(() => setTeamHosts(team, hostDraft.value, team.hostsVersion), "Hosts saved.", hostDraft.reset)}
          >
            Save hosts
          </Button>
        </div>
      </Section>

      <Section title="Delete team" tone="danger" description="Members keep their accounts but lose the hosts granted through this team.">
        <div className="flex justify-end">
          <Button variant="danger" disabled={busy} onClick={() => setConfirmDelete(true)}>
            Delete team
          </Button>
        </div>
      </Section>

      {confirmDelete && (
        <ConfirmDialog
          title={`Delete ${team.name}?`}
          confirmLabel="Delete team"
          danger
          onCancel={() => setConfirmDelete(false)}
          onConfirm={() => {
            setConfirmDelete(false);
            setBusy(true);
            deleteTeam(team)
              .then(() => {
                refresh();
                void navigate("/settings/users?tab=teams");
              })
              .catch((err: unknown) => {
                setBusy(false);
                setError(errorMessage(err, "Could not delete the team."));
              });
          }}
        >
          <p>Members keep their accounts but lose the hosts granted through this team.</p>
        </ConfirmDialog>
      )}
    </>
  );
}

/** Settings → Users and teams → a team (admin). */
export function TeamDetailPage() {
  const selfId = useAdminId();
  const { teamId } = useParams();
  const teams = useTeams(selfId !== null);
  const team = teams.data?.find((t) => String(t.id) === teamId);

  return (
    <section className="mx-auto max-w-3xl space-y-4">
      <SettingsHeader
        title={team?.name ?? "Team"}
        parent={PARENT}
        description={
          team &&
          `${team.memberIds.length === 1 ? "1 member" : `${team.memberIds.length} members`} · ${team.hostIds.length === 1 ? "1 host" : `${team.hostIds.length} hosts`}`
        }
      />
      {selfId === null ? (
        <AdminOnlyNote />
      ) : (
        <>
          {teams.error && <ErrorBanner>{teams.error.message}</ErrorBanner>}
          {teams.isPending && !teams.error && <p className="text-muted">Loading…</p>}
          {teams.data && !team && <p className="text-sm text-muted">This team does not exist (any more).</p>}
          {team && <TeamDetail key={team.id} team={team} />}
        </>
      )}
    </section>
  );
}
