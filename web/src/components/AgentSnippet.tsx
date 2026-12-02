import { useId, useState } from "react";
import { Copy } from "lucide-react";
import { formatDate } from "../format";
import { Button, inputClass } from "./ui";

// The agent's docker-compose.yaml and .env, in the owner's compose style.
// The repository's agent/docker-compose.yaml and agent/.env.example are the
// same text with placeholder values (a test compares them).

export const AGENT_IMAGE = "ghcr.io/fahed-alhammadi/boxship:latest";
export const AGENT_SERVER_PLACEHOLDER = "https://boxship.example.com";
export const AGENT_TOKEN_PLACEHOLDER = "bsj_paste-the-token-boxship-shows-when-you-add-the-host";

/** The stacks folder, mounted at the same path on the host and in the agent's container. */
export const STACKS_DIR = "/opt/boxship/stacks";
export const STACKS_MOUNT = `${STACKS_DIR}:${STACKS_DIR}`;
/** The optional read-only mount of the host's /proc (host metrics for the dashboards). */
export const HOST_PROC_MOUNT = "/proc:/host/proc:ro";

export function agentCompose(image: string): string {
  return `services:
  boxship-agent:
    image: ${image}
    container_name: boxship-agent
    restart: unless-stopped
    command: agent
    env_file: .env
    volumes:
      - ./data:/data                # the agent's key (keep it; deleting it means pairing again)
      - /var/run/docker.sock:/var/run/docker.sock
      - ${STACKS_MOUNT}   # stacks; must be the same path on both sides
      - ${HOST_PROC_MOUNT}         # host CPU, memory and network for the dashboards
    read_only: true
    tmpfs: [/tmp]
    security_opt: [no-new-privileges:true]
    cap_drop: [ALL]
    cap_add: [CHOWN, SETUID, SETGID]  # used only at startup to switch to PUID/PGID
`;
}

const INSECURE_OPTION = "BOXSHIP_ALLOW_INSECURE_AGENT=true      # allow an http:// server address (trusted LAN only)";
const CA_OPTION = "BOXSHIP_SERVER_CA=/data/ca.pem         # CA certificate of the server, if it is not publicly trusted";
const STACKS_OPTION = `BOXSHIP_STACKS_DIR=/srv/stacks         # stacks folder; mount it at this same path (default ${STACKS_DIR})`;

/** The agent's .env. An http:// address turns BOXSHIP_ALLOW_INSECURE_AGENT on. */
export function agentEnv(serverUrl: string, joinToken: string): string {
  const insecure = serverUrl.trim().toLowerCase().startsWith("http://");
  const lines = ["PUID=1000", "PGID=1000", `BOXSHIP_SERVER_URL=${serverUrl.trim()}`, `BOXSHIP_JOIN_TOKEN=${joinToken}`];
  if (insecure) lines.push(INSECURE_OPTION);
  lines.push("", "# Optional settings (remove the # to use one):");
  if (!insecure) lines.push(`# ${INSECURE_OPTION}`);
  lines.push(`# ${CA_OPTION}`, `# ${STACKS_OPTION}`);
  return lines.join("\n") + "\n";
}

/** The server address as the agent needs it: http(s)://host[:port], nothing after. Null when valid. */
export function serverUrlError(raw: string): string | null {
  const s = raw.trim();
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return "Enter the address the agent uses to reach this server, like https://boxship.example.com.";
  }
  if (u.protocol !== "https:" && u.protocol !== "http:") return "The address must start with https:// (or http://).";
  if (u.username || u.password) return "Leave the user name and password out of the address.";
  if ((u.pathname !== "/" && u.pathname !== "") || u.search || u.hash || /[?#]/.test(s))
    return "Use only the scheme, host and port, without a path.";
  return null;
}

/** The address without a trailing slash. */
function normalized(raw: string): string {
  return raw.trim().replace(/\/+$/, "");
}

function CopyBlock({ title, text }: { title: string; text: string }) {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");
  const id = useId();
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setState("copied");
    } catch {
      setState("failed");
    }
  }
  return (
    <div className="space-y-1">
      <div className="flex items-center justify-between gap-2">
        <h3 id={id} className="font-mono text-code font-semibold text-fg">
          {title}
        </h3>
        <div className="flex items-center gap-2">
          <span role="status" className="text-xs text-muted">
            {state === "copied" ? "Copied" : state === "failed" ? "Copy failed: select the text" : ""}
          </span>
          <Button onClick={copy} aria-label={`Copy ${title}`}>
            <Copy aria-hidden="true" />
            Copy
          </Button>
        </div>
      </div>
      <pre
        aria-labelledby={id}
        className="max-h-72 overflow-auto rounded-md border border-line bg-surface-2 px-3 py-2 font-mono text-code leading-relaxed text-fg"
      >
        {text}
      </pre>
    </div>
  );
}

interface Props {
  image: string;
  joinToken: string;
  expiresAt: string;
  /** Pre-filled server address; defaults to this page's origin. */
  defaultServerUrl?: string;
}

/**
 * The two files to put on the new host, with the join token filled in. The
 * server address field starts with this page's address and can be edited
 * (the agent may reach the server under another name).
 */
export function AgentSnippet({ image, joinToken, expiresAt, defaultServerUrl }: Props) {
  const [serverUrl, setServerUrl] = useState(defaultServerUrl ?? window.location.origin);
  const urlId = useId();
  const errId = useId();
  const error = serverUrlError(serverUrl);
  const url = normalized(serverUrl);
  const insecure = !error && url.toLowerCase().startsWith("http://");

  return (
    <div className="space-y-3 text-sm">
      <label htmlFor={urlId} className="flex flex-col gap-1">
        <span className="text-xs font-medium">Server address the agent connects to</span>
        <input
          id={urlId}
          className={`${inputClass} font-mono`}
          value={serverUrl}
          spellCheck={false}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? errId : undefined}
          onChange={(e) => setServerUrl(e.target.value)}
        />
      </label>
      {error && (
        <p id={errId} role="alert" className="text-sm text-bad">
          {error}
        </p>
      )}
      {insecure && (
        <p role="note" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
          This address uses plain http://: the agent's traffic, including Docker commands, is not encrypted. Use it only
          on a network you trust.
        </p>
      )}
      <ol className="list-decimal space-y-1 pl-5 text-muted">
        <li>On the new host, create a folder with these two files.</li>
        <li>
          Run <code className="font-mono text-fg">docker compose up -d</code> in that folder.
        </li>
      </ol>
      <CopyBlock title="docker-compose.yaml" text={agentCompose(image)} />
      <CopyBlock title=".env" text={agentEnv(error ? serverUrl : url, joinToken)} />
      <p className="text-xs text-muted">
        The join token works once and until {formatDate(expiresAt)}. It is shown only now.
      </p>
    </div>
  );
}
