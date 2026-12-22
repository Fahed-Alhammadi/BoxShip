# Installing BoxShip

From an empty folder to a list of your containers. If something does not work, [Getting help](../../SUPPORT.md) has the usual
problems.

## Contents

- [What you need](#what-you-need)
- [Install](#install)
- [What is in the compose file](#what-is-in-the-compose-file)
- [Sign in safely](#sign-in-safely)
- [Add more hosts](#add-more-hosts)
- [Settings in .env](#settings-in-env)
- [Update](#update)
- [Remove BoxShip](#remove-boxship)

## What you need

- Linux with Docker Engine and Docker Compose v2, on a 64-bit Intel or AMD computer (`linux/amd64`) or a 64-bit ARM one
  (`linux/arm64`).
- About 90 MB to download, and about 350 MB on the disk for the image.
- For GPU readings: the [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/) on the
  host. Everything else works without it.

BoxShip manages standalone Docker engines. It does not manage Kubernetes or Swarm.

## Install

```bash
mkdir boxship && cd boxship
curl -fsSLO https://raw.githubusercontent.com/Fahed-Alhammadi/BoxShip/main/docker-compose.yaml
curl -fsSL https://raw.githubusercontent.com/Fahed-Alhammadi/BoxShip/main/.env.example -o .env
chmod 600 .env
```

Open `.env`. Set `BOXSHIP_ADMIN_PASSWORD` to a password of at least 12 characters (the example value is refused), and `PUID` and
`PGID` to the user that should own the data folder. `id -u` and `id -g` show yours.

```env
PUID=1000
PGID=1000
BOXSHIP_ADMIN_USERNAME=admin
BOXSHIP_ADMIN_PASSWORD=change-me-to-a-long-password
```

Then start it and open `http://YOUR_SERVER:8080`:

```bash
docker compose up -d
```

The admin account is created on the first start only. Changing the password in `.env` later does nothing: change it in the app,
under **Settings → Account**.

## What is in the compose file

| Line | What it is for |
| --- | --- |
| `"8080:8080"` | The port you open in the browser |
| `./data:/data` | BoxShip's own data: the database and its key. Back this folder up |
| `/var/run/docker.sock` | Lets BoxShip manage this host. Remove the line if it should only manage others |
| `/opt/boxship/stacks` | The folder of your Compose stacks. It must be the same path on both sides ([why](../guide.md#stacks)) |
| `/proc:/host/proc:ro` | Optional and read-only. Adds the host's network traffic to the charts |

The other lines take rights away from the container: a read-only file system, no new privileges, and no capabilities except the
three it needs for a moment at the start ([how the container starts](../guide.md#how-the-container-starts)).

## Sign in safely

> [!WARNING]
> **Access to the Docker socket is root access to the host.** Anyone who can sign in and use a host can control it. Use a strong
> password, turn on two-factor sign-in, and do not expose BoxShip to networks you do not trust.

Plain `http://` sends your password and session in clear text. That is fine on a home network you trust. Anywhere else, pick one
of these before you sign in for the first time:

- **SSH tunnel** (nothing else to set up). Publish the port on loopback only, `"127.0.0.1:8080:8080"` in `docker-compose.yaml`.
  Then run `ssh -L 8080:127.0.0.1:8080 YOUR_SERVER` on your computer and open `http://localhost:8080`.
- **Reverse proxy with HTTPS** (Caddy, Traefik, nginx). Publish on loopback the same way and let the proxy serve BoxShip on a
  domain. It has to pass WebSockets and the `Host` header. [Behind a reverse proxy](../guide.md#behind-a-reverse-proxy) has the
  examples.
- **Built-in HTTPS.** Set `BOXSHIP_TLS_CERT` and `BOXSHIP_TLS_KEY` in `.env` and open `https://YOUR_SERVER:8080`.

Over HTTPS the session cookie is marked `Secure` by itself.

## Add more hosts

Open **Hosts → Add host**. BoxShip shows a short `docker-compose.yaml` and `.env` for the new host. Copy them to that host and
run `docker compose up -d` there. The agent connects to your server, and the host appears within seconds. The new host needs no
open port. More: [Adding a remote host](../guide.md#adding-a-remote-host).

## Settings in .env

Only the admin password is required, as a variable or as a file. Everything else is optional:

| Variable | Purpose |
| --- | --- |
| `PUID`, `PGID` | User and group BoxShip runs as (default `1000`) |
| `BOXSHIP_ADMIN_USERNAME`, `BOXSHIP_ADMIN_PASSWORD` | First administrator, created on the first start |
| `BOXSHIP_ADMIN_USERNAME_FILE`, `BOXSHIP_ADMIN_PASSWORD_FILE` | Files with the username and password ([Docker secrets](../guide.md#secrets-from-files)), instead of the variables |
| `BOXSHIP_TRUSTED_PROXIES` | Addresses of your reverse proxy, so sign-in limits apply per visitor |
| `BOXSHIP_SECURE_COOKIES` | `auto` (default), `true` or `false` |
| `BOXSHIP_TLS_CERT`, `BOXSHIP_TLS_KEY` | Built-in HTTPS, if you do not use a reverse proxy |
| `BOXSHIP_DOCKER_HOST` | Address of the local engine, when it is not the mounted socket |
| `BOXSHIP_STACKS_DIR` | Stacks folder (default `/opt/boxship/stacks`) |

Limits, timeouts, metrics and update checks are not here. They are in the app under **Settings → Server** and apply at once.
[Configuration](../guide.md#configuration) explains every one.

## Update

Use **Maintenance** in the menu, or run this in the folder with `docker-compose.yaml`:

```bash
docker compose pull && docker compose up -d
```

[Updating BoxShip](../guide.md#updating-boxship) says what happens, and how it goes back when a new version does not start.

## Remove BoxShip

In its folder, run `docker compose down`. Your containers and stacks keep running: they belong to Docker, not to BoxShip. Its own
data stays in `./data`, and the compose files of your stacks in `/opt/boxship/stacks`, until you delete them.
