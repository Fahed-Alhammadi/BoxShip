import { Fragment, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { isTwoFactorChallenge, loginSecondStep as postSecondStep, type LoginResponse, type SecondFactor } from "../api/account";
import { ApiError, api, onStaleSession, onUnauthorized, setCsrfToken } from "../api/client";
import { signInWithPasskey } from "../api/passkeys";
import type { Session, User } from "../api/types";
import { AuthContext, type AuthState } from "./context";

/** Waits between attempts while the server does not answer the first question. */
const RETRY_MS = [1_000, 2_000, 5_000, 10_000];

/** Tells the other tabs of this browser that somebody signed in or out. */
const CHANNEL = "boxship-session";

export function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient();
  const [state, setState] = useState<AuthState>({ status: "loading", user: null });
  // Goes up when another user takes over this tab: everything below starts afresh.
  const [epoch, setEpoch] = useState(0);
  const userId = useRef<number | null>(null);
  const channel = useRef<BroadcastChannel | null>(null);

  const endSession = useCallback(() => {
    setCsrfToken("");
    userId.current = null;
    queryClient.clear();
    setState((s) => (s.status === "anonymous" ? s : { status: "anonymous", user: null }));
  }, [queryClient]);

  const signedIn = useCallback(
    (s: Session) => {
      setCsrfToken(s.csrfToken);
      if (userId.current !== null && userId.current !== s.user.id) {
        // Somebody else signed in in another tab: nothing of the user before may stay on screen.
        queryClient.clear();
        setEpoch((n) => n + 1);
      }
      userId.current = s.user.id;
      setState((old) =>
        old.status === "authenticated" && JSON.stringify(old.user) === JSON.stringify(s.user)
          ? old
          : { status: "authenticated", user: s.user },
      );
    },
    [queryClient],
  );

  const refresh = useCallback(async () => {
    signedIn(await api.get<Session>("/auth/me"));
  }, [signedIn]);

  useEffect(() => {
    onUnauthorized(endSession);
    onStaleSession(async () => {
      const before = userId.current;
      await refresh();
      return userId.current === before;
    });
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let failures = 0;
    const load = () => {
      api
        .get<Session>("/auth/me")
        .then((s) => {
          if (!cancelled) signedIn(s);
        })
        .catch((err: unknown) => {
          // A 401 is the only answer that means "not signed in" (endSession ran already).
          if (cancelled || (err instanceof ApiError && err.status === 401)) return;
          setState((s) => (s.status === "loading" ? { status: "unreachable", user: null } : s));
          timer = setTimeout(load, RETRY_MS[Math.min(failures++, RETRY_MS.length - 1)]);
        });
    };
    load();

    // Another tab may have signed in or out, or an administrator may have
    // changed this user, while this tab was not looking.
    const again = () => void refresh().catch(() => {});
    const onVisible = () => {
      if (document.visibilityState === "visible") again();
    };
    document.addEventListener("visibilitychange", onVisible);
    if (typeof BroadcastChannel !== "undefined") {
      channel.current = new BroadcastChannel(CHANNEL);
      channel.current.onmessage = again;
    }
    return () => {
      cancelled = true;
      clearTimeout(timer);
      onUnauthorized(null);
      onStaleSession(null);
      document.removeEventListener("visibilitychange", onVisible);
      channel.current?.close();
      channel.current = null;
    };
  }, [endSession, signedIn, refresh]);

  /** A sign-in made in this tab. */
  const begin = useCallback(
    (s: Session) => {
      signedIn(s);
      channel.current?.postMessage("in");
    },
    [signedIn],
  );

  const login = useCallback(
    async (username: string, password: string) => {
      const r = await api.post<LoginResponse>("/auth/login", { username, password });
      if (isTwoFactorChallenge(r)) return r.twoFactor;
      begin(r);
      return null;
    },
    [begin],
  );

  const loginSecondStep = useCallback(
    async (challenge: string, factor: SecondFactor) => {
      begin(await postSecondStep(challenge, factor));
    },
    [begin],
  );

  const loginWithPasskey = useCallback(async () => {
    begin(await signInWithPasskey());
  }, [begin]);

  const logout = useCallback(async () => {
    try {
      await api.post("/auth/logout");
    } finally {
      endSession();
      setState({ status: "anonymous", user: null, signedOut: true });
      channel.current?.postMessage("out");
    }
  }, [endSession]);

  const setUser = useCallback((user: User) => setState({ status: "authenticated", user }), []);

  const value = useMemo(
    () => ({ state, login, loginSecondStep, loginWithPasskey, logout, setUser, refresh, endSession }),
    [state, login, loginSecondStep, loginWithPasskey, logout, setUser, refresh, endSession],
  );
  return (
    <AuthContext.Provider value={value}>
      <Fragment key={epoch}>{children}</Fragment>
    </AuthContext.Provider>
  );
}
