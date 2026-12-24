import { createContext, useContext } from "react";
import type { Host } from "../api/types";

/** Why a host does not answer: its agent never connected yet, or it is away. "" while it is online or not known. */
export type HostAwayKind = "" | "new" | "away";

export function hostAwayKind(host: Pick<Host, "status"> | undefined): HostAwayKind {
  if (!host || host.status === "online") return "";
  return host.status === "pending" ? "new" : "away";
}

/**
 * Set by HostLayout, which says why the host is away above every page of it.
 * The parts of a page read it, so that none of them says it again.
 */
export const HostAwayContext = createContext<HostAwayKind>("");

export const useHostAway = (): HostAwayKind => useContext(HostAwayContext);
