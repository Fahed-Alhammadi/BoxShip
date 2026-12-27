<h1 align="center">
  <a href="https://fahed-alhammadi.github.io/BoxShip/"><img src="docs/assets/header.png" alt="BoxShip: every Docker host, one browser tab. Below, the list of hosts, each with its state, updates, stacks, CPU, memory and disk" width="100%"></a>
</h1>

<p align="center">
  <b>See, run and update the containers on all your servers from one page.</b><br>
  BoxShip is a web app for Docker that you host yourself, with an undo for updates that go wrong.
</p>

<p align="center">
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/releases/latest"><img src="https://img.shields.io/github/v/release/Fahed-Alhammadi/BoxShip?label=release&color=015ad0" alt="Latest release"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/docker.yml"><img src="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/docker.yml/badge.svg?branch=main" alt="Build and test status"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/security.yml"><img src="https://github.com/Fahed-Alhammadi/BoxShip/actions/workflows/security.yml/badge.svg?branch=main" alt="Security audit status"></a>
  <a href="https://github.com/Fahed-Alhammadi/BoxShip/pkgs/container/boxship"><img src="https://img.shields.io/badge/image-amd64%20%7C%20arm64-015ad0?logo=docker&logoColor=white" alt="Container image for amd64 and arm64"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-09224a" alt="MIT License"></a>
</p>

<p align="center">
  <a href="#quick-start"><b>Quick start</b></a> ·
  <a href="https://fahed-alhammadi.github.io/BoxShip/">Website</a> ·
  <a href="docs/README.md">Documentation</a> ·
  <a href="CHANGELOG.md">What's new</a> ·
  <a href="SUPPORT.md">Get help</a>
</p>

---

You have Docker on a server, maybe on a second one and on the NAS too. To see what runs, you open a terminal on each. To update,
you pull, restart and hope. BoxShip puts all of them on one page: what runs, what is behind, and what restarts when you say yes.
If a new version does not start, the old one comes back by itself.

## Contents

- [Why BoxShip](#why-boxship)
- [Quick start](#quick-start)
- [Features](#features)
- [How it works](#how-it-works)
- [Updating](#updating), [backup and restore](#backup-and-restore)
- [Documentation](#documentation)
- [Screenshots](#screenshots)
- [Development](#development)
- [Security](#security), [support](#support), [contributing](#contributing) and [license](#license)

## Why BoxShip

- **Updates you can undo.** You see what will restart before anything happens. A new version has to stay up or turn healthy, or
  the same old container is started again.
- **No open ports on your other servers.** A small agent there calls your BoxShip server, never the other way round.
- **It stays with you.** No telemetry and no account with anyone. Everything BoxShip knows is in one folder you can back up.
- **Few rights for itself.** It runs as your own user, with a read-only file system and no capabilities left. Each user can turn
  on two-factor sign-in and passkeys.
- **Two short files.** A `docker-compose.yaml` and a `.env` with four lines. Every other setting is in the app and applies without
  a restart.

## Quick start

You need Linux with Docker Engine and Docker Compose v2. The image is a download of about 90 MB.

```bash
mkdir boxship && cd boxship
curl -fsSLO https://raw.githubusercontent.com/Fahed-Alhammadi/BoxShip/main/docker-compose.yaml
curl -fsSL https://raw.githubusercontent.com/Fahed-Alhammadi/BoxShip/main/.env.example -o .env
chmod 600 .env
```

Open `.env` and set your own `BOXSHIP_ADMIN_PASSWORD`, 12 characters or more. If your user is not number 1000 (`id -u` tells you),
change `PUID` and `PGID` too. Then start it:

```bash
docker compose up -d
```

Open `http://YOUR_SERVER:8080` and sign in as `admin`. The containers of this server are already there. To add the next server,
choose **Hosts → Add host** and copy the two files it shows you.

> [!IMPORTANT]
> **Whoever can use a host in BoxShip has root on it**, because that is what access to Docker means. Use a strong password and
> two-factor sign-in. Outside a network you trust, use HTTPS or an SSH tunnel from the first sign-in on:
> [sign in safely](docs/guides/install.md#sign-in-safely).

## Features

### See everything that runs

<img src="docs/assets/containers.png" alt="The list of containers. Above it stand the stacks as cards with their containers. Each row has its state, symbols for logs, stats and console, its stack, image, published ports, CPU and memory" width="100%">

- Containers, images, networks, volumes, published ports and activity of each host
- Pages change by themselves, also when somebody else or the `docker` command did it
- A click on a container shows its state, logs, stats and a console in a sheet over the page
- Start, stop or remove several containers at once
- Search over all hosts with `Ctrl K`

### Update without fear

<img src="docs/assets/updates.png" alt="The updates of a host. On the left five containers with a tick, the image they run and the one that waits; on the right the order in which they restart, a note that a failed update rolls back by itself, and the button Update 5 workloads" width="100%">

- A mark on every container and stack that has a newer image
- Tick what you want, and see what restarts and in which order. Update runs exactly that list
- The old version back by itself after a failure, or by hand for 7 days
- Nothing updates without a click, unless you choose **Automatic** for it
- Your data is never rolled back: if a new version changed it, that stays

### Edit Compose stacks in the browser

<p align="center"><img src="docs/assets/stacks.png" alt="The editor with a compose.yaml. Beside it the checks warn about a fixed container name, a privileged container and the Docker socket" width="100%"></p>

- `compose.yaml` and `.env` with errors and warnings beside the line as you type
- Deploy and watch the output live
- Adopt a project you started by hand, under the same name
- 14 app templates to start from, or your own list

### Know how your hosts are doing

<img src="docs/assets/resources.png" alt="CPU, memory and disk of a host as rings and its network traffic, and below them charts of the last 24 hours" width="100%">

- CPU, memory, disk and network of each host and container, live and up to 7 days back
- Load, temperature, memory, power and fan of NVIDIA GPUs
- An email when an automatic update fails or a host stays offline, through your own mail server
- Users and teams who see only the hosts you give them

[**See the full list of features**](docs/features.md), and [what BoxShip cannot do](docs/guide.md#known-limitations).

## How it works

```mermaid
flowchart LR
    you(["Your browser"]) --> server["<b>BoxShip server</b><br>app and database"]
    server --> local["Docker<br>on the same host"]
    server <-- opened by the agent --> nas["<b>BoxShip agent</b><br>on the NAS"] --> d1["Docker"]
    server <-- opened by the agent --> vps["<b>BoxShip agent</b><br>on another server"] --> d2["Docker"]
```

One image is both the server and the agent. The server has the web app, the users and a small database. An agent sits beside
Docker on each other host, calls the server and keeps that line open; everything you do on that host goes through it.

BoxShip asks the registries of your images whether there is a newer version, and downloads its own new version ahead of time. You
can turn both off. It reads a file from GitHub when you use one of the stack templates, and uses your mail server if you set one
up. That is all it contacts by itself. [Architecture](docs/architecture.md) has the details.

## Updating

Choose **Maintenance** in the menu. BoxShip copies its database, starts the new version, and goes back to the current one if the
new one does not turn healthy. Or do it by hand, in its folder:

```bash
docker compose pull && docker compose up -d
```

[What's new](CHANGELOG.md) lists every version. [More about updating](docs/guide.md#updating-boxship)

## Backup and restore

Back up the `./data` folder. It holds the database and `secret.key`; without that key, saved passwords cannot be read. The copies
made before an update are listed under **Maintenance**, to download or delete. Going back to one takes four commands:
[backups](docs/guide.md#backups).

## Documentation

| | |
| --- | --- |
| [Installing](docs/guides/install.md) | Every step, HTTPS, the settings in `.env`, removing it again |
| [Everyday use](docs/guides/everyday.md) | Where things are, and how the common jobs go |
| [The guide](docs/guide.md) | Everything in detail: hosts, stacks, templates, registries, updates, metrics, GPUs, email, reverse proxies, Docker secrets |
| [All features](docs/features.md) | The full list |
| [What was tested](docs/tested.md) | What runs on every change, and what nobody has tried yet |
| [Getting help](SUPPORT.md) | The usual problems and what to do |

## Screenshots

<details>
<summary><b>Show more of BoxShip</b></summary>

| | |
| --- | --- |
| **One host at a glance** | **GPUs** |
| ![The dashboard of a host: its state in one line, CPU, memory, disk and network with their last hour, tiles that count what is on it, its stacks as cards, and recent activity](screenshots/web/03-host-overview.png) | ![An NVIDIA card with its load, temperature, fan, memory and power, and charts below](screenshots/web/60-gpus.png) |
| **A container in the sheet** | **An update while it runs** |
| ![A sheet over the list of containers with the state of one of them, its buttons and its live log](screenshots/web/66-container-sheet.png) | ![A window with a progress bar at the first of three steps, downloading the new image](screenshots/web/59-update-progress.png) |
| **App templates** | **Add another host** |
| ![Tiles of ready-made apps such as Nginx, Uptime Kuma and Nextcloud](screenshots/web/38-templates.png) | ![A window with the two files to copy to the new host](screenshots/web/23-add-host.png) |
| **Search** | **Dark** |
| ![The search window with hosts, containers and pages for the letters nas](screenshots/web/67-search.png) | ![The list of containers in the dark theme](screenshots/web/21-containers-dark.png) |

</details>

The pictures come from BoxShip 1.24.0 with sample data.

## Development

BoxShip is written in Go, with a web interface in TypeScript and React. `docker build -t boxship:dev .` builds the image.
[CONTRIBUTING.md](CONTRIBUTING.md) has the setup, the checks and a map of the code.

It stands on the work of others: [Docker Compose](https://github.com/docker/compose),
[compose-go](https://github.com/compose-spec/compose-go), [yamux](https://github.com/hashicorp/yamux),
[chi](https://github.com/go-chi/chi), [SQLite for Go](https://modernc.org/sqlite), [CodeMirror](https://codemirror.net),
[xterm.js](https://xtermjs.org) and [Lucide](https://lucide.dev). Thank you.

## Security

Found a weak spot? Please [report it privately](https://github.com/Fahed-Alhammadi/BoxShip/security/advisories/new), not in an
issue. [SECURITY.md](SECURITY.md) says what happens then, how to run BoxShip safely, and how to check the signature of an image.

## Support

Questions and problems go to [GitHub Issues](https://github.com/Fahed-Alhammadi/BoxShip/issues). [SUPPORT.md](SUPPORT.md) has a
few things to look at first, which often solve it.

## Contributing

Bug reports, ideas and pull requests are welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md), and please keep to the
[code of conduct](CODE_OF_CONDUCT.md).

## License

BoxShip is free and open source under the [MIT License](LICENSE), and comes without warranty of any kind. The parts it is built
with keep their own licenses, among them [yamux](https://github.com/hashicorp/yamux) (MPL 2.0),
[go-webauthn](https://github.com/go-webauthn/webauthn) (BSD 3-Clause) and the Figtree, Inter and JetBrains Mono fonts (SIL Open Font
License 1.1). The app lists all of them under **Settings → About BoxShip**.

---

© 2026 Fahed Alhammadi. All rights reserved.
