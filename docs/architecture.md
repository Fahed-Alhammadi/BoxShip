# BoxShip architecture

A one-page overview of how BoxShip is built. [Installing](guides/install.md) and the [guide](guide.md) cover
using it; [SECURITY.md](../SECURITY.md) covers reporting problems.

## Components

BoxShip is one Go binary, `boxship`, shipped in one container image (`linux/amd64`, `linux/arm64`).
The same image runs in two modes:

| Part | What it does |
|---|---|
| **Server** (`boxship server`, the default) | HTTP API, WebSockets and the web UI; the SQLite database; users, sessions and access checks. Manages its own host when the Docker socket is mounted (the "local" host). |
| **Embedded UI** | React + TypeScript, built with Vite and embedded into the binary (`go:embed`). There is no separate web server. |
| **Agent** (`boxship agent`) | Runs on each remote host next to its Docker socket and connects **out** to the server. Holds no users, sessions or settings of its own. |
| **Tunnel** | One WebSocket from agent to server (`/api/agent/connect`), with [yamux](https://github.com/hashicorp/yamux) streams inside it. |
| **Stacks runner** | Runs `docker compose` on the host that owns the stack: in the server process for the local host, in the agent for a remote host. |
| **Live pages** | The server reads the Docker events of each host while a page is open, and tells open pages what changed over one Server-Sent Events stream. |
| **Metrics** | A collector in the server samples every host and container on a fixed interval and keeps the history in SQLite; a live view polls a watched host every few seconds. |
| **Updates** | An update checker compares running images with their registries; update jobs pull by digest, recreate and verify, and roll back on failure. |
| **Self-update** | A short-lived updater container, started from BoxShip's current image, replaces the server or an agent container and restores it if the new version is not healthy. |

## How a request reaches a remote host

1. The browser calls the server's API (session cookie + CSRF token). The server checks the session
   and the user's access to that host in one place; a host the user may not see answers "unknown host".
2. The server opens a new yamux stream to that host's agent through the existing WebSocket. Only the
   server opens streams; the agent never sends requests to the server's API.
3. There are two stream kinds:
   - **docker**: a raw byte pipe to the host's Docker socket. The server uses the normal Docker Go
     SDK client with a dialer that opens such a stream, so logs, exec, stats and events stream
     exactly as they do locally.
   - **agent**: a small HTTP API for work that must happen on the host itself (deploying stacks,
     host counters for metrics, GPU list, updater results).
4. The local host uses the same code paths in the server process, so every feature works the same on
   every host.

Enrolment: an administrator adds a host and gets a single-use, expiring **join token**. On its first
connection the agent creates an Ed25519 key and the server pins it; later connections prove that key
in a handshake bound to the address the agent dialled. Re-pairing issues a new token and revokes the
old key. An agent with a different tunnel protocol or major version is refused with "update the
agent" (except agents of the previous major version, accepted with a warning so they can be updated
from the UI); other version differences show a warning on the host.
The agent trusts the server address in `BOXSHIP_SERVER_URL`: point it only at a name you control
(with HTTPS, a certificate for that name). An agent that connects to someone else's server gives that
server its host. Each agent signs the name it dialled; when Settings → Email has a public address,
the server accepts only that name (any port) or an IP address, so a server that relays the handshake
of an agent pointed at another name cannot pose as the agent here. Without a public address the
server accepts the name the request arrived for, so such a relay is not stopped.

## How a change reaches an open page

1. While at least one page is open, the server reads the Docker events of every online host through the same connection as
   everything else, so agents need nothing new. Changes made through BoxShip's own API are announced too.
2. It merges them to at most one message per host and second and sends it over `GET /api/updates/events`. A message says where
   something changed (IDs, a stack name, a host's state), never what, and only to users with access to that host.
3. The page reads the new state with an ordinary request, with the usual access check. If the stream is cut, it refreshes on a
   timer.

The stream never extends a session. It ends when the session ends and when the server stops.

## Where data lives

Everything is in the `/data` volume (`./data` on the host):

| File | Contents |
|---|---|
| `boxship.db` | SQLite (pure Go, no cgo): users, teams, grants, sessions, hosts and agent keys, stacks, registries, settings, metrics history, update results and jobs. |
| `secret.key` | 32 random bytes created on first start (mode 0600). Encrypts two-factor secrets, registry passwords and stack `.env` files (AES-256-GCM) and keys the recovery-code hashes. Back it up with the database. |
| `backups/` | A copy of the database made before every server update (the last three). |
| `self-update/` | One record per updater run, so only the expected updater's result is trusted. |

An agent's `/data` holds only its key (`agent.key`) and enrolment state. Stack files are stored in the
database; the copies written into each host's stacks folder are for reference only and never read
back by a deploy.

## Security model in brief

- **The Docker socket is root on its host.** Anyone who can use BoxShip on a host can control that
  host; access to the host BoxShip runs on means control of BoxShip itself.
- **Sign-in:** Argon2id password hashes, database-backed sessions with a sliding expiry, CSRF tokens
  on every state-changing request, same-origin checks on WebSockets, rate limits on failed sign-ins,
  optional TOTP two-factor sign-in with recovery codes. The first administrator comes from `.env`, so
  an instance is never reachable unclaimed.
- **Access:** administrators see every host; other users see the hosts granted to them or their
  teams, with full control inside them. Open consoles and logs are re-checked every 30 seconds; live updates end at once.
- **Agents are untrusted input** for the server: the server never accepts requests from an agent,
  never dials an address an agent supplies, caps every response, and stores host metrics keyed by
  its own clock with per-host limits. A compromised agent host gains nothing beyond its own host;
  a compromised server controls every host it manages.
- **Runs without root:** the entrypoint starts as root only to give `/data` (and the stacks folder)
  to `PUID:PGID` and add the socket's group, then drops every capability. The container has a
  read-only root filesystem.
- **Helper containers** (volume browsing, disk usage, updater) run from BoxShip's own image with no
  network, no capabilities beyond what each needs, read-only mounts where possible and memory and
  process limits.
- **Outbound fetches** (template lists, Git stack files) go through one guarded HTTPS client that
  checks every dialled address; Docker Hub update checks use `HEAD` requests only.

## Stability promises

These hold for every 1.x release:

- **Database migrations are additive within a major version**: new tables and new columns with
  defaults only, never drops, renames or changed meanings. A server rolled back to an older 1.x
  release runs on a database a newer 1.x release already used.
- **The updater contract is stable**: the updater's arguments, its result format, its container
  labels and `boxship healthcheck [--connected]` stay compatible, so the updater of any 1.x release
  can update to any later 1.x release.
- **Agents follow the server:** agents are updated to the server's own version. Within a major
  version, an older agent keeps working with a warning; a server of the next major version still
  accepts agents of the previous one, so they can be updated from the UI.
- **Configuration stays small:** `docker-compose.yaml` and `.env` from an earlier 1.x release keep
  working. Behaviour and limits are settings in the app, not environment variables.
