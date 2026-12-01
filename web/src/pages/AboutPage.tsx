import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api } from "../api/client";
import { Logo, MARK_SRC_SET } from "../components/Logo";
import { ExternalRow, RowGroup } from "../components/SettingsList";
import { APP_NAME, COPYRIGHT, LINKS } from "../config";

interface Health {
  status: string;
  version: string;
}

export function AboutPage() {
  const { data } = useQuery({
    queryKey: ["health"],
    queryFn: () => api.get<Health>("/health"),
  });
  const websiteHost = new URL(LINKS.website).host + new URL(LINKS.website).pathname.replace(/\/$/, "");

  return (
    <section className="mx-auto max-w-xl space-y-6">
      <Link to="/settings" className="text-sm text-accent">
        ‹ Settings
      </Link>
      <h1 className="sr-only">About {APP_NAME}</h1>

      {/* Brand panel: the one bold element. */}
      <div
        className="relative overflow-hidden rounded-2xl px-6 py-10 text-center text-white"
        style={{
          background: "linear-gradient(135deg, #09224a 0%, #0e2d59 45%, #015ad0 100%)",
        }}
      >
        {/* Motif: the ship mark as a large, faint white silhouette. */}
        <img
          src="/boxship-mark-512.png"
          srcSet={MARK_SRC_SET}
          sizes="280px"
          alt=""
          aria-hidden="true"
          width={280}
          height={280}
          className="pointer-events-none absolute -right-14 -bottom-16 opacity-[0.08] brightness-0 invert select-none"
          draggable={false}
        />
        <div className="relative flex flex-col items-center gap-3">
          <Logo size={84} className="shadow-[0_10px_30px_rgba(0,0,0,0.35)]" />
          <p className="text-2xl font-bold tracking-tight">{APP_NAME}</p>
          <p className="text-xs text-white/75">{COPYRIGHT}</p>
          <p className="rounded-full bg-[#1ed9ff]/15 px-3 py-1 text-xs font-medium text-[#9fe9ff]">
            Version {data?.version ?? "…"}
          </p>
        </div>
      </div>

      <RowGroup>
        <ExternalRow href={LINKS.help} icon="?" title="Help" detail="Documentation on GitHub" />
        <ExternalRow href={LINKS.feedback} icon="✉" title="Send feedback" detail="GitHub Issues" />
      </RowGroup>

      <RowGroup>
        <ExternalRow href={LINKS.website} icon="◎" title="Website" detail={websiteHost} />
        <ExternalRow href={LINKS.privacy} icon="⛨" title="Privacy policy" />
      </RowGroup>

      <p className="text-center text-xs text-muted">
        Open source under the{" "}
        <a href={LINKS.license} target="_blank" rel="noopener noreferrer" className="underline">
          MIT License
        </a>
        .
      </p>
    </section>
  );
}
