// Account (global rule §11): details, password, two-factor sign-in, Sign
// out, then Delete account in its own last section.
import { useState } from "react";
import { useLocation, useNavigate } from "react-router";
import { KeyRound, LogOut, ShieldCheck } from "lucide-react";
import { useAuth } from "../auth/context";
import { Avatar } from "../components/Avatar";
import { ActionRow, NavRow, RowGroup, Tile } from "../components/SettingsList";
import { BackLink } from "../components/ui";
import { DeleteAccountDialog } from "./account/DeleteAccountDialog";

export function AccountPage() {
  const { state, logout, endSession } = useAuth();
  const navigate = useNavigate();
  const location = useLocation();
  const [deleting, setDeleting] = useState(false);
  if (state.status !== "authenticated") return null;
  const { user } = state;
  const notice = (location.state as { notice?: string } | null)?.notice;

  const details: [string, string][] = [
    ["Username", user.username],
    ["Role", user.isAdmin ? "Administrator" : "User"],
    ["Server", window.location.host],
  ];

  return (
    <section className="mx-auto max-w-xl space-y-5">
      <BackLink to="/settings">Settings</BackLink>
      <div className="flex flex-col items-center gap-2 pt-1 text-center">
        <Avatar name={user.username} size={76} />
        <h1 className="text-xl font-semibold tracking-tight break-all">{user.username}</h1>
        <p className="text-sm text-muted">{user.isAdmin ? "Administrator" : "User"} account</p>
      </div>
      {notice && (
        <p role="status" className="rounded-md border border-ok/30 bg-ok-bg px-3 py-2 text-sm text-ok">
          {notice}
        </p>
      )}
      <dl className="divide-y divide-line overflow-hidden rounded-lg border border-line bg-surface shadow-xs">
        {details.map(([k, v]) => (
          <div key={k} className="flex justify-between gap-4 px-4 py-2.5 text-sm">
            <dt className="text-muted">{k}</dt>
            <dd className="font-medium break-all">{v}</dd>
          </div>
        ))}
      </dl>

      <RowGroup>
        <NavRow
          to="/settings/account/password"
          icon={
            <Tile color="#64748b">
              <KeyRound />
            </Tile>
          }
          title="Change password"
        />
        <NavRow
          to="/settings/account/two-factor"
          icon={
            <Tile color="#16a34a">
              <ShieldCheck />
            </Tile>
          }
          title="Two-factor authentication"
          detail={user.twoFactorEnabled ? "On" : "Off"}
        />
      </RowGroup>

      <RowGroup>
        <ActionRow
          icon={
            <Tile color="#f59e0b">
              <LogOut />
            </Tile>
          }
          title="Sign out"
          onClick={() => void logout()}
        />
      </RowGroup>

      <RowGroup>
        <li>
          <button
            type="button"
            onClick={() => setDeleting(true)}
            className="flex w-full cursor-pointer items-center justify-center px-4 py-2.5 font-medium text-bad transition-colors hover:bg-bad-bg"
          >
            Delete account
          </button>
        </li>
      </RowGroup>

      {deleting && (
        <DeleteAccountDialog
          username={user.username}
          twoFactor={user.twoFactorEnabled === true}
          onCancel={() => setDeleting(false)}
          onDeleted={() => {
            endSession();
            void navigate("/login", { replace: true });
          }}
        />
      )}
    </section>
  );
}
