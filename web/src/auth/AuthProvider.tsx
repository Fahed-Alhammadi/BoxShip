import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { isTwoFactorChallenge, loginSecondStep as postSecondStep, type LoginResponse, type SecondFactor } from "../api/account";
import { api, onUnauthorized, setCsrfToken } from "../api/client";
import { signInWithPasskey } from "../api/passkeys";
import type { Session, User } from "../api/types";
import { AuthContext, type AuthState } from "./context";

export function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient();
  const [state, setState] = useState<AuthState>({ status: "loading", user: null });

  const endSession = useCallback(() => {
    setCsrfToken("");
    queryClient.clear();
    setState({ status: "anonymous", user: null });
  }, [queryClient]);

  const signedIn = useCallback((s: Session) => {
    setCsrfToken(s.csrfToken);
    setState({ status: "authenticated", user: s.user });
  }, []);

  useEffect(() => {
    onUnauthorized(endSession);
    let cancelled = false;
    api
      .get<Session>("/auth/me")
      .then((s) => {
        if (!cancelled) signedIn(s);
      })
      .catch(() => {
        if (!cancelled) setState({ status: "anonymous", user: null });
      });
    return () => {
      cancelled = true;
      onUnauthorized(null);
    };
  }, [endSession, signedIn]);

  const login = useCallback(
    async (username: string, password: string) => {
      const r = await api.post<LoginResponse>("/auth/login", { username, password });
      if (isTwoFactorChallenge(r)) return r.twoFactor;
      signedIn(r);
      return null;
    },
    [signedIn],
  );

  const loginSecondStep = useCallback(
    async (challenge: string, factor: SecondFactor) => {
      signedIn(await postSecondStep(challenge, factor));
    },
    [signedIn],
  );

  const loginWithPasskey = useCallback(async () => {
    signedIn(await signInWithPasskey());
  }, [signedIn]);

  const logout = useCallback(async () => {
    try {
      await api.post("/auth/logout");
    } finally {
      endSession();
    }
  }, [endSession]);

  const setUser = useCallback((user: User) => setState({ status: "authenticated", user }), []);

  const refresh = useCallback(async () => {
    signedIn(await api.get<Session>("/auth/me"));
  }, [signedIn]);

  const value = useMemo(
    () => ({ state, login, loginSecondStep, loginWithPasskey, logout, setUser, refresh, endSession }),
    [state, login, loginSecondStep, loginWithPasskey, logout, setUser, refresh, endSession],
  );
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}
