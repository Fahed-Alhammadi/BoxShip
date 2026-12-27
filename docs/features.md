# All features

Everything BoxShip does, by area. What it does not do is under [Known limitations](guide.md#known-limitations).

## Hosts

- The Docker engine of the server itself, and any number of remote hosts through agents
- Agents connect out to the server over one WebSocket: no open port and no published Docker socket on the remote host
- Agents are paired with a token that works once, then prove themselves with their own key
- A dashboard for each host: CPU, memory, disk and network live, a tile for each kind of thing on it, what needs attention, its stacks as cards and recent activity
- Pages that change by themselves, whoever made the change: you, another user, the `docker` command or another host
- A notice when the server cannot be reached, with the time of the last known state
- Search over hosts, pages and the containers of every online host with `Ctrl K` or `⌘ K`

## Containers

- Start, stop, restart, pause, remove, create, and edit in a form
- Live logs with search that connect again after a break, a console in the browser, live stats and their history, processes, inspect
- One list with search, filters, sorting, pages, and stack, ports, CPU and memory in each row; grouped by stack if you like
- Logs, stats and the console one click away in every row
- A sheet over the page with the state, actions, logs, stats, console and inspect of a container
- Several rows started, stopped, restarted or removed together
- Published ports as links that open the app
- Environment values hidden until you ask for them

## Images, networks and volumes

- Pull, build (from a Dockerfile, an upload or a Git address), import, export, tag and remove images, with live progress
- Create and remove networks, connect and disconnect containers
- Create and remove volumes, look through their files and download one
- Every published port of a host on one page
- Saved logins for Docker Hub, `ghcr.io` and other registries, encrypted, shared with users or not

## Compose stacks

- Write `compose.yaml` and `.env` in the browser, with errors and warnings at their line as you type
- Deploy, pull, stop, start, restart and remove, with the output live
- See projects started by hand, and adopt them under the same name
- A question before unsaved changes are lost, and a choice when somebody else changed the same file
- 14 built-in app templates (container or stack), and your own list in the v2/v3 app-template JSON format
- `.env` files stored encrypted

## Updates

- Compares each running image with its registry, every 6 hours or when you ask. Checks on Docker Hub do not use up your pulls
- Tick what to update, and see what restarts and in which order. Update runs exactly that list
- The new version has to stay up or turn healthy. If it does not, the same old container is started again
- Roll back by hand for 7 days, or as long as you set
- An update cut off by a restart or a lost connection is put back when the host answers again
- Automatic updates for the containers and stacks you choose, off by default
- Progress and results on the page as they happen, and a history with the image before and after
- BoxShip and its agents update the same way, with a copy of the database first that you can download, delete or skip

## Metrics and GPUs

- CPU, load, memory, swap, disk and network of each host; CPU, memory, network and disk traffic of each container
- Live, and as history: 24 hours by default, up to 7 days. It stays on your server
- NVIDIA GPUs: load, temperature, memory, power and fan, with charts while the page is open
- GPU requests in the container form, and a check for them in stacks

## People and sign-in

- Users and teams, each with the hosts they may use
- Two-factor sign-in with an authenticator app, ten recovery codes, and passkeys
- Limits on failed sign-ins, session length and session age
- Reset links by email, and a command on the server for when nobody can sign in

## Email

- Through your own mail server: password reset, a welcome email, a failed (or successful) automatic update, and a host that stays
  offline and comes back

## Look

- Light and dark, following your device or your choice
- Dense lists on a wide screen, two lines per row on a phone
- Every state has a word beside its colour

## Running it

- One image for `linux/amd64` and `linux/arm64`, for the server and the agents
- A short `docker-compose.yaml` and a `.env` with four lines. Everything else is in the app and applies without a restart
- Runs as your `PUID:PGID` with no capabilities left and a read-only file system
- Admin sign-in and join token from files, for Docker secrets
- Built-in HTTPS, or behind a reverse proxy
- Release images signed with cosign ([how to check one](../SECURITY.md#verify-an-image))
- No telemetry, no account, and no requests from the interface to anyone else
