// Vite plugin: writes the license texts the About page shows.
//
//   licenses/web.txt  every npm package that ends up in the built UI, with
//                     its version, license name and license file
//
// The Go side (licenses/go.txt) is written by scripts/notices in the image
// build. BoxShip's own LICENSE is bundled into the page itself (?raw import).
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const licenseFile = /^(licen[cs]e|copying|notice)(\.[a-z]+)?$/i;

/** The package folder of a module inside node_modules, or null. */
function packageRoot(id) {
  // Vite and Rolldown give module ids with "/" on every platform.
  const clean = id.replace(/^\0/, "").split("?")[0].replaceAll("\\", "/");
  const marker = "/node_modules/";
  const at = clean.lastIndexOf(marker);
  if (at < 0) return null;
  const rest = clean.slice(at + marker.length).split("/");
  const parts = rest[0].startsWith("@") ? rest.slice(0, 2) : rest.slice(0, 1);
  return join(clean.slice(0, at + marker.length), ...parts);
}

function describe(root) {
  const pkg = JSON.parse(readFileSync(join(root, "package.json"), "utf8"));
  const files = readdirSync(root)
    .filter((f) => licenseFile.test(f))
    .sort();
  const texts = files.map((f) => readFileSync(join(root, f), "utf8").trim());
  const license = typeof pkg.license === "string" ? pkg.license : (pkg.license?.type ?? "see the package");
  return { name: pkg.name, version: pkg.version, license, texts };
}

export function thirdPartyLicenses() {
  let root = process.cwd();
  return {
    name: "boxship-licenses",
    apply: "build",
    configResolved(config) {
      root = config.root;
    },
    generateBundle(_options, bundle) {
      const ids = new Set(this.getModuleIds?.() ?? []);
      for (const item of Object.values(bundle)) {
        if (item.type === "chunk") for (const id of item.moduleIds ?? []) ids.add(id);
        // Files CSS pulls in (the fonts) are assets, not modules: their
        // original names, relative to the root, say which package they came from.
        if (item.type === "asset") {
          for (const name of [...(item.originalFileNames ?? []), item.originalFileName ?? ""]) {
            if (name) ids.add(join(root, name));
          }
        }
      }
      const roots = new Set();
      for (const id of ids) {
        const root = packageRoot(id);
        if (root && existsSync(join(root, "package.json"))) roots.add(root);
      }
      const packages = [...roots].map(describe).sort((a, b) => a.name.localeCompare(b.name));
      if (packages.length === 0) this.error("no npm packages found in the bundle");

      const out = packages.map((p) => {
        const head = `${p.name} ${p.version}\nLicense: ${p.license}`;
        const body = p.texts.length ? p.texts.join("\n\n") : "(The package ships no license file.)";
        return `${head}\n\n${body}`;
      });
      this.emitFile({
        type: "asset",
        fileName: "licenses/web.txt",
        source: `Web interface: ${packages.length} packages\n\n${"=".repeat(72)}\n\n${out.join(`\n\n${"=".repeat(72)}\n\n`)}\n`,
      });
    },
  };
}
