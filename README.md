<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/boxship-logo-white.png">
  <img src="assets/brand/boxship-logo.png" width="380" alt="BoxShip">
</picture>

<p><strong>Self-hosted Docker management for all your hosts, from one browser tab</strong></p>

<p>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/docker.yml"><img src="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/docker.yml/badge.svg" alt="Build status"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/security.yml"><img src="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/security.yml/badge.svg" alt="Security audit status"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/releases/latest"><img src="https://img.shields.io/github/v/release/Fahed-Alhammadi/BoxShip?label=release" alt="Latest release"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/pkgs/container/boxship"><img src="https://img.shields.io/badge/GHCR-boxship-blue?logo=docker" alt="GitHub Container Registry"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="MIT License"></a>
</p>

<p><a href="https://fahed-alhammadi.github.io/BoxShip/">Website</a> · <a href="#quick-start">Quick start</a> · <a href="docs/guide.md">Guide</a> · <a href="docs/architecture.md">Architecture</a> · <a href="SECURITY.md">Security</a></p>

</div>

BoxShip manages the Docker engines on all your servers from one web interface: containers, images,
networks, volumes, Compose stacks, metrics and image updates, for several users with their own
access. It is a single Go binary with an embedded React interface, shipped as one container image
for `linux/amd64` and `linux/arm64`. The same image runs as a small agent on your other hosts, which
connects out to the server, so remote hosts need no open ports.

![BoxShip container list with state, ports, Compose project, update badges and actions](screenshots/web/04-containers.png)

> **Status:** stable. BoxShip 1.x is released as `ghcr.io/fahed-alhammadi/boxship`; see the
> [release notes](https://github.com/Fahed-Alhammadi/BoxShip/releases/latest) and the
> [changelog](CHANGELOG.md).

## Features

**Docker on every host**
- Remote hosts through agents: add a host, copy the short compose file BoxShip shows, start it there.
  Every feature works on remote hosts, live streams included.
- Containers at a glance with state, uptime, ports and Compose project; start, stop, restart, pause,
  kill and remove; live logs, an in-browser console, live stats and the process list.
- One form to create, edit and duplicate containers (ports, mounts, environment, network, limits,
  capabilities, devices, GPUs). Editing keeps the old container until the new one runs and puts it
  back if anything fails.
- Images: pull and build (Dockerfile, context tar or Git URL) with live progress, tag, export,
  import and prune. Networks (bridge, macvlan, ipvlan) and volumes, with a read-only file browser.
- The engine's live event stream with filters and the last hour of history.

**Compose stacks and apps**
- Write `compose.yaml` and `.env` in the browser with highlighting and checks as you type, then
  deploy, redeploy, stop, start or remove with the output live. Each host runs its own stacks.
- External Compose projects are listed and can be **adopted** as BoxShip stacks.
- App templates: a built-in catalogue with safe defaults, plus any list in the v2/v3 app-template
  JSON format.
- Saved registry logins for Docker Hub, ghcr.io and private registries, stored encrypted and sent
  only to the host doing the work.

**Metrics and GPUs**
- A home page with CPU, memory, disk and network for every host; per-host metrics with live tiles
  and history charts; history for every container. Kept in BoxShip's own database, sent nowhere.
- NVIDIA GPU detection per host and a GPU section in the container form.

**Updates**
- Image update checks on every host, without counting against Docker Hub's pull limit.
- One-click update of a container or stack: pulls exactly the image you saw, recreates it, and
  rolls back by itself if the new one does not start or turns unhealthy. **Update all** per host.
- BoxShip updates itself and its agents from the browser, with a database backup first and an
  automatic rollback. Nothing is ever updated without a click.

**Users and security**
- Users and teams with access to chosen hosts; administrators see everything.
- Two-factor sign-in (TOTP) with recovery codes, Argon2id passwords, server-side sessions, CSRF
  protection and sign-in rate limits.
- A hardened container: read-only root filesystem, every capability dropped, runs as your
  `PUID`/`PGID`. BoxShip cannot stop or remove its own container from the interface.

**Look and settings**
- Behaviour and limits are set in **Settings → Server** and applied without a restart.
- Your own name, logo, icon, sign-in banner and accent colour in **Settings → Branding**.
- Light and dark themes, usable on a phone.

## Screenshots

| Hosts with metrics | Host metrics |
| --- | --- |
| ![Hosts page with CPU, memory and disk meters, network rates and update counts for each host](screenshots/web/02-hosts.png) | ![Host metrics with live tiles and 24-hour history charts](screenshots/web/43-host-metrics.png) |
| **Stack editor** | **App templates** |
| ![Stack editor with compose.yaml, line numbers and warnings](screenshots/web/35-stack-editor.png) | ![App template catalogue with container and stack templates](screenshots/web/38-templates.png) |
| **Image updates** | **BoxShip updates** |
| ![Host updates page with old and new digests, Update and Update all](screenshots/web/50-host-updates.png) | ![BoxShip updates page with the current version, a new version and the agents table](screenshots/web/53-boxship-updates.png) |
| **Console** | **Dark mode** |
| ![Shell session in a running container in the browser](screenshots/web/07-console.png) | ![Container list in dark mode](screenshots/web/21-containers-dark.png) |

More screenshots of every page are in [`screenshots/web`](screenshots/web) and on the
[website](https://fahed-alhammadi.github.io/BoxShip/).

## How it works

```text
Browser ──HTTPS──► reverse proxy ──► BoxShip server container
                                      ├─ Web UI + JSON API + WebSockets (Go, chi)
                                      ├─ Metrics collector, update checker, update jobs
                                      ├─ SQLite (users, hosts, stacks, registries, metrics, jobs)
                                      └─ Docker socket ──► this host's engine
                                             ▲
                     one outbound WebSocket  │  (yamux streams: Docker API, stacks, host metrics)
                                             │
            Agent container on host B ───────┤──► host B's engine
            Agent container on host C ───────┘──► host C's engine
```

- The **server** talks to its own engine through the mounted socket and to every other engine
  through that host's **agent**. Agents dial out to the server, prove themselves with their own key
  and carry Docker traffic through one tunnel; the server never accepts requests from an agent.
- **Stacks** are stored in the database and deployed by each host with the `docker compose` CLI,
  reading the compose file from the database, never from disk.
- **Updates** pull by digest, keep the old image for rollback, recreate, and wait for the new
  container to prove itself before the old one is removed.

More detail: [architecture overview](docs/architecture.md).

## Requirements

- Linux with Docker Engine and Docker Compose v2 (`linux/amd64` or `linux/arm64`); Docker Desktop
  also works.
- Port 8080 (or any port you choose) for the web interface; remote hosts need no open ports.
- For GPU containers: an NVIDIA GPU and the
  [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/) on that host.

## Quick start

BoxShip needs two files: `docker-compose.yaml` and `.env`.

```bash
mkdir boxship && cd boxship
curl -fsSLO https://raw.githubusercontent.com/Fahed-Alhammadi/BoxShip/main/docker-compose.yaml
curl -fsSL https://raw.githubusercontent.com/Fahed-Alhammadi/BoxShip/main/.env.example -o .env
chmod 600 .env
```

`docker-compose.yaml`:

```yaml
services:
  boxship:
    image: ghcr.io/fahed-alhammadi/boxship:latest
    container_name: boxship
    restart: unless-stopped
    ports:
      - "8080:8080"                 # behind a reverse proxy on this host: "127.0.0.1:8080:8080"
    env_file: .env
    volumes:
      - ./data:/data                # BoxShip's own data (database)
      - /var/run/docker.sock:/var/run/docker.sock   # remove to not manage this host
      - /opt/boxship/stacks:/opt/boxship/stacks   # stacks; must be the same path on both sides
      - /proc:/host/proc:ro         # host CPU, memory and network for the dashboards
    read_only: true
    tmpfs: [/tmp]
    security_opt: [no-new-privileges:true]
    cap_drop: [ALL]
    cap_add: [CHOWN, SETUID, SETGID]  # used only at startup to switch to PUID/PGID
```

`.env`:

```env
PUID=1000
PGID=1000
BOXSHIP_ADMIN_USERNAME=admin
BOXSHIP_ADMIN_PASSWORD=change-me-to-a-long-password
```

1. In `.env`, set `BOXSHIP_ADMIN_PASSWORD` to a password of at least 12 characters (the example
   value is refused). Set `PUID`/`PGID` to the user that should own `./data` (`id -u` and `id -g`).
2. Start BoxShip and open `http://<server>:8080`:

```bash
docker compose up -d
```

On start, BoxShip creates `./data`, gives it to `PUID`/`PGID`, generates its encryption key and drops
root. Sign-in works over plain HTTP on your LAN and switches to HTTPS-only cookies automatically
behind an HTTPS proxy. Everything else is configured in the web interface.

> [!WARNING]
> **The Docker socket is root access to this host.** Anyone who can sign in to BoxShip and use a
> host can run containers that control it. Use a strong password, turn on two-factor sign-in, and
> don't expose the port to untrusted networks.

### First run

1. **Sign in** as the admin from `.env`, then change the password under **Settings → Account** (or
   remove it from `.env`) and turn on two-factor sign-in.
2. **Hosts:** the server's own host is already there. Add your other hosts with **Add host**.
3. **Users:** add users and teams under **Settings → Users and teams** and give them the hosts they need.
4. **Stacks and templates:** deploy your first app from **Templates**, or write a stack.

## Adding a remote host

Each extra host runs the same image as an agent, which connects **out** to your server over one
WebSocket.

1. As an administrator, open **Hosts → Add host** and name it.
2. BoxShip shows a `docker-compose.yaml` and a `.env` with the server address and a single-use
   **join token**. Copy both into a new folder on that host and run `docker compose up -d`. (The same
   files are in [`agent/`](agent).)
3. The dialog switches to **Connected**, and the host appears on the Hosts page.

On its first connection the agent creates its own key and the server pins it; the token is then no
longer needed. Re-pairing, versions, private CAs, plain-HTTP servers and proxies are covered in the
[guide](docs/guide.md#adding-a-remote-host).

## Stacks, templates and registries

- **Stacks** need one folder per host, mounted at the **same path** inside and outside the
  container (`/opt/boxship/stacks` in the compose files; change it with `BOXSHIP_STACKS_DIR`).
  Compose runs without root and with a minimal environment; `include`, `extends.file` and `provider`
  are refused. Removing a stack keeps its data folders.
- **App templates**: container templates open the create form prefilled; stack templates fetch
  their compose file once and save it for review, never deploying directly. Administrators can add
  their own list in **Settings → Server**.
- **Registries**: logins live in **Settings → Registries**, encrypted with `data/secret.key`.
  Shared logins can be used by everyone without seeing the password.

Details: [Stacks](docs/guide.md#stacks), [App templates](docs/guide.md#app-templates),
[Registries](docs/guide.md#registries).

## Metrics and GPUs

Container metrics come through each host's engine; host metrics (CPU, load, memory, network) are
read on the host itself. The optional read-only `/proc:/host/proc:ro` line adds the host's network
counters. History is one sample a minute for 24 hours by default (about 4.5 MB per host per day with
30 containers), all adjustable in **Settings → Server**.

GPUs are detected from the engine's `nvidia` runtime or CDI devices and the host's
`/proc/driver/nvidia`; stacks use Compose's own `deploy.resources.reservations.devices` syntax.
See [Metrics](docs/guide.md#metrics) and [GPU](docs/guide.md#gpu).

## Image updates

BoxShip checks every running container and every stack against its registry two minutes after
start, then every 6 hours, or when you click **Check now**. Docker Hub is asked by the server with
`HEAD` requests only, which do not count as pulls; other registries are asked by each host's engine.

**Update** pulls exactly the image whose digest you saw, keeps the old one as
`boxship-rollback:…` for 7 days, recreates the container with the same settings and waits until it
runs (and is healthy). If it does not, the **same old container** is started again. Stacks update
only the services with a newer image. **Data is never rolled back.**

Full behaviour, logins and what is not checked: [Image updates](docs/guide.md#image-updates).

## Configuration

Only the admin password is required. See [.env.example](.env.example) for the template.

| Variable | Purpose |
| --- | --- |
| `PUID`, `PGID` | User and group BoxShip runs as; they own `./data` (default `1000`) |
| `BOXSHIP_ADMIN_USERNAME`, `BOXSHIP_ADMIN_PASSWORD` | First administrator, created on first start only (password ≥ 12 characters) |
| `BOXSHIP_TRUSTED_PROXIES` | Reverse proxy IPs/CIDRs whose `X-Forwarded-For` is trusted |
| `BOXSHIP_SECURE_COOKIES` | `auto` (default): `Secure` cookies whenever the browser uses HTTPS. `true`/`false` force it |
| `BOXSHIP_TLS_CERT`, `BOXSHIP_TLS_KEY` | Built-in HTTPS; set both or neither (usually a reverse proxy handles TLS) |
| `BOXSHIP_DOCKER_HOST` | Local engine address when it is not the mounted socket |
| `BOXSHIP_STACKS_DIR` | Stacks folder (default `/opt/boxship/stacks`), mounted at the same path on both sides |

Session length, sign-in limits, upload limits, console timeout, join token lifetime, stacks,
templates, metrics, update checks and log level are **Settings → Server** options, stored in the
database and applied without a restart. Every option, default and range is listed in
[Settings → Server](docs/guide.md#settings--server).

### Behind a reverse proxy

Serve BoxShip at the root of a (sub)domain and publish the port on loopback only
(`"127.0.0.1:8080:8080"`). The proxy must forward the `Host` header and WebSocket upgrades (logs,
console, stats, events and agents use WebSockets). For nginx:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    client_max_body_size 2g;   # image builds and imports
}
```

Caddy and Traefik forward `Host` and WebSockets by default. Set `BOXSHIP_TRUSTED_PROXIES` to your
proxy's address only (for a proxy on the host, the gateway of BoxShip's compose network, such as
`172.18.0.1`), so sign-in limits apply per visitor rather than to the proxy. More examples:
[Behind a reverse proxy](docs/guide.md#behind-a-reverse-proxy).

## Security

- Anyone with access to a host controls that host: that is what a Docker manager does. BoxShip makes
  sure nobody gains more than they were given: other hosts, other accounts, or the server from an agent.
- Passwords are hashed with Argon2id; two-factor secrets, registry passwords and stack `.env` files
  are encrypted with `data/secret.key`. Every change needs a CSRF token, and so does opening a console.
- The container starts as root only to give `/data` to `PUID`/`PGID` and add the socket's group, then
  runs with no capabilities. Helper containers (volume browsing, disk space, updates) run without
  network or capabilities.
- The server never accepts requests from an agent and never dials an address an agent supplies,
  so a compromised host gains nothing beyond itself. Join tokens are single use, expire and are
  stored only as hashes.

The full design is in [Security notes](docs/guide.md#security-notes). Report vulnerabilities
privately as described in [SECURITY.md](SECURITY.md).

### Locked out

An administrator resets passwords and two-factor sign-in under **Settings → Users and teams**. If no
administrator can sign in, use the `users` command in the container, as `PUID:PGID`:

```bash
docker exec -u 1000:1000 boxship boxship users list
docker exec -u 1000:1000 boxship boxship users reset-2fa admin
printf %s 'a-new-long-password' | docker exec -i -u 1000:1000 boxship boxship users set-password admin
```

## Backup and restore

Everything BoxShip keeps is in `./data`: the database (`boxship.db`), `secret.key` (without it,
two-factor secrets, registry passwords and stack `.env` files cannot be read) and automatic database
copies in `./data/backups/` made before each BoxShip update. Back up the whole folder and keep it
private. To restore, stop BoxShip and put the folder back. Each agent's `./data` holds only its key;
if it is lost, re-pair the host.

## Updating

An administrator updates BoxShip from **Settings → BoxShip updates**: it backs up the database,
updates the server through a short-lived updater container, then each agent, and restores the
current version if the new one is not healthy. The command line always works too:

```bash
docker compose pull
docker compose up -d
```

Agents update the same way in their own folder. Database changes within a major version only add
tables and columns, so rolling back stays possible. Details and recovery steps:
[Updating BoxShip](docs/guide.md#updating-boxship).

## Known limitations

- GPU memory and utilisation are not shown (BoxShip does not run `nvidia-smi`).
- No image signature verification; no automatic or scheduled updates, notifications or maintenance
  windows. Stopped containers that are not part of a stack are not checked for updates.
- A rollback restores the previous image, never data.
- A multi-platform image whose index changed only for another platform can show "Update" once.
- On Docker Desktop, host metrics are those of Docker's VM.
- Sub-path proxying (`https://example.com/docker/`) is not supported.
- Image builds use the engine's classic builder (no BuildKit-only Dockerfile features).

## Tech stack

| Part | Technology |
| --- | --- |
| Server | Go 1.27, [chi](https://github.com/go-chi/chi), official Docker SDK (`moby/moby/client`), [coder/websocket](https://github.com/coder/websocket) |
| Agent tunnel | [hashicorp/yamux](https://github.com/hashicorp/yamux) over one WebSocket, Ed25519 agent keys |
| Stacks | `docker compose` CLI on each host; server-side checks with [compose-go](https://github.com/compose-spec/compose-go) |
| Storage | SQLite ([modernc.org/sqlite](https://modernc.org/sqlite), no cgo); secrets sealed with AES-256-GCM |
| Auth | Argon2id, database-backed sessions, TOTP (RFC 6238) |
| Web UI | React 19, TypeScript, Vite, Tailwind CSS 4, TanStack Query, React Router, xterm.js, CodeMirror 6, Lucide icons, IBM Plex Sans and Mono (bundled) |
| Image | Alpine, multi-stage, multi-arch via Buildx |
| CI | GitHub Actions: tests, image build, smoke tests, weekly dependency audit, release to ghcr.io, website on GitHub Pages |

## Project structure

```text
cmd/boxship/          CLI: server, agent, users (lock-out recovery), healthcheck, version
internal/
  server/             HTTP API, middleware, WebSockets (logs, console, stats, events)
  docker/             Docker Engine API wrapper: containers, recreate, images, networks, volumes
  agent/  tunnel/     the agent, its connection loop, and the yamux tunnel with its handshake
  hosts/              local engine and agent sessions, host status
  stacks/  compose/   stack runner (docker compose) and compose file checks, Adopt
  updates/            image update checks, update and rollback jobs
  selfupdate/         BoxShip and agent updates through the updater container
  metrics/  hostprobe/ metrics collector and history; host counters read from /proc
  auth/  secret/      passwords, sessions, TOTP, recovery codes; data/secret.key sealing
  store/              SQLite store and migrations
  templates/          app templates; safefetch/ is their guarded HTTPS client
  branding/  settings/  Settings → Branding and Settings → Server
  config/  validate/  webui/   environment, input checks, the embedded UI
web/                  React + TypeScript UI (built into internal/webui/dist and embedded)
agent/                the agent's docker-compose.yaml and .env.example
docker/entrypoint.sh  container start: hand /data to PUID:PGID, drop root
templates/stacks/     compose files of the built-in stack templates
scripts/              release script and Docker smoke tests
docs/                 guide and architecture overview
Website/              project website (GitHub Pages)
screenshots/          current interface screenshots
```

## Development

Requirements: Go 1.27, Node.js 24, and Docker for the image and smoke tests.

```bash
# UI dev server on :5173 (proxies /api to :8080)
cd web && npm ci && npm run dev

# Server against your local Docker engine
BOXSHIP_DATA_DIR=./data BOXSHIP_ADMIN_USERNAME=admin BOXSHIP_ADMIN_PASSWORD='a-long-dev-password' \
  go run ./cmd/boxship

# Checks (the same as CI)
go vet ./... && go test -race ./...
cd web && npm run lint && npm run typecheck && npm test -- --run

# Image and end-to-end smoke tests
docker build -t boxship:dev .
bash scripts/docker-smoke.sh boxship:dev
```

The other smoke tests (`docker-smoke-agent.sh`, `-stacks.sh`, `-dashboards.sh`, `-updates.sh`) run
the same way. Releases are cut by the maintainer with `scripts/release.sh X.Y.Z`; CI publishes the
image only after every smoke test has passed against exactly that image.

## Contributing

Issues and pull requests are welcome. Open an [issue](https://github.com/Fahed-Alhammadi/BoxShip/issues)
first for larger changes, keep commits focused (Conventional Commits style), make sure the checks
above pass, and never include credentials. Report security problems privately (see
[SECURITY.md](SECURITY.md)), not in a public issue.

## License

BoxShip is released under the [MIT License](LICENSE). You may use, copy, modify, merge, publish,
distribute, sublicense and sell copies of the software, provided the copyright and permission notice
is included in all copies or substantial portions of it. The software is provided "as is", without
warranty of any kind.

BoxShip uses [hashicorp/yamux](https://github.com/hashicorp/yamux) unmodified, under the
[Mozilla Public License 2.0](https://www.mozilla.org/en-US/MPL/2.0/) (file-level copyleft, compatible
with MIT-licensed software); its source is available from that repository. The web interface bundles
the IBM Plex Sans and IBM Plex Mono typefaces under the
[SIL Open Font License 1.1](https://openfontlicense.org). Other dependencies use permissive licences
(MIT, BSD, ISC, Apache-2.0).

---

© 2026 Fahed Alhammadi. All rights reserved.
