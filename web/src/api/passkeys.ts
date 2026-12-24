// Passkeys (WebAuthn): sign-in without a password, the signed-in user's own
// passkeys, and the browser side of both ceremonies. The server sends and
// takes the standard JSON forms (base64url fields).
import { useQuery } from "@tanstack/react-query";
import { api, ApiError } from "./client";
import { useLivePoll } from "./live";
import type { Session } from "./types";

export interface Passkey {
  id: number;
  name: string;
  createdAt: string;
  /** null until the passkey was used to sign in. */
  lastUsedAt: string | null;
}

/** Longest passkey name the form lets through; the server has the last word. */
export const MAX_PASSKEY_NAME_LENGTH = 64;

export const passkeysKey = ["account", "passkeys"];

/** A started ceremony: the options for the browser and the id to finish it with. */
export interface PasskeyChallenge<T> {
  challengeId: string;
  publicKey: T;
}

export type PasskeyRegistration = PasskeyChallenge<PublicKeyCredentialCreationOptionsJSON>;

/** True when this browser, at this address, can use passkeys (HTTPS or localhost, and WebAuthn). */
export function passkeysSupported(): boolean {
  return (
    typeof window !== "undefined" &&
    window.isSecureContext === true &&
    "PublicKeyCredential" in window &&
    typeof navigator.credentials?.get === "function"
  );
}

/** Why passkeys cannot be added here, in one line; null when they can. */
export function passkeysUnsupportedReason(): string | null {
  if (passkeysSupported()) return null;
  if (typeof window !== "undefined" && window.isSecureContext !== true)
    return "Passkeys need HTTPS. Open BoxShip at its https:// address to add one.";
  return "This browser does not support passkeys.";
}

// --- base64url, for browsers without the JSON helpers ---

export function base64urlToBuffer(value: string): ArrayBuffer {
  const base64 = value.replace(/-/g, "+").replace(/_/g, "/");
  const binary = atob(base64 + "=".repeat((4 - (base64.length % 4)) % 4));
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes.buffer;
}

export function bufferToBase64url(buffer: ArrayBuffer): string {
  let binary = "";
  for (const b of new Uint8Array(buffer)) binary += String.fromCharCode(b);
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

/** The static JSON helpers of newer browsers, when present. */
interface JSONHelpers {
  parseRequestOptionsFromJSON?: (o: PublicKeyCredentialRequestOptionsJSON) => PublicKeyCredentialRequestOptions;
  parseCreationOptionsFromJSON?: (o: PublicKeyCredentialCreationOptionsJSON) => PublicKeyCredentialCreationOptions;
}

function helpers(): JSONHelpers {
  return (globalThis as { PublicKeyCredential?: JSONHelpers }).PublicKeyCredential ?? {};
}

function descriptors(list: PublicKeyCredentialDescriptorJSON[] | undefined): PublicKeyCredentialDescriptor[] | undefined {
  return list?.map((d) => ({
    type: d.type as PublicKeyCredentialType,
    id: base64urlToBuffer(d.id),
    ...(d.transports ? { transports: d.transports as AuthenticatorTransport[] } : {}),
  }));
}

/** The server's sign-in options as navigator.credentials.get takes them. */
export function requestOptionsFromJSON(json: PublicKeyCredentialRequestOptionsJSON): PublicKeyCredentialRequestOptions {
  const parse = helpers().parseRequestOptionsFromJSON;
  if (typeof parse === "function") return parse.call(PublicKeyCredential, json);
  const { challenge, allowCredentials, ...rest } = json;
  const allow = descriptors(allowCredentials);
  return {
    ...(rest as Omit<PublicKeyCredentialRequestOptions, "challenge" | "allowCredentials">),
    challenge: base64urlToBuffer(challenge),
    ...(allow ? { allowCredentials: allow } : {}),
  };
}

/** The server's registration options as navigator.credentials.create takes them. */
export function creationOptionsFromJSON(json: PublicKeyCredentialCreationOptionsJSON): PublicKeyCredentialCreationOptions {
  const parse = helpers().parseCreationOptionsFromJSON;
  if (typeof parse === "function") return parse.call(PublicKeyCredential, json);
  const { challenge, user, excludeCredentials, ...rest } = json;
  const exclude = descriptors(excludeCredentials);
  return {
    ...(rest as Omit<PublicKeyCredentialCreationOptions, "challenge" | "user" | "excludeCredentials">),
    challenge: base64urlToBuffer(challenge),
    user: { ...user, id: base64urlToBuffer(user.id) },
    ...(exclude ? { excludeCredentials: exclude } : {}),
  };
}

type AnyResponse = Partial<AuthenticatorAssertionResponse> & Partial<AuthenticatorAttestationResponse>;

/** What the browser answered, as the JSON the server reads (as PublicKeyCredential.toJSON() makes it). */
export function credentialToJSON(credential: Credential): unknown {
  const c = credential as PublicKeyCredential;
  if (typeof c.toJSON === "function") {
    try {
      return c.toJSON();
    } catch {
      // Some password-manager extensions hand out credentials whose toJSON throws: build it by hand.
    }
  }
  const r = c.response as AnyResponse & { clientDataJSON: ArrayBuffer };
  const response: Record<string, unknown> = { clientDataJSON: bufferToBase64url(r.clientDataJSON) };
  if (r.attestationObject) {
    response.attestationObject = bufferToBase64url(r.attestationObject);
    response.transports = typeof r.getTransports === "function" ? r.getTransports() : [];
    const authData = typeof r.getAuthenticatorData === "function" ? r.getAuthenticatorData() : null;
    if (authData) response.authenticatorData = bufferToBase64url(authData);
    const publicKey = typeof r.getPublicKey === "function" ? r.getPublicKey() : null;
    if (publicKey) response.publicKey = bufferToBase64url(publicKey);
    if (typeof r.getPublicKeyAlgorithm === "function") response.publicKeyAlgorithm = r.getPublicKeyAlgorithm();
  } else {
    if (r.authenticatorData) response.authenticatorData = bufferToBase64url(r.authenticatorData);
    if (r.signature) response.signature = bufferToBase64url(r.signature);
    if (r.userHandle) response.userHandle = bufferToBase64url(r.userHandle);
  }
  const out: Record<string, unknown> = {
    id: c.id,
    rawId: bufferToBase64url(c.rawId),
    type: c.type,
    response,
    clientExtensionResults: typeof c.getClientExtensionResults === "function" ? c.getClientExtensionResults() : {},
  };
  if (c.authenticatorAttachment) out.authenticatorAttachment = c.authenticatorAttachment;
  return out;
}

/** True when the user closed the browser's passkey sheet (or it timed out): not an error to show. */
export function isPasskeyCancelled(err: unknown): boolean {
  const name = (err as { name?: unknown } | null)?.name;
  return name === "NotAllowedError" || name === "AbortError";
}

function cancelled(): Error {
  return new DOMException("no passkey was chosen", "NotAllowedError");
}

/**
 * The line to show for a failed passkey step: the server's own message, or a
 * plain one for what the browser refused.
 */
export function passkeyErrorMessage(err: unknown, fallback: string): string {
  if (err instanceof ApiError) return err.message;
  const name = (err as { name?: unknown } | null)?.name;
  if (name === "InvalidStateError") return "This device already has a passkey for this account.";
  if (name === "SecurityError") return "Passkeys cannot be used at this address.";
  if (name === "NotSupportedError") return "This device cannot create the kind of passkey BoxShip needs.";
  return fallback;
}

// --- sign-in (public) ---

/** The whole passkey sign-in: begin, the browser's sheet, finish. Rejects with the browser's error when the sheet is closed. */
export async function signInWithPasskey(): Promise<Session> {
  const begin = await api.post<PasskeyChallenge<PublicKeyCredentialRequestOptionsJSON>>("/auth/passkey/begin");
  const credential = await navigator.credentials.get({ publicKey: requestOptionsFromJSON(begin.publicKey) });
  if (!credential) throw cancelled();
  return api.post<Session>("/auth/passkey/finish", {
    challengeId: begin.challengeId,
    credential: credentialToJSON(credential),
  });
}

// --- the signed-in user's passkeys ---

export function usePasskeys() {
  return useQuery({
    queryKey: passkeysKey,
    queryFn: () => api.get<Passkey[]>("/account/passkeys"),
    refetchInterval: useLivePoll(60_000, false),
  });
}

/** Starts adding a passkey; code is "" when two-factor sign-in is off. */
export const beginPasskey = (password: string, code: string) =>
  api.post<PasskeyRegistration>("/account/passkeys/begin", { password, code });

/** The browser's sheet for a started registration; resolves with the credential as JSON. */
export async function createPasskeyCredential(registration: PasskeyRegistration): Promise<unknown> {
  const credential = await navigator.credentials.create({ publicKey: creationOptionsFromJSON(registration.publicKey) });
  if (!credential) throw cancelled();
  return credentialToJSON(credential);
}

export const finishPasskey = (challengeId: string, name: string, credential: unknown) =>
  api.post<Passkey>("/account/passkeys/finish", { challengeId, name, credential });

export const renamePasskey = (id: number, name: string) =>
  api.patch<Passkey>(`/account/passkeys/${encodeURIComponent(String(id))}`, { name });

/** Removes one passkey; code is "" when two-factor sign-in is off. */
export const removePasskey = (id: number, password: string, code: string) =>
  api.post<void>(`/account/passkeys/${encodeURIComponent(String(id))}/remove`, { password, code });

/** A first name for a new passkey, guessed from the device this browser runs on. */
export function defaultPasskeyName(): string {
  if (typeof navigator === "undefined") return "This device";
  const hinted = (navigator as { userAgentData?: { platform?: string } }).userAgentData?.platform ?? "";
  const ua = navigator.userAgent ?? "";
  const text = `${hinted} ${ua}`;
  if (/iPhone/i.test(text)) return "iPhone";
  if (/iPad/i.test(text)) return "iPad";
  if (/Android/i.test(text)) return "Android device";
  if (/CrOS|Chrome OS|Chromium OS/i.test(text)) return "Chromebook";
  if (/mac/i.test(text)) return "Mac";
  if (/Windows/i.test(text)) return "Windows PC";
  if (/Linux/i.test(text)) return "Linux computer";
  return "This device";
}
