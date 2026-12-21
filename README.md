<div align="center">

<img src="assets/brand/boxship-mark.png" width="88" alt="BoxShip logo">

<h1>BoxShip</h1>

<p><strong>Self-hosted Docker management for all your hosts,<br>from one browser tab</strong></p>

<p>
  <a href="CHANGELOG.md"><img src="https://img.shields.io/github/v/release/Fahed-Alhammadi/BoxShip?label=release&color=015ad0" alt="Latest release"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/docker.yml"><img src="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/docker.yml/badge.svg" alt="Build and test status"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/security.yml"><img src="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/security.yml/badge.svg" alt="Security audit status"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/pkgs/container/boxship"><img src="https://img.shields.io/badge/GHCR-boxship-015ad0?logo=docker&logoColor=white" alt="Image on GitHub Container Registry"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-09224a" alt="MIT License"></a>
</p>

<p><a href="https://fahed-alhammadi.github.io/BoxShip/">Website</a> · <a href="#install">Install</a> · <a href="#features">Features</a> · <a href="CHANGELOG.md">What's new</a> · <a href="SECURITY.md">Security</a></p>

</div>

![BoxShip containers in the dark theme: the menu grouped by Host, Infrastructure, Deployment and Administration with a colour for each kind of resource, and the inventory grouped by project with search, filters, state, health, image, published ports, CPU and memory](screenshots/web/21-containers-dark.png)

BoxShip manages the Docker engines on all your servers from one web interface: containers, images,
networks, volumes, Compose stacks, metrics and image updates, for several users with their own
access. It ships as one container image for `linux/amd64` and `linux/arm64`. The same image runs as
a small agent on your other hosts and connects out to the server, so they need no open ports.

## Why BoxShip

- **One image, every host.** The same image is the server and the agent. Agents dial out to the
  server, so remote hosts need no open port and no exposed Docker socket.
- **Updates you can undo.** You review exactly what will restart. A new version that fails its
  health check is replaced by the old one again, and BoxShip backs up its own database before it
  updates itself.
- **Your server, your data.** No telemetry, no account with anyone, no third-party requests from
  the interface. Everything lives in one data folder you can back up.
- **Hardened by default.** It runs as your `PUID:PGID` with no capabilities left, from a read-only
  container, with two-factor sign-in and passkeys for every user.
- **Two short files to run it.** A `docker-compose.yaml` and a `.env` with four lines; every other
  setting is in the app and applies without a restart.

## Contents

- [Features](#features)
- [Install](#install)
- [Everyday use](#everyday-use)
- [Updating](#updating)
- [Backup and restore](#backup-and-restore)
- [Configuration](#configuration)
- [Screenshots](#screenshots)
- [Tech stack](#tech-stack)
- [Project structure](#project-structure)
- [Build from source](#build-from-source)
- [Known limitations](#known-limitations)
- [Security](#security)
- [Support](#support)
- [Contributing](#contributing)
- [License](#license)

## Features

- **Every host in one place.** An overview for each host that leads with what needs a look, and
  its containers, images, published ports, networks, volumes and activity, on your local engine and
  on remote hosts through agents. Live logs, an
  in-browser console and live stats. Lists sort and filter, and several rows can be started,
  stopped, restarted or removed together.
- **Compose stacks.** Write and deploy `compose.yaml` in the browser with checks as you type, adopt
  existing Compose projects, and start apps from a catalogue of templates.
- **Safe updates.** See which containers and stacks are behind, one row per workload. Review shows
  exactly what will restart, and Update runs exactly that list. If a new version fails, the old one
  comes back by itself, and the history shows the image before and after. BoxShip updates itself
  and its agents the same way, with a database backup first that you can download, delete or skip.
  Nothing is updated without a click, unless you switch on automatic updates for a container or
  stack (they run at the scheduled check; Check now only checks). The page shows checks and updates
  as they happen, with progress, without reloading.
- **Metrics and GPUs.** Live and historical CPU, memory, disk and network for every host and
  container. For NVIDIA GPUs: requests in the container form, and each card's load, temperature,
  memory, power and fan on the host's GPUs page.
- **Users and teams.** Give people access to the hosts they need, with two-factor sign-in, recovery
  codes, passkeys and saved registry logins.
- **Email.** Through your own mail server: password reset links, a welcome email, and a note to
  administrators when an automatic update fails or a host stays offline.
- **Easy to find your way.** Each kind of resource has its own colour (containers blue, stacks
  violet, images magenta, networks and ports teal, volumes ochre), in the menu and before each name
  in the lists. Status badges carry a symbol, so they never rest on colour alone.
- **Yours.** Light and dark themes that follow your device, and settings that apply without a restart. No telemetry: nothing
  about you or your containers leaves your server.

## Install

You need Linux with Docker Engine and Docker Compose v2. GPU readings also need the
[NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/) on the host. BoxShip uses two files:

```bash
mkdir boxship && cd boxship
curl -fsSLO https://raw.githubusercontent.com/Fahed-Alhammadi/BoxShip/main/docker-compose.yaml
curl -fsSL https://raw.githubusercontent.com/Fahed-Alhammadi/BoxShip/main/.env.example -o .env
chmod 600 .env
```

In `.env`, set `BOXSHIP_ADMIN_PASSWORD` to a password of at least 12 characters, and `PUID`/`PGID`
to the user that should own the data folder (`id -u` and `id -g`):

```env
PUID=1000
PGID=1000
BOXSHIP_ADMIN_USERNAME=admin
BOXSHIP_ADMIN_PASSWORD=change-me-to-a-long-password
```

Start BoxShip and open `http://<server>:8080`:

```bash
docker compose up -d
```

> [!WARNING]
> **Access to the Docker socket is root access to the host.** Anyone who can sign in and use a host
> can control it. Use a strong password, turn on two-factor sign-in, and don't expose BoxShip to
> untrusted networks.

### Sign in safely

Plain `http://` sends your password and session in clear text. That is fine on a home network you
trust. Anywhere else, pick one of these before you sign in for the first time:

- **SSH tunnel** (nothing else to set up). Publish the port on loopback only, `"127.0.0.1:8080:8080"`
  in `docker-compose.yaml`, then from your computer run `ssh -L 8080:127.0.0.1:8080 <server>` and
  open `http://localhost:8080`.
- **Reverse proxy with HTTPS** (Caddy, Traefik, nginx). Publish on loopback the same way and let the
  proxy serve BoxShip on a domain. See [Configuration](#configuration).
- **Built-in HTTPS.** Set `BOXSHIP_TLS_CERT` and `BOXSHIP_TLS_KEY` in `.env` and open `https://<server>:8080`.

Over HTTPS the session cookie is marked `Secure` automatically.

### Add more hosts

Open **Hosts → Add host**. BoxShip shows a short `docker-compose.yaml` and `.env` for the new host;
copy them to that host and run `docker compose up -d`. The agent connects to your server and the
host appears within seconds. See [Adding a remote host](docs/guide.md#adding-a-remote-host).

## Everyday use

- **Hosts** lists every engine with its CPU, memory, disk and update counts. Pick one to see its
  overview, containers, stacks, images, ports, networks and volumes.
- **Containers** opens logs, a console, live stats and settings for each container. Select several
  rows to start, stop, restart or remove them together.
- **Stacks** holds your Compose projects: write a `compose.yaml` in the browser, deploy it, or adopt
  a project that already runs.
- **Updates** shows which workloads are behind. Review, then Update; switch on Automatic for the
  ones that should follow new images by themselves.
- **Settings** has your account, two-factor sign-in and passkeys, and for admins the users and
  teams, registries, email and server limits.


The full reference:

- [Guide](docs/guide.md): remote hosts, stacks, templates, registries, metrics, GPUs,
  image updates, every setting, reverse proxies, security notes and known limitations
- [Architecture](docs/architecture.md): how the server, agents and helpers fit together
- [Security policy](SECURITY.md): supported versions, reporting a vulnerability, running BoxShip safely
- [Changelog](CHANGELOG.md): what changed in each release

## Updating

Update from **Maintenance** in the menu (Settings → BoxShip maintenance), which backs up the database first (you can turn that
off for one update) and restores the current version if the new one fails to start, or from the
command line:

```bash
docker compose pull && docker compose up -d
```

## Backup and restore

Before it updates itself, BoxShip saves a copy of its database. **Settings → BoxShip maintenance**
lists these backups to download or delete; restoring one is a few commands on the server
([guide](docs/guide.md#backups)).

**Back up** the `./data` folder too. It holds the database and `secret.key`, without which saved
passwords and secrets cannot be read.

## Configuration

Only the admin password is required (as `BOXSHIP_ADMIN_PASSWORD` or as a file). Everything else is optional:

| Variable | Purpose |
| --- | --- |
| `PUID`, `PGID` | User and group BoxShip runs as (default `1000`) |
| `BOXSHIP_ADMIN_USERNAME`, `BOXSHIP_ADMIN_PASSWORD` | First administrator, created on first start |
| `BOXSHIP_ADMIN_USERNAME_FILE`, `BOXSHIP_ADMIN_PASSWORD_FILE` | Files with the username and password (Docker secrets), instead of the variables |
| `BOXSHIP_TRUSTED_PROXIES` | Addresses of your reverse proxy, so sign-in limits apply per visitor |
| `BOXSHIP_SECURE_COOKIES` | `auto` (default), `true` or `false` |
| `BOXSHIP_TLS_CERT`, `BOXSHIP_TLS_KEY` | Built-in HTTPS, if you don't use a reverse proxy |
| `BOXSHIP_STACKS_DIR` | Stacks folder (default `/opt/boxship/stacks`) |

Limits, timeouts, metrics and update checks are set in **Settings → Server** and apply at once.

**Behind a reverse proxy**, serve BoxShip at the root of a domain, publish the port as
`"127.0.0.1:8080:8080"`, and make sure the proxy forwards WebSockets and the `Host` header (Caddy
and Traefik do this by default). The Updates pages also keep a live event stream open; a proxy that
buffers it only makes them refresh once a minute instead. Examples for nginx and proxy containers are in the
[guide](docs/guide.md#behind-a-reverse-proxy).

### Docker secrets

The admin username and password, and an agent's join token, can come from files instead of `.env`,
so they stay out of `docker inspect`. Set `<NAME>_FILE` to the file's path and leave `<NAME>` out:

```yaml
services:
  boxship:
    # ...
    environment:
      BOXSHIP_ADMIN_PASSWORD_FILE: /run/secrets/boxship_admin_password
    secrets:
      - boxship_admin_password

secrets:
  boxship_admin_password:
    file: ./admin_password.txt
```

The container reads the file when it starts, while it is still root, so a file only root can read
(`chmod 600`) works. Setting a variable and its `_FILE` form together, or a missing or empty file,
stops the container with a one-line error. Details: [Secrets from files](docs/guide.md#secrets-from-files).

## Screenshots

| Host dashboard | GPUs |
| --- | --- |
| ![Host overview with containers, local images, port bindings and pending updates, the latest workload update, host resources and the container inventory](screenshots/web/03-host-overview.png) | ![GPUs page with a card's load, temperature, memory, power and fan](screenshots/web/60-gpus.png) |
| **Stack editor** | **Workload updates** |
| ![Stack editor with compose.yaml, line numbers and warnings](screenshots/web/35-stack-editor.png) | ![Workload updates page: each container or stack is one row with its change, an Automatic switch and Review](screenshots/web/50-host-updates.png) |
| **Hosts** | **Host metrics** |
| ![Hosts page with CPU, memory and disk meters, network rates and update counts for each host](screenshots/web/32-hosts-dark.png) | ![Host metrics with live tiles and 24-hour history charts](screenshots/web/44-host-metrics-dark.png) |
| **Database backups** | **Updating BoxShip** |
| ![BoxShip maintenance page with the database backups made before updates, each with Download and Delete](screenshots/web/61-database-backups.png) | ![Update server confirmation with the "Back up the database first" switch turned off](screenshots/web/62-update-without-backup.png) |

The [website](https://fahed-alhammadi.github.io/BoxShip/) shows each area with its screen.

## Tech stack

| Part | Technology |
| --- | --- |
| Server | Go 1.27, [chi](https://github.com/go-chi/chi), official Docker SDK (`moby/moby/client`), [coder/websocket](https://github.com/coder/websocket) |
| Agent tunnel | [hashicorp/yamux](https://github.com/hashicorp/yamux) over one WebSocket, Ed25519 agent keys |
| Stacks | `docker compose` CLI on each host; server-side checks with [compose-go](https://github.com/compose-spec/compose-go) |
| Storage | SQLite ([modernc.org/sqlite](https://modernc.org/sqlite), no cgo); secrets sealed with AES-256-GCM |
| Auth | Argon2id, database-backed sessions, TOTP (RFC 6238) |
| Web UI | React 19, TypeScript, Vite, Tailwind CSS 4, TanStack Query, React Router, xterm.js, CodeMirror 6, Lucide icons, Inter and JetBrains Mono |
| Image | Debian (slim), multi-stage, multi-arch via Buildx |
| CI | GitHub Actions: tests, image build, smoke tests, weekly dependency audit, release to ghcr.io |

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
  metrics/  hostprobe/  metrics collector and history; host counters read from /proc
  auth/  secret/      passwords, sessions, TOTP, recovery codes; data/secret.key sealing
  store/              SQLite store and migrations
  templates/          app templates; safefetch/ is their guarded HTTPS client
  settings/           Settings → Server
  config/  validate/  webui/  environment, input checks, the embedded UI
  e2e/                in-process end-to-end tests: server, real agents and fake engines
web/                  React + TypeScript UI (built into internal/webui/dist and embedded)
agent/                the agent's docker-compose.yaml and .env.example
docker/entrypoint.sh  container start: hand /data to PUID:PGID, drop root
templates/stacks/     compose files of the built-in stack templates
scripts/              release script and Docker smoke tests
docs/                 user guide and architecture overview
Website/              project website (GitHub Pages)
screenshots/          current interface screenshots
```

See the [architecture overview](docs/architecture.md) for how the parts fit together.

## Build from source

You need Go 1.27, Node.js 24 and Docker.

```bash
git clone https://github.com/Fahed-Alhammadi/BoxShip.git && cd BoxShip
docker build -t boxship:dev .
```

To work on the code without building the image, see the development setup in
[CONTRIBUTING.md](CONTRIBUTING.md).

## Known limitations


- GPU readings are live only: the charts cover the time the page has been open, nothing is stored, and there is no reading per container. Only NVIDIA GPUs.
- No image signature verification; no update schedules, maintenance windows or notifications
  (automatic updates run when the scheduled check finds a newer image). Stopped containers that are not part of a stack are not checked for updates.
- A rollback restores the previous image, never data: if a new version changed its data, rolling
  back does not undo that.
- A multi-platform image whose index changed only for another platform can show "Update" once.
- On Docker Desktop, host metrics are those of Docker's VM.
- Sub-path proxying (`https://example.com/docker/`) is not supported; serve BoxShip at the root of
  a (sub)domain.
- Image builds use the engine's classic builder (no BuildKit-only Dockerfile features).

## Security

Access to the Docker socket is root access to the host, so treat BoxShip like any root login. See
[SECURITY.md](SECURITY.md) for supported versions, how to report a vulnerability privately, and how
to run BoxShip safely. Release images are signed with cosign; how to verify one is in the same file.

## Support

Questions and bug reports go to [GitHub Issues](https://github.com/Fahed-Alhammadi/BoxShip/issues).
Please include the BoxShip version (Settings → About) and what you did. Never post passwords,
tokens or your server's address.

## Contributing

Contributions are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup and
checks, and report security problems privately as described in [SECURITY.md](SECURITY.md).

## License

BoxShip is released under the [MIT License](LICENSE). It includes
[hashicorp/yamux](https://github.com/hashicorp/yamux) under the
[Mozilla Public License 2.0](https://www.mozilla.org/en-US/MPL/2.0/),
[go-webauthn/webauthn](https://github.com/go-webauthn/webauthn) under the
[BSD 3-Clause License](https://github.com/go-webauthn/webauthn/blob/master/LICENSE) and the Inter and JetBrains Mono typefaces under
the [SIL Open Font License 1.1](https://openfontlicense.org).

---

© 2026 Fahed Alhammadi. All rights reserved.
