import { useQuery } from "@tanstack/react-query";
import { CircleHelp, Globe, MessageSquare, ShieldCheck } from "lucide-react";
import { api } from "../api/client";
import { Logo, MARK_SRC_SET } from "../components/Logo";
import { ExternalRow, RowGroup, settingsPage } from "../components/SettingsList";
import { BackLink } from "../components/ui";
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
    <section className={settingsPage.narrow}>
      <BackLink to="/settings">Settings</BackLink>
      <h1 className="sr-only">About {APP_NAME}</h1>

      {/* Brand panel: the one bold element. */}
      <div
        className="relative overflow-hidden rounded-xl px-6 py-11 text-center text-white shadow-sm"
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
        <div className="relative flex flex-col items-center gap-2.5">
          <Logo size={84} className="shadow-[0_10px_30px_rgba(0,0,0,0.35)]" />
          <p className="mt-1 text-[30px] leading-tight font-bold tracking-tight">{APP_NAME}</p>
          <p className="text-xs text-white/75">{COPYRIGHT}</p>
          <p className="mt-1 rounded-full bg-[#1ed9ff]/15 px-3 py-1 text-xs font-medium text-[#9fe9ff] tabular-nums ring-1 ring-[#1ed9ff]/25">
            Version {data?.version ?? "…"}
          </p>
        </div>
      </div>

      <RowGroup>
        <ExternalRow href={LINKS.help} icon={<CircleHelp />} title="Help" detail="Documentation on GitHub" />
        <ExternalRow href={LINKS.feedback} icon={<MessageSquare />} title="Send feedback" detail="GitHub Issues" />
      </RowGroup>

      <RowGroup>
        <ExternalRow href={LINKS.website} icon={<Globe />} title="Website" detail={websiteHost} />
        <ExternalRow href={LINKS.privacy} icon={<ShieldCheck />} title="Privacy policy" />
      </RowGroup>

      <p className="pt-1 text-center text-xs text-muted">
        Open source under the{" "}
        <a
          href={LINKS.license}
          target="_blank"
          rel="noopener noreferrer"
          className="underline decoration-line-strong underline-offset-2 hover:text-accent hover:decoration-accent"
        >
          MIT License
        </a>
        .
      </p>
    </section>
  );
}
