/// <reference types="vitest/config" />
import { defineConfig, searchForWorkspaceRoot } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { thirdPartyLicenses } from "./scripts/licenses.mjs";

// Node's process, typed here only for what this file reads.
declare const process: { env: Record<string, string | undefined>; cwd(): string };

export default defineConfig({
  plugins: [react(), tailwindcss(), thirdPartyLicenses()],
  build: {
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
    // The server's CSP has no data: for fonts (default-src 'self'): never
    // inline the bundled font files, however small.
    assetsInlineLimit: (file) => (/\.(woff2?|ttf|otf)$/.test(file) ? false : undefined),
    rolldownOptions: {
      output: {
        // React itself (react-dom alone is ~200 kB) in its own long-cached
        // chunk; it changes far less often than the app. Pages are split per
        // route (src/lazyPage.ts).
        codeSplitting: {
          groups: [{ name: "react", test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/ }],
        },
      },
    },
  },
  server: {
    // The About page bundles the repository's LICENSE (?raw); allow that one
    // file outside web/, nothing else of the repository.
    fs: { allow: [searchForWorkspaceRoot(process.cwd()), "../LICENSE"] },
    // BOXSHIP_API points the dev server at another BoxShip (the screenshot rig runs on :18080).
    proxy: { "/api": { target: process.env.BOXSHIP_API ?? "http://localhost:8080", ws: true } },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test-setup.ts"],
    globals: false,
    css: false,
  },
});
