import { useEffect, useRef, useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useParams } from "react-router";
import { Hammer } from "lucide-react";
import { buildImage, imagesKey, trackStream, type BuildMode, type BuildOptions } from "../../api/images";
import { KeyValueEditor, toRecord, type KeyValue } from "../../components/KeyValueEditor";
import { useRegistries } from "../../api/registries";
import type { Registry } from "../../api/types";
import { ListEditor } from "../../components/ListEditor";
import { ProgressLog, useProgress } from "../../components/ProgressLog";
import { TabPanel, Tabs } from "../../components/Tabs";
import { Button, ButtonLink, Card, DetailHeader, ErrorBanner, inputClass, stickyBar } from "../../components/ui";

const MODES = [
  { id: "dockerfile", label: "Write a Dockerfile" },
  { id: "tar", label: "Upload a context" },
  { id: "git", label: "Git repository" },
] as const;

const STARTER_DOCKERFILE = `FROM alpine:3
# Add your build steps, for example:
# RUN apk add --no-cache curl
CMD ["sh"]
`;

/**
 * "Registries this build may pull from" (tar and Git builds): the saved
 * logins the caller may use, none picked by default.
 */
function RegistryPicker({
  registries,
  selected,
  onChange,
}: {
  registries: Registry[];
  selected: number[];
  onChange: (ids: number[]) => void;
}) {
  const list = registries;
  if (list.length === 0) return null;
  return (
    <fieldset className="space-y-1.5 text-sm">
      <legend className="mb-1.5 font-medium">Registries this build may pull from</legend>
      <div className="divide-y divide-line overflow-hidden rounded-md border border-line">
        {list.map((r) => (
          <label key={r.id} className="flex cursor-pointer items-center gap-2 px-3 py-2 hover:bg-surface-2">
            <input
              className="accent-[var(--accent)]"
              type="checkbox"
              checked={selected.includes(r.id)}
              onChange={(e) => onChange(e.target.checked ? [...selected, r.id] : selected.filter((id) => id !== r.id))}
            />
            <span className="font-medium break-all">{r.name}</span>
            <span className="text-xs break-all text-muted">
              {r.address} as {r.username}
            </span>
          </label>
        ))}
      </div>
      <span className="block text-xs text-muted">
        Only the picked logins are sent to this host, for this build. Without any, base images are pulled anonymously.
      </span>
    </fieldset>
  );
}

/** Build an image from a Dockerfile, a context tar or a Git URL (M2 plan Task 11). */
export function ImageBuildPage() {
  const { hostId = "" } = useParams();
  const queryClient = useQueryClient();
  const [mode, setMode] = useState<BuildMode>("dockerfile");
  const [dockerfileText, setDockerfileText] = useState(STARTER_DOCKERFILE);
  const [context, setContext] = useState<File | null>(null);
  const [remote, setRemote] = useState("");
  const [dockerfilePath, setDockerfilePath] = useState("");
  const [tags, setTags] = useState<string[]>([""]);
  const [buildArgs, setBuildArgs] = useState<KeyValue[]>([]);
  const [labels, setLabels] = useState<KeyValue[]>([]);
  const [pull, setPull] = useState(false);
  const [noCache, setNoCache] = useState(false);
  const registries = useRegistries();
  const usable = Array.isArray(registries.data) ? registries.data : [];
  const [picked, setPicked] = useState<number[]>([]);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [progress, push, reset] = useProgress();
  const abort = useRef<AbortController | null>(null);
  const list = `/hosts/${encodeURIComponent(hostId)}/images`;

  useEffect(() => () => abort.current?.abort(), []);

  const cleanTags = tags.map((t) => t.trim()).filter(Boolean);
  const ready =
    cleanTags.length > 0 &&
    (mode === "dockerfile" ? dockerfileText.trim() !== "" : mode === "tar" ? context !== null : remote.trim() !== "");

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!ready || running) return;
    const options: BuildOptions & { registries?: number[] } = {
      mode,
      tags: cleanTags,
      pull,
      noCache,
    };
    if (mode !== "dockerfile" && dockerfilePath.trim()) options.dockerfile = dockerfilePath.trim();
    if (mode === "git") options.remote = remote.trim();
    // Only registries still in the list (one removed meanwhile is dropped).
    const ids = mode === "dockerfile" ? [] : picked.filter((id) => usable.some((r) => r.id === id));
    if (ids.length > 0) options.registries = ids;
    const args = toRecord(buildArgs);
    if (Object.keys(args).length > 0) options.buildArgs = args;
    const lbls = toRecord(labels);
    if (Object.keys(lbls).length > 0) options.labels = lbls;

    reset();
    setError(null);
    setRunning(true);
    abort.current = new AbortController();
    const stream = trackStream(push);
    try {
      await buildImage(
        hostId,
        options,
        { dockerfile: dockerfileText, context: context ?? undefined },
        stream.onLine,
        abort.current.signal,
      );
    } catch (err) {
      setError(stream.failureMessage(err));
    } finally {
      setRunning(false);
      void queryClient.invalidateQueries({ queryKey: imagesKey(hostId) });
    }
  }

  // The file input remounts empty on a mode change, so forget the file too:
  // Build must never upload a file the picker no longer shows.
  function changeMode(m: BuildMode) {
    setMode(m);
    setContext(null);
  }

  const imageId = progress.done?.imageId;

  const fieldLabel = "block text-sm font-medium";
  const help = "block text-xs text-muted";

  return (
    <section className="max-w-4xl space-y-4">
      <DetailHeader back={{ to: list, label: "Images" }} title="Build an image" />

      <form onSubmit={submit} className="space-y-4">
        <Card title="Source">
          <div className="space-y-4">
            <Tabs tabs={MODES} active={mode} onChange={changeMode} label="Build source" idPrefix="build-mode" />
            <TabPanel active={mode} idPrefix="build-mode">
              <div className="space-y-4">
                {mode === "dockerfile" && (
                  <label className="block space-y-1.5">
                    <span className={fieldLabel}>Dockerfile</span>
                    <textarea
                      className={`${inputClass} block h-64 w-full py-2 font-mono text-xs`}
                      value={dockerfileText}
                      onChange={(e) => setDockerfileText(e.target.value)}
                      spellCheck={false}
                    />
                    <span className={help}>
                      The build has no other files: COPY and ADD can only fetch URLs. Upload a context for local files.
                    </span>
                    <span className={help}>
                      Base images from a registry with a saved login you may use are pulled with that login (from the FROM
                      lines).
                    </span>
                  </label>
                )}
                {mode === "tar" && (
                  <label className="block space-y-1.5">
                    <span className={fieldLabel}>Build context</span>
                    <input
                      type="file"
                      accept=".tar,.tar.gz,.tgz,.tar.bz2,.tar.xz,application/x-tar,application/gzip"
                      className="block w-full text-sm text-muted file:mr-3 file:h-8 file:cursor-pointer file:rounded-md file:border file:border-line-strong file:bg-surface file:px-3 file:text-[13px] file:font-medium file:text-fg file:shadow-xs hover:file:bg-surface-2"
                      onChange={(e) => setContext(e.target.files?.[0] ?? null)}
                    />
                    <span className={help}>
                      A tar archive (plain, gzip, bzip2 or xz) of the folder with your Dockerfile, e.g.{" "}
                      <code className="font-mono">tar -czf context.tar.gz -C myapp .</code>
                    </span>
                    {context && (
                      <span className="block text-xs" aria-live="polite">
                        Selected: {context.name}
                      </span>
                    )}
                  </label>
                )}
                {mode === "git" && (
                  <label className="block space-y-1.5">
                    <span className={fieldLabel}>Repository URL</span>
                    <input
                      className={`${inputClass} w-full font-mono`}
                      placeholder="https://github.com/owner/repo.git#main:subfolder"
                      value={remote}
                      onChange={(e) => setRemote(e.target.value)}
                      autoComplete="off"
                      spellCheck={false}
                    />
                    <span className={help}>
                      An https URL ending in “.git”, optionally followed by “#branch” and “:folder”. The Docker host
                      fetches it with git.
                    </span>
                  </label>
                )}
                {mode !== "dockerfile" && (
                  <label className="block space-y-1.5">
                    <span className={fieldLabel}>Dockerfile path</span>
                    <input
                      className={`${inputClass} w-full font-mono sm:w-80`}
                      placeholder="Dockerfile"
                      value={dockerfilePath}
                      onChange={(e) => setDockerfilePath(e.target.value)}
                      autoComplete="off"
                      spellCheck={false}
                    />
                  </label>
                )}
                {mode !== "dockerfile" && <RegistryPicker registries={usable} selected={picked} onChange={setPicked} />}
              </div>
            </TabPanel>
          </div>
        </Card>

        <Card title="Image">
          <div className="space-y-5">
            <fieldset className="space-y-1.5">
              <legend className={`${fieldLabel} mb-1.5`}>Tags</legend>
              <ListEditor label="Tags" value={tags} onChange={setTags} placeholder="myapp:1.0" addLabel="Add tag" />
            </fieldset>
            <fieldset className="space-y-1.5">
              <legend className={`${fieldLabel} mb-1.5`}>Build arguments</legend>
              <KeyValueEditor label="Build arguments" value={buildArgs} onChange={setBuildArgs} keyPlaceholder="NAME" addLabel="Add argument" />
            </fieldset>
            <fieldset className="space-y-1.5">
              <legend className={`${fieldLabel} mb-1.5`}>Labels</legend>
              <KeyValueEditor label="Labels" value={labels} onChange={setLabels} addLabel="Add label" />
            </fieldset>
          </div>
        </Card>

        <Card title="Options">
          <div className="space-y-3">
            <div className="flex flex-wrap gap-x-6 gap-y-2 text-sm">
              <label className="flex items-center gap-2">
                <input type="checkbox" className="accent-[var(--accent)]" checked={pull} onChange={(e) => setPull(e.target.checked)} />
                Always pull newer base images
              </label>
              <label className="flex items-center gap-2">
                <input type="checkbox" className="accent-[var(--accent)]" checked={noCache} onChange={(e) => setNoCache(e.target.checked)} />
                Do not use the cache
              </label>
            </div>
            <p className="text-xs text-muted">
              Builds use the engine’s classic builder: BuildKit-only syntax such as{" "}
              <code className="font-mono">RUN --mount</code> is not supported.
            </p>
          </div>
        </Card>

        {error && <ErrorBanner>{error}</ErrorBanner>}
        <div className={`${stickyBar} justify-end`}>
          {running && <Button onClick={() => abort.current?.abort()}>Cancel build</Button>}
          <Button type="submit" variant="primary" disabled={!ready || running}>
            <Hammer aria-hidden="true" />
            {running ? "Building…" : "Build"}
          </Button>
        </div>
      </form>

      {(running || progress.log || progress.error || progress.done) && (
        <Card
          title="Build output"
          actions={
            imageId && (
              <ButtonLink to={`${list}/${encodeURIComponent(imageId)}`}>Open the image</ButtonLink>
            )
          }
        >
          <ProgressLog state={progress} doneText="Build finished." />
        </Card>
      )}
    </section>
  );
}
