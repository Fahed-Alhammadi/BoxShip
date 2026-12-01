# Changelog

## 1.0.1 — 2026-12-01

### Fixed

- Starting an update, rollback or another update action right after one finished could fail with
  "an update is already running on this host" (or "another operation is running on this stack").
  A finished job now lets go of its host and stack before it shows as done.

### Security

- Updated the OpenTelemetry Go modules, an indirect dependency of the Docker client, to v1.47.0
  (GO-2026-6974). BoxShip does not turn on tracing, so it was not exposed in practice.

## 1.0.0 — 2026-12-01

The first public release of BoxShip: a self-hosted Docker manager with a web UI, shipped as one
container image for `linux/amd64` and `linux/arm64`. The same image runs as an agent on other hosts.

### Containers and the engine

- Containers: list with search and state filters; start, stop, restart, pause, kill and remove;
  create, edit (recreate with rollback if the new container fails), duplicate, rename and inspect.
- Live logs (follow, search, download), live stats, the process list and a console in the browser.
- Images: pull and build (Dockerfile, context archive or Git URL) with live progress; tag, remove,
  prune, export and import.
- Networks (bridge, macvlan, ipvlan) and volumes, including a read-only volume file browser.
- The engine's live event stream with filters and the last hour of history.
- A host overview with engine details, counts and disk use.

### Hosts, users and sign-in

- Remote hosts through agents that connect out to the server over one WebSocket: the remote host
  needs no open ports, and every feature works there too.
- Users, teams and per-host access; administrators see every host.
- Two-factor sign-in with an authenticator app and recovery codes; your own account page
  (password, two-factor, delete account); a `boxship users` command for lock-out recovery.
- Argon2id passwords, server-side sessions, CSRF protection and sign-in rate limits.

### Stacks, templates and registries

- Compose stacks written in the browser with checks as you type; deploy, pull, redeploy, stop,
  start and remove with live output, on any host.
- External Compose projects are listed and can be adopted as BoxShip stacks.
- App templates: a built-in catalogue plus a list your administrator adds in the v2/v3
  app-template JSON format.
- Registry logins for Docker Hub, ghcr.io and private registries, stored encrypted and sent only
  to the host that needs them.

### Dashboards, GPUs and branding

- A home page with CPU, memory, disk and network for every host; per-host metrics with live tiles
  and history charts; history for each container.
- NVIDIA GPUs: which hosts can run GPU containers, their GPUs, and a GPU section in the container
  form.
- Branding: your own app name, logo, browser-tab icon, sign-in banner and accent colour.

### Updates

- Image update checks for running containers and stacks on every host, on a schedule or on
  demand, without using Docker Hub's pull limit.
- One-click updates that pull exactly the image you saw and roll back by themselves if the new
  container does not start or turns unhealthy; manual rollback for 7 days; "Update all" per host.
  Nothing is updated without a click.
- BoxShip updates itself and its agents from Settings, with a database backup first and an
  automatic return to the current version if the new one does not start.

### Running it

- One short `docker-compose.yaml` and `.env`: runs as your `PUID`/`PGID` with a read-only root
  filesystem and no capabilities; signs in over plain HTTP on a LAN and over HTTPS behind a
  reverse proxy.
- Server settings (sessions, limits, metrics, updates, log level) are changed in the UI and
  applied without a restart.
- Light and dark themes.
