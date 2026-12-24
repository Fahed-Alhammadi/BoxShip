import { Link } from "react-router";
import { ChevronRight, CircleArrowUp, Library, Mail, Server, SunMoon, Users } from "lucide-react";
import { displayName } from "../api/types";
import { useAuth } from "../auth/context";
import { Avatar } from "../components/Avatar";
import { ActionRow, NavRow, RowGroup, Tile, settingsPage } from "../components/SettingsList";
import { pageTitleClass } from "../components/ui";
import { Logo } from "../components/Logo";
import { APP_NAME } from "../config";
import { THEME_CHOICES, useThemeChoice, type ThemeChoice } from "../theme";

const THEME_NAMES: Record<ThemeChoice, string> = { dark: "Dark", light: "Light", system: "Same as the device" };

export function SettingsPage() {
  const { state } = useAuth();
  const [choice, setChoice] = useThemeChoice();
  if (state.status !== "authenticated") return null;
  const { user } = state;
  const name = displayName(user);
  // Under the name: who that is (the username only when the full name is shown above it), then where.
  const who = [name !== user.username ? user.username : "", user.isAdmin ? "Administrator" : "User"];
  const where = [user.email ?? "", window.location.host];

  return (
    <section className={settingsPage.narrow}>
      <h1 className={pageTitleClass}>Settings</h1>

      <Link
        to="/settings/account"
        className="group flex items-center gap-4 rounded-lg border border-line bg-surface p-4 transition-colors hover:border-line-strong hover:bg-surface-2"
      >
        <Avatar name={name} size={52} />
        <span className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate text-base font-semibold">{name}</span>
          {[who, where].map((parts, i) => (
            <span key={i} className="truncate text-xs text-muted">
              {parts.filter(Boolean).join(" · ")}
            </span>
          ))}
        </span>
        <ChevronRight aria-hidden="true" className="ml-auto size-4 shrink-0 text-muted group-hover:text-fg" />
        <span className="sr-only">Account</span>
      </Link>

      <RowGroup>
        <ActionRow
          icon={
            <Tile color="#6366f1">
              <SunMoon />
            </Tile>
          }
          title="Appearance"
          value={THEME_NAMES[choice]}
          onClick={() => setChoice(THEME_CHOICES[(THEME_CHOICES.indexOf(choice) + 1) % THEME_CHOICES.length])}
        />
      </RowGroup>

      <RowGroup>
        <NavRow
          to="/settings/registries"
          icon={
            <Tile color="#0891b2">
              <Library />
            </Tile>
          }
          title="Registries"
          detail={user.isAdmin ? "Logins for Docker Hub, ghcr.io and private registries" : "Shared registry logins"}
        />
      </RowGroup>

      {user.isAdmin && (
        <RowGroup>
          <NavRow
            to="/settings/users"
            icon={
              <Tile color="#015ad0">
                <Users />
              </Tile>
            }
            title="Users & teams"
            detail="Accounts, roles and host access"
          />
          <NavRow
            to="/settings/server"
            icon={
              <Tile color="#0f766e">
                <Server />
              </Tile>
            }
            title="Server"
            detail="Sign-in, limits, hosts, stacks, templates, metrics and logging"
          />
          <NavRow
            to="/settings/email"
            icon={
              <Tile color="#ea580c">
                <Mail />
              </Tile>
            }
            title="Email"
            detail="Mail server, notifications and password reset links"
          />
          <NavRow
            to="/settings/updates"
            icon={
              <Tile color="#16a34a">
                <CircleArrowUp />
              </Tile>
            }
            title="Maintenance"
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
