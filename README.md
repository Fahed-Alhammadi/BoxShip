<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/boxship-logo-white.png">
    <img src="assets/brand/boxship-logo.png" width="420" alt="BoxShip">
  </picture>
</p>

<p align="center">
  <strong>Manage Docker on all your hosts from one browser tab: self-hosted, one container, two short config files.</strong>
</p>

<p align="center">
  <a href="https://fahed-alhammadi.github.io/BoxShip/">Website</a> ·
  <a href="#install">Install</a> ·
  <a href="#configuration">Configuration</a> ·
  <a href="docs/architecture.md">Architecture</a> ·
  <a href="SECURITY.md">Security</a>
</p>

<p align="center">
  <img src="screenshots/web/04-containers.png" alt="BoxShip container list with state, ports, Compose project, update badges and actions for each container">
</p>

## Overview

BoxShip is a Go server with an embedded React UI, shipped as a single container image for
`linux/amd64` and `linux/arm64`. It talks to the Docker engine on its own host and, through a small
agent, to the engines on your other hosts, and lets you see and control your containers from a
browser, without SSH.

BoxShip manages containers, images, networks, volumes, Compose stacks and the engine's events
on every host, for several users with their own access, with app templates and saved registry
logins. It shows live and historical metrics for every host and container, runs NVIDIA GPU
containers, can carry your own name and logo, tells you when a newer image is out, updates
containers and stacks with one click (and rolls back by itself when the new one fails), and
updates itself and its agents from the browser.

> **Status:** BoxShip 1.0.0 is released: `ghcr.io/fahed-alhammadi/boxship` for `linux/amd64` and
> `linux/arm64`. See the [release notes](https://github.com/Fahed-Alhammadi/BoxShip/releases/tag/v1.0.0).

## Features

### Docker on every host

- **Remote hosts through agents**: add a host, copy the short compose file BoxShip
  shows, and start it there. The agent connects out to your server over one WebSocket, so the host
  needs no open ports. Every feature works on remote hosts too, streams included. Hosts show
  Online, Offline (with when they were last seen), Pending, Unreachable or Refused (agent too old).
- **Containers at a glance**: name, image, state, uptime, ports and compose project, with search and
  a switch to show stopped containers. Image, network and volume names link to their pages.
- **Actions**: start, stop, restart, pause, unpause, kill and remove, with confirmation for
  destructive ones.
- **Live logs**: follow output over a WebSocket, search it, or download it as a text file.
- **Host overview**: engine version, OS, CPUs and memory, counts of running, paused and
  stopped containers, images, volumes and networks, and disk use per kind.
- **Create, edit and duplicate containers**: one form for image, command, ports, mounts,
  environment (paste a `.env`), labels, network, restart policy, resource limits, capabilities and
  devices. Edit recreates the container: the old one is kept until the new one runs and is put back
  if anything fails; volumes (anonymous ones too) and the settings the form doesn't show (log
  driver, healthcheck, DNS, extra networks...) are kept. A new image tag brings that image's own
  defaults. Rename, inspect (raw JSON) and the process list are on each container's page.
- **Console**: a shell (or any command) in a running container, in the browser.
- **Live stats**: CPU, memory, network and disk I/O with small live charts.
- **Images**: list with in-use and dangling badges; pull and build (from a Dockerfile, a
  context tar or a Git URL) with live progress; tag, untag, remove, prune; export to and import from
  a `.tar`; history and inspect.
- **Networks**: create bridge, macvlan and ipvlan networks with subnets, connect and disconnect
  containers (aliases, static IPs), remove and prune. Built-in networks are protected.
- **Volumes**: create, remove and prune, see which containers use each one, and browse a
  volume's files read-only (preview text files, download any file).
- **Events**: the engine's live event stream with type and container filters and the last hour
  of history.

### Compose stacks and apps

- **Compose stacks**: write a stack's `compose.yaml` and `.env` in the browser with line
  numbers, YAML highlighting and checks as you type (errors and warnings at their line, such as
  privileged containers or host folders), then deploy, pull and redeploy, stop, start, restart or
  remove it, with the output live. Stacks are stored in BoxShip's database and deployed by
  each host itself, so they work the same on remote hosts ([Stacks](#stacks)).
- **External stacks and Adopt**: Compose projects started outside BoxShip are listed
  with their folder and containers, and can be started, stopped or removed. **Adopt** turns one into
  a BoxShip stack: it reads the project's files from the host (or rebuilds them from the
  running containers), lets you review them and deploys under the same project name.
- **App templates**: a catalogue of ready-made apps (built in, plus a list your
  administrator adds in the v2/v3 app-template JSON format). Container templates open the create
  form prefilled; stack templates fetch their compose file once and save a stack for you to review
  ([App templates](#app-templates)).
- **Registries**: saved logins for Docker Hub, ghcr.io and any private v2 registry, stored
  encrypted, used for pulls, builds and stack deploys, and sent only to the host doing that work
  ([Registries](#registries)).

### Metrics and GPUs

- **Dashboards and metrics**: the home page shows every host with CPU, memory and disk
  meters, network traffic, a one-hour CPU sparkline and its container counts. Each host has a
  **Metrics** page with live tiles (refreshed every 2 seconds), history charts and a table of its
  containers; each container has a **History** under its live stats. History is kept in BoxShip's
  own database (one sample a minute for 24 hours by default) ([Metrics](#metrics)).
- **NVIDIA GPUs**: each host shows whether its engine can run GPU containers and which GPUs
  it has; the container form gets a **GPU** section (all GPUs, a number of them, or specific ones),
  edits keep GPU requests, and stacks use Compose's own GPU syntax ([GPU](#gpu)).

### Updates

- **Image update checks**: BoxShip compares the image every running container uses
  with its registry, on every host, every 6 hours or when you click **Check now**. Badges and an
  "Only outdated" filter show what is out of date on containers, stacks, images and hosts. Checks
  never count against Docker Hub's pull limit ([Image updates](#image-updates)).
- **One-click update with rollback**: **Update** pulls exactly the image you saw,
  recreates the container with the same settings and waits until it runs (and is healthy). If it
  does not, the old container comes back by itself. The previous image is kept for 7 days for a
  manual **Roll back**. Stacks update the same way, and **Update all** updates a whole host one item
  at a time, stopping at the first failure. Nothing is ever updated without a click.
- **BoxShip updates itself**: **Settings → BoxShip updates** shows a new version
  when it is out, backs up the database and updates the server, then each agent, through a
  short-lived, locked-down updater container that restores the current version if the new one
  does not start ([Updating BoxShip](#updating-boxship)).

### Users and security

- **Users, teams and per-host access**: administrators add users, group them into teams and
  give users or teams access to chosen hosts (full control inside those hosts). Administrators see
  every host. A password set by an administrator must be changed at the next sign-in.
- **Two-factor sign-in**: any user can turn on codes from an authenticator app (TOTP), with
  ten single-use recovery codes. Administrators can reset it for someone who lost their phone.
- **Your own account**: change your password, manage two-factor sign-in, and delete your own
  account. BoxShip never lets the last administrator go.
- **Lock-out recovery**: the `boxship users` command inside the container lists users,
  sets a password, resets two-factor sign-in or makes someone an administrator
  ([see below](#locked-out)).
- **Secure sign-in**: Argon2id password hashes, server-side sessions with a sliding expiry, CSRF
  protection, and a rate limit on failed sign-ins (proxy-aware).
- **Hardened container**: read-only root filesystem, every capability dropped, and the app runs as
  the `PUID`/`PGID` you choose.
- **Protects itself**: BoxShip's own container can be restarted but not stopped, killed,
  paused, removed, edited or disconnected from the UI, so you can't lock yourself out. The same goes
  for each agent's container on its host.

### Look and settings

- **Settings → Server**: session length, sign-in limits, upload and download limits, console
  idle timeout, join token lifetime, stack and template settings, metrics, image update and
  BoxShip update settings and log level, stored in the database and
  applied without a restart.
- **Branding**: an administrator sets the app name, logo, browser-tab icon, sign-in banner
  and accent colour in **Settings → Branding**, applied at once ([Branding](#branding)).
- **Light and dark themes**, following your system setting.

## Screenshots

### Containers, images, networks and volumes

| Container details | Live logs |
|---|---|
| ![Container Info tab with state, command, ports, networks, mounts and labels](screenshots/web/05-container-info.png) | ![Live log viewer following a container's output with search and download](screenshots/web/06-live-logs.png) |
| **Console** | **Live stats** |
| ![Shell session in a running container in the browser](screenshots/web/07-console.png) | ![Live CPU, memory, network and disk I/O charts for a container](screenshots/web/08-stats.png) |
| **Create a container** | **Images** |
| ![Create container form prefilled from the Uptime Kuma app template, with image, name, ports and volumes](screenshots/web/09-container-create.png) | ![Image list with in-use, dangling and update badges and pull, build, import and prune actions](screenshots/web/10-images.png) |
| **Image details** | **Build an image** |
| ![Image details with ID, tags, digests, size, platform and configuration](screenshots/web/11-image-detail.png) | ![Image build from a Dockerfile with the build output and the finished result](screenshots/web/12-image-build.png) |
| **Networks** | **Network details** |
| ![Network list with drivers, subnets and container counts](screenshots/web/13-networks.png) | ![Network details with address pool, connected containers and a connect form](screenshots/web/14-network-detail.png) |
| **Volumes** | **Volume details** |
| ![Volume list showing which container uses each volume](screenshots/web/15-volumes.png) | ![Volume details with driver, mount point, users and labels](screenshots/web/16-volume-detail.png) |
| **Events** | **Dark mode: containers** |
| ![Live engine event stream with type and container filters](screenshots/web/17-events.png) | ![Container list in dark mode](screenshots/web/21-containers-dark.png) |

### Hosts, metrics and GPUs

| Hosts with metrics | Host overview |
|---|---|
| ![Hosts page with CPU, memory and disk meters, network rates, a CPU sparkline, a GPU badge and update counts for each host](screenshots/web/02-hosts.png) | ![Host overview with engine details, counts, disk use, and the resources, GPU and updates cards](screenshots/web/03-host-overview.png) |
| **Host metrics** | **Container history** |
| ![Host Metrics page with live tiles for CPU, memory, network, swap and disk and 24-hour history charts](screenshots/web/43-host-metrics.png) | ![Container Stats tab with 24-hour CPU, memory, network and block I/O history charts](screenshots/web/45-container-history.png) |
| **GPU card** | **GPU in the container form** |
| ![Host overview with resource meters, the GPU card listing the NVIDIA runtime and a GeForce RTX 3060, and the updates card](screenshots/web/46-gpu-card.png) | ![Container form at the GPU section with Specific GPUs chosen and capability checkboxes](screenshots/web/47-container-gpu.png) |
| **Add a host** | **Host settings and agent details** |
| ![Add host dialog with the agent's compose file and .env, ready to copy](screenshots/web/23-add-host.png) | ![Host settings with the agent's version, hostname, key fingerprint and address, and re-pair and access sections](screenshots/web/24-host-settings.png) |
| **A remote host** | **Dark mode: hosts** |
| ![Overview of a remote host managed through its agent](screenshots/web/33-remote-host-overview.png) | ![Hosts page in dark mode with metrics and update counts](screenshots/web/32-hosts-dark.png) |
| **Dark mode: host metrics** | **Dark mode: live stats** |
| ![Host Metrics page in dark mode](screenshots/web/44-host-metrics-dark.png) | ![Container stats charts in dark mode](screenshots/web/22-container-stats-dark.png) |

### Stacks, templates and registries

| Stacks | Stack editor |
|---|---|
| ![Stacks of a host: BoxShip stacks with status and last deploy, one with changes not deployed, and external Compose projects with their folders](screenshots/web/34-stacks.png) | ![Stack editor with compose.yaml, line numbers and warnings for container_name, privileged and the Docker socket mount](screenshots/web/35-stack-editor.png) |
| **Deploy output** | **Adopt an external stack** |
| ![Pull and redeploy of a stack with the compose output and Done](screenshots/web/36-stack-deploy.png) | ![Adopt preview of an external project read from the host, with relative paths made absolute and the editable compose.yaml](screenshots/web/37-adopt-preview.png) |
| **App templates** | **Stack template** |
| ![App template catalogue with container and stack templates and category filters](screenshots/web/38-templates.png) | ![Gitea with PostgreSQL stack template with its settings and Create stack](screenshots/web/39-template-detail.png) |
| **Registries** | **Registry login** |
| ![Saved registry logins for Docker Hub, GitHub Container Registry and a private registry](screenshots/web/40-registries.png) | ![Registry page with address, user name, shared switch and a successful sign-in test from a host](screenshots/web/41-registry-detail.png) |
| **Dark mode: stack editor** |  |
| ![Stack editor in dark mode](screenshots/web/42-stack-editor-dark.png) |  |

### Updates

| Image updates of a host | Update banner |
|---|---|
| ![Host Updates page listing images with newer versions, their old and new digests, Update, Ignore this version, Check now and Update all](screenshots/web/50-host-updates.png) | ![Container page with the banner "A newer image is available" and an Update button](screenshots/web/51-container-update.png) |
| **Update job** | **BoxShip updates** |
| ![Update job dialog with its steps: pin the old image, pull by digest, move the tag, recreate, health check, done](screenshots/web/52-update-job.png) | ![BoxShip updates settings page with the current version, a downloaded new version, Update server and the agents table](screenshots/web/53-boxship-updates.png) |
| **Server settings: metrics and updates** |  |
| ![Server settings scrolled to the Image updates and BoxShip updates cards](screenshots/web/54-settings-server-updates.png) |  |

### Users, sign-in and settings

| Sign in | Sign-in with a code |
|---|---|
| ![Sign-in page](screenshots/web/01-sign-in.png) | ![Second sign-in step asking for the code from an authenticator app](screenshots/web/30-sign-in-code.png) |
| **Users** | **User access** |
| ![Users list with roles, two-factor status and host access](screenshots/web/25-users.png) | ![User page with role, password reset and a host picker that warns about the server's own host](screenshots/web/26-user-detail.png) |
| **Team** | **Account** |
| ![Team page with members and host access](screenshots/web/27-team-detail.png) | ![Account page with change password, two-factor authentication, sign out and delete account](screenshots/web/28-account.png) |
| **Two-factor setup** | **Choose your own password** |
| ![Two-factor setup with a QR code, the setup key and a code field](screenshots/web/29-two-factor-setup.png) | ![Forced password change after an administrator set the password](screenshots/web/31-change-password.png) |
| **Settings** | **Server settings** |
| ![Settings with account, appearance, registries, users and teams, server, branding, BoxShip updates and About rows](screenshots/web/18-settings.png) | ![Server settings for sign-in, limits, hosts and stacks](screenshots/web/19-settings-server.png) |
| **Branding** | **Branded sign-in** |
| ![Branding settings with an app name, accent colour, sign-in banner, a custom logo and favicon, and a light and dark preview](screenshots/web/48-branding.png) | ![Sign-in page with a custom name, logo, accent colour and banner](screenshots/web/49-sign-in-branded.png) |
| **About** |  |
| ![About BoxShip page with version and links](screenshots/web/20-about.png) |  |

## Tech stack

| Part | Technology |
|---|---|
| Server | Go 1.27, [chi](https://github.com/go-chi/chi), official Docker SDK (`moby/moby/client`), [coder/websocket](https://github.com/coder/websocket) |
| Agent tunnel | [hashicorp/yamux](https://github.com/hashicorp/yamux) over one WebSocket, Ed25519 agent keys |
| Stacks | `docker compose` CLI on each host; server-side checks with [compose-go](https://github.com/compose-spec/compose-go) |
| Storage | SQLite ([modernc.org/sqlite](https://modernc.org/sqlite), no cgo); TOTP secrets, registry passwords and stack `.env` files sealed with AES-256-GCM |
| Auth | Argon2id (`golang.org/x/crypto`), database-backed sessions, TOTP (RFC 6238) with a QR code from [rsc.io/qr](https://pkg.go.dev/rsc.io/qr) |
| Web UI | React 19, TypeScript, Vite, Tailwind CSS 4, TanStack Query, React Router, xterm.js (console), CodeMirror 6 (stack editor), Lucide icons, IBM Plex Sans and Mono (bundled, no external font requests) |
| Image | Alpine, multi-stage build, multi-arch via Buildx |
| CI | GitHub Actions: tests, image build, smoke test, release to ghcr.io, website to GitHub Pages |

## Install

```sh
mkdir boxship && cd boxship
curl -fsSLO https://raw.githubusercontent.com/Fahed-Alhammadi/BoxShip/main/docker-compose.yaml
curl -fsSL https://raw.githubusercontent.com/Fahed-Alhammadi/BoxShip/main/.env.example -o .env
```

Edit `.env`: set `BOXSHIP_ADMIN_PASSWORD` to your own password (12+ characters) and, if needed,
`PUID`/`PGID` to the user that should own `./data` (`id -u` and `id -g`). Then start it:

```sh
docker compose up -d
```

Open `http://<your-server>:8080` and sign in.

**The Docker socket is root access to this host.** Anyone who can sign in to BoxShip can run
containers that control the machine. Use a strong password and don't expose the port to untrusted
networks. Remove the socket line in `docker-compose.yaml` to not manage this host.

### Update

An administrator updates BoxShip from **Settings → BoxShip updates**
([Updating BoxShip](#updating-boxship)). The command line always works too:

```sh
docker compose pull && docker compose up -d
```

## Usage

- **Hosts** (home page) shows each Docker engine and its status; administrators add hosts here
  ([Adding a remote host](#adding-a-remote-host)). The sidebar on the left holds a host switcher
  (switching keeps you in the same area) and the host's areas: **Overview**, **Metrics** and
  **Events**; **Containers**, **Stacks** and **Templates**; **Images**, **Networks** and
  **Volumes**; **Updates** and, for administrators, **Host settings** (rename, agent details,
  re-pair, remove, who has access). On small screens the sidebar opens from the menu button.
- **Stacks**: **New stack** opens the editor; click a stack to edit, deploy or remove it, or an
  external project to start, stop, remove or **Adopt** it.
- **Templates**: search or filter the catalogue, open an app, then **Deploy as container** or
  **Create stack**.
- **Containers**: search by name, image or project, and use **Show stopped** to include stopped
  containers (the overview's running/paused/stopped counts open the list filtered). **Create
  container** opens the form; each row has start/stop, restart, logs and console icons, and its
  **⋯** menu has the rest (pause, kill, edit, duplicate, rename, remove). Click a
  name for its page with the tabs Info, Logs, Console, Stats, Processes and Inspect.
- **Images**: **Pull**, **Build**, **Import** and **Prune** are at the top; each row's icons tag,
  export or remove the image.
- **Volumes**: open a volume and choose **Files** to browse it.
- **Settings** (in the sidebar; your name and the light/dark switch sit at its bottom): your
  **account** (change password, two-factor authentication, sign out, delete account), appearance,
  **Registries**, **Users and teams**, **Server**, **Branding** and **BoxShip updates**
  (administrators), and About.
- **Updates**: **Check now**, then **Update** a row, or **Update all**; a container or
  stack with a newer image also shows a banner with **Update** on its own page.

## Adding a remote host

Each extra Docker host runs a small agent: the same image as the server, started with
`command: agent`. The agent connects **out** to your BoxShip server over one WebSocket
(`/api/agent/connect`) and carries all Docker traffic for that host through it, so the remote host
needs no open ports and no published Docker socket.

1. As an administrator, open **Hosts → Add host** and give the host a name.
2. BoxShip shows two files for the new host: a `docker-compose.yaml` and a `.env` with the
   server address and a **join token**. Check the server address (the address the agent should dial,
   such as `https://boxship.example.com`), copy both files into a new folder on that host and run
   `docker compose up -d` there. The same files are in this repository as
   [`agent/docker-compose.yaml`](agent/docker-compose.yaml) and
   [`agent/.env.example`](agent/.env.example):

   ```env
   PUID=1000
   PGID=1000
   BOXSHIP_SERVER_URL=https://boxship.example.com
   BOXSHIP_JOIN_TOKEN=bsj_paste-the-token-boxship-shows-when-you-add-the-host
   ```

3. The dialog switches to **Connected** when the agent is in. The host is now on the Hosts page.

The join token is shown once, works once and expires after the time set in **Settings → Server**
(24 hours by default). On its first connection the agent creates its own key in `./data` and the
server pins it; from then on the agent proves itself with that key on every connection, and the
token is no longer needed (you can remove it from `.env`). Keep the agent's `./data` folder: if it
is lost, re-pair the host. The agent runs hardened like the server (read-only root filesystem, every
capability dropped, `PUID`/`PGID`), and reports its version, hostname and key fingerprint on the
host's **Host settings** page, so an unexpected enrolment is easy to see.

- **Re-pair** (Host settings) issues a new join token and revokes the agent's current key: the
  old agent is disconnected at once. Put the new token in that host's `.env` and restart the agent;
  it then creates a new key. Use it when the agent's data folder was lost, or when an agent you do
  not expect has connected.
- **Remove host** disconnects the agent and deletes the host and its access grants. Then stop and
  remove the agent's container on that host (`docker compose down` in its folder).
- **Versions:** an agent with another tunnel protocol or major version is refused, and the host card
  says "update the agent"; other version differences only show a warning. Update an agent from
  **Settings → BoxShip updates**, or like the server: `docker compose pull && docker
  compose up -d` in its folder.
- **`BOXSHIP_SERVER_CA`**: if your server's HTTPS certificate is not publicly trusted (your own CA), put
  the CA certificate in the agent's `./data` folder and set `BOXSHIP_SERVER_CA=/data/ca.pem`.
- **`BOXSHIP_ALLOW_INSECURE_AGENT=true`** lets the agent use a plain `http://` server address. Docker
  commands then cross the network unencrypted, so use it only on a LAN you trust (the dialog adds
  this line, with a warning, when the server address starts with `http://`).
- **The agent does not follow redirects.** `BOXSHIP_SERVER_URL` must be the final address of the server
  (scheme, host and port the server answers on); a redirect, for example from `http://` to
  `https://`, is reported in the agent's log instead of followed.
- **Behind a reverse proxy**, `/api/agent/connect` is a long-lived WebSocket like the console and
  logs: the proxy must pass the WebSocket upgrade and the original `Host` (the agent signs the host
  name it dialled, and the server checks it). See [Behind a reverse proxy](#behind-a-reverse-proxy).

## Stacks

A stack is a Compose project that BoxShip manages: its `compose.yaml` and `.env` live
in BoxShip's database, and the host itself runs `docker compose` for it (the server for its own
host, the agent on a remote host). Stack names are compose project names: lower-case letters,
digits, `-` and `_`, starting with a letter or digit, unique per host.

**The stacks folder, at the same path on both sides.** Each host needs one folder for its stacks,
mounted into BoxShip's container at the **same path** it has on the host. The compose files in
this repository already have the line:

```yaml
      - /opt/boxship/stacks:/opt/boxship/stacks   # stacks; must be the same path on both sides
```

Each stack gets a sub-folder (`/opt/boxship/stacks/<name>/`), which is the project directory:
a relative bind mount such as `./data:/data` points there. BoxShip hands the path to the
Docker engine, and the engine reads it on the host, not inside BoxShip's container, so it
only means the same folder when both paths are equal. To use another folder, set `BOXSHIP_STACKS_DIR` in
`.env` and mount that path on both sides (`/srv/stacks:/srv/stacks`). On Docker Desktop, share the
folder with the VM (Settings → Resources → File sharing) or pick a path that is already shared.
Without the line, or with a different path on each side, the Stacks page says what is wrong and shows
the line to add; everything else keeps working.

**How a deploy works.**

- BoxShip checks the files on the server before saving and as you type: YAML and Compose
  errors are shown at their line, warnings for things that give a container power over the host
  (`privileged`, host folders, the Docker socket, host network, devices, build contexts and file
  secrets outside the stack folder). Warnings never block a deploy: anyone with access to a host can
  already run such containers there.
- `docker compose` runs as `PUID:PGID` with the socket's group, never as root, with a minimal
  environment (nothing of BoxShip's own, such as `BOXSHIP_ADMIN_PASSWORD` or the agent's join token)
  and a fresh config folder in `/tmp` that holds only the registry logins this deploy needs and is
  deleted afterwards. The entrypoint gives the stacks folder (and each stack's sub-folder) to
  `PUID:PGID` without going into the stacks' own data.
- **Compose reads only from the database.** The stored `compose.yaml` is passed on standard input
  and `.env` from a copy in the run's temporary folder. BoxShip also writes both files into the
  stack's folder, for reference only: a container that can write to its own folder cannot change
  what the next deploy runs. Stop, start, restart and remove work by project name and read no file.
- Refused: `include`, `extends` with a `file`, and `provider` services (compose would run a program
  from the host). The server refuses them when you save, and the host refuses them again before it
  runs compose.
- Interpolation uses only the stack's `.env`: `${BOXSHIP_ADMIN_PASSWORD}` in a compose file becomes empty,
  never the server's value. Keep passwords in `.env`; it is stored encrypted.
- One operation runs per stack at a time, and at most two per host. A deploy keeps running if you
  leave the page and stops after the stack operation timeout in Settings → Server. The output is
  shown live; the last error is kept on the stack.

**Remove** runs `docker compose down` (optionally with the named volumes), deletes `compose.yaml`
and `.env` from the stack folder and the stack's record. **Data folders are kept**: anything else in
the stack's folder (such as `./data`) stays on the host, and the output lists it. When a host is
offline, its stack's record can still be removed; the containers stay.

**External stacks** are Compose projects on the host that BoxShip does not manage, found by the
`com.docker.compose.project` label of their containers. You can start, stop or remove them (through
the Docker API, so this works with any agent version). **Adopt** reads the project's compose files
and `.env` from the host with a short-lived, read-only helper container, turns relative paths into
absolute ones so the data stays where it is, and shows the result for review. If the files cannot
be read (or BoxShip does not run in a container on that host) it rebuilds a compose file from
the running containers, which you check before deploying. Adopt keeps the project name, so compose
takes over the existing containers instead of starting a second copy; some may be recreated if
their settings differ. BoxShip's own project can never be stopped, removed or adopted, and no
stack may take its name.

**Agent hosts.** Each agent deploys its own host's stacks with the same code as the server, so add
the stacks line to each agent's `docker-compose.yaml` too. **A dropped agent connection stops an
in-flight deploy on that host:** the agent stops compose when the server's connection goes away, and
the stack keeps the error. Deploy again once the host is back online; the status shows what is
really running.

## App templates

The **Templates** tab of each host lists ready-made apps. BoxShip ships a small
built-in list (web servers, monitoring, a password manager, Git, databases, WordPress, Nextcloud)
with safe defaults: databases listen on `127.0.0.1` only, sign-ups are off where the app has a
switch, and apps whose first visitor becomes the administrator say so.

- A **container** template opens the create form prefilled; review every setting, then create it.
- A **stack** template fetches its compose file **once** from its Git repository (GitHub, GitLab,
  Gitea, Forgejo and Codeberg; the file is read over HTTPS, nothing is cloned) and saves it as a
  normal stack, not deployed. You review the file and its warnings in the editor before deploying;
  later changes in the repository are not followed.
- Administrators can add their own list under **Settings → Server → App templates**: an `https://`
  address of a list in the **v2/v3 app-template JSON** format, added to the built-in templates and
  kept for the time set there. Entries the format cannot describe (Swarm stacks) or that are invalid
  are skipped. Templates marked `administrator_only` are hidden from users. Users never see the
  list's address or its fetch errors.
- Template lists and Git files are fetched by the server through one guarded client: `https://`
  only, every address checked when it is dialled (so a DNS answer cannot redirect it), redirects
  checked again, size and time limits. Addresses on private networks (10.x, 172.16-31.x, 192.168.x)
  are refused unless **Allow template and Git addresses on private networks** is on; loopback,
  link-local and cloud metadata addresses are always refused.
- Logos are not loaded and notes are shown as plain text, so a template list cannot make your
  browser contact anyone.

## Registries

**Settings → Registries** keeps logins for Docker Hub, the GitHub Container Registry
(`ghcr.io`) and any other v2 registry (`host[:port]`), one per registry address.

- Administrators add, change and delete them. A registry marked **Shared** can be used by every
  user, who sees its name and user name, never the password. Unshared ones are used only for
  administrators' own work.
- The password is stored encrypted with `/data/secret.key` and bound to the record's address and
  user name, so changing either one asks for the password again. Back up `./data` with that key.
- A login goes only to the host doing the work, and only for what it needs: a pull sends the login
  for that image's registry, a build the ones its `FROM` and `COPY --from` lines name (or the ones you
  pick for a context upload or Git build), a stack deploy the ones its images need. Logins are never
  logged or sent back to the browser, and nothing is kept on the host after the operation.
- **Test** signs in from a host you choose, with that host's Docker engine, so the server itself
  never contacts a registry. A registry over plain HTTP needs the engine's `insecure-registries`
  setting (except on `127.0.0.1`).

## Metrics

BoxShip measures every host and every running container and keeps the numbers in its
own database. Nothing is sent anywhere.

- **Containers** (CPU, memory, network, block I/O) are read by the server through each host's
  Docker engine, so they work on every host.
- **Hosts** (CPU, load, memory, swap, network) are read on the host itself: by the server for its
  own host and by the agent on a remote host, which sends only raw counters; the server turns them
  into rates.
- **Disk** (used and total space of Docker's data folder and of the host's `/`) is measured every
  10 minutes by a short-lived helper container started from BoxShip's own image: it runs as
  `nobody`, with those two folders mounted read-only, no network and no capabilities, and is
  removed right after. It shows up in the host's events. Set **Check disk space every** to `0` to
  turn it off.

**The `/proc` line.** Both compose files (server and agent) have an optional line:

```yaml
      - /proc:/host/proc:ro         # host CPU, memory and network for the dashboards
```

It gives BoxShip a read-only view of the host's `/proc`, which is where the host's network
counters live (a container only sees its own network). Without it, CPU, load and memory come from
the container's own `/proc`, which shows the whole host on a standard Docker engine, and the
network tiles say which line to add. On Docker Desktop the numbers are those of Docker's VM; under
LXC or other systems that virtualise `/proc`, the mount gives the real host values. The mount is
read-only and needs no capabilities.

**Live and history.** The Metrics tab refreshes its tiles every 2 seconds while it is open (one
shared reader per host, whoever watches). History is one sample per host and per running container
every 60 seconds, kept for 24 hours; container history is kept by container **name**, so it
survives edits and updates. The charts offer 1 h, 6 h and 24 h, and 72 h and 7 days when the
history is kept that long. Settings → Server → **Metrics** sets the interval (15-600 s), how long
history is kept (1-168 hours), how many containers per host are sampled (default 100), the live
refresh and the disk check, shows the expected database size, and has **Delete history**. About
4.5 MB per host per day with 30 containers at the defaults. With history turned off, the home page
shows status and counts only and the live view still works.

## GPU

BoxShip shows on each host's overview whether its engine can run NVIDIA GPU containers
and which GPUs the host has.

- **Detected:** the engine can run GPU containers when `docker info` lists the `nvidia` runtime or
  NVIDIA CDI devices (`nvidia.com/gpu=…`). The GPU list (model, UUID, bus order) is read from the
  host's `/proc/driver/nvidia`. No `nvidia-smi` and no GPU helper container are used, so GPU
  memory and utilisation are not shown. Install the
  [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/)
  on the host and restart Docker first.
- **Requests:** the container form has a **GPU** section: None, All GPUs, a number of GPUs, or
  specific GPUs (by index or UUID), plus the capabilities (`gpu`, `utility` and `compute` by
  default). Requests the form cannot show (set outside BoxShip) are shown read-only and kept
  exactly as they are. Editing a container keeps its GPU requests.
- **Stacks** use Compose's own syntax:

  ```yaml
  services:
    ollama:
      image: ollama/ollama
      deploy:
        resources:
          reservations:
            devices:
              - driver: nvidia
                count: all
                capabilities: [gpu]
  ```

- **No GPU on the host:** the form and the stack editor warn, but do not refuse (some setups only
  expose GPUs through CDI); if the engine then cannot start the container, its error message is
  shown.

## Branding

**Settings → Branding** (administrators) sets the app name (up to 40 characters), the
logo, the browser-tab icon, a banner on the sign-in page (plain text, up to 500 characters and 10
lines) and an accent colour (a hex value; the dark-mode shade is derived from it, and a low
contrast is pointed out). A live preview shows the sign-in card in light and dark mode, and
**Reset to BoxShip** puts everything back. Changes apply at once, also on the sign-in page.

- **Images are PNG or JPEG only.** The logo may be up to 1 MiB and 16-1024 pixels per side; the
  icon must be square, 16-256 pixels, up to 256 KiB. The server decodes every upload and stores a
  fresh PNG of it, which also drops metadata and anything hidden in the file.
- **No SVG:** an SVG is a document that can carry scripts and links, and cleaning one reliably
  needs a parser BoxShip would have to trust; converting it to pixels needs a renderer it does
  not ship. SVG uploads are refused.
- The name and banner are shown as plain text everywhere (no Markdown, no links). Branding is
  public: the sign-in page reads it before anyone signs in.
- The About page always says "About BoxShip", with BoxShip's own logo and version.

## Image updates

BoxShip tells you when a container's image tag has a newer image in its registry, and
updates it with one click. **Nothing is ever updated automatically.**

**What is checked.** Every running container and every container of a BoxShip stack, on every
online host: two minutes after start, then every 6 hours (Settings → Server → **Image updates**),
and whenever someone clicks **Check now** on a host's **Updates** tab (administrators can check all
hosts at once in Settings → BoxShip updates). Containers that use the same image are checked
once. A check asks the registry which image the tag points to now (its digest) and compares it with
the image the container runs. Results: **Update** (a newer image exists), **Up to date**,
**Update (downloaded)** (a newer image is already on the host; updating recreates the container with it),
**Ignored** (you hid that version), **Error** (the last good result is kept) and **Not checked**.

**Where the registry is asked.**

- **Docker Hub** is asked by the **server**, with `HEAD` requests only. Docker Hub counts every
  manifest download as a pull (100 per 6 hours without an account), and the Docker engine's own
  lookup downloads the manifest; a `HEAD` request does not count. Each tag is asked once per run
  for all hosts. Servers without internet access can switch on **Ask Docker Hub through each
  host's engine**; each check then counts as a pull.
- **Every other registry** (ghcr.io, lscr.io, quay.io, your own) is asked by **each host's
  engine**, so the host's own registry settings (certificates, insecure registries, proxy) apply.
- A registry that answers "too many requests" is left alone for a while (30 minutes, doubling up
  to a day, or as long as the registry asks).

**Logins.** Saved logins from Settings → Registries are used for checks. Logins that are not
shared (administrators only) are used only for the server's own host and for Docker Hub requests
the server makes for images its own host uses; other hosts get shared logins only. An image on such
a host whose registry has only an unshared login is checked anonymously, and the row says when a
shared login is needed. A login goes only to the registry it belongs to, for that one request.

**Not checked:** images pinned by digest (`image@sha256:…`), containers started from an image ID,
images built or loaded on the host (they have no registry digest), and stopped containers that are
not part of a stack.

**Update.** BoxShip pulls exactly the image whose digest you saw, checks it, keeps the old
image under a local tag (`boxship-rollback:…`), moves the image's tag to the new image and
recreates the container with the same settings (networks, ports, volumes, GPU requests, labels).
The old container stays until the new one has run long enough: healthy within 60 seconds when the
image has a health check, otherwise still running after 10 seconds (both in Settings → Server).
If the new container does not start, exits, restarts or turns unhealthy, **the same old container
is started again** and the tag goes back to the old image. The job's steps are shown live, and the
job continues if you close the dialog or the page.

- **Roll back:** the previous image is kept for 7 days (0-90; 0 removes it after a successful
  update). **Roll back** on the container or stack page brings it back the same way and hides that
  newer version from the update badges (**Show again** undoes it).
- **Stacks** update only the services that have a newer image: their images are pulled and
  re-tagged, then the stack is deployed again without pulling, and compose recreates exactly those
  services. If one of them fails, every service goes back to its old image. A stack with changes
  that are not deployed yet cannot be updated (the update would deploy them too). External Compose
  projects are updated container by container, and their compose labels are kept, so a later
  `docker compose up -d` changes nothing.
- **Update all** on a host's Updates tab updates every container and stack with an update, one at
  a time, and stops at the first one that fails or is rolled back.
- **Data is never rolled back.** Volumes and host folders are not touched by an update or a
  rollback; if a new version changed its data, rolling back the image does not undo that.
- Anyone with access to a host can update and roll back its containers and stacks. BoxShip's
  own containers are updated only through Settings → BoxShip updates.
- **Not supported yet:** automatic or scheduled updates, notifications, image signature verification, and
  updating stopped containers that are not part of a stack. A multi-platform image whose index
  changed only for another platform shows "Update" once; updating finds the same image and marks it
  up to date without recreating anything.

## Updating BoxShip

**Settings → BoxShip updates** (administrators) shows the running version and image.
BoxShip checks its own image like any other; when a new one is out it downloads it in the
background (Settings → Server, on by default; downloading changes nothing that runs) and reads the
version from the image. The page then offers "BoxShip X.Y.Z is available" with a link to its
release notes.

**Update server:**

1. BoxShip copies its database to `/data/backups/` (`backup-<from>-to-<to>-<time>.db`, the
   last three are kept). If the copy fails, nothing changes.
2. It starts a short-lived **updater** container on its own host, from its **current** image (the
   version that is known to work decides about the rollback).
3. The updater recreates the BoxShip container from the new image with the same settings
   (ports, volumes, `PUID`/`PGID`, hardening, compose labels, so compose stays in charge), and runs
   `boxship healthcheck` inside the new container until it answers. If the new version is not
   healthy within 120 seconds (Settings → Server), the **same old container** is started again and
   the image tag goes back.
4. The page shows "Updating BoxShip…" during the restart, reloads when the server answers, and
   shows the result. The updater is removed afterwards. You stay signed in.

**Agents:** the Agents table lists each agent's version. **Update agent** updates one host,
**Update all agents** updates every online agent one at a time and stops at the first failure.
Agents are only ever updated to the server's own version, so update the server first. Each agent
is updated by an updater container on its own host, the same way, and must also reconnect to the
server before the update counts as done.

**When the page cannot update.** Updating from the UI needs BoxShip to run in a container,
reach the engine through the mounted Docker socket, and run an official image by tag (such as
`:latest`). A pinned tag like `:1.0.2` shows "pinned"; change the tag in `docker-compose.yaml` to
move. In every other case the page says why, and the command line works as before:

```sh
docker compose pull && docker compose up -d
```

Agents update the same way in their own folder.

**If both containers are stopped** (for example after a host reboot in the middle of an update),
the old container is kept under the name `boxship-bs-old-<8 characters>`:

```sh
docker ps -a --filter name=boxship
docker rm boxship                                # only if a new, stopped one exists
docker rename boxship-bs-old-1a2b3c4d boxship
docker start boxship
```

To go back to an older database, stop BoxShip and copy a file from `./data/backups/` over
`./data/boxship.db`.

## Configuration

Everything is in two files.

**`docker-compose.yaml`** has the port, the data folder, the Docker socket, the stacks folder
and the optional read-only `/proc` line for host metrics. Comments mark the lines
you might change.

**`.env`** has only what you must decide:

| Variable | Meaning |
|---|---|
| `PUID`, `PGID` | User and group the app runs as; they own `./data`. Default `1000`. |
| `BOXSHIP_ADMIN_USERNAME` | First admin account, created on first start only. Letters, digits, `_`, `.`, `@` and `-`, at most 64 characters, starting with a letter or digit. |
| `BOXSHIP_ADMIN_PASSWORD` | Its password, 12+ characters. The example value is refused. Changing it later has no effect. After the first sign-in, change the password in the app (Settings → Account) or remove this line from `.env`: the value stays visible in the container's settings to anyone who can inspect it. |

Optional settings (commented out in `.env.example`):

| Variable | Meaning |
|---|---|
| `BOXSHIP_TRUSTED_PROXIES` | Reverse proxy IPs/CIDRs whose `X-Forwarded-For` is trusted. See [below](#behind-a-reverse-proxy). |
| `BOXSHIP_SECURE_COOKIES` | Session cookie `Secure` flag: `auto` (default, only over HTTPS), `true` or `false`. |
| `BOXSHIP_TLS_CERT`, `BOXSHIP_TLS_KEY` | Built-in HTTPS; set both or neither. Usually a reverse proxy handles TLS. |
| `BOXSHIP_DOCKER_HOST` | Local engine address when it isn't the mounted socket. |
| `BOXSHIP_STACKS_DIR` | Stacks folder, default `/opt/boxship/stacks`. Mount it at this same path on both sides ([Stacks](#stacks)). Agents read it too. |

### Settings → Server

Behaviour and limits are set in the app (**Settings → Server**, admins only), stored in the database
and applied at once, without a restart. There are no environment variables for them.

| Setting | Default | Range |
|---|---|---|
| Session length | 168 hours (7 days) | 1-720 hours |
| Failed sign-ins allowed per window (then further tries are refused until it ends) | 5 | 3-100 |
| Failed sign-in window | 15 minutes | 1-1440 minutes |
| Upload limit (image build context, image import) | 2048 MB | 1-65536 MB |
| Volume file download limit | 10 MB | 1-1024 MB |
| Console idle timeout | 30 minutes | 0-1440 minutes (0 = never) |
| Join token valid for (how long a new host's token works before its agent must connect) | 24 hours | 1-168 hours |
| Stack operation timeout (longest a deploy, pull, stop or removal may run) | 15 minutes | 1-120 minutes |
| Stack file size (`compose.yaml` and `.env` each; also files read for Adopt or fetched from Git) | 512 KiB | 16-4096 KiB |
| Template list address (a v2/v3 app-template JSON list added to the built-in templates) | empty (built-in only) | `https://` address |
| Keep the fetched template list for | 60 minutes | 0-1440 minutes (0 = fetch every time) |
| Allow template and Git addresses on private networks | off | on or off |
| **Metrics**: keep metrics history | on | on or off (live views work either way) |
| Sample every (one history point per host and container) | 60 seconds | 15-600 seconds |
| Keep history for | 24 hours | 1-168 hours |
| Containers per host (running containers sampled; 0 = host metrics only) | 100 | 0-500 |
| Live view refresh | 2 seconds | 1-30 seconds |
| Check disk space every (runs the disk helper; 0 = off) | 10 minutes | 0-1440 minutes |
| **Image updates**: check for newer images | on | on or off (Check now works either way) |
| Check every | 6 hours | 1-168 hours |
| Ask Docker Hub through each host's engine (each check then counts as a pull) | off | on or off |
| Wait for an updated container (to run, or be healthy when it has a health check) | 60 seconds | 10-600 seconds |
| Running time without a health check | 10 seconds | 0-120 seconds |
| Keep the previous image for rollback (0 = remove after a successful update) | 7 days | 0-90 days |
| **BoxShip updates**: download new versions in the background | on | on or off |
| Wait for the new version (to be healthy, else the current one is restored) | 120 seconds | 30-600 seconds |
| Log level (also sent to connected agents) | `info` | `debug`, `info`, `warn`, `error` |

A shorter session length applies to new sign-ins and never ends your current session early.
**Delete history** in the Metrics card removes all stored metrics.

### Backups

Everything BoxShip keeps is in `./data`: the database (`boxship.db`), `secret.key` (it encrypts
two-factor secrets, registry passwords and stack `.env` files; without it they cannot be read) and
the update backups in `./data/backups/`. Back up the whole folder. Each agent's `./data` holds only
its key; if it is lost, re-pair the host.

### How the container starts

The image starts as root only long enough to give `/data` (and, when it is mounted, the stacks
folder and each stack's sub-folder, without going into their contents) to `PUID:PGID` and to add
the Docker socket's group. Then it drops to `PUID:PGID` with no capabilities left. That is why the compose
file has `cap_add: [CHOWN, SETUID, SETGID]`; without them the container exits with a clear message.
On hosts where the socket is not group-writable (some desktop Docker setups), set `PUID=0` to run
as root.

### Behind a reverse proxy

Serve BoxShip at the root of a (sub)domain, such as `https://docker.example.com/`; sub-path
proxying (`https://example.com/docker/`) isn't supported.

Publish the port on loopback only: `"127.0.0.1:8080:8080"`. Terminate HTTPS at the proxy. The proxy
must forward the original `Host` header (the live-log WebSocket checks the request origin against it)
and the WebSocket upgrade headers. For nginx:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
}
```

Caddy and Traefik forward `Host` and WebSocket upgrades by default. Live logs, the console, stats,
events and the agent connection (`/api/agent/connect`) are WebSockets. Agent connections ping every
30 seconds; the others send a ping every 25 seconds, so a quiet stream stays open under nginx's
default `proxy_read_timeout` of 60s (any value of 60s or more is fine).

Image builds and imports upload files: raise the proxy's body limit to match the upload limit in
Settings → Server (nginx: `client_max_body_size 2g;`, or `0` for no limit; some hosted proxies cap
uploads at 100 MB). Pull, build and import progress is streamed; BoxShip sends
`X-Accel-Buffering: no` so nginx passes it through at once; other proxies that buffer responses show
the progress only at the end.

Set `BOXSHIP_TRUSTED_PROXIES` so failed sign-ins are rate-limited per client rather than per proxy
(otherwise every visitor shares the proxy's address, and anyone can keep `admin` locked out). It is
a comma-separated list of CIDRs or IPs whose `X-Forwarded-For` header is believed; the client is the
rightmost address in that header that is not itself a trusted proxy.

- **Not behind a proxy:** leave it unset. `X-Forwarded-For` is then ignored. (`X-Forwarded-Proto`
  is always read, but only to decide the `Secure` flag of the visitor's own cookie under
  `BOXSHIP_SECURE_COOKIES=auto`.)
- **Proxy installed on the host (nginx, Caddy, ...):** trust only the gateway IP of BoxShip's
  compose network, a single address. Find it with
  `docker network inspect <project>_default -f '{{(index .IPAM.Config 0).Gateway}}'`
  (typically `172.18.0.1`; `172.17.0.1` on the default bridge), then set
  `BOXSHIP_TRUSTED_PROXIES=172.18.0.1`.
- **Proxy running as a container:** put the proxy and BoxShip on a dedicated compose network with
  a pinned subnet and trust that subnet (or pin the proxy's `ipv4_address` and trust that one IP):

  ```yaml
  services:
    boxship:
      networks: [proxy]
    proxy:
      networks:
        proxy:
          ipv4_address: 10.250.0.2   # optional: trust just this IP
  networks:
    proxy:
      ipam:
        config:
          - subnet: 10.250.0.0/24
  ```

  then `BOXSHIP_TRUSTED_PROXIES=10.250.0.0/24` (or `10.250.0.2`).
- **`127.0.0.1`** only applies when the `boxship` binary runs directly on the host, not in Docker.

Only list addresses that can only be your proxy: anything trusted can set `X-Forwarded-For` and pick
its own rate-limit identity.

### Security notes

- **Console.** It opens a shell in any container, which is as powerful as `docker exec`. It is
  never privileged, and besides the session cookie and a same-origin check it needs the CSRF token
  in its first message, so another website cannot open one in your browser. At most 16 consoles run
  at once, and each closes after the idle timeout in Settings → Server. When a console closes, BoxShip
  sends the shell Ctrl-C and Ctrl-D, like a hang-up, and checks that it ended (the Docker API
  cannot kill a process started with `exec`). A program that ignores both, such as an editor, keeps
  running in the container and is logged. Only administrators can open a console in a BoxShip
  container (the server's or an agent's).
- **Volume browsing** starts a short-lived helper container from BoxShip's own image, with the
  volume mounted read-only, no network, no capabilities except reading files of any owner, and a
  memory and process limit. Paths are checked on the server and resolved inside the volume, so `..`
  and symbolic links cannot reach outside it; symbolic links are listed but never followed.
  Downloads are always sent as attachments. Browsing needs BoxShip to run as a container.
- **Image builds** use the engine's classic builder. Dockerfiles that need BuildKit (`RUN --mount`,
  heredocs) fail with the engine's message. Builds from a Git URL accept `https://` URLs ending in
  `.git`; the engine fetches them, so it needs `git` on the Docker host. Services with `build:` in a
  stack are built by `docker compose` on the host (the image includes the buildx plugin).
- **Stacks**. Anyone with access to a host can deploy stacks there, with the same power the
  container form already gives (privileged containers, host folders, the Docker socket); the editor
  warns instead of refusing. The server checks compose files without reading any file or
  environment variable of its own, within fixed limits (size, nesting, aliases, merge keys, four
  checks at once), so a hostile file cannot make it read its secrets or run out of memory. On the
  host, compose runs without root, with a minimal environment, reads the compose file only from the
  database, and writes stack files only inside the stacks folder (a symbolic link planted in a stack
  folder is replaced, never followed). BoxShip's own Compose project is protected.
- **App templates and Git fetches**. Only the server fetches, only from the admin's list
  address and the repositories that templates name, only when used, through the guarded client
  described under [App templates](#app-templates). Stack templates are saved, never deployed
  directly; container templates only fill in the form.
- **Registry logins**. Encrypted in the database with `/data/secret.key`, never in API
  answers or logs, and sent only to the host doing the pull, build or deploy, only for the
  registries it needs. While a deploy runs, its logins sit in a temporary folder in that host's
  `/tmp` (memory), removed when it ends. A compromised agent host can only see the logins used for
  work on that host.
- **Metrics**. Host numbers come from the host itself and are untrusted input for the
  server: every answer is size-capped, strictly decoded and clamped, samples are keyed by the
  server's own clock, and the number of containers and series stored per host is capped, so a
  compromised agent cannot fill the database. The `/proc` mount is read-only. The disk helper runs
  as `nobody` without network or capabilities and only sees two folders read-only.
- **Branding**. Three read-only routes answer without signing in: the branding the sign-in
  page needs (name, banner, colour, logo, icon). Images are re-encoded as PNG and
  served with `nosniff` and a sandboxing content security policy; text is plain text.
- **Image updates**. An update installs only the image whose digest you saw (pulled by
  digest; the engine checks the content against it), and the old container is removed only after
  the new one has proven itself. Docker Hub is asked with `HEAD` requests only, and the server
  sends Docker Hub logins only to Docker Hub's own sign-in service. There are **no automatic
  updates**: background work is limited to checks and, for BoxShip itself, downloading a new
  image by digest, which changes nothing that runs.
- **The updater container**. Updating BoxShip or an agent starts a helper container
  from BoxShip's current image ID (never a tag) with a fixed, validated argument list, the
  Docker socket as its only mount, no network, no capabilities, `no-new-privileges`, a read-only
  file system and small memory and process limits. It refuses a target that is not a BoxShip
  container running its own image, a new image from another source, and a second helper for the
  same container. The server records each helper's ID before starting it and trusts only that
  container's result. Only administrators can start it. Remember that access to the host BoxShip
  runs on is already control of BoxShip (see Access to hosts).
- **Database and versions**. Within a major version, database changes only add tables and
  columns, so a rolled-back server runs on a database a newer version already used. Every server
  update makes a database copy in `/data/backups/` first.
- **Remote hosts and agents**. An agent holds the Docker socket of its own host, so whoever
  controls that host already controls its containers; the design makes sure they gain nothing
  beyond it. The server never accepts requests from an agent (only the server opens streams through
  the tunnel), never dials an address an agent supplies, sends an agent only the Docker requests
  that users make on that host, and limits what one agent can use (handshakes, streams, response
  sizes). An agent cannot reach the server's API, other hosts, sessions, password hashes or
  two-factor secrets. Join tokens are random, single use, expire, and are stored only as hashes;
  rejected join tokens count against the failed sign-in limit for that address. The other way
  round, a compromised **server** controls every host it manages.
- **Access to hosts**. Users see only the hosts granted to them or their teams; any other
  host answers "unknown host". Inside a granted host they have full control, and access to a Docker
  host is root on that host. **Access to the host BoxShip itself runs on means control of
  BoxShip** (its container and its data), which the host picker warns about. Removing access
  ends that user's open consoles and live streams within 30 seconds, and HTTP requests at once.
- **Two-factor sign-in**. Codes are standard TOTP (30 seconds, 6 digits), so any
  authenticator app works; the server's clock must be right (one step of drift is accepted), and a
  code cannot be used twice. Turning it on needs your password; turning it off or making new
  recovery codes needs your password and a current code. The secret is stored encrypted with
  `/data/secret.key`; the ten recovery codes are shown once, work once each, and are stored only as
  keyed hashes. Back up `./data` with that key.
- <a id="locked-out"></a>**Locked out.** An administrator can reset another user's password or
  two-factor sign-in under **Settings → Users and teams**. When no administrator can sign in, use the
  `users` command inside the server container, as the user the app runs as (`PUID:PGID` from `.env`):

  ```sh
  docker exec -u 1000:1000 boxship boxship users list
  docker exec -u 1000:1000 boxship boxship users reset-2fa admin
  docker exec -u 1000:1000 boxship boxship users make-admin sam
  printf %s 'a-new-long-password' | docker exec -i -u 1000:1000 boxship boxship users set-password admin
  ```

  `set-password` reads the new password from standard input (it refuses a terminal, so the password
  never shows on screen), signs that user out everywhere and asks for a new password at the next
  sign-in. The command refuses to run as a user that does not own the database, so it never leaves
  files the server cannot write. It is safe while the server runs.

## Known limitations

- GPU memory and utilisation are not shown (BoxShip does not run `nvidia-smi`).
- No image signature verification; no automatic or scheduled updates, notifications or maintenance
  windows. Stopped containers that are not part of a stack are not checked for updates.
- A rollback restores the previous image, never data: if a new version changed its data, rolling
  back does not undo that.
- A multi-platform image whose index changed only for another platform can show "Update" once.
- On Docker Desktop, host metrics are those of Docker's VM.
- Sub-path proxying (`https://example.com/docker/`) is not supported; serve BoxShip at the root of
  a (sub)domain.
- Image builds use the engine's classic builder (no BuildKit-only Dockerfile features).

## Project structure

```
cmd/boxship/          CLI entry: server, agent, users (lock-out recovery), healthcheck, version
                      (+ hidden helpers: volume-helper for volume browsing and disk space,
                      self-update for the updater container)
internal/
  agent/              the agent: configuration, key and enrolment state, connection loop, Docker pipe
  branding/           Settings → Branding: names, colours, PNG/JPEG checks and re-encoding
  auth/               passwords, sessions, login rate limit, first-admin bootstrap, TOTP,
                      recovery codes, pending two-step sign-ins
  compose/            compose file checks, lint warnings, Adopt path rewriting and rebuilding
                      a compose file from containers (text only, never reads files)
  config/             settings from environment variables
  docker/             Docker Engine API wrapper: containers, recreate, images, networks,
                      volumes, exec, stats, events (+ dockertest fake for tests)
  e2e/                in-process end-to-end tests: server, real agents and fake engines
  hostprobe/          host CPU, memory, load, network and GPU list read from /proc on each host
  hosts/              host registry and hub: the local engine and agent sessions, status, same-engine
                      detection
  metrics/            collector, rates, disk helper, live view and history retention
  safefetch/          guarded HTTPS client for template lists and Git files (address checks)
  server/             HTTP API, middleware, WebSockets (logs, console, stats, events)
  secret/             /data/secret.key: AES-256-GCM sealing and a keyed MAC (HKDF subkey)
  selfupdate/         BoxShip and agent updates: the updater container, its contract,
                      background download, database backup and result collection
  settings/           Settings → Server, stored in the database
  stacks/             host side of stacks: stack files, the docker compose runner, the agent's
                      stacks API and the server's client for it
  store/              SQLite store and migrations (users, teams, grants, hosts, two-factor,
                      stacks, registries, metrics, branding, update checks, rollbacks, jobs)
  templates/          app templates: built-in list, v2/v3 JSON format, one-time Git fetch
  updates/            image update checks (Docker Hub HEAD client, engine lookups, backoff),
                      update and rollback jobs, Update all, rollback image sweep
  tunnel/             agent tunnel: handshake, version rule, yamux streams over a WebSocket
  validate/           input validation shared by the API and the engine wrapper
  webui/              embeds the built UI into the binary
web/                  React + TypeScript UI (Vite builds into internal/webui/dist)
agent/                the agent's docker-compose.yaml and .env.example
docker/entrypoint.sh  drops from root to PUID:PGID at container start
templates/stacks/     compose files of the built-in stack templates
scripts/              release script, Docker smoke tests (server, agent, stacks, dashboards,
                      updates) and their WebSocket probe
docs/                 architecture overview
Website/              project website (GitHub Pages)
screenshots/          current UI screenshots
```

## Development

Requirements: Go 1.27, Node.js 24, and Docker for the image build and smoke test.

```sh
# UI (dev server on :5173, proxies /api to :8080)
cd web && npm ci && npm run dev

# Server against your local Docker engine
BOXSHIP_DATA_DIR=./data BOXSHIP_ADMIN_USERNAME=admin BOXSHIP_ADMIN_PASSWORD='a-long-dev-password' \
  go run ./cmd/boxship

# An agent for a second engine (add the host in the UI first for the join token)
BOXSHIP_SERVER_URL=http://127.0.0.1:8080 BOXSHIP_ALLOW_INSECURE_AGENT=true BOXSHIP_JOIN_TOKEN=bsj_... \
  BOXSHIP_DATA_DIR=./agent-data BOXSHIP_DOCKER_HOST=unix:///path/to/other.sock go run ./cmd/boxship agent

# Checks (the same as CI)
go vet ./... && go test -race ./...
cd web && npm run lint && npm run typecheck && npm test -- --run

# Image and end-to-end smoke tests (need Node.js for the WebSocket checks)
docker build -t boxship:dev .
bash scripts/docker-smoke.sh boxship:dev
bash scripts/docker-smoke-agent.sh boxship:dev
bash scripts/docker-smoke-stacks.sh boxship:dev
bash scripts/docker-smoke-dashboards.sh boxship:dev
bash scripts/docker-smoke-updates.sh boxship:dev
```

### Releasing

Releases are cut by the maintainer.

1. On a clean, up-to-date `main` whose last CI run is green, run `scripts/release.sh 1.2.3`. It
   checks the version format, a clean tree on `main` and that the tag is new, writes the version
   into `VERSION` and `web/package.json`, adds a `CHANGELOG.md` section from the commit subjects
   since the last tag, commits `release: v1.2.3` and creates the annotated tag. It pushes nothing.
2. Push with the command it prints: `git push origin main v1.2.3`.
3. CI runs the tests, builds the multi-arch image (`linux/amd64`, `linux/arm64`) once and pushes it
   by digest only, runs every smoke test against exactly that image, and only then tags the same
   digest as `ghcr.io/fahed-alhammadi/boxship:1.2.3` and `:latest` (pre-releases such as
   `1.2.3-rc.1` don't move `:latest`). If anything fails, nothing is tagged.
4. After the first release, make the package public once: GitHub → your profile → Packages →
   `boxship` → Package settings → Change visibility → Public, so `docker compose pull` works
   without signing in.

## Contributing

Issues and pull requests are welcome. Please open an
[issue](https://github.com/Fahed-Alhammadi/BoxShip/issues) first for larger changes, keep
commits focused (Conventional Commits style), and make sure the checks above pass. Report security
problems privately through GitHub's "Report a vulnerability" on the repository's Security tab rather
than in a public issue.

## License

[MIT](LICENSE)

BoxShip uses [hashicorp/yamux](https://github.com/hashicorp/yamux) unmodified, which is under the
[Mozilla Public License 2.0](https://www.mozilla.org/en-US/MPL/2.0/) (a file-level copyleft that
allows use in MIT-licensed software); its source is available from that repository. The web UI
bundles the IBM Plex Sans and IBM Plex Mono typefaces under the
[SIL Open Font License 1.1](https://openfontlicense.org). Other dependencies use permissive
licences (MIT, BSD, ISC, Apache-2.0).

© 2026 Fahed Alhammadi. All rights reserved.
