// Branding API (Milestone 5, Area B4): GET /api/branding (public), PUT
// /api/branding, PUT/DELETE /api/branding/logo|favicon. The type is Branding
// in types.ts.
import { api, send } from "./client";
import type { Branding } from "./types";

export type BrandingImageKind = "logo" | "favicon";

/** The text an admin sets; "" for appName or accentColor means the built-in value. */
export interface BrandingText {
  appName: string;
  loginBanner: string;
  accentColor: string;
}

export interface BrandingImage {
  url: string;
  width: number;
  height: number;
}

export const brandingKey = ["branding"] as const;

/** Upload limits (the server checks them again). */
export const BRANDING_LIMITS: Record<BrandingImageKind, { maxBytes: number; minSide: number; maxSide: number; square: boolean }> = {
  logo: { maxBytes: 1 << 20, minSide: 16, maxSide: 1024, square: false },
  favicon: { maxBytes: 256 << 10, minSide: 16, maxSide: 256, square: true },
};

export const MAX_APP_NAME = 40;
export const MAX_LOGIN_BANNER = 500;
export const MAX_BANNER_LINES = 10;

export const fetchBranding = () => api.get<Branding>("/branding");

export const saveBrandingText = (t: BrandingText) => api.put<Branding>("/branding", t);

/** Sends the file as the raw body with its type (image/png or image/jpeg; the server checks the bytes agree). */
export async function uploadBrandingImage(kind: BrandingImageKind, file: Blob, type: string): Promise<BrandingImage> {
  const res = await send("PUT", `/branding/${kind}`, { body: file, headers: { "Content-Type": type } });
  return (await res.json()) as BrandingImage;
}

export const deleteBrandingImage = (kind: BrandingImageKind) => api.del(`/branding/${kind}`);
