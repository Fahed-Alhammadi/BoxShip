import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router";
import { ApiError } from "../../api/client";
import { useHosts } from "../../api/hosts";
import { setTeamMember, teamsKey, useTeams, type Team } from "../../api/teams";
import { displayName, emailError, nameError, type Host } from "../../api/types";
import {
  deleteUser,
  generatePassword,
  passwordError,
  removeUserPasskeys,
  resetUserTwoFactor,
  setUserHosts,
  setUserPassword,
  updateUser,
  usernameError,
  usersKey,
  useUsers,
  type AdminUser,
} from "../../api/users";
import { Avatar } from "../../components/Avatar";
import { FieldsChanged } from "../../components/ChangedMeanwhile";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { HostPicker } from "../../components/HostPicker";
import { NotFound } from "../../components/LoadFailed";
import { ActionPanel, FormSection, PanelFoot, SettingsHeader, settingsPage, SettingsState } from "../../components/SettingsList";
import { Badge, Button, LineSkeleton } from "../../components/ui";
import { pick, useFormDraft } from "../../components/useFormDraft";
import { useFormsGuard, useReportDirty, type ReportDirty } from "../../components/useUnsavedGuard";
import {
  AdminOnlyNote,
  errorMessage,
  Field,
  FormDialog,
  isStaleList,
  pickList,
  say,
  STALE_LIST_MESSAGE,
  Switch,
  TypeToConfirmDialog,
  useAdminId,
  useListDraft,
} from "./shared";

const PARENT = { to: "/settings/users", label: "Users & teams" };

/** Runs one request at a time and says how it went. `failed` may take the error over (a field that shows it). */
function useAction() {
  const [busy, setBusy] = useState(false);
  async function run(fn: () => Promise<unknown>, done?: string, failed?: (err: unknown) => boolean): Promise<boolean> {
    setBusy(true);
    try {
      await fn();
      if (done) say(done);
      return true;
    } catch (err) {
      if (!failed?.(err)) say(isStaleList(err) ? STALE_LIST_MESSAGE : errorMessage(err), false);
      return false;
    } finally {
      setBusy(false);
    }
  }
  return { busy, run };
}

type Action = ReturnType<typeof useAction>;

interface FormProps {
  user: AdminUser;
  action: Action;
  refresh: () => Promise<unknown>;
  report: ReportDirty;
}

function RenameForm({ user, action, refresh, report }: FormProps) {
  const draft = useFormDraft({ name: user.username });
  const { name } = draft.value;
  useReportDirty(report, "username", name.trim() !== user.username);
  const conflict = !action.busy && draft.conflicts.length > 0;
  const [error, setError] = useState<string | null>(null);
  function submit(e: FormEvent) {
    e.preventDefault();
    if (action.busy || conflict) return;
    const trimmed = name.trim();
    const bad = usernameError(trimmed);
    if (bad) return setError(bad);
    if (trimmed === user.username) return;
    void action
      .run(async () => {
        await updateUser(user, { username: trimmed });
        await refresh();
        draft.saved({ name }, { name: trimmed });
      }, "Username changed.")
      .then((ok) => ok || refresh());
  }
  return (
    <form onSubmit={submit} noValidate className="space-y-3 sm:max-w-md">
      <Field
        label="Username"
        value={name}
        onChange={(v) => {
          draft.set({ name: v });
          setError(null);
        }}
        error={error}
        trailing={
          <Button type="submit" disabled={action.busy || conflict || name.trim() === user.username}>
            Rename
          </Button>
        }
      />
      {conflict && (
        <FieldsChanged fields={[`The username is now ${user.username}`]} onTheirs={draft.takeTheirs} onMine={draft.keepMine} />
      )}
    </form>
  );
}

const PROFILE_LABELS = { firstName: "First name", lastName: "Last name", email: "Email" };

/** First name, last name and email address: saved together, each optional. */
function ProfileForm({ user, action, refresh, report }: FormProps) {
  const draft = useFormDraft({ firstName: user.firstName, lastName: user.lastName, email: user.email });
  const form = draft.value;
  const conflicts = action.busy ? [] : draft.conflicts;
  const [errors, setErrors] = useState<Partial<Record<keyof typeof form, string | null>>>({});
  const trimmed = { firstName: form.firstName.trim(), lastName: form.lastName.trim(), email: form.email.trim() };
  // Only what this admin changed is sent, so another change is never put back.
  const changed = draft.changed.filter((k) => trimmed[k] !== user[k]);
  useReportDirty(report, "profile", changed.length > 0);
  const set = (k: keyof typeof form, v: string) => {
    draft.set({ [k]: v });
    setErrors((e) => ({ ...e, [k]: null }));
  };
  async function submit(e: FormEvent) {
    e.preventDefault();
    const next = {
      firstName: nameError(form.firstName),
      lastName: nameError(form.lastName),
      email: emailError(form.email),
    };
    if (Object.values(next).some(Boolean)) return setErrors(next);
    if (changed.length === 0 || conflicts.length > 0 || action.busy) return;
    const ok = await action.run(
      async () => {
        const now = await updateUser(user, pick(trimmed, changed));
        await refresh();
        draft.saved(form, { firstName: now.firstName, lastName: now.lastName, email: now.email });
      },
      "Profile saved.",
      (err) => {
        // A field error is shown under its field, not twice.
        if (!(err instanceof ApiError && err.field && err.field in form)) return false;
        setErrors({ [err.field]: err.message });
        return true;
      },
    );
    if (!ok) void refresh();
  }
  return (
    <form onSubmit={(e) => void submit(e)} noValidate>
      <FormSection
        title="Profile"
        description="Name and email address. All optional."
        foot={
          <PanelFoot show={changed.length > 0}>
            <Button
              disabled={action.busy}
              onClick={() => {
                draft.reset();
                setErrors({});
              }}
            >
              Discard
            </Button>
            <Button type="submit" variant="primary" disabled={action.busy || conflicts.length > 0}>
              Save profile
            </Button>
          </PanelFoot>
        }
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="First name" value={form.firstName} onChange={(v) => set("firstName", v)} error={errors.firstName} />
          <Field label="Last name" value={form.lastName} onChange={(v) => set("lastName", v)} error={errors.lastName} />
        </div>
        <Field
          label="Email"
          type="email"
          value={form.email}
          onChange={(v) => set("email", v)}
          error={errors.email}
          hint="For reset links and, for administrators, notifications. Leave empty for none."
        />
        <FieldsChanged fields={conflicts.map((k) => PROFILE_LABELS[k])} onTheirs={draft.takeTheirs} onMine={draft.keepMine} />
      </FormSection>
    </form>
  );
}

function PasswordDialog({ user, onClose, onDone }: { user: AdminUser; onClose: () => void; onDone: () => void }) {
  const [password, setPassword] = useState("");
  const [shown, setShown] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  async function submit() {
    const bad = passwordError(password);
    if (bad) return setError(bad);
    setBusy(true);
    try {
      await setUserPassword(user, password);
      onDone();
    } catch (err) {
      setBusy(false);
      setError(errorMessage(err, "Could not set the password."));
    }
  }
  return (
    <FormDialog title={`Set a new password for ${user.username}`} submitLabel="Set password" busy={busy} onSubmit={() => void submit()} onClose={onClose}>
      <Field
        label="New password"
        type={shown ? "text" : "password"}
        autoComplete="new-password"
        mono={shown}
        value={password}
        onChange={(v) => {
          setPassword(v);
          setError(null);
        }}
        error={error}
        hint={`${user.username} is signed out everywhere and must choose a new password at the next sign-in. The password is not shown again.`}
        trailing={
          <Button
            onClick={() => {
              setPassword(generatePassword());
              setShown(true);
              setError(null);
            }}
          >
            Generate
          </Button>
        }
      />
    </FormDialog>
  );
}

function HostsSection({ user, hosts, teams, action, refresh, report }: FormProps & { hosts: Host[]; teams: Team[] }) {
  const draft = useListDraft(user.hostIds);
  useReportDirty(report, "hosts", !user.isAdmin && draft.changed);
  const section = { title: "Hosts", description: "Hosts this user may use directly, with full control inside them." };
  if (user.isAdmin) {
    return (
      <FormSection {...section}>
        <p className="text-sm text-muted">Administrators can use every host.</p>
      </FormSection>
    );
  }
  const viaTeams = teams.filter((t) => user.teamIds.includes(t.id) && t.hostIds.length > 0);
  const hostName = (id: string) => hosts.find((h) => h.id === id)?.name ?? id;
  function save() {
    void action.run(() => setUserHosts(user, draft.value, user.hostsVersion), "Host access saved.").then((ok) => {
      if (ok) draft.reset();
      void refresh(); // on a stale version: reload, the pending edits stay selected
    });
  }
  return (
    <FormSection
      flush
      {...section}
      foot={
        <PanelFoot show={draft.changed}>
          <Button disabled={action.busy} onClick={draft.reset}>
            Discard
          </Button>
          <Button variant="primary" disabled={action.busy} onClick={save}>
            Save hosts
          </Button>
        </PanelFoot>
      }
    >
      <HostPicker hosts={hosts} selected={draft.value} onChange={draft.set} label={`Hosts ${user.username} may use`} disabled={action.busy} />
      {viaTeams.length > 0 && (
        <p className="border-t border-line px-4 py-2.5 text-xs text-muted">
          Also through teams:{" "}
          {viaTeams.map((t) => `${t.name} (${t.hostIds.map(hostName).join(", ")})`).join("; ")}.
        </p>
      )}
    </FormSection>
  );
}

function TeamsSection({ user, teams, action, refresh }: { user: AdminUser; teams: Team[]; action: Action; refresh: () => Promise<unknown> }) {
  // One member at a time: never a whole list built from a cached copy.
  function toggle(team: Team, on: boolean) {
    void action.run(() => setTeamMember(team, user, on), on ? `Added to ${team.name}.` : `Removed from ${team.name}.`).then(refresh);
  }
  return (
    <FormSection flush title="Teams" description="Members also get the hosts granted to their teams. A tick is saved at once.">
      {teams.length === 0 ? (
        <p className="px-4 py-3 text-sm text-muted">
          No teams yet. <Link to="/settings/users?tab=teams" className="text-accent hover:underline">Add one</Link> to grant hosts to several users at once.
        </p>
      ) : (
        <fieldset aria-label={`Teams of ${user.username}`} className={pickList.box}>
          {teams.map((t) => (
            <label key={t.id} className={pickList.row}>
              <input
                type="checkbox"
                className="size-4"
                checked={t.memberIds.includes(user.id)}
                // Not "disabled": the box in use would lose the keyboard's focus.
                aria-disabled={action.busy || undefined}
                onChange={(e) => {
                  if (!action.busy) toggle(t, e.target.checked);
                }}
              />
              <span className="font-medium [overflow-wrap:anywhere]">{t.name}</span>
              <span className="ml-auto shrink-0 text-xs text-muted">{t.hostIds.length === 1 ? "1 host" : `${t.hostIds.length} hosts`}</span>
            </label>
          ))}
        </fieldset>
      )}
    </FormSection>
  );
}

function UserDetail({ user, users, selfId }: { user: AdminUser; users: AdminUser[]; selfId: number }) {
  const hosts = useHosts();
  const teams = useTeams();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const action = useAction();
  const guard = useFormsGuard("this user");
  const [dialog, setDialog] = useState<"password" | "two-factor" | "passkeys" | "delete" | null>(null);
  const [confirmText, setConfirmText] = useState("");
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const self = user.id === selfId;
  const passkeys = user.passkeys ?? 0;
  const passkeyCount = passkeys === 1 ? "1 passkey" : `${passkeys} passkeys`;
  const lastAdmin = user.isAdmin && users.filter((u) => u.isAdmin).length === 1;
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: usersKey }),
      queryClient.invalidateQueries({ queryKey: teamsKey }),
    ]);

  let roleHint = user.isAdmin
    ? "Administrators can use every host and manage users, teams and server settings. Turning it off signs them out."
    : "Administrators can use every host and manage users, teams and server settings.";
  if (self) roleHint = "You cannot change your own role. Ask another administrator.";
  else if (lastAdmin) roleHint = "BoxShip needs at least one administrator.";

  let deleteHint: string | null = null;
  if (self) deleteHint = "Delete your own account from Account settings.";
  else if (lastAdmin) deleteHint = "BoxShip needs at least one administrator.";

  return (
    <>
      {guard.dialog}
      <ProfileForm user={user} action={action} refresh={refresh} report={guard.report} />

      <FormSection title="Account" description="Username and role.">
        <RenameForm user={user} action={action} refresh={refresh} report={guard.report} />
        <Switch
          label="Administrator"
          checked={user.isAdmin}
          disabled={self || lastAdmin || action.busy}
          hint={roleHint}
          onChange={(on) => void action.run(() => updateUser(user, { isAdmin: on }), on ? "Now an administrator." : "No longer an administrator.").then(refresh)}
        />
      </FormSection>

      <ActionPanel
        title="Sign-in"
        description={
          <>
            <p>
              Passkeys: <span className="font-medium text-fg">{passkeys === 0 ? "None" : passkeyCount}</span>
            </p>
            {self && (
              <p>
                Change your own password, two-factor sign-in and passkeys from{" "}
                <Link to="/settings/account" className="text-accent hover:underline">
                  Account
                </Link>
                .
              </p>
            )}
          </>
        }
      >
        {!self && (
          <>
            {passkeys > 0 && (
              <Button onClick={() => setDialog("passkeys")} disabled={action.busy}>
                Remove passkeys
              </Button>
            )}
            {user.twoFactorEnabled && (
              <Button onClick={() => setDialog("two-factor")} disabled={action.busy}>
                Turn off two-factor
              </Button>
            )}
            <Button onClick={() => setDialog("password")} disabled={action.busy}>
              Set new password
            </Button>
          </>
        )}
      </ActionPanel>

      <HostsSection user={user} hosts={hosts.data ?? []} teams={teams.data ?? []} action={action} refresh={refresh} report={guard.report} />
      <TeamsSection user={user} teams={teams.data ?? []} action={action} refresh={refresh} />

      <ActionPanel
        title="Delete user"
        description={
          <>
            <p>Removes the account, its sessions and its host access.</p>
            {deleteHint && <p id="delete-user-hint">{deleteHint}</p>}
          </>
        }
      >
        <Button
          variant="danger"
          disabled={deleteHint !== null}
          aria-describedby={deleteHint ? "delete-user-hint" : undefined}
          onClick={() => {
            setConfirmText("");
            setDeleteError(null);
            setDialog("delete");
          }}
        >
          Delete user
        </Button>
      </ActionPanel>

      {dialog === "password" && (
        <PasswordDialog
          user={user}
          onClose={() => setDialog(null)}
          onDone={() => {
            setDialog(null);
            say(`New password set. ${user.username} must change it at the next sign-in.`);
            void refresh();
          }}
        />
      )}
      {dialog === "two-factor" && (
        <ConfirmDialog
          title={`Turn off two-factor sign-in for ${user.username}?`}
          confirmLabel="Turn off"
          danger
          onCancel={() => setDialog(null)}
          onConfirm={() => {
            setDialog(null);
            void action.run(() => resetUserTwoFactor(user), "Two-factor sign-in turned off.").then(refresh);
          }}
        >
          <p>Use this when they lost their authenticator. They sign in with the password only and are signed out everywhere now; they can set two-factor up again from Account.</p>
        </ConfirmDialog>
      )}
      {dialog === "passkeys" && (
        <ConfirmDialog
          title={`Remove the passkeys of ${user.username}?`}
          confirmLabel="Remove passkeys"
          danger
          onCancel={() => setDialog(null)}
          onConfirm={() => {
            setDialog(null);
            void action.run(() => removeUserPasskeys(user), "Passkeys removed.").then(refresh);
          }}
        >
          <p>
            Use this when they lost the device that holds {passkeys === 1 ? "the passkey" : "their passkeys"}. This removes{" "}
            {passkeys === 1 ? "it" : `all ${passkeys}`} and signs them out everywhere now; they sign in with the password
            and can add a passkey again from Account.
          </p>
        </ConfirmDialog>
      )}
      {dialog === "delete" && (
        <TypeToConfirmDialog
          title={`Delete ${user.username}?`}
          name={user.username}
          what="user"
          value={confirmText}
          onValue={setConfirmText}
          error={deleteError}
          onClose={() => setDialog(null)}
          onConfirm={() => {
            deleteUser(user)
              .then(() => {
                void refresh();
                guard.release();
                void navigate("/settings/users");
              })
              .catch((err: unknown) => setDeleteError(errorMessage(err, "Could not delete the user.")));
          }}
        >
          <p>The account, its sessions and its host access are removed. This cannot be undone.</p>
        </TypeToConfirmDialog>
      )}
    </>
  );
}

/** Settings → Users & teams → a user (admin). */
export function UserDetailPage() {
  const selfId = useAdminId();
  const { userId } = useParams();
  const users = useUsers(selfId !== null);
  const user = users.data?.find((u) => String(u.id) === userId);
  if (selfId !== null && !user && (users.data || users.error))
    return <NotFound q={users.data ? undefined : users} kind="user" as="h1" back={PARENT} all="All users" />;

  return (
    <section className={settingsPage.wide}>
      <SettingsHeader
        parent={PARENT}
        title={
          <span className="flex items-center gap-3">
            {user && <Avatar name={displayName(user)} size={32} />}
            {user ? displayName(user) : users.isPending && selfId !== null ? <LineSkeleton className="w-40" /> : "User"}
          </span>
        }
        description={user && displayName(user) !== user.username ? user.username : undefined}
        badges={
          user && (
            <>
              <Badge tone={user.isAdmin ? "ok" : "idle"}>{user.isAdmin ? "Administrator" : "User"}</Badge>
              <Badge tone={user.twoFactorEnabled ? "ok" : "idle"}>{user.twoFactorEnabled ? "2FA on" : "2FA off"}</Badge>
              {user.mustChangePassword && <Badge tone="warn">Password change pending</Badge>}
            </>
          )
        }
      />
      {selfId === null ? (
        <AdminOnlyNote />
      ) : (
        <>
          <SettingsState query={users} rows={8} />
          {users.data && user && <UserDetail key={user.id} user={user} users={users.data} selfId={selfId} />}
        </>
      )}
    </section>
  );
}
