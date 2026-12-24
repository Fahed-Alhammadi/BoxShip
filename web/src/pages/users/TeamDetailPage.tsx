import { useState, type FormEvent, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router";
import { useHosts } from "../../api/hosts";
import { deleteTeam, renameTeam, setTeamHosts, setTeamMembers, teamNameError, teamsKey, useTeams, type Team } from "../../api/teams";
import { displayName } from "../../api/types";
import { usersKey, useUsers, type AdminUser } from "../../api/users";
import { FieldsChanged } from "../../components/ChangedMeanwhile";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { HostPicker } from "../../components/HostPicker";
import { NotFound } from "../../components/LoadFailed";
import { ActionPanel, FormSection, PanelFoot, SettingsHeader, settingsPage, SettingsState } from "../../components/SettingsList";
import { Button, ErrorBanner, SkeletonLines } from "../../components/ui";
import { useFormDraft } from "../../components/useFormDraft";
import { useFormsGuard, useReportDirty, type ReportDirty } from "../../components/useUnsavedGuard";
import {
  AdminOnlyNote,
  errorMessage,
  Field,
  isStaleList,
  pickList,
  say,
  STALE_LIST_MESSAGE,
  useAdminId,
  useListDraft,
} from "./shared";

const PARENT = { to: "/settings/users?tab=teams", label: "Users & teams" };

/** Rename form. It follows the team's name until the admin types. */
function RenameTeamForm({
  team,
  busy,
  onRename,
  report,
}: {
  team: Team;
  busy: boolean;
  onRename: (name: string) => Promise<boolean>;
  report: ReportDirty;
}) {
  const draft = useFormDraft({ name: team.name });
  const { name } = draft.value;
  useReportDirty(report, "name", name.trim() !== team.name);
  const conflict = !busy && draft.conflicts.length > 0;
  const [error, setError] = useState<string | null>(null);
  function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || conflict) return;
    const trimmed = name.trim();
    const bad = teamNameError(trimmed);
    if (bad) return setError(bad);
    if (trimmed === team.name) return;
    void onRename(trimmed).then((ok) => ok && draft.saved({ name }, { name: trimmed }));
  }
  return (
    <form onSubmit={submit} noValidate className="sm:max-w-md">
      <Field
        label="Team name"
        value={name}
        onChange={(v) => {
          draft.set({ name: v });
          setError(null);
        }}
        error={error}
        trailing={
          <Button type="submit" disabled={busy || conflict || name.trim() === team.name}>
            Rename
          </Button>
        }
      />
      {conflict && (
        <div className="pt-3">
          <FieldsChanged fields={[`The name is now ${team.name}`]} onTheirs={draft.takeTheirs} onMine={draft.keepMine} />
        </div>
      )}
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
  if (users.length === 0) return <p className="px-4 py-3 text-sm text-muted">No users.</p>;
  return (
    <fieldset aria-label={label} className={pickList.box}>
      {users.map((u) => (
        <label key={u.id} className={pickList.row}>
          <input
            type="checkbox"
            className="size-4"
            checked={selected.includes(u.id)}
            disabled={disabled}
            onChange={(e) =>
              onChange(e.target.checked ? [...selected, u.id] : selected.filter((id) => id !== u.id))
            }
          />
          <span className="flex min-w-0 flex-wrap gap-x-3">
            <span className="font-medium [overflow-wrap:anywhere]">{u.username}</span>
            {displayName(u) !== u.username && <span className="[overflow-wrap:anywhere] text-muted">{displayName(u)}</span>}
          </span>
          {u.isAdmin && <span className="ml-auto text-right text-xs text-muted">Administrator: every host already</span>}
        </label>
      ))}
    </fieldset>
  );
}

/** The list in a panel: grey lines until it came, the error when it never did. */
function ListState({ query, children }: { query: { error: Error | null; isPending: boolean; data?: unknown }; children: ReactNode }) {
  if (query.data !== undefined) return children;
  if (query.isPending) return <SkeletonLines rows={3} />;
  return (
    <div className="p-4">
      <ErrorBanner>{query.error?.message}</ErrorBanner>
    </div>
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
  const guard = useFormsGuard("this team");
  useReportDirty(guard.report, "members", members.changed);
  useReportDirty(guard.report, "hosts", hostDraft.changed);
  const [busy, setBusy] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);

  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: teamsKey }),
      queryClient.invalidateQueries({ queryKey: usersKey }),
    ]);

  /** Runs fn; on success calls ok and says done. Resolves with whether it worked. Reloads either way (a stale save keeps the draft). */
  async function run(fn: () => Promise<unknown>, done: string, ok?: () => void): Promise<boolean> {
    setBusy(true);
    try {
      await fn();
      // The new lists first, so that nothing on screen jumps back for a moment.
      await refresh();
      ok?.();
      say(done);
      return true;
    } catch (err) {
      say(isStaleList(err) ? STALE_LIST_MESSAGE : errorMessage(err), false);
      void refresh();
      return false;
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      {guard.dialog}
      <FormSection title="Name">
        <RenameTeamForm team={team} busy={busy} report={guard.report} onRename={(name) => run(() => renameTeam(team, name), "Team renamed.")} />
      </FormSection>

      <FormSection
        flush
        title="Members"
        description="Users in this team."
        foot={
          <PanelFoot show={members.changed}>
            <Button disabled={busy} onClick={members.reset}>
              Discard
            </Button>
            <Button
              variant="primary"
              disabled={busy}
              onClick={() => void run(() => setTeamMembers(team, members.value, team.membersVersion), "Members saved.", members.reset)}
            >
              Save members
            </Button>
          </PanelFoot>
        }
      >
        <ListState query={users}>
          <MembersPicker users={users.data ?? []} selected={members.value} onChange={members.set} disabled={busy} label={`Members of ${team.name}`} />
        </ListState>
      </FormSection>

      <FormSection
        flush
        title="Hosts"
        description="Every member may use these hosts, with full control inside them."
        foot={
          <PanelFoot show={hostDraft.changed}>
            <Button disabled={busy} onClick={hostDraft.reset}>
              Discard
            </Button>
            <Button
              variant="primary"
              disabled={busy}
              onClick={() => void run(() => setTeamHosts(team, hostDraft.value, team.hostsVersion), "Hosts saved.", hostDraft.reset)}
            >
              Save hosts
            </Button>
          </PanelFoot>
        }
      >
        <ListState query={hosts}>
          <HostPicker hosts={hosts.data ?? []} selected={hostDraft.value} onChange={hostDraft.set} disabled={busy} label={`Hosts of ${team.name}`} />
        </ListState>
      </FormSection>

      <ActionPanel title="Delete team" description="Members keep their accounts but lose the hosts granted through this team.">
        <Button variant="danger" disabled={busy} onClick={() => setConfirmDelete(true)}>
          Delete team
        </Button>
      </ActionPanel>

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
                void refresh();
                guard.release();
                void navigate("/settings/users?tab=teams");
              })
              .catch((err: unknown) => {
                setBusy(false);
                say(errorMessage(err, "Could not delete the team."), false);
              });
          }}
        >
          <p>Members keep their accounts but lose the hosts granted through this team.</p>
        </ConfirmDialog>
      )}
    </>
  );
}

/** Settings → Users & teams → a team (admin). */
export function TeamDetailPage() {
  const selfId = useAdminId();
  const { teamId } = useParams();
  const teams = useTeams(selfId !== null);
  const team = teams.data?.find((t) => String(t.id) === teamId);
  if (selfId !== null && !team && (teams.data || teams.error))
    return <NotFound q={teams.data ? undefined : teams} kind="team" as="h1" back={PARENT} all="All teams" />;

  return (
    <section className={settingsPage.wide}>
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
          <SettingsState query={teams} rows={8} />
          {team && <TeamDetail key={team.id} team={team} />}
        </>
      )}
    </section>
  );
}
