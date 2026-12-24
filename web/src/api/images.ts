// Image types, queries and calls (M2 plan Tasks 10-12).
import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { hostPath } from "./hosts";
import { useLivePoll } from "./live";
import { streamNDJSON } from "./stream";
import type { ProgressLine, PruneReport } from "./types";

export interface ImageSummary {
  id: string;
  repoTags: string[];
  repoDigests: string[];
  created: string;
  size: number;
  labels?: Record<string, string>;
  /** Containers (any state) created from the image. */
  containers: number;
  inUse: boolean;
  dangling: boolean;
}

export interface HistoryItem {
  id: string;
  created: string;
  createdBy: string;
  size: number;
  tags: string[] | null;
  comment: string;
}

export interface RemoveReport {
  untagged: string[];
  deleted: string[];
}

/** The parts of the engine's image inspect JSON the Info tab shows. */
export interface ImageInspect {
  Id: string;
  RepoTags?: string[] | null;
  RepoDigests?: string[] | null;
  Created?: string;
  Size?: number;
  Architecture?: string;
  Variant?: string;
  Os?: string;
  Author?: string;
  Config?: {
    Env?: string[] | null;
    Cmd?: string[] | null;
    Entrypoint?: string[] | null;
    WorkingDir?: string;
    User?: string;
    ExposedPorts?: Record<string, unknown> | null;
    Volumes?: Record<string, unknown> | null;
    Labels?: Record<string, string> | null;
  } | null;
}

export type BuildMode = "dockerfile" | "tar" | "git";

/** The "options" part of a build request. */
export interface BuildOptions {
  mode: BuildMode;
  tags: string[];
  dockerfile?: string;
  buildArgs?: Record<string, string>;
  labels?: Record<string, string>;
  pull?: boolean;
  noCache?: boolean;
  remote?: string;
}

export const imagesKey = (hostId: string) => ["images", hostId] as const;

function imagesPath(hostId: string): string {
  return `${hostPath(hostId)}/images`;
}

function imagePath(hostId: string, id: string): string {
  return `${imagesPath(hostId)}/${encodeURIComponent(id)}`;
}

const useListPoll = (hostId: string) => useLivePoll(30_000, 5 * 60_000, hostId);

export function useImages(hostId: string) {
  return useQuery({
    queryKey: imagesKey(hostId),
    queryFn: () => api.get<ImageSummary[]>(imagesPath(hostId)),
    refetchInterval: useListPoll(hostId),
  });
}

export function useImageInspect(hostId: string, id: string) {
  return useQuery({
    queryKey: [...imagesKey(hostId), id, "inspect"],
    queryFn: () => api.get<ImageInspect>(imagePath(hostId, id)),
    refetchInterval: useListPoll(hostId),
  });
}

export function useImageHistory(hostId: string, id: string) {
  return useQuery({
    queryKey: [...imagesKey(hostId), id, "history"],
    queryFn: () => api.get<HistoryItem[]>(`${imagePath(hostId, id)}/history`),
  });
}

export function tagImage(hostId: string, id: string, ref: string): Promise<void> {
  return api.post<void>(`${imagePath(hostId, id)}/tag`, { ref });
}

/** Removes the image, or with `ref` only that tag. */
export function removeImage(hostId: string, id: string, opts: { force?: boolean; ref?: string } = {}) {
  const q = new URLSearchParams();
  if (opts.force) q.set("force", "1");
  if (opts.ref !== undefined) q.set("ref", opts.ref);
  const qs = q.size ? `?${q}` : "";
  return api.del<RemoveReport>(`${imagePath(hostId, id)}${qs}`);
}

/** all=false removes dangling images only; all=true every unused image. */
export function pruneImages(hostId: string, all: boolean) {
  return api.post<PruneReport>(`${imagesPath(hostId)}/prune`, { all });
}

/** Download URL of `docker save` for the image (GET, cookie auth). */
export function exportUrl(hostId: string, id: string): string {
  return `/api${imagePath(hostId, id)}/export`;
}

export function pullImage(hostId: string, ref: string, onLine: (l: ProgressLine) => void, signal?: AbortSignal) {
  return streamNDJSON(
    `${imagesPath(hostId)}/pull`,
    { body: JSON.stringify({ ref }), headers: { "Content-Type": "application/json" }, signal },
    onLine,
  );
}

/**
 * Builds an image. The parts go in the order the server reads them:
 * "options" first, then the Dockerfile text or the context file.
 */
export function buildImage(
  hostId: string,
  options: BuildOptions,
  source: { dockerfile?: string; context?: File },
  onLine: (l: ProgressLine) => void,
  signal?: AbortSignal,
) {
  const form = new FormData();
  form.append("options", JSON.stringify(options));
  if (options.mode === "dockerfile") form.append("dockerfile", source.dockerfile ?? "");
  if (options.mode === "tar" && source.context) form.append("context", source.context, source.context.name);
  return streamNDJSON(`${imagesPath(hostId)}/build`, { body: form, signal }, onLine);
}

/** Content type for an image archive: gzip by name, else plain tar. */
export function archiveType(name: string): string {
  return /\.(tgz|gz)$/i.test(name) ? "application/gzip" : "application/x-tar";
}

/**
 * Wraps a progress callback and remembers whether a terminal {"error"} line
 * arrived. failureMessage(err) then returns the text to show for a failed
 * stream, or null when there is nothing more to say: the error line is
 * already in the progress log, or the user cancelled. Streams that end
 * without a result or send an unreadable line throw a StreamError without
 * an error line, and that message must be shown.
 */
export function trackStream(onLine: (l: ProgressLine) => void) {
  let sawErrorLine = false;
  return {
    onLine: (l: ProgressLine) => {
      if (l.error) sawErrorLine = true;
      onLine(l);
    },
    failureMessage: (err: unknown): string | null => {
      if (!(err instanceof Error) || err.name === "AbortError") return null;
      if (err.name === "StreamError" && sawErrorLine) return null;
      return err.message;
    },
  };
}

/** Streams a `docker save` archive into `docker load` (the browser streams the File). */
export function importImages(hostId: string, file: File, onLine: (l: ProgressLine) => void, signal?: AbortSignal) {
  return streamNDJSON(
    `${imagesPath(hostId)}/import`,
    { body: file, headers: { "Content-Type": archiveType(file.name) }, signal },
    onLine,
  );
}
