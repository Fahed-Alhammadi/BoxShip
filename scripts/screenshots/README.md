# Screenshot rig

Runs the real BoxShip server and one real agent on macOS or Linux (no Docker needed) against two
fake Docker Engine APIs with a fixed cast of hosts, containers, stacks and users, so every
`screenshots/web/NN-*.png` can be retaken. The repo is never changed: `build.sh` copies it to
`$WORK/src` and patches the copy. `$WORK` (default `$TMPDIR/boxship-screenshots`) holds every
build output and the run state; delete it when done.

Needs Go 1.27 (on `PATH`, or `GOENV=<file to source>`), Node 22+ with npm, and a global
Playwright install (`npm i -g playwright && npx playwright install chromium`; set
`PLAYWRIGHT=<path to its index.mjs>` if it is not at `/opt/homebrew/lib/node_modules/playwright`).

## Retake everything

```bash
scripts/screenshots/retake.sh          # build, up, seed, all 66 shots into screenshots/web, README pictures, down
```

It ends with `readme.mjs`, which makes the pictures of the README in `docs/assets` (the header and
the cut features) from the shots. Alone: `node scripts/screenshots/readme.mjs`. When a page of the app
changes its layout, check the cuts at the end of that file.

Then look at every shot before committing (`node tools/sheet.mjs <dir> <out.png> [01,02,…]`
makes a contact sheet).

## Step by step

```bash
cd scripts/screenshots
./build.sh                  # copy the CURRENT working tree to $WORK/src, patch, npm ci + build, go build (≈1-2 min)
SNAPSHOT=head ./build.sh    # same, from the last commit (when web/ is mid-edit and does not build)
./up.sh                     # fake engines + server on 127.0.0.1:18080 (refuses if the port is taken)
node seed.mjs               # hosts, agent, users/teams/grants, stacks, registries, 24 h history, update checks
node tools/capture.mjs <outdir> main      # then settings / job, see "Screen map" for the order
./down.sh                   # stops exactly the PIDs in $WORK/run/pids, removes $WORK/run (KEEP=1 keeps it)
```

After a change to the app, `./build.sh && ./start-server.sh` replaces only the server (the web UI is
part of its binary); the engines, the agent, the data and the sessions stay.

- URL `http://127.0.0.1:18080` (when that port is taken: `RIG_PORT=18081 BOXSHIP_URL=http://127.0.0.1:18081` for every step), admin **`admin` / `Harbor-Light-2026`** (`ADMIN_PASSWORD=… ./up.sh` to change).
- Seeded users `jonas`, `lina`, `omar`, `sam` (admin, 2FA on): password `Seed-Password-2026`.
  `guest`: `Seed-Password-2026-init` (still has to change it → screen 31). `seed.mjs` prints sam's TOTP secret.
- `VERSION` (default: the repo's `VERSION` file, so the shots show the release being made) is the
  running version on server, agent and the fake images; `NEWVERSION` (default: the next patch) is
  the "newer BoxShip" the fake registry offers (screens 2, 53). Set both on `build.sh` and `up.sh`
  for other numbers.
- Helpers: `node seed.mjs reset-settings` (Server settings back to defaults), `node tools/probe.mjs` (GETs every read API, prints failures),
  `node tools/shoot.mjs <outdir> name=/path,… [light|dark] [WIDTHxHEIGHT]` (signed-in Playwright @2x shots, 1440×900 by default;
  `PW_CHANNEL=chrome` uses the installed Chrome;
  `{nas}` = media-nas host id, `{c:<name>}` / `{nc:<name>}` = container id on atlas / media-nas),
  `node tools/interact-check.mjs <outdir>` (console session, Gitea template, 2FA step, dark containers).
- `node tools/outside.mjs stop grafana` changes something behind BoxShip's back, as the docker command
  line on the host would, to watch the pages follow it. It talks to the fake engine's socket:
  `ps`, `stop`, `start`, `restart`, `kill`, `pause`, `unpause`, `rename <name> <new>`, `rm <name>`,
  `run <name> [image]`, `pull <image>`, `rmi <image>`, `network create|rm <name>`,
  `volume create|rm <name>`. `--host media-nas` in front picks the agent host (default: wherever the
  container is; new things go to atlas).
- `node tools/live-check.mjs` stops and starts a container from outside on both hosts and measures how long
  the live stream takes to say so (2 s at most); `node tools/live-check.mjs idle 120` shows what the
  stream carries while nothing happens.
- `(cd fakeengine && go test ./...)` checks that every change sends its Docker events and that the
  ambient health probes send none that make a page refresh.
- Playwright: viewport 1440×900, `deviceScaleFactor: 2`,
  `colorScheme: "dark"` for the dark shots. Sign in through the API and hand the cookie to the browser
  (see `tools/shoot.mjs`) or use the login form.

## What runs

Paths `bin/…` and `run/…` below are inside `$WORK`.

| Piece | What it is |
|---|---|
| `bin/fakeengine -profile atlas` | `run/l.sock`. Docker 29.1.2 / API 1.52, Ubuntu 24.04.1, 8 CPUs, 31 GiB, runtimes runc+nvidia, CDI `nvidia.com/gpu=0,all`. 19 containers after seeding (18 running + `backup` exited), 20 images (one dangling), 13 networks, 12 volumes. External compose projects ai, boxship (BoxShip itself, protected), cloud, edge, homepage, monitoring, vaultwarden; plus the BoxShip stacks gitea (3 services, incl. a privileged runner with the socket) and wiki once deployed. |
| `bin/fakeengine -profile nas` | `run/n.sock`, host **media-nas**: Docker 29.0.4, Ubuntu 22.04.5, 4 CPUs, 16 GiB. 10 containers (boxship-agent, media: jellyfin/sonarr/radarr/prowlarr/qbittorrent/bazarr, sync: syncthing, photos: immich-server/immich-db). |
| fake `/proc` | `run/proc-atlas`, `run/proc-nas`, rewritten every second by the engines (CPU jiffies, meminfo, loadavg, `1/net/dev`, boot_id; atlas also `driver/nvidia/gpus/0000_01_00.0` = GeForce RTX 3060). |
| fake mountinfo | `run/mi-atlas`, `run/mi-nas`: name the `boxship` / `boxship-agent` container IDs, so both run "in a container" (self protection, Adopt from host, disk helper, self-update support). |
| fake `docker` CLI | `run/bin/docker` (from `tools/docker.in`): `compose version`, `up`/`pull`/`stop`/`start`/`restart`/`down`. It hands the request to the fake engine (`fakeengine/compose.go`), which reads the compose file and really creates, recreates, stops or removes the stack's containers, networks and volumes, and prints compose-like lines. gitea and wiki have their full profile (load, logs); other stacks get plain containers. Not read: `extends`, YAML anchors, `depends_on` order, `deploy`, `secrets`. |
| server | `bin/boxship server`, data `run/server/`, `BOXSHIP_STACKS_DIR=run/stacks`, `BOXSHIP_DOCKER_HOST=unix://l.sock`. Logs: `run/logs/`. |
| agent | `bin/boxship agent` (started by `seed.mjs` with the join token), data `run/agent/`. |

The engines implement: ping/version/info, system/df (1.52 shape), events (with `since`
history: 2 h of health execs, pulls, restarts; live health probes every few seconds; and for every
change made through the API or the compose CLI the events Docker sends for it, with the real IDs),
containers list/inspect (full documents)/top/logs (multiplexed, per-app realistic lines,
follow, tail, timestamps)/stats (stream + one-shot, smooth growing counters)/exec (TTY fake
shell: `ls`, `ls -l`, `df -h`, `ps aux`, `whoami`, `id`, `uname -a`, `free`, `uptime`, `env`,
`cat /etc/os-release`, `cd`, `pwd`, `date`, `exit`), attach (helper containers: `statfs`,
`read` of the external projects' compose files, `list` for the volume browser),
create/start/stop (takes 0.6 s)/restart/kill/pause/unpause/rename/update/wait/remove/prune with health
("starting" → "healthy" after 2 s), images list/inspect/history/tag/remove/prune/pull (incl. by
digest)/build (reads the Dockerfile from the context, classic builder output)/load/save,
`/distribution/{ref}/json` (6 updates on atlas: boxship, homepage, home-assistant,
open-webui, grafana, vaultwarden; 5 on media-nas: boxship-agent, jellyfin, sonarr, radarr,
syncthing; everything else up to date), networks list/inspect/create/remove/connect/
disconnect, volumes list/inspect/create/remove, `POST /auth` (any password without "wrong"
succeeds).

`seed.mjs` also sets `updatesHubThroughEngine=true` (no request ever reaches the real Docker
Hub), `metricsIntervalSeconds=15`, `metricsDiskMinutes=1`, and writes 24 h of history straight
into `run/server/boxship.db` (`metric_host`, `metric_containers`, `metric_container_samples`;
1-minute points, 15 s for the last 3 h), then runs an update check on both hosts and the
BoxShip self-update check (downloads the fake NEWVERSION image by digest).

## Screen map (66)

Light mode unless noted. "atlas" = `/hosts/local`, "nas" = `/hosts/<media-nas id>` (from `GET /api/hosts`).
Order that keeps state clean: everything else first; **19, 54** after `node seed.mjs reset-settings`;
**52** (it consumes one update) last.

| # | File | Route / steps |
|---|---|---|
| 01 | sign-in | `/login`, signed out. |
| 02 | hosts | `/` (3 hosts: atlas, edge-vps pending, media-nas; "11 updates", "BoxShip NEWVERSION is available"). Wait ~1 min after seeding so the sparklines have a live tail. |
| 03 | host-overview | `/hosts/local`. |
| 04 | containers | `/hosts/local/containers`. |
| 05 | container-info | `/hosts/local/containers/<nextcloud>` (Overview tab). |
| 06 | live-logs | same, `?tab=logs` (Follow is on), e.g. nginx-proxy or nextcloud; optionally type in the search box. |
| 07 | console | same, `?tab=console`, click **Connect**, type `ls -l`, `df -h`, `ps aux` (see `tools/interact-check.mjs`). |
| 08 | stats | same, `?tab=stats`, wait ~10 s for the live tiles. |
| 09 | container-create | `/hosts/local/templates` → **Uptime Kuma** → its container form (prefilled image, name, ports, volumes). |
| 10 | images | `/hosts/local/images`. |
| 11 | image-detail | `/hosts/local/images/<id>` of e.g. `grafana/grafana:11.3.0` (click the row). |
| 12 | image-build | `/hosts/local/images/build`, tag `homelab/backup-tools:1.4`, Dockerfile e.g. `FROM alpine:3.20` / `RUN apk add --no-cache ca-certificates tzdata curl` / `COPY backup.sh /usr/local/bin/backup.sh` / `ENTRYPOINT ["/usr/local/bin/backup.sh"]` → **Build**; shoot after "Successfully tagged". |
| 13 | networks | `/hosts/local/networks`. |
| 14 | network-detail | `/hosts/local/networks/<proxy>` (5 containers + connect form). |
| 15 | volumes | `/hosts/local/volumes`. |
| 16 | volume-detail | `/hosts/local/volumes/cloud_nextcloud` (or `monitoring_grafana`). |
| 17 | events | `/hosts/local/events`, switch on **Include the last hour**. |
| 18 | settings | `/settings`. |
| 19 | settings-server | `node seed.mjs reset-settings`, then `/settings/server` (top). |
| 20 | about | `/settings/about`. |
| 21 | containers-dark | 04 in dark. |
| 22 | container-stats-dark | 08 in dark. |
| 23 | add-host | `/` → **Add host** → name e.g. `backup-pi` → the dialog with compose + .env. (Creates a pending host; remove it afterwards or shoot before 02.) |
| 24 | host-settings | `/hosts/<nas>/settings`. |
| 25 | users | `/settings/users`. |
| 26 | user-detail | `/settings/users` → **lina** (direct grant on atlas = the server's own host → warning). |
| 27 | team-detail | `/settings/users` → Teams → **Family** (or **Media crew**). |
| 28 | account | `/settings/account`. |
| 29 | two-factor-setup | `/settings/account/two-factor` as admin → start setup → password `Harbor-Light-2026` → QR + key + code field. |
| 30 | sign-in-code | signed out, `/login` as `sam` / `Seed-Password-2026` → code step. |
| 31 | change-password | signed out, `/login` as `guest` / `Seed-Password-2026-init` → forced change. |
| 32 | hosts-dark | 02 in dark. |
| 33 | remote-host-overview | `/hosts/<nas>`. |
| 34 | stacks | `/hosts/local/stacks` (gitea 3/3, paperless not deployed, wiki "Changes not deployed"; 7 external). |
| 35 | stack-editor | `/hosts/local/stacks/gitea`: the other stacks at the left, the file, and the checks at the right (container_name, privileged and docker.sock warnings of the `runner` service). |
| 36 | stack-deploy | `/hosts/local/stacks/wiki` → **Pull and redeploy** (or Deploy) → output → Done. Deploying wiki clears its "Changes not deployed" badge, so shoot 34 first. |
| 37 | adopt-preview | `/hosts/local/stacks/external/monitoring/adopt` (read from the host, relative paths made absolute). |
| 38 | templates | `/hosts/local/templates`. |
| 39 | template-detail | Templates → **Gitea with PostgreSQL** (this page and "Create stack" fetch the compose file from raw.githubusercontent.com: needs internet). |
| 40 | registries | `/settings/registries`. |
| 41 | registry-detail | `/settings/registries` → **Docker Hub** → test from host atlas → "Login Succeeded". |
| 42 | stack-editor-dark | 35 in dark. |
| 43 | host-metrics | `/hosts/local/metrics` → **24 h**. |
| 44 | host-metrics-dark | 43 in dark. |
| 45 | container-history | `/hosts/local/containers/<prometheus or nextcloud>?tab=stats`, scroll to History, **24 h**. |
| 46 | gpu-card | `/hosts/local/metrics`, scrolled to the GPU card at the end (below the containers). |
| 47 | container-gpu | `/hosts/local/containers/<ollama>/edit` (or `/containers/new`) → GPU section → **Specific GPUs**, tick GPU 0 and capabilities. |
| 48, 49 | — | removed with the branding option (numbers kept free). |
| 50 | host-updates | `/hosts/local/updates`. |
| 63 | update-check-result | `/hosts/local/updates` → **Check now** → the notice "Check finished. N workloads ready · … Nothing was updated…" (waits out the one-check-a-minute limit). Taken right after 50. |
| 51 | container-update | `/hosts/local/containers/<grafana>` (banner "A newer image is available"). |
| 52 | update-job | on 51 click **Update** → confirm → job dialog until "done" (works fully: pull by digest, rollback pin, tag move, recreate, health). Uses up grafana's update. |
| 53 | boxship-updates | `/settings/updates` (NEWVERSION downloaded, **Update server**, agents table: media-nas "already on the target version"). Do NOT click Update server. |
| 54 | settings-server-updates | after reset-settings, `/settings/server` scrolled to Image updates + BoxShip updates. |
| 55 | containers-selected | `/hosts/local/containers` with grafana, prometheus and node-exporter ticked: the bar with Start, Stop, Restart and Remove at the bottom. |
| 56 | account-passkeys | `/settings/account` scrolled to Passkeys (none added: a passkey needs a real authenticator). |
| 57 | settings-email | `/settings/email` (relay `mail.home.arpa`, which does not resolve, so nothing is sent; notifications off). |
| 58 | forgot-password | signed out: `/login` → **Forgot password?** (shown because the seed switches it on). |
| 59 | update-progress | taken inside 52, while the image downloads: the progress bar with "Step 1 of 3 · Downloading the new image" (the fake engine slows pulls by digest for this). |
| 60 | gpus | `/hosts/local/gpus`: the RTX 3060 with load, temperature, memory, power and fan (the fake engine answers the GPU helper's `nvidia-smi`). |
| 64 | update-review | `/hosts/local/updates` → **Review** of homepage: the dialog with the server's plan for that one. Taken right after 50. |
| 65 | ports | `/hosts/local/ports`: every published port of the host, and the ports only exposed inside Docker. |
| 66 | container-sheet | `/hosts/local/containers?inspect=nginx-proxy&view=logs`: the sheet over the list, on Logs. |
| 67 | search | dark, `/hosts/local` → search for `nas`. |
| 68 | phone | `/hosts/local` at 390×844. |
| 61 | database-backups | `/settings/updates` (Maintenance), scrolled to Agents: the Database backups table with the two copies `seed.mjs` writes into `run/server/backups`. |
| 62 | update-without-backup | `/settings/updates` → **Update server**: the confirmation with "Back up the database first" switched off. Do NOT confirm. |

## Not capturable / caveats

- **Running server self-update** (after clicking Update server): needs a real engine to run the helper container. Not captured before either.
- **Volume file browser**: now answers (`GET …/volumes/<name>/files` returns a canned listing through the real helper path); not part of the 66 shots and not checked in the UI.
- Live tiles' sparklines start empty and fill over the first minutes; wait ~1-2 min after seeding before shooting 02, 08, 43.
- The first scheduled update check runs ~2 min after start (the "next" time on 03/50 is then 6 h later).
- **39** and Gitea "Create stack" need internet (GitHub raw). Everything else is offline (`updatesHubThroughEngine=true`).
- Times in shots are real "now"; container uptimes are relative to `up.sh` start; history is synthetic (CPU spikes every 90 min, daytime network bump).
- Paths: the BoxShip container's stacks mount and `BOXSHIP_STACKS_DIR` show the rig's `run/stacks` path (the stack runner insists the mount matches); avoid the boxship container's Info/Inspect in shots, or crop.
- The local host card's network shows the fake `eno1`, ports show both `0.0.0.0` and `::` (as real Docker does).
- One-time actions change state (52 update, 36 deploy, 23 extra host). `./down.sh && ./up.sh && node seed.mjs` restores everything in ~20 s.
- `build.sh` (working tree) fails while `web/` does not type-check or import; it then retries a plain `vite build`, which still fails on missing exports. Use `SNAPSHOT=head` meanwhile.
