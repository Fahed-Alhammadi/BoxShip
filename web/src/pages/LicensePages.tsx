import { useQuery } from "@tanstack/react-query";
import licenseText from "../../../LICENSE?raw";
import { SettingsHeader, settingsPage } from "../components/SettingsList";
import { panelClass, SkeletonLines } from "../components/ui";

const aboutParent = { to: "/settings/about", label: "About" };
const textClass =
  "overflow-x-auto bg-bg p-4 font-mono text-code leading-relaxed whitespace-pre-wrap text-fg [overflow-wrap:anywhere]";

/** BoxShip's own license, bundled into the page so it reads without a connection. */
export function LicensePage() {
  return (
    <section className={settingsPage.narrow}>
      <SettingsHeader title="Software license" parent={aboutParent} />
      <div className={`${panelClass} p-4 text-sm leading-relaxed`}>
        <div className="max-w-prose space-y-3">
          {paragraphs(licenseText).map((p, i) => (
            <p key={i} className={i === 0 ? "font-semibold" : ""}>
              {p}
            </p>
          ))}
        </div>
      </div>
    </section>
  );
}

/** The file's paragraphs, each with its hard line breaks joined. */
function paragraphs(text: string): string[] {
  return text
    .trim()
    .split(/\n\s*\n/)
    .map((p) => p.replace(/\s*\n\s*/g, " "));
}

/**
 * The license texts of the code BoxShip ships: the npm packages in the web
 * interface (written by the Vite build) and the Go modules in the server
 * (written by the image build). Both are files next to the web interface.
 */
export function ThirdPartyLicensesPage() {
  const web = useLicenseFile("web");
  const server = useLicenseFile("go");
  return (
    <section className={settingsPage.wide}>
      <SettingsHeader
        title="Third-party licenses"
        parent={aboutParent}
        description="BoxShip is built with open-source software. These are the notices their licenses ask to be shown."
      />
      <LicenseFile title="Web interface" file={web} />
      <LicenseFile title="Server" file={server} />
    </section>
  );
}

function useLicenseFile(name: "web" | "go") {
  return useQuery({
    queryKey: ["licenses", name],
    staleTime: Infinity,
    retry: false,
    queryFn: async () => {
      const res = await fetch(`/licenses/${name}.txt`);
      const type = res.headers.get("Content-Type") ?? "";
      // The UI answers unknown paths with index.html: only a text file counts.
      if (!res.ok || !type.startsWith("text/plain")) return null;
      return res.text();
    },
  });
}

function LicenseFile({ title, file }: { title: string; file: ReturnType<typeof useLicenseFile> }) {
  return (
    <section aria-label={title}>
      <h2 className="mb-2 text-base font-semibold">{title}</h2>
      {file.isPending ? (
        <SkeletonLines className={panelClass} />
      ) : file.data ? (
        <pre className={`${panelClass} ${textClass} max-h-[70vh] overflow-y-auto`} tabIndex={0}>
          {file.data.trim()}
        </pre>
      ) : (
        <p className={`${panelClass} px-4 py-3 text-sm text-muted`}>
          This build does not include them. Builds from the published image do.
        </p>
      )}
    </section>
  );
}
