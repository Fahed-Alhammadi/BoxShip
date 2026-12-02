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
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { HostPicker } from "../../components/HostPicker";
import { SettingsHeader } from "../../components/SettingsList";
import { Badge, Button, ErrorBanner } from "../../components/ui";
import {
  AdminOnlyNote,
  errorMessage,
  Field,
  FormDialog,
  isStaleList,
  Section,
  STALE_LIST_MESSAGE,
  Switch,
  TypeToConfirmDialog,
  useAdminId,
  useListDraft,
} from "./shared";

const PARENT = { to: "/settings/users", label: "Users and teams" };

/** Runs one request at a time and keeps its error and a short success notice. */
function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  async function run(fn: () => Promise<unknown>, done?: string): Promise<boolean> {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await fn();
      if (done) setNotice(done);
      return true;
    } catch (err) {
      setError(isStaleList(err) ? STALE_LIST_MESSAGE : errorMessage(err));
      return false;
    } finally {
      setBusy(false);
    }
  }
  return { busy, error, notice, run, notify: setNotice, clearError: () => setError(null) };
}

type Action = ReturnType<typeof useAction>;

function RenameForm({ user, action, refresh }: { user: AdminUser; action: Action; refresh: () => void }) {
  const [name, setName] = useState(user.username);
  const [error, setError] = useState<string | null>(null);
  function submit(e: FormEvent) {
    e.preventDefault();
    const trimmed = name.trim();
    const bad = usernameError(trimmed);
    if (bad) return setError(bad);
    if (trimmed === user.username) return;
    void action.run(() => updateUser(user, { username: trimmed }), "Username changed.").then(refresh);
  }
  return (
    <form onSubmit={submit} noValidate className="space-y-2">
      <Field
        label="Username"
        value={name}
        onChange={(v) => {
          setName(v);
          setError(null);
        }}
        error={error}
        trailing={
          <Button type="submit" disabled={action.busy || name.trim() === user.username}>
            Rename
          </Button>
        }
      />
    </form>
  );
}

/** First name, last name and email address: saved together, each optional. */
function ProfileForm({ user, action, refresh }: { user: AdminUser; action: Action; refresh: () => void }) {
  const [form, setForm] = useState({ firstName: user.firstName, lastName: user.lastName, email: user.email });
  const [errors, setErrors] = useState<Partial<Record<keyof typeof form, string | null>>>({});
  const trimmed = { firstName: form.firstName.trim(), lastName: form.lastName.trim(), email: form.email.trim() };
  const changed =
    trimmed.firstName !== user.firstName || trimmed.lastName !== user.lastName || trimmed.email !== user.email;
  const set = (k: keyof typeof form, v: string) => {
    setForm((f) => ({ ...f, [k]: v }));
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
    if (!changed) return;
    let field: string | undefined;
    const ok = await action.run(async () => {
      try {
        await updateUser(user, trimmed);
      } catch (err) {
        if (err instanceof ApiError && err.field && err.field in form) {
          field = err.field;
          setErrors({ [err.field]: err.message });
        }
        throw err;
      }
    }, "Profile saved.");
    // A field error is shown under its field, not twice.
    if (!ok && field) action.clearError();
    refresh();
  }
  return (
    <form onSubmit={(e) => void submit(e)} noValidate className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-2">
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
      <div className="flex justify-end">
        <Button type="submit" variant="primary" disabled={action.busy || !changed}>
          Save profile
        </Button>
      </div>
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

function HostsSection({ user, hosts, teams, action, refresh }: { user: AdminUser; hosts: Host[]; teams: Team[]; action: Action; refresh: () => void }) {
  const draft = useListDraft(user.hostIds);
  if (user.isAdmin) {
    return <p className="text-sm text-muted">Administrators can use every host.</p>;
  }
  const viaTeams = teams.filter((t) => user.teamIds.includes(t.id) && t.hostIds.length > 0);
  const hostName = (id: string) => hosts.find((h) => h.id === id)?.name ?? id;
  function save() {
    void action.run(() => setUserHosts(user, draft.value, user.hostsVersion), "Host access saved.").then((ok) => {
      if (ok) draft.reset();
      refresh(); // on a stale version: reload, the pending edits stay selected
    });
  }
  return (
    <div className="space-y-3">
      <HostPicker hosts={hosts} selected={draft.value} onChange={draft.set} label={`Hosts ${user.username} may use`} disabled={action.busy} />
      {viaTeams.length > 0 && (
        <p className="text-xs text-muted">
          Also through teams:{" "}
          {viaTeams.map((t) => `${t.name} (${t.hostIds.map(hostName).join(", ")})`).join("; ")}.
        </p>
      )}
      <div className="flex justify-end">
        <Button variant="primary" disabled={!draft.changed || action.busy} onClick={save}>
          Save hosts
        </Button>
      </div>
    </div>
  );
}

function TeamsSection({ user, teams, action, refresh }: { user: AdminUser; teams: Team[]; action: Action; refresh: () => void }) {
  if (teams.length === 0) {
    return (
      <p className="text-sm text-muted">
        No teams yet. <Link to="/settings/users?tab=teams" className="text-accent">Add one</Link> to grant hosts to several users at once.
      </p>
    );
  }
  // One member at a time: never a whole list built from a cached copy.
  function toggle(team: Team, on: boolean) {
    void action.run(() => setTeamMember(team, user, on), on ? `Added to ${team.name}.` : `Removed from ${team.name}.`).then(refresh);
  }
  return (
    <fieldset aria-label={`Teams of ${user.username}`} className="divide-y divide-line overflow-hidden rounded-lg border border-line">
      {teams.map((t) => (
        <label key={t.id} className="flex cursor-pointer items-center gap-3 px-3 py-2.5 hover:bg-surface-2">
          <input
            type="checkbox"
            className="h-4 w-4"
            style={{ accentColor: "var(--accent)" }}
            checked={t.memberIds.includes(user.id)}
            disabled={action.busy}
            onChange={(e) => toggle(t, e.target.checked)}
          />
          <span className="font-medium break-all">{t.name}</span>
          <span className="ml-auto text-xs text-muted">{t.hostIds.length === 1 ? "1 host" : `${t.hostIds.length} hosts`}</span>
        </label>
      ))}
    </fieldset>
  );
}

function UserDetail({ user, users, selfId }: { user: AdminUser; users: AdminUser[]; selfId: number }) {
  const hosts = useHosts();
  const teams = useTeams();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const action = useAction();
  const [dialog, setDialog] = useState<"password" | "two-factor" | "passkeys" | "delete" | null>(null);
  const [confirmText, setConfirmText] = useState("");
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const self = user.id === selfId;
  const passkeys = user.passkeys ?? 0;
  const passkeyCount = passkeys === 1 ? "1 passkey" : `${passkeys} passkeys`;
  const lastAdmin = user.isAdmin && users.filter((u) => u.isAdmin).length === 1;
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: usersKey });
    void queryClient.invalidateQueries({ queryKey: teamsKey });
  };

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
      {action.error && <ErrorBanner onDismiss={action.clearError}>{action.error}</ErrorBanner>}
      {action.notice && (
        <p role="status" className="text-sm text-ok">
          {action.notice}
        </p>
      )}

      <Section title="Profile" description="Name and email address. All optional.">
        <ProfileForm
          key={`${user.firstName}|${user.lastName}|${user.email}`}
          user={user}
          action={action}
          refresh={refresh}
        />
      </Section>

      <Section title="Account" description="Username and role.">
        <RenameForm key={user.username} user={user} action={action} refresh={refresh} />
        <Switch
          label="Administrator"
          checked={user.isAdmin}
          disabled={self || lastAdmin || action.busy}
          hint={roleHint}
          onChange={(on) => void action.run(() => updateUser(user, { isAdmin: on }), on ? "Now an administrator." : "No longer an administrator.").then(refresh)}
        />
      </Section>

      <Section title="Sign-in" description="Password, two-factor sign-in and passkeys.">
        <p className="text-sm">
          <span className="text-muted">Passkeys: </span>
          <span className="font-medium">{passkeys === 0 ? "None" : passkeyCount}</span>
        </p>
        {self ? (
          <p className="text-sm text-muted">
            Change your own password, two-factor sign-in and passkeys from{" "}
            <Link to="/settings/account" className="text-accent">
              Account
            </Link>
            .
          </p>
        ) : (
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setDialog("password")} disabled={action.busy}>
              Set new password
            </Button>
            {user.twoFactorEnabled && (
              <Button onClick={() => setDialog("two-factor")} disabled={action.busy}>
                Turn off two-factor
              </Button>
            )}
            {passkeys > 0 && (
              <Button onClick={() => setDialog("passkeys")} disabled={action.busy}>
                Remove passkeys
              </Button>
            )}
          </div>
        )}
      </Section>

      <Section title="Hosts" description="Hosts this user may use directly, with full control inside them.">
        <HostsSection user={user} hosts={hosts.data ?? []} teams={teams.data ?? []} action={action} refresh={refresh} />
      </Section>

      <Section title="Teams" description="Members also get the hosts granted to their teams.">
        <TeamsSection user={user} teams={teams.data ?? []} action={action} refresh={refresh} />
      </Section>

      <Section title="Delete user" tone="danger" description="Removes the account, its sessions and its host access.">
        <div className="flex flex-wrap items-center justify-end gap-3">
          {deleteHint && (
            <p id="delete-user-hint" className="mr-auto text-xs text-muted">
              {deleteHint}
            </p>
          )}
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
        </div>
      </Section>

      {dialog === "password" && (
        <PasswordDialog
          user={user}
          onClose={() => setDialog(null)}
          onDone={() => {
            setDialog(null);
            action.notify(`New password set. ${user.username} must change it at the next sign-in.`);
            refresh();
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
                refresh();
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

/** Settings → Users and teams → a user (admin). */
export function UserDetailPage() {
  const selfId = useAdminId();
  const { userId } = useParams();
  const users = useUsers(selfId !== null);
  const user = users.data?.find((u) => String(u.id) === userId);

  return (
    <section className="mx-auto max-w-3xl space-y-4">
      <SettingsHeader
        parent={PARENT}
        title={
          <span className="flex items-center gap-3">
            {user && <Avatar name={displayName(user)} size={32} />}
            {user ? displayName(user) : "User"}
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
          {users.error && <ErrorBanner>{users.error.message}</ErrorBanner>}
          {users.isPending && !users.error && <p className="text-muted">Loading…</p>}
          {users.data && !user && <p className="text-sm text-muted">This user does not exist (any more).</p>}
          {users.data && user && <UserDetail key={user.id} user={user} users={users.data} selfId={selfId} />}
        </>
      )}
    </section>
  );
}
