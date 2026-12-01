import { createContext, useContext } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { Branding } from "../api/types";
import { APP_NAME } from "../config";
import { isHexColor } from "./accent";

/** BoxShip's own branding: the default until /api/branding answers, and after a reset. */
export const BUILTIN_BRANDING: Branding = {
  appName: APP_NAME,
  loginBanner: "",
  accentColor: "",
  logo: null,
  favicon: null,
};

/** Provided by BrandingProvider; the built-in branding without a provider (tests). */
export const BrandingContext = createContext<Branding>(BUILTIN_BRANDING);

/**
 * The current branding (app name, login banner, accent colour, logo,
 * favicon). Plain text only: render appName and loginBanner as text nodes.
 * The About page does not use it: it always says BoxShip.
 */
export function useBranding(): Branding {
  return useContext(BrandingContext);
}

/**
 * The query client that holds the branding. BrandingProvider keeps it apart
 * from the app's client because signing out (or a 401 on the login page)
 * clears that one, which would drop the branding the login page shows.
 */
export const BrandingQueryClientContext = createContext<QueryClient | null>(null);

/** The branding's query client: BrandingProvider's own, else the app's (tests without a provider). */
export function useBrandingQueryClient(): QueryClient {
  const own = useContext(BrandingQueryClientContext);
  const app = useQueryClient();
  return own ?? app;
}

const IMAGE_URL = /^\/api\/branding\/(logo|favicon)(\?v=[0-9a-f]{64})?$/;

function positive(n: unknown): n is number {
  return typeof n === "number" && Number.isFinite(n) && n > 0;
}

/**
 * Takes a /api/branding answer and keeps only well-formed values (the
 * built-in ones otherwise): images only from the server's own branding
 * paths, the accent only as #rrggbb.
 */
export function normalizeBranding(raw: Partial<Branding> | null | undefined): Branding {
  const r = raw ?? {};
  const appName = typeof r.appName === "string" && r.appName.trim() !== "" ? r.appName : BUILTIN_BRANDING.appName;
  const loginBanner = typeof r.loginBanner === "string" ? r.loginBanner : "";
  const accentColor = typeof r.accentColor === "string" && isHexColor(r.accentColor) ? r.accentColor.toLowerCase() : "";
  const logo =
    r.logo && typeof r.logo.url === "string" && IMAGE_URL.test(r.logo.url) && positive(r.logo.width) && positive(r.logo.height)
      ? { url: r.logo.url, width: r.logo.width, height: r.logo.height }
      : null;
  const favicon = r.favicon && typeof r.favicon.url === "string" && IMAGE_URL.test(r.favicon.url) ? { url: r.favicon.url } : null;
  return { appName, loginBanner, accentColor, logo, favicon };
}
