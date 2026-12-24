/** "ghcr.io/", "home-assistant/home-assistant" and ":2024.11" of an image name; a digest is cut to 12 digits. */
export function splitImage(image: string): { registry: string; repo: string; version: string } {
  const slash = image.indexOf("/");
  const first = image.slice(0, Math.max(0, slash));
  // As Docker reads it: the first part is a registry when it looks like a host.
  const registry = /[.:]/.test(first) || first === "localhost" ? image.slice(0, slash + 1) : "";
  const rest = image.slice(registry.length);
  const digest = rest.indexOf("@");
  const name = digest < 0 ? rest : rest.slice(0, digest);
  const colon = name.lastIndexOf(":");
  const tag = colon > name.lastIndexOf("/") ? name.slice(colon) : "";
  // With a tag the digest stays in the tooltip.
  const version = tag || (digest < 0 ? "" : rest.slice(digest).replace(/^(@sha256:[0-9a-f]{12})[0-9a-f]+$/, "$1"));
  return { registry, repo: name.slice(0, name.length - tag.length), version };
}

/**
 * An image name on one line, for a narrow column. The version always stays:
 * the registry goes first (it needs 17rem), then the repository is cut short.
 * Put the whole name in the `title` of what holds it.
 */
export function ImageName({ image }: { image: string }) {
  const { registry, repo, version } = splitImage(image);
  return (
    <span className="@container block w-full">
      <span className="flex min-w-0">
        {registry && <span className="hidden shrink-0 @min-[17rem]:inline">{registry}</span>}
        <span className="min-w-0 truncate">{repo}</span>
        {version && <span className="max-w-[75%] shrink-0 truncate">{version}</span>}
      </span>
    </span>
  );
}
