// Email settings API (admin only): the mail server, links in emails and
// which emails BoxShip sends.
import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { useLivePoll } from "./live";

export type EmailSecurity = "starttls" | "tls" | "none";

export interface EmailSettings {
  enabled: boolean;
  host: string;
  port: number;
  security: EmailSecurity;
  username: string;
  /** A password is stored on the server (it is never sent back). */
  hasPassword: boolean;
  /** Changes with the password; goes back in `base`. */
  passwordVersion?: string;
  fromAddress: string;
  fromName: string;
  /** The address people open BoxShip at; used for links in emails. */
  publicUrl: string;
  notifyUpdateFailed: boolean;
  notifyUpdateSucceeded: boolean;
  notifyHostOffline: boolean;
  hostOfflineMinutes: number;
  welcomeEmail: boolean;
  forgotPassword: boolean;
}

/**
 * What Save sends: the changed settings (the server keeps the ones left out),
 * plus `password` only to replace ("" clears) the stored one.
 */
export type EmailSettingsUpdate = Partial<Omit<EmailSettings, "hasPassword">> & { password?: string };

export const HOST_OFFLINE_MINUTES: [number, number] = [1, 1440];

export const emailSettingsKey = ["settings", "email"];

export function useEmailSettings(enabled = true) {
  return useQuery({
    queryKey: emailSettingsKey,
    enabled,
    refetchInterval: useLivePoll(60_000, false),
    queryFn: () => api.get<EmailSettings>("/settings/email"),
  });
}

/** `base` is what the form started from (see saveServerSettings). */
export function saveEmailSettings(v: EmailSettingsUpdate, base: EmailSettings) {
  return api.put<EmailSettings>("/settings/email", { ...v, base });
}

/** Sends a test email with the saved settings; fails with the mail server's own error text. */
export function sendTestEmail(to: string) {
  return api.post<void>("/settings/email/test", { to }, { readOnly: true });
}
