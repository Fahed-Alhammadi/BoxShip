import { useEffect, useId, useRef, useState, type CSSProperties, type FormEvent } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { ApiError } from "../../api/client";
import {
  BRANDING_LIMITS,
  MAX_APP_NAME,
  MAX_BANNER_LINES,
  MAX_LOGIN_BANNER,
  brandingKey,
  deleteBrandingImage,
  fetchBranding,
  saveBrandingText,
  uploadBrandingImage,
  type BrandingImageKind,
  type BrandingText,
} from "../../api/branding";
import type { Branding } from "../../api/types";
import { useAuth } from "../../auth/context";
import { accentVars, contrast, isHexColor, lowContrastThemes, SURFACE } from "../../branding/accent";
import { BUILTIN_FAVICON } from "../../branding/BrandingProvider";
import { readImageFile } from "../../branding/imageFile";
import { normalizeBranding, useBrandingQueryClient } from "../../branding/useBranding";
import { BrandMark } from "../../components/BrandMark";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { Logo } from "../../components/Logo";
import { Button, ErrorBanner, inputClass } from "../../components/ui";
import { APP_NAME } from "../../config";
import { LoginHeader } from "../LoginPage";

/** The built-in accent (index.css), shown in the colour picker when none is set. */
const DEFAULT_ACCENT = "#015ad0";

/** /settings/branding (admin): app name, accent colour, login banner, logo and favicon. */
export function BrandingPage() {
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  return (
    <section className="mx-auto max-w-5xl space-y-4">
      <div className="flex items-center gap-2">
        <Link to="/settings" className="text-sm text-muted hover:text-fg">
          Settings
        </Link>
        <span aria-hidden="true" className="text-muted">
          /
        </span>
        <h1 className="text-lg font-semibold">Branding</h1>
      </div>
      {isAdmin ? <BrandingEditor /> : <p className="text-sm text-muted">Only administrators can change the branding.</p>}
    </section>
  );
}

function BrandingEditor() {
  const client = useBrandingQueryClient();
  const { data, error, isPending } = useQuery({ queryKey: brandingKey, queryFn: fetchBranding, staleTime: 0 }, client);
  if (isPending) return <p className="text-sm text-muted">Loading…</p>;
  if (error) return <ErrorBanner>{error.message}</ErrorBanner>;
  return <BrandingForm saved={normalizeBranding(data)} />;
}

function toText(b: Branding): BrandingText {
  return { appName: b.appName, loginBanner: b.loginBanner, accentColor: b.accentColor };
}

/** A chosen image waiting to be uploaded. */
interface Pending {
  file: File;
  type: string;
  dataUrl: string;
  width: number;
  height: number;
}

function BrandingForm({ saved }: { saved: Branding }) {
  const queryClient = useBrandingQueryClient();
  const [form, setForm] = useState<BrandingText>(() => toText(saved));
  const [fieldError, setFieldError] = useState<{ field: string; message: string } | null>(null);
  const [toast, setToast] = useState<string | null>(null);
  const [confirmReset, setConfirmReset] = useState(false);
  const [pending, setPending] = useState<Record<BrandingImageKind, Pending | null>>({ logo: null, favicon: null });
  const nameId = useId();
  const colourId = useId();
  const hexId = useId();
  const bannerId = useId();

  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(() => setToast(null), 3000);
    return () => clearTimeout(t);
  }, [toast]);

  const refresh = () => queryClient.invalidateQueries({ queryKey: brandingKey });

  const save = useMutation({
    mutationFn: saveBrandingText,
    onSuccess: (res) => {
      const next = normalizeBranding(res);
      queryClient.setQueryData(brandingKey, next);
      setForm(toText(next));
      setToast("Branding saved.");
    },
    onError: (err) => {
      if (err instanceof ApiError && err.field) setFieldError({ field: err.field, message: err.message });
    },
  });

  const reset = useMutation({
    mutationFn: async () => {
      await saveBrandingText({ appName: "", loginBanner: "", accentColor: "" });
      await deleteBrandingImage("logo");
      await deleteBrandingImage("favicon");
    },
    onSettled: () => refresh(),
    onSuccess: () => {
      setForm({ appName: APP_NAME, loginBanner: "", accentColor: "" });
      setPending({ logo: null, favicon: null });
      setFieldError(null);
      setToast("Branding reset to BoxShip.");
    },
  });

  const set = (k: keyof BrandingText, v: string) => {
    setForm((f) => ({ ...f, [k]: v }));
    setFieldError(null);
  };

  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate({ ...form, appName: form.appName.trim(), accentColor: form.accentColor.trim() });
  }

  const errorFor = (k: string) => (fieldError?.field === k ? fieldError.message : undefined);
  const generalError = save.error && !(save.error instanceof ApiError && save.error.field) ? save.error.message : null;
  const accentValid = form.accentColor === "" || isHexColor(form.accentColor);
  const weak = lowContrastThemes(form.accentColor);
  const bannerLines = form.loginBanner === "" ? 0 : form.loginBanner.split("\n").length;

  // What the preview shows: the form's text and the chosen or saved images.
  const preview: Branding = {
    appName: form.appName.trim() || APP_NAME,
    loginBanner: form.loginBanner.trim(),
    accentColor: accentValid ? form.accentColor.toLowerCase() : "",
    logo: pending.logo ? { url: pending.logo.dataUrl, width: pending.logo.width, height: pending.logo.height } : saved.logo,
    favicon: pending.favicon ? { url: pending.favicon.dataUrl } : saved.favicon,
  };

  return (
    <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,22rem)]">
      <div className="space-y-4">
        <form onSubmit={submit} className="space-y-4" noValidate>
          {generalError && <ErrorBanner>{generalError}</ErrorBanner>}
          <fieldset className="space-y-4 rounded-xl border border-line bg-surface p-4">
            <legend className="px-1 text-sm font-semibold">Name and colour</legend>
            <div className="space-y-1">
              <label htmlFor={nameId} className="block text-sm font-medium">
                App name
              </label>
              <input
                id={nameId}
                className={`${inputClass} w-full`}
                value={form.appName}
                maxLength={MAX_APP_NAME * 2}
                placeholder={APP_NAME}
                autoComplete="off"
                aria-invalid={errorFor("appName") ? true : undefined}
                aria-describedby={`${nameId}-hint`}
                onChange={(e) => set("appName", e.target.value)}
              />
              <p id={`${nameId}-hint`} className="text-xs text-muted">
                Shown in the header, on the login page and in the browser tab. Up to {MAX_APP_NAME} characters. The About
                page always names {APP_NAME}.
              </p>
              {errorFor("appName") && <p className="text-xs text-bad">{errorFor("appName")}</p>}
            </div>
            <div className="space-y-1">
              <label htmlFor={hexId} className="block text-sm font-medium">
                Accent colour
              </label>
              <div className="flex flex-wrap items-center gap-2">
                <input
                  id={colourId}
                  type="color"
                  aria-label="Pick the accent colour"
                  className="h-8 w-10 cursor-pointer rounded-md border border-line bg-surface p-0.5"
                  value={isHexColor(form.accentColor) ? form.accentColor.toLowerCase() : DEFAULT_ACCENT}
                  onChange={(e) => set("accentColor", e.target.value)}
                />
                <input
                  id={hexId}
                  className={`${inputClass} w-32 font-mono`}
                  value={form.accentColor}
                  placeholder={`${DEFAULT_ACCENT}`}
                  maxLength={7}
                  spellCheck={false}
                  autoComplete="off"
                  aria-invalid={errorFor("accentColor") || !accentValid ? true : undefined}
                  aria-describedby={`${hexId}-hint`}
                  onChange={(e) => set("accentColor", e.target.value.trim())}
                />
                {form.accentColor !== "" && <Button onClick={() => set("accentColor", "")}>Use the default</Button>}
              </div>
              <p id={`${hexId}-hint`} className="text-xs text-muted">
                Buttons, links and focus outlines. Written as #rrggbb; empty uses the default blue. A lighter shade is used
                in dark mode.
              </p>
              {!accentValid && <p className="text-xs text-bad">Write the colour as # and six hex digits, like #015ad0.</p>}
              {weak.length > 0 && (
                <p role="status" className="rounded-md bg-warn-bg px-2 py-1 text-xs text-warn">
                  ▮▮ Low contrast: this colour is hard to see on {weak.join(" and ")} backgrounds (
                  {weak.map((t) => `${contrastAgainst(form.accentColor, t).toFixed(1)}:1`).join(", ")}; at least 3:1 is
                  recommended).
                </p>
              )}
              {errorFor("accentColor") && <p className="text-xs text-bad">{errorFor("accentColor")}</p>}
            </div>
          </fieldset>
          <fieldset className="space-y-4 rounded-xl border border-line bg-surface p-4">
            <legend className="px-1 text-sm font-semibold">Login page</legend>
            <div className="space-y-1">
              <label htmlFor={bannerId} className="block text-sm font-medium">
                Banner
              </label>
              <textarea
                id={bannerId}
                rows={4}
                className={`${inputClass} w-full`}
                value={form.loginBanner}
                placeholder="For example: Authorised use only. Contact IT on extension 4242."
                aria-invalid={errorFor("loginBanner") ? true : undefined}
                aria-describedby={`${bannerId}-hint`}
                onChange={(e) => set("loginBanner", e.target.value)}
              />
              <p id={`${bannerId}-hint`} className="flex justify-between gap-2 text-xs text-muted">
                <span>Plain text above the sign-in form; links and formatting are not supported.</span>
                <span
                  className={
                    form.loginBanner.length > MAX_LOGIN_BANNER || bannerLines > MAX_BANNER_LINES ? "text-bad" : undefined
                  }
                >
                  {form.loginBanner.length}/{MAX_LOGIN_BANNER} · {bannerLines}/{MAX_BANNER_LINES} lines
                </span>
              </p>
              {errorFor("loginBanner") && <p className="text-xs text-bad">{errorFor("loginBanner")}</p>}
            </div>
          </fieldset>
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" variant="primary" className="px-3 py-1.5 text-sm" disabled={save.isPending || !accentValid}>
              Save
            </Button>
            {toast && (
              <span role="status" className="text-sm text-ok">
                {toast}
              </span>
            )}
          </div>
        </form>

        <fieldset className="space-y-4 rounded-xl border border-line bg-surface p-4">
          <legend className="px-1 text-sm font-semibold">Images</legend>
          <ImageField
            kind="logo"
            label="Logo"
            current={saved.logo ? { url: saved.logo.url, width: saved.logo.width, height: saved.logo.height } : null}
            pending={pending.logo}
            onPending={(p) => setPending((s) => ({ ...s, logo: p }))}
            onChanged={refresh}
          />
          <ImageField
            kind="favicon"
            label="Browser tab icon"
            current={saved.favicon ? { url: saved.favicon.url, width: 32, height: 32 } : null}
            pending={pending.favicon}
            onPending={(p) => setPending((s) => ({ ...s, favicon: p }))}
            onChanged={refresh}
          />
        </fieldset>

        <fieldset className="space-y-2 rounded-xl border border-line bg-surface p-4">
          <legend className="px-1 text-sm font-semibold">Reset</legend>
          <p className="text-sm text-muted">Clears the name, colour and banner and removes both images.</p>
          <Button variant="danger" disabled={reset.isPending} onClick={() => setConfirmReset(true)}>
            Reset to {APP_NAME}
          </Button>
          {reset.error && <ErrorBanner>{reset.error.message}</ErrorBanner>}
        </fieldset>
        {confirmReset && (
          <ConfirmDialog
            title={`Reset to ${APP_NAME}?`}
            confirmLabel="Reset"
            danger
            onCancel={() => setConfirmReset(false)}
            onConfirm={() => {
              setConfirmReset(false);
              reset.mutate();
            }}
          >
            <p>The name, accent colour, login banner, logo and browser tab icon go back to {APP_NAME}&apos;s own.</p>
          </ConfirmDialog>
        )}
      </div>

      <BrandingPreview branding={preview} />
    </div>
  );
}

function contrastAgainst(hex: string, theme: "light" | "dark"): number {
  const v = accentVars(hex);
  return contrast(theme === "light" ? v.light.accent : v.dark.accent, SURFACE[theme]);
}

const ACCEPT = "image/png,image/jpeg";

const NOT_PNG_OR_JPEG = "Use a PNG or JPEG image (SVG is not accepted because it can contain scripts).";

/** Client-side checks before an upload (the server checks again and decides). */
export function checkImageFile(kind: BrandingImageKind, size: number, w: number, h: number): string | null {
  const lim = BRANDING_LIMITS[kind];
  if (size > lim.maxBytes) return `The image is too large: the limit is ${lim.maxBytes >> 10} KiB.`;
  if (w < lim.minSide || h < lim.minSide || w > lim.maxSide || h > lim.maxSide) {
    return `The image must be ${lim.minSide} to ${lim.maxSide} pixels on each side (this one is ${w} × ${h}).`;
  }
  if (lim.square && w !== h) return `The image must be square (this one is ${w} × ${h}).`;
  return null;
}

function ImageField({
  kind,
  label,
  current,
  pending,
  onPending,
  onChanged,
}: {
  kind: BrandingImageKind;
  label: string;
  current: { url: string; width: number; height: number } | null;
  pending: Pending | null;
  onPending: (p: Pending | null) => void;
  onChanged: () => void;
}) {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [error, setError] = useState<string | null>(null);
  const lim = BRANDING_LIMITS[kind];

  const upload = useMutation({
    mutationFn: (p: Pending) => uploadBrandingImage(kind, p.file, p.type),
    onSuccess: () => {
      onPending(null);
      onChanged();
    },
    onError: (err) => setError(err.message),
  });
  const remove = useMutation({
    mutationFn: () => deleteBrandingImage(kind),
    onSuccess: onChanged,
    onError: (err) => setError(err.message),
  });

  async function choose(file: File | undefined) {
    setError(null);
    if (input.current) input.current.value = "";
    if (!file) return;
    if (file.size > lim.maxBytes) {
      setError(`The image is too large: the limit is ${lim.maxBytes >> 10} KiB.`);
      return;
    }
    try {
      const info = await readImageFile(file);
      if (!info) {
        setError(NOT_PNG_OR_JPEG);
        return;
      }
      const bad = checkImageFile(kind, file.size, info.width, info.height);
      if (bad) {
        setError(bad);
        return;
      }
      onPending({ file, type: info.type, dataUrl: info.dataUrl, width: info.width, height: info.height });
    } catch (e) {
      setError(e instanceof Error ? e.message : "could not read the file");
    }
  }

  const shown = pending ? { url: pending.dataUrl, width: pending.width, height: pending.height } : current;
  const box = kind === "logo" ? 48 : 32;
  const busy = upload.isPending || remove.isPending;

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-3">
        <div
          className="flex h-16 w-28 shrink-0 items-center justify-center rounded-lg border border-dashed border-line bg-bg"
          aria-label={`${label} preview`}
          role="img"
        >
          {shown ? (
            kind === "logo" ? (
              <BrandMark size={box} logo={shown} />
            ) : (
              <img src={shown.url} alt="" width={box} height={box} />
            )
          ) : kind === "logo" ? (
            <Logo size={box} />
          ) : (
            <img src={BUILTIN_FAVICON} alt="" width={box} height={box} />
          )}
        </div>
        <div className="min-w-0 flex-1 space-y-1">
          <p className="text-sm font-medium">
            <label htmlFor={id}>{label}</label>
            {pending ? (
              <span className="ml-2 text-xs font-normal text-warn">not uploaded yet</span>
            ) : !current ? (
              <span className="ml-2 text-xs font-normal text-muted">built-in</span>
            ) : null}
          </p>
          <p id={`${id}-hint`} className="text-xs text-muted">
            PNG or JPEG, {lim.square ? "square, " : ""}
            {lim.minSide}–{lim.maxSide} pixels{lim.square ? "" : " on each side"}, up to {lim.maxBytes >> 10} KiB. Stored as
            PNG. SVG is not accepted.
          </p>
          <div className="flex flex-wrap gap-2">
            <input
              ref={input}
              id={id}
              type="file"
              accept={ACCEPT}
              className="sr-only"
              aria-describedby={`${id}-hint`}
              onChange={(e) => void choose(e.target.files?.[0])}
            />
            {pending ? (
              <>
                <Button variant="primary" disabled={busy} onClick={() => upload.mutate(pending)}>
                  Upload
                </Button>
                <Button disabled={busy} onClick={() => onPending(null)}>
                  Cancel
                </Button>
              </>
            ) : (
              <>
                <Button disabled={busy} onClick={() => input.current?.click()}>
                  Choose image…
                </Button>
                {current && (
                  <Button variant="danger" disabled={busy} onClick={() => remove.mutate()}>
                    Remove
                  </Button>
                )}
              </>
            )}
          </div>
        </div>
      </div>
      {error && (
        <p role="alert" className="text-xs text-bad">
          {error}
        </p>
      )}
    </div>
  );
}

/** The light theme's base colours (index.css :root), for the light preview inside a dark page. */
const LIGHT_BASE = {
  "--bg": "#f6f7f9",
  "--surface": "#ffffff",
  "--fg": "#16181d",
  "--muted": "#5b6270",
  "--line": "#dde1e8",
  "--accent": "#015ad0",
  "--accent-fg": "#ffffff",
};

function previewStyle(theme: "light" | "dark", accent: string): CSSProperties {
  const base: Record<string, string> = theme === "light" ? { ...LIGHT_BASE } : {};
  if (isHexColor(accent)) {
    const v = accentVars(accent)[theme];
    base["--accent"] = v.accent;
    base["--accent-fg"] = v.fg;
  }
  return { ...base, colorScheme: theme } as CSSProperties;
}

function BrandingPreview({ branding }: { branding: Branding }) {
  return (
    <aside aria-label="Preview" className="space-y-3 lg:sticky lg:top-4 lg:self-start">
      <h2 className="text-sm font-semibold">Preview</h2>
      {(["light", "dark"] as const).map((theme) => (
        <div
          key={theme}
          data-theme={theme}
          style={previewStyle(theme, branding.accentColor)}
          className="overflow-hidden rounded-xl border border-line bg-bg text-fg"
        >
          <p className="sr-only">{theme === "light" ? "Light mode" : "Dark mode"}</p>
          <div className="flex items-center gap-2 border-b border-line bg-surface px-3 py-1.5 text-xs">
            <img src={branding.favicon?.url ?? BUILTIN_FAVICON} alt="" width={14} height={14} />
            <span className="truncate text-muted">{branding.appName}</span>
          </div>
          <div className="flex items-center gap-2 border-b border-line bg-surface px-3 py-2 text-sm font-semibold">
            <BrandMark size={20} logo={branding.logo} />
            <span className="truncate">{branding.appName}</span>
          </div>
          <div className="p-4">
            <div className="mx-auto max-w-xs space-y-3 rounded-lg border border-line bg-surface p-4 shadow-sm">
              <LoginHeader appName={branding.appName} banner={branding.loginBanner} logo={branding.logo} preview />
              <div className="h-7 rounded-md border border-line bg-surface" aria-hidden="true" />
              <div className="h-7 rounded-md border border-line bg-surface" aria-hidden="true" />
              <div className="flex h-8 items-center justify-center rounded-md bg-accent text-xs font-medium text-accent-fg">
                Sign in
              </div>
              <p className="text-center text-xs text-accent">Accent link</p>
            </div>
          </div>
        </div>
      ))}
    </aside>
  );
}
