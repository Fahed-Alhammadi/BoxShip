// Email settings API (admin only): the mail server, links in emails and
// which emails BoxShip sends.
import { useQuery } from "@tanstack/react-query";
import { api } from "./client";

export type EmailSecurity = "starttls" | "tls" | "none";

export interface EmailSettings {
  enabled: boolean;
  host: string;
  port: number;
  security: EmailSecurity;
  username: string;
  /** A password is stored on the server (it is never sent back). */
  hasPassword: boolean;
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

/** What Save sends: the settings, plus `password` only to replace ("" clears) the stored one. */
export type EmailSettingsUpdate = Omit<EmailSettings, "hasPassword"> & { password?: string };

export const HOST_OFFLINE_MINUTES: [number, number] = [1, 1440];

export const emailSettingsKey = ["settings", "email"];

export function useEmailSettings(enabled = true) {
  return useQuery({
    queryKey: emailSettingsKey,
    enabled,
    queryFn: () => api.get<EmailSettings>("/settings/email"),
  });
}

export function saveEmailSettings(v: EmailSettingsUpdate) {
  return api.put<EmailSettings>("/settings/email", v);
}

/** Sends a test email with the saved settings; fails with the mail server's own error text. */
export function sendTestEmail(to: string) {
  return api.post<void>("/settings/email/test", { to });
}
