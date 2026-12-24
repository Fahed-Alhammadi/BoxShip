import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  BookOpen,
  Check,
  CodeXml,
  Globe,
  Library,
  MessageSquare,
  Newspaper,
  Scale,
  ShieldCheck,
} from "lucide-react";
import { api } from "../api/client";
import { Logo, MARK_SRC_SET } from "../components/Logo";
import { LinkRow, RowSection, SettingsHeader } from "../components/SettingsList";
import { APP_NAME, COPYRIGHT, DEVELOPER, LINKS, releaseNotesUrl } from "../config";

interface Health {
  status: string;
  version: string;
}

export function AboutPage() {
  const { data } = useQuery({
    queryKey: ["health"],
    queryFn: () => api.get<Health>("/health"),
  });
  const version = data?.version;

  return (
    // Narrower than the other pages, and centred: the layout every app's About page has.
    <section className="mx-auto w-full max-w-[40rem] space-y-6">
      <SettingsHeader title={`About ${APP_NAME}`} />

      {/* Brand panel: the one bold element. Its height follows the content. */}
      <div
        className="relative overflow-hidden rounded-3xl px-6 py-7 text-center text-white"
        style={{ background: "linear-gradient(135deg, #09224a 0%, #0e2d59 45%, #015ad0 100%)" }}
      >
        {/* Motif: the ship mark as a large, faint white silhouette. */}
        <img
          src="/boxship-mark-512.png"
          srcSet={MARK_SRC_SET}
          sizes="240px"
          alt=""
          aria-hidden="true"
          width={240}
          height={240}
          className="pointer-events-none absolute -right-12 -bottom-14 opacity-[0.06] brightness-0 invert select-none"
          draggable={false}
        />
        <div className="relative flex flex-col items-center gap-2">
          <Logo size={72} className="shadow-[0_8px_24px_rgba(0,0,0,0.35)]" />
          <p className="mt-1 text-3xl leading-tight font-bold tracking-tight">{APP_NAME}</p>
          <VersionCapsule version={version} />
          <p className="text-xs text-white/70">Developed by {DEVELOPER}</p>
        </div>
      </div>

      <RowSection title="Support">
        <LinkRow href={LINKS.help} icon={<BookOpen />} title="Help and documentation" />
        <LinkRow href={LINKS.feedback} icon={<MessageSquare />} title="Send feedback" />
      </RowSection>

      <RowSection title="Project">
        <LinkRow href={LINKS.website} icon={<Globe />} title="Official website" />
        <LinkRow href={LINKS.source} icon={<CodeXml />} title="Source code" />
        <LinkRow href={releaseNotesUrl(version)} icon={<Newspaper />} title="What's new" />
      </RowSection>

      <RowSection title="Legal">
        <LinkRow href={LINKS.privacy} icon={<ShieldCheck />} title="Privacy policy" />
        <LinkRow to="/settings/about/license" icon={<Scale />} title="Software license" detail="MIT" />
        <LinkRow to="/settings/about/licenses" icon={<Library />} title="Third-party licenses" />
      </RowSection>

      <p className="pt-1 pb-2 text-center text-xs text-muted">{COPYRIGHT}</p>
    </section>
  );
}

/** "Version X.Y.Z" in a capsule; a click copies the number and says so. */
function VersionCapsule({ version }: { version: string | undefined }) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  async function copy() {
    if (!version || !(await copyText(version))) return;
    setCopied(true);
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setCopied(false), 1800);
  }

  return (
    <>
      <button
        type="button"
        onClick={copy}
        disabled={!version}
        title="Copy the version number"
        className="mt-0.5 inline-flex min-h-10 cursor-pointer items-center gap-1.5 rounded-full bg-[#1ed9ff]/15 px-3 text-xs font-medium text-[#9fe9ff] tabular-nums ring-1 ring-[#1ed9ff]/25 transition-colors hover:bg-[#1ed9ff]/25 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[#9fe9ff]"
      >
        {copied && <Check aria-hidden="true" className="size-3.5" />}
        {copied ? "Copied" : `Version ${version ?? "…"}`}
      </button>
      <span role="status" className="sr-only">
        {copied ? `Version ${version} copied` : ""}
      </span>
    </>
  );
}

/**
 * Copies text. The Clipboard API exists only on HTTPS and localhost; a
 * self-hosted install on plain HTTP in a LAN falls back to a selected
 * textarea and the copy command.
 */
async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fall through to the fallback
  }
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("readonly", "");
  area.style.position = "fixed";
  area.style.opacity = "0";
  document.body.appendChild(area);
  area.select();
  try {
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    area.remove();
  }
}
