import { createContext, useContext } from "react";
import type { SecondFactor, TwoFactorChallenge } from "../api/account";
import type { User } from "../api/types";

export type AuthState =
  | { status: "loading"; user: null }
  /** The server does not answer, so nobody knows yet; asked again by itself. */
  | { status: "unreachable"; user: null }
  /** signedOut: the user chose to leave, so the page they were on is not offered after the next sign-in. */
  | { status: "anonymous"; user: null; signedOut?: boolean }
  | { status: "authenticated"; user: User };

export interface AuthContextValue {
  state: AuthState;
  /**
   * Password step. Resolves with null when signed in, or with a challenge
   * when the account needs a two-factor code (then call loginSecondStep).
   */
  login: (username: string, password: string) => Promise<TwoFactorChallenge | null>;
  /** Second sign-in step with an authenticator or recovery code. */
  loginSecondStep: (challenge: string, factor: SecondFactor) => Promise<void>;
  /**
   * Signs in with a passkey (no password, no code). Rejects with the
   * browser's error when the user closes its sheet.
   */
  loginWithPasskey: () => Promise<void>;
  logout: () => Promise<void>;
  /** Replaces the signed-in user (after a password change). */
  setUser: (user: User) => void;
  /** Reloads the signed-in user from the server (after two-factor changes). */
  refresh: () => Promise<void>;
  /** Forgets the session locally (after the account was deleted). */
  endSession: () => void;
}

export const AuthContext = createContext<AuthContextValue | null>(null);

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used inside AuthProvider");
  return ctx;
}
