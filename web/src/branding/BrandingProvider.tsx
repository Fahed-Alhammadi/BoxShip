import { useEffect, useMemo, useState, type ReactNode } from "react";
import { QueryClient, useQuery } from "@tanstack/react-query";
import { brandingKey, fetchBranding } from "../api/branding";
import type { Branding } from "../api/types";
import { setTabApp } from "../tabTitle";
import { accentCss } from "./accent";
import { BUILTIN_BRANDING, BrandingContext, BrandingQueryClientContext, normalizeBranding } from "./useBranding";

/** The built-in favicon (index.html; a PNG like custom favicons). */
export const BUILTIN_FAVICON = "/favicon-32.png";

const STYLE_ID = "bs-branding-accent";

/**
 * Applies the branding to the document: the tab title, the favicon and the
 * accent colour variables for both themes. Applying the built-in branding
 * puts every default back.
 */
export function applyBranding(b: Branding): void {
  setTabApp(b.appName);

  // index.html has one icon link per size (favicon-32, favicon-16). A
  // custom favicon replaces every one; the built-in branding puts each
  // link's own file back (kept in data-builtin).
  const links = Array.from(document.head.querySelectorAll<HTMLLinkElement>('link[rel~="icon"]'));
  if (links.length === 0) {
    const link = document.createElement("link");
    link.rel = "icon";
    link.setAttribute("href", BUILTIN_FAVICON);
    document.head.appendChild(link);
    links.push(link);
  }
  for (const link of links) {
    const builtin = (link.dataset.builtin ??= link.getAttribute("href") ?? BUILTIN_FAVICON);
    link.type = "image/png";
    link.href = b.favicon ? b.favicon.url : builtin;
  }

  const css = accentCss(b.accentColor);
  let style = document.getElementById(STYLE_ID);
  if (!css) {
    style?.remove();
    return;
  }
  if (!style) {
    style = document.createElement("style");
    style.id = STYLE_ID;
    document.head.appendChild(style);
  }
  // Built only from a checked #rrggbb value, so it cannot carry other CSS.
  style.textContent = css;
}

/**
 * Provides the branding to the whole app; main.tsx wraps the app in it,
 * inside QueryClientProvider. It fetches /api/branding into its own query
 * client (see BrandingQueryClientContext), refetching on focus and after 5
 * minutes, and applies it to the document.
 */
export function BrandingProvider({ children }: { children: ReactNode }) {
  const [client] = useState(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: {
            retry: 1,
            staleTime: 5 * 60_000,
            refetchOnWindowFocus: true,
          },
        },
      }),
  );
  // Like QueryClientProvider: follow window focus and the network.
  useEffect(() => {
    client.mount();
    return () => client.unmount();
  }, [client]);

  const { data } = useQuery({ queryKey: brandingKey, queryFn: fetchBranding }, client);
  const branding = useMemo(() => (data ? normalizeBranding(data) : BUILTIN_BRANDING), [data]);

  useEffect(() => applyBranding(branding), [branding]);

  return (
    <BrandingQueryClientContext.Provider value={client}>
      <BrandingContext.Provider value={branding}>{children}</BrandingContext.Provider>
    </BrandingQueryClientContext.Provider>
  );
}
