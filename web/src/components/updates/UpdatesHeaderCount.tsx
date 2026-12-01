import { useContext } from "react";
import { Link } from "react-router";
import type { UpdatesSummary } from "../../api/types";
import { AuthContext } from "../../auth/context";
import { AccentPill } from "./shared";

/**
 * Home page header: "N updates available", linking to the first host with
 * updates; for admins also "BoxShip X.Y.Z is available".
 */
export function UpdatesHeaderCount({ summary }: { summary: UpdatesSummary | undefined }) {
  // Without a provider (some page tests) nobody is an admin.
  const state = useContext(AuthContext)?.state;
  const isAdmin = state?.status === "authenticated" && state.user.isAdmin;
  if (!summary) return null;
  const first = summary.hosts.find((h) => h.available > 0);
  const total = summary.total > 0 ? summary.total : summary.hosts.reduce((n, h) => n + h.available, 0);
  const dp = isAdmin ? summary.boxShip.available?.version : undefined;
  if ((total <= 0 || !first) && !dp) return null;
  return (
    <div className="flex flex-wrap items-center gap-2 text-sm">
      {total > 0 && first && (
        <Link
          to={`/hosts/${encodeURIComponent(first.hostId)}/updates?show=updates`}
          className="inline-flex items-center hover:opacity-80"
        >
          <AccentPill>{total === 1 ? "1 update available" : `${total} updates available`}</AccentPill>
        </Link>
      )}
      {dp && (
        <Link to="/settings/updates" className="inline-flex items-center hover:opacity-80">
          <AccentPill>BoxShip {dp} is available</AccentPill>
        </Link>
      )}
    </div>
  );
}
