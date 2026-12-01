import { Link } from "react-router";
import { useAuth } from "../auth/context";
import { Avatar } from "../components/Avatar";
import { ActionRow, NavRow, RowGroup, Tile } from "../components/SettingsList";
import { Logo } from "../components/Logo";
import { APP_NAME } from "../config";
import { useTheme } from "../theme";

export function SettingsPage() {
  const { state } = useAuth();
  const [theme, toggleTheme] = useTheme();
  if (state.status !== "authenticated") return null;
  const { user } = state;

  return (
    <section className="mx-auto max-w-xl space-y-6">
      <h1 className="text-lg font-semibold">Settings</h1>

      <Link
        to="/settings/account"
        className="flex items-center gap-4 rounded-xl border border-line bg-surface p-4 hover:border-accent"
      >
        <Avatar name={user.username} size={48} />
        <span className="flex flex-col">
          <span className="text-base font-semibold">{user.username}</span>
          <span className="text-xs text-muted">
            {user.isAdmin ? "Administrator" : "User"} · {window.location.host}
          </span>
        </span>
        <span aria-hidden="true" className="ml-auto text-muted">
          ›
        </span>
        <span className="sr-only">Account</span>
      </Link>

      <RowGroup>
        <ActionRow
          icon={<Tile color="#6366f1">◐</Tile>}
          title="Appearance"
          value={theme === "dark" ? "Dark" : "Light"}
          onClick={toggleTheme}
        />
      </RowGroup>

      <RowGroup>
        <NavRow
          to="/settings/registries"
          icon={<Tile color="#0891b2">⬢</Tile>}
          title="Registries"
          detail={user.isAdmin ? "Logins for Docker Hub, ghcr.io and private registries" : "Shared registry logins"}
        />
      </RowGroup>

      {user.isAdmin && (
        <RowGroup>
          <NavRow
            to="/settings/users"
            icon={<Tile color="#015ad0">⚇</Tile>}
            title="Users and teams"
            detail="Accounts, roles and host access"
          />
          <NavRow
            to="/settings/server"
            icon={<Tile color="#0f766e">⚙</Tile>}
            title="Server"
            detail="Sign-in, limits, hosts, stacks, templates, metrics and logging"
          />
          <NavRow
            to="/settings/branding"
            icon={<Tile color="#db2777">✦</Tile>}
            title="Branding"
            detail="App name, logo, colour and login banner"
          />
          <NavRow
            to="/settings/updates"
            icon={<Tile color="#16a34a">⇪</Tile>}
            title="BoxShip updates"
            detail="New versions for this installation and its agents"
          />
        </RowGroup>
      )}

      <RowGroup>
        <NavRow to="/settings/about" icon={<Logo size={28} />} title={`About ${APP_NAME}`} />
      </RowGroup>
    </section>
  );
}
