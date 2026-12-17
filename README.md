<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/boxship-logo-white.png">
  <img src="assets/brand/boxship-logo.png" width="380" alt="BoxShip">
</picture>

<p><strong>Self-hosted Docker management for all your hosts, from one browser tab</strong></p>

<p>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/docker.yml"><img src="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/docker.yml/badge.svg" alt="Build status"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/releases/latest"><img src="https://img.shields.io/github/v/release/Fahed-Alhammadi/BoxShip?label=release" alt="Latest release"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/pkgs/container/boxship"><img src="https://img.shields.io/badge/GHCR-boxship-blue?logo=docker" alt="GitHub Container Registry"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="MIT License"></a>
</p>

<p><a href="https://fahed-alhammadi.github.io/BoxShip/">Website</a> · <a href="#quick-start">Quick start</a> · <a href="docs/guide.md">Guide</a> · <a href="SECURITY.md">Security</a> · <a href="CHANGELOG.md">Changelog</a></p>

</div>

BoxShip manages the Docker engines on all your servers from one web interface: containers, images,
networks, volumes, Compose stacks, metrics and image updates, for several users with their own
access. It ships as one container image for `linux/amd64` and `linux/arm64`. The same image runs as
a small agent on your other hosts and connects out to the server, so they need no open ports.

![BoxShip containers in the dark theme: the menu grouped by Host, Infrastructure, Deployment and Administration with a colour for each kind of resource, and the inventory grouped by project with search, filters, state, health, image, published ports, CPU and memory](screenshots/web/21-containers-dark.png)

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

## Quick start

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
  proxy serve BoxShip on a domain. See [Behind a reverse proxy](#configuration).
- **Built-in HTTPS.** Set `BOXSHIP_TLS_CERT` and `BOXSHIP_TLS_KEY` in `.env` and open `https://<server>:8080`.

Over HTTPS the session cookie is marked `Secure` automatically.

### Add more hosts

Open **Hosts → Add host**. BoxShip shows a short `docker-compose.yaml` and `.env` for the new host;
copy them to that host and run `docker compose up -d`. The agent connects to your server and the
host appears within seconds. See [Adding a remote host](docs/guide.md#adding-a-remote-host).

## Configuration

Only the admin password is required (as `BOXSHIP_ADMIN_PASSWORD` or as a file). Everything else is optional:

| Variable | Purpose |
| --- | --- |
| `PUID`, `PGID` | User and group BoxShip runs as (default `1000`) |
| `BOXSHIP_ADMIN_USERNAME`, `BOXSHIP_ADMIN_PASSWORD` | First administrator, created on first start |
| `BOXSHIP_ADMIN_PASSWORD_FILE` | A file with the password (a Docker secret), instead of `BOXSHIP_ADMIN_PASSWORD` |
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

## Updating

Update from **Maintenance** in the menu (Settings → BoxShip maintenance), which backs up the database first (you can turn that
off for one update) and restores the current version if the new one fails to start, or from the
command line:

```bash
docker compose pull && docker compose up -d
```

The same page lists the database backups to download or delete; restoring one is a few commands on
the server ([guide](docs/guide.md#backups)).

**Back up** the `./data` folder. It holds the database and `secret.key`, without which saved
passwords and secrets cannot be read.

## Documentation

- [Guide](docs/guide.md): remote hosts, stacks, templates, registries, metrics, GPUs,
  image updates, every setting, reverse proxies, security notes and known limitations
- [Architecture](docs/architecture.md): how the server, agents and helpers fit together
- [Security policy](SECURITY.md): supported versions, reporting a vulnerability, running BoxShip safely
- [Changelog](CHANGELOG.md): what changed in each release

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
