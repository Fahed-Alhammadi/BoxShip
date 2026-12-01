// Own-account API: the second sign-in step, password change, two-factor
// setup, recovery codes and deleting the account.
import { api, send } from "./client";
import type { Session } from "./types";

/** Answer of POST /auth/login when two-factor sign-in is on: no session yet. */
export interface TwoFactorChallenge {
  challenge: string;
  /** Seconds until the challenge expires. */
  expiresIn: number;
}

export type LoginResponse = Session | { twoFactor: TwoFactorChallenge };

export function isTwoFactorChallenge(r: LoginResponse): r is { twoFactor: TwoFactorChallenge } {
  return "twoFactor" in r && r.twoFactor !== undefined;
}

/** A 6-digit authenticator code or a recovery code. */
export type SecondFactor = { code: string } | { recoveryCode: string };

export const loginSecondStep = (challenge: string, factor: SecondFactor) =>
  api.post<Session>("/auth/login/2fa", { challenge, ...factor });

export const changePassword = (current: string, next: string) =>
  api.post<Session>("/account/password", { current, new: next });

export interface TwoFactorSetup {
  /** Base32 secret, for typing into an authenticator app by hand. */
  secret: string;
  /** otpauth:// URI. */
  uri: string;
  /** QR code as a data:image/png URL. */
  qr: string;
}

export interface RecoveryCodes {
  recoveryCodes: string[];
}

export const setupTwoFactor = (password: string) => api.post<TwoFactorSetup>("/account/two-factor/setup", { password });

export const enableTwoFactor = (code: string) => api.post<RecoveryCodes>("/account/two-factor/enable", { code });

/** code: an authenticator code or a recovery code. */
export const disableTwoFactor = (password: string, code: string) =>
  api.post<void>("/account/two-factor/disable", { password, code });

export const regenerateRecoveryCodes = (password: string, code: string) =>
  api.post<RecoveryCodes>("/account/two-factor/recovery-codes", { password, code });

/** Deletes the signed-in user's account; code only when two-factor sign-in is on. */
export async function deleteAccount(password: string, code?: string): Promise<void> {
  const body = code ? { password, code } : { password };
  await send("DELETE", "/account", { body: JSON.stringify(body), headers: { "Content-Type": "application/json" } });
}
