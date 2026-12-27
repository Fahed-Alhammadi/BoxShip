# BoxShip guide

The full reference for running BoxShip: remote hosts, stacks, templates, registries, metrics, GPUs,
image updates, updating BoxShip itself, every setting, reverse proxies and the security
design. To install it, see [Installing](guides/install.md); for the daily jobs, see
[Everyday use](guides/everyday.md). All guides are listed under [Documentation](README.md).

## Contents

- [Adding a remote host](#adding-a-remote-host)
- [Stacks](#stacks)
- [App templates](#app-templates)
- [Registries](#registries)
- [Live pages](#live-pages)
- [The container sheet](#the-container-sheet)
- [Selecting several items](#selecting-several-items)
- [Metrics](#metrics)
- [GPU](#gpu)
- [Email](#email)
- [Image updates](#image-updates)
- [Updating BoxShip](#updating-boxship)
- [Configuration](#configuration): [Settings → Server](#settings--server), [Backups](#backups),
  [How the container starts](#how-the-container-starts), [Behind a reverse proxy](#behind-a-reverse-proxy),
  [Security notes](#security-notes), [Locked out](#locked-out)
- [Known limitations](#known-limitations)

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
   [`agent/docker-compose.yaml`](../agent/docker-compose.yaml) and
   [`agent/.env.example`](../agent/.env.example):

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

- **Address** (Host settings) is the IP or domain name the host is reached at. With it, a
  published TCP port of a running container is a link that opens `http://address:port` in a new
  tab (https for 443, 8443 and 9443). The host BoxShip runs on uses the address you opened
  BoxShip with when the field is empty.
- **Re-pair** (Host settings) issues a new join token and revokes the agent's current key: the
  old agent is disconnected at once. Put the new token in that host's `.env` and restart the agent;
  it then creates a new key. Use it when the agent's data folder was lost, or when an agent you do
  not expect has connected.
- **Remove host** disconnects the agent and deletes the host and its access grants. Then stop and
  remove the agent's container on that host (`docker compose down` in its folder).
- **Versions:** an agent with another tunnel protocol or major version is refused, and the host card
  says "update the agent"; other version differences only show a warning. Update an agent from
  **Settings → Maintenance**, or like the server: `docker compose pull && docker
  compose up -d` in its folder.
- **`BOXSHIP_SERVER_CA`**: if your server's HTTPS certificate is not publicly trusted (your own CA), put
  the CA certificate in the agent's `./data` folder and set `BOXSHIP_SERVER_CA=/data/ca.pem`.
- **`BOXSHIP_JOIN_TOKEN_FILE`**: path of a file that holds the join token, used instead of
  `BOXSHIP_JOIN_TOKEN` ([Secrets from files](#secrets-from-files)).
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
- **Home folders:** `~` and `${HOME}` in a compose file need the line `HOME=/home/you` in the stack's `.env`
  (your home folder on that host). Without it BoxShip refuses the file, in the editor and again on the host:
  write the full path instead. Up to version 1.21 they pointed to a new temporary folder under `/tmp` on
  every deploy, so copy your files from there first (the container's mounts show the folder).
  An image update of such a stack is refused as well, before anything is downloaded.
  `${DOCKER_CONFIG}` is always refused, and `${PATH}` and `${DOCKER_HOST}` are BoxShip's own values.
- One operation runs per stack at a time, and at most two per host. A deploy keeps running if you
  leave the page and stops after the stack operation timeout in Settings → Server. The output is
  shown live; the last error is kept on the stack.

**On the stack's page**, **Deploy**, **Stop**, **Start** and **Restart** are under **Actions** at the top, and
**Remove** is in the menu beside them. **Save** and **Save and deploy** appear when you change a file; **Deploy** waits until
the changes are saved. The output shows above the files.

**Remove** runs `docker compose down` (optionally with the named volumes), deletes `compose.yaml`
and `.env` from the stack folder and the stack's record. **Data folders are kept**: anything else in
the stack's folder (such as `./data`) stays on the host, and the output lists it. When a host is
offline, its stack's record can still be removed; the containers stay.

**External stacks** are Compose projects on the host that BoxShip does not manage, found by the
`com.docker.compose.project` label of their containers. You can start, stop or remove them (through
the Docker API, so this works with any agent version). **Adopt** reads the project's compose files
and `.env` from the host with a short-lived, read-only helper container, turns relative paths into
absolute ones so the data stays where it is, and shows the result for review. An `env_file` (other than
`.env`), a `label_file` or a build folder outside the stacks folder gets a warning: compose runs inside
BoxShip's container and cannot read it, so copy it into the stack's folder. If the files cannot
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

The **Templates** page of each host lists ready-made apps. BoxShip ships a small
built-in list (web servers, monitoring, a password manager, Git, databases, WordPress, Nextcloud, and the
author's own SubGen, Cloudy and PassAuth)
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

## Live pages

Pages change by themselves. When you, another user, the `docker` command or another host starts, stops,
creates or removes something, open pages show it within about two seconds, also changes to stacks,
updates, users and settings. The top bar says how things stand:

| Word | Meaning |
| --- | --- |
| **Live** | Changes arrive as they happen |
| **Connecting**, **Reconnecting** | The live connection is not open (yet). The page refreshes on a timer until it is |
| **Offline** | The BoxShip server does not answer. The page keeps the last known state, says from when it is, and tries again |

- A tab in the background closes its connection after a few seconds and catches up when you come back.
- While you edit something, a change by somebody else never replaces your text: a banner shows it, and
  you choose which version to keep. Leaving with unsaved changes asks first.
- When BoxShip itself was updated, a notice offers **Reload**. The page never reloads by itself, except
  after an update you started on that page.
- Some things are read again only on request: the storage table of the dashboard (**Measure again**), the
  files of a volume (**Refresh**), and GPU support.
- Buttons that need a host are off while that host or the server is away.

What this needs from a reverse proxy is under [Behind a reverse proxy](#behind-a-reverse-proxy).

## The container sheet

A click on a container, in any list, on a stack's card or in the search, opens it in a sheet over the page: its state, the
buttons to start, stop, restart, pause and remove it, a waiting update, and tabs for **Overview**, **Logs**, **Stats**,
**Console** and **Inspect**. The page below keeps its filters and its place. **Escape**, a click beside the sheet or the
browser's Back closes it.

The arrows at the top of the sheet open the container's own page, which also has its processes and its settings. A link opened
in a new tab leads there directly. The address of an open sheet can be bookmarked: it names the container, so it still works
after an update has replaced it.

## Selecting several items

The Containers, Images, Networks, Volumes and Stacks lists have a box at the start of each row
and one in the header that ticks every row shown (a search or filter narrows what "all" means, and
in a list with pages it is the page in view).
The actions show in a bar at the bottom of the window as soon as a row is ticked:

| List | Actions |
| --- | --- |
| Containers | Start, Stop, Restart, Remove (with "Also remove anonymous volumes"; running ones are stopped first) |
| Images | Remove (with "Force") |
| Networks | Remove |
| Volumes | Remove (with "Force") |
| Stacks (managed by BoxShip) | Start, Stop, Restart |

Remove always asks first and lists the names. The items are done one after another; one that
fails does not stop the rest, and the result names each failure with the engine's reason.
BoxShip's own container cannot be stopped or removed this way, and the built-in networks
(`bridge`, `host`, `none`) cannot be ticked.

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
network figures say which line to add. On Docker Desktop the numbers are those of Docker's VM; under
LXC or other systems that virtualise `/proc`, the mount gives the real host values. The mount is
read-only and needs no capabilities.

**Live and history.** The Resources page refreshes its figures every 2 seconds while it is open (one
shared reader per host, whoever watches). History is one sample per host and per running container
every 60 seconds, kept for 24 hours; container history is kept by container **name**, so it
survives edits and updates. The charts offer 1 h, 6 h and 24 h, and 72 h and 7 days when the
history is kept that long. Settings → Server → **Metrics** sets the interval (15-600 s), how long
history is kept (1-168 hours), how many containers per host are sampled (default 100), the live
refresh and the disk check, shows the expected database size, and has **Delete history**. About
4.5 MB per host per day with 30 containers at the defaults. With history turned off, the home page
shows status and counts only and the live view still works.

## GPU

BoxShip shows on each host's Resources page whether its engine can run NVIDIA GPU containers
and which GPUs the host has.

- **Detected:** the engine can run GPU containers when `docker info` lists the `nvidia` runtime or
  NVIDIA CDI devices (`nvidia.com/gpu=…`). The GPU list (model, UUID, bus order) is read from the
  host's `/proc/driver/nvidia`. Install the
  [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/)
  on the host and restart Docker first.
- **Readings:** the host's **GPUs** page shows each GPU's load, temperature, memory in use, power
  draw and fan speed, read again every 10 seconds while the page is open. BoxShip reads them with
  the host's own `nvidia-smi`: it starts a short-lived helper container from its own image on that
  host and asks Docker for the GPUs with the `utility` capability, so the NVIDIA runtime puts
  `nvidia-smi` into it. The helper runs as `nobody`, without network, capabilities or mounts, and
  is removed after each reading. Nothing runs while nobody has the page open, and no history is
  kept. A value a GPU does not report (a card without a fan, for example) is shown as "Not
  reported". Below them, charts show the readings since you opened the page (up to an hour);
  they are kept in the page only and start again when you reload. An agent host needs an agent of BoxShip 1.11 or later (older images cannot run
  `nvidia-smi`). The readings are for the whole GPU, not per container.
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

## Email

BoxShip can send a few short plain-text emails through your own mail server (an SMTP relay). It
is off until an administrator sets it up under **Settings → Email**; changes apply at once.

**Mail server.** Enter the host, the port (587 by default), the security mode, the user name and
password if the server asks for them, and the sender address and name.

- **STARTTLS** (port 587) and **TLS** (port 465) encrypt the connection and check the server's
  certificate against its host name. With STARTTLS, BoxShip refuses to send when the server does
  not offer it; it never falls back to plain text.
- **None** sends without encryption: for a relay on the same machine or a trusted network. A
  user name and password are then only accepted for a relay on `localhost`.
- The password is stored encrypted with `/data/secret.key` and is never shown again. If you
  change the host or the user name, enter it again.
- A test email uses the saved settings and shows the mail server's own answer when it refuses.
- The public address is the address people open BoxShip at (for example
  `https://boxship.example.com`). It is used for the links in emails; BoxShip does not guess it
  from requests. When it is set, agents must connect to this name (any port) or to an IP address of
  the server: an agent whose `BOXSHIP_SERVER_URL` uses another name is refused, which stops a server
  an attacker controls from relaying the agent's sign-in here.

**What is sent.** Notifications go to every administrator who has an email address:

- **An automatic update failed** (on by default) or **worked** (off by default): the host, what
  was updated and the error. See [Image updates](#image-updates).
- **A host is offline** (on by default): one email when an agent host has been offline or
  unreachable for the set time (5 minutes by default, 1 to 1440), and one when it is back. Short
  drops send nothing, and hosts that never connected are left out. After a server restart each
  host gets the same time to reconnect before anything is sent.
- **Welcome** (on by default): when an administrator creates a user with an email address, that
  user gets their user name and the sign-in address. The password is never sent.
- **Forgot password** (on by default; needs the public address): the sign-in page offers
  "Forgot password?". The user enters their user name and gets a link at the address on their
  account. The link works once and for one hour, and at most three can be open per user. Setting
  the new password signs the user out everywhere; two-factor sign-in still applies. The answer
  is the same whether or not the user exists or has an email address.

A failed send is written to the log (`email not sent`) and never stops the action that caused it.

**Names and email addresses.** Every user can have a first name, a last name and an email
address, all optional. Administrators set them under **Settings → Users & teams**; users change
their own under **Settings → Account** (changing the email address asks for the current
password, because reset links go there). The address is not used to sign in and need not be
unique.

## Image updates

BoxShip tells you when a container's image tag has a newer image in its registry, and
updates it with one click. Nothing is updated without a click, except the containers and stacks an
administrator sets to **Automatic**, and those only at the scheduled check. **Check now only
checks:** it never updates anything. When it ends, the page says what it found.

The Updates pages change as things happen: when a check or an update starts or ends (also one
started by the schedule or by someone else), the page shows it at once, with the update's progress
([Live pages](#live-pages)).

**The host's Updates page** lists workloads: a standalone container or a stack is one row, and a
stack opens to show its services. **Needs attention** lists the ones with an update or a failed
check, **All workloads** lists every one, and **History** lists the update jobs with what each item
did ("1 updated · 1 failed · 1 restored") and the image before and after. Image digests, the
per-image check button and **Ignore** are in each row's details.

**What is checked.** Every running container and every container of a BoxShip stack, on every
online host: two minutes after start, then every 6 hours (Settings → Server → **Image updates**),
and whenever someone clicks **Check now** on a host's **Updates** page (administrators can check all
hosts at once in Settings → Maintenance). Containers that use the same image are checked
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
shared (administrators only) are used only for the server's own host; other hosts get shared logins
only, also for the Docker Hub requests the server makes on their behalf. An image on such
a host whose registry has only an unshared login is checked anonymously, and the row says when a
shared login is needed. A login goes only to the registry it belongs to, for that one request.

**Not checked:** images pinned by digest (`image@sha256:…`), containers started from an image ID,
images built or loaded on the host (they have no registry digest), and stopped containers that are
not part of a stack.

**Update.** BoxShip pulls exactly the image whose digest you saw, checks it, keeps the old
image under a local tag (`boxship-rollback:…`), moves the image's tag to the new image and
recreates the container with the same settings (networks, ports, volumes, GPU requests, labels).
While an update runs, its window shows a progress bar: the percentage done, the current step
(downloading the new image, replacing the container, checking that it runs) and how much has
been downloaded. Closing the window does not stop the update. A download takes as long as it
needs while data keeps arriving; it is given up when nothing has arrived for 10 minutes.

The old container stays until the new one has run long enough: healthy within 60 seconds when the
image has a health check, otherwise still running after 10 seconds (both in Settings → Server).
If the new container does not start, exits, restarts or turns unhealthy, **the same old container
is started again** and the tag goes back to the old image. The job's steps are shown live, and the
job continues if you close the dialog or the page.

- **Roll back:** the previous image is kept for 7 days. Administrators change this in Settings →
  Server → Image updates: **Keep the previous version after an update** (1-90 days), or switch it
  off to delete the old image as soon as an update has succeeded (no rollback then). **Roll back** on the container or stack page brings it back the same way and hides that
  newer version from the update badges (**Show again** undoes it). On a stack it undoes the **last update only**: the dialog
  lists exactly which services go back and to which image. Services on the same image tag go back together. After that, or
  after **Keep this version**, an earlier update of the stack is offered if its images are still kept.
- **Interrupted updates:** if BoxShip stops, or the connection to a host drops, in the middle of an update or of saving a
  container's settings, BoxShip looks at the host again as soon as it answers. A container that was stopped is started again, a
  half-replaced one is put back, and the job in the history says what was done. It never undoes a newer change; when it cannot
  be sure, it changes nothing and the job gives the commands to finish by hand.
- **Stacks** update only the services that have a newer image: their images are pulled and
  re-tagged, then the stack is deployed again without pulling, and compose recreates exactly those
  services. If one of them fails, every service goes back to its old image. A stack with changes
  that are not deployed yet cannot be updated (the update would deploy them too). External Compose
  projects are updated container by container, and their compose labels are kept, so a later
  `docker compose up -d` changes nothing.
- **What will happen**, beside the list on a host's Updates page, shows the ticked updates as the server plans
  them: which workloads restart, in which order, and which stack services change. Every update is ticked at
  first; take the tick away from what should wait. (**Review** on a row shows the same for that one alone.)
  **Update** runs exactly that list, one at a time, and stops at the first failure. If something
  changed since you opened the page (a new update, a different image), BoxShip shows the new plan and asks
  again instead of updating more than you saw. A failed update is put back to the previous version
  when it had already started; one that failed before anything changed has nothing to undo.
- **Automatic updates** are off for everything until an administrator switches on **Automatic**
  for a container or a stack on the host's Updates page. From then on, when the scheduled check
  (every 6 hours by default) finds a newer image for it, BoxShip pulls and deploys it like the
  Update button does, with the same health wait and the same rollback. **Check now** never starts
  an automatic update; switching **Automatic** on installs an update that is already waiting right
  away. The job appears
  under History as "Automatic update". A version that failed or was rolled back is not
  tried again; the switch shows a warning and the next newer version is tried. An update that
  could not start (the container is being edited, the host is offline) is tried again at the next
  check. Automatic updates use shared registry logins only. Containers of a stack managed by BoxShip are switched on as
  the whole stack, a stack with changes that are not deployed yet waits until they are deployed, and BoxShip's own
  container is never updated automatically. Removing a stack forgets its choice.
- **Data is never rolled back.** Volumes and host folders are not touched by an update or a
  rollback; if a new version changed its data, rolling back the image does not undo that.
- Anyone with access to a host can update and roll back its containers and stacks. BoxShip's
  own containers are updated only through Settings → Maintenance.
- **Not supported yet:** maintenance windows, checking image signatures during an update, and
  updating stopped containers that are not part of a stack. A multi-platform image whose index
  changed only for another platform shows "Update" once; updating finds the same image and marks it
  up to date without recreating anything.

## Updating BoxShip

**Settings → Maintenance** (administrators) shows the running version and image.
BoxShip checks its own image like any other; when a new one is out it downloads it in the
background (Settings → Server, on by default; downloading changes nothing that runs) and reads the
version from the image. The page then offers "BoxShip X.Y.Z is available" with a link to its
release notes.

**Update server:**

1. BoxShip copies its database to `/data/backups/` (`backup-<from>-to-<to>-<time>.db`, the
   last three are kept). If the copy fails, nothing changes. The confirmation has a switch
   **Back up the database first** (on each time it opens); turned off, no copy is made and the
   job log says so. The image rollback below works either way; only the copy of your data is
   missing.
2. It starts a short-lived **updater** container on its own host, from its **current** image (the
   version that is known to work decides about the rollback).
3. The updater recreates the BoxShip container from the new image with the same settings
   (ports, volumes, `PUID`/`PGID`, hardening, compose labels, so compose stays in charge), and runs
   `boxship healthcheck` inside the new container until it answers. If the new version is not
   healthy within 120 seconds (Settings → Server), the **same old container** is started again and
   the image tag goes back.
4. The page shows "Updating BoxShip…" during the restart, reloads when the server answers, and
   shows the result. The updater is removed afterwards. You stay signed in.

**Database backups:** the section below lists the copies with their date and size. **Download**
saves one to your computer; **Delete** removes it from the server after a confirmation. A backup is
the whole database: password hashes, two-factor and registry secrets (encrypted with
`secret.key`, which is not in it), users, stacks and settings, so keep downloaded copies safe.
Restoring one is done on the server, see [Backups](#backups).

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
| `BOXSHIP_ADMIN_USERNAME_FILE` | Path of a file that holds the admin username, used instead of `BOXSHIP_ADMIN_USERNAME` ([Secrets from files](#secrets-from-files)). |
| `BOXSHIP_ADMIN_PASSWORD_FILE` | Path of a file that holds the admin password, used instead of `BOXSHIP_ADMIN_PASSWORD` ([Secrets from files](#secrets-from-files)). |
| `BOXSHIP_TRUSTED_PROXIES` | Reverse proxy IPs/CIDRs whose `X-Forwarded-For` is trusted. See [below](#behind-a-reverse-proxy). |
| `BOXSHIP_SECURE_COOKIES` | Session cookie `Secure` flag: `auto` (default, only over HTTPS), `true` or `false`. |
| `BOXSHIP_TLS_CERT`, `BOXSHIP_TLS_KEY` | Built-in HTTPS; set both or neither. Usually a reverse proxy handles TLS. |
| `BOXSHIP_DOCKER_HOST` | Local engine address when it isn't the mounted socket. |
| `BOXSHIP_STACKS_DIR` | Stacks folder, default `/opt/boxship/stacks`. Mount it at this same path on both sides ([Stacks](#stacks)). Agents read it too. |

### Secrets from files

The admin sign-in and the join token can come from a file instead of a variable, so they stay out
of `.env` and out of the container's settings (`docker inspect`):

| Instead of | Set | On |
|---|---|---|
| `BOXSHIP_ADMIN_USERNAME` | `BOXSHIP_ADMIN_USERNAME_FILE` | the server |
| `BOXSHIP_ADMIN_PASSWORD` | `BOXSHIP_ADMIN_PASSWORD_FILE` | the server |
| `BOXSHIP_JOIN_TOKEN` | `BOXSHIP_JOIN_TOKEN_FILE` | an agent |

With Docker Compose secrets:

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

Remove the `BOXSHIP_ADMIN_PASSWORD` line from `.env` when you do this: setting both is refused.

- The path must be absolute. Line ends at the end of the file (also a Windows line end) are
  dropped; the file may be at most 4096 bytes and must not be empty.
- The container reads the file when it starts, while it is still root, so a file owned by root
  with mode `600` works. If root cannot read it, it tries again as `PUID:PGID`. Then the app runs
  as `PUID:PGID` with the value, and the `_FILE` variable is removed from its environment.
- Setting a variable and its `_FILE` form together stops the container with exit code 64. A file
  that is missing, cannot be read or is empty stops it with a one-line error. The value itself is
  never printed.
- A container started as a non-root user (compose `user:`) skips that step; the app then reads the
  file itself, so that user must be able to read it.

### Settings → Server

Behaviour and limits are set in the app (**Settings → Server**, admins only), stored in the database
and applied at once, without a restart. There are no environment variables for them.

| Setting | Default | Range |
|---|---|---|
| Session length (a session not used for this long ends; a tab in the background does not count as use) | 168 hours (7 days) | 1-720 hours |
| Sign in again after (however often a session is used, it ends this long after signing in) | 30 days | 1-365 days |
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
| Keep the previous version after an update | on, for 7 days | on (1-90 days) or off (the old image is deleted after a successful update) |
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

**Restoring a database backup.** BoxShip cannot replace its own database while it runs, so this is
done on the server, in the folder with `docker-compose.yaml`:

```sh
docker compose stop boxship
cp data/backups/backup-<from>-to-<to>-<time>.db data/boxship.db
rm -f data/boxship.db-wal data/boxship.db-shm
docker compose start boxship
```

Everything changed after the backup was made is lost. A backup from an older 1.x version works
with a newer one: database changes within a major version only add.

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

Every open BoxShip page also keeps one Server-Sent Events stream open, `/api/updates/events`
(the name is from when it only carried updates). It is what keeps the pages current without a
reload: it says when something changed on a host, in Docker, or in BoxShip itself, and the page then
reads the new state with an ordinary request. It carries no details, only IDs, stack names and host
states, and only for hosts the user may use.

- It is an ordinary `GET` that never ends, with a small message at least every 25 seconds. The proxy
  must allow that: a read timeout of 60 seconds or more, and no limit on the length of a response.
- BoxShip sends `X-Accel-Buffering: no`, so nginx passes messages on at once. In another proxy, turn
  response buffering and compression off for this path if changes show up late.
- A proxy that buffers or cuts the stream breaks nothing: the pages refresh on a timer instead, so
  changes appear later.
- Use HTTPS with HTTP/2 between the browser and the proxy where you can. Over plain HTTP or HTTP/1.1
  a browser opens only about six connections to one address, and every visible BoxShip window uses
  one of them for this stream.
- One user can have 16 of these streams open, all users together 256. A page beyond that refreshes
  on a timer.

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
- **Image updates**. An update installs only the image whose digest you saw (pulled by
  digest; the engine checks the content against it), and the old container is removed only after
  the new one has proven itself. Docker Hub is asked with `HEAD` requests only, and the server
  sends Docker Hub logins only to Docker Hub's own sign-in service. **Automatic updates
  are off by default** and apply only to the containers and stacks an administrator chose; they
  run without any person's unshared registry login. Otherwise background work is limited to checks
  and, for BoxShip itself, downloading a new image by digest, which changes nothing that runs.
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
  ends that user's open consoles and logs within 30 seconds, and requests and live updates at once.
- **Two-factor sign-in**. Codes are standard TOTP (30 seconds, 6 digits), so any
  authenticator app works; the server's clock must be right (one step of drift is accepted), and a
  code cannot be used twice. Turning it on needs your password; turning it off or making new
  recovery codes needs your password and a current code. The secret is stored encrypted with
  `/data/secret.key`; the ten recovery codes are shown once, work once each, and are stored only as
  keyed hashes. Back up `./data` with that key.
- <a id="passkeys"></a>**Passkeys.** A passkey lets you sign in with your fingerprint, face,
  device PIN or a security key instead of your password. Browsers offer passkeys only over
  **HTTPS or on `localhost`**, and only for a host name, never an IP address; anywhere else BoxShip
  hides them. A passkey belongs to the address BoxShip is opened at: the public address in
  **Settings → Email** when one is set, otherwise the address in your browser. If that host name
  changes, add your passkeys again.
  - **Add one** under **Settings → Account → Passkeys**: enter your password (and a two-factor
    code when two-factor sign-in is on), follow your browser, and give the passkey a name. An
    account holds up to 10.
  - **Sign in** with the passkey button on the sign-in page. No user name is typed. Your
    device verifies you, so BoxShip asks for **no password and no two-factor code**; everything
    else is as after a password sign-in. Failed attempts count against your address.
  - **Remove one** on the same page, with your password (and a code when two-factor sign-in is
    on). Your password keeps working, and changing or resetting it leaves your passkeys alone.
  - **Lost device.** An administrator can remove all passkeys of another user under
    **Settings → Users & teams** (that user is signed out everywhere), and
    `boxship users remove-passkeys NAME` does the same from the command line (see below).
  - BoxShip stores only public keys. A passkey whose signature counter goes backwards (a sign of
    a copied key) is refused and logged.
- <a id="locked-out"></a>**Locked out.** An administrator can reset another user's password or
  two-factor sign-in, or remove their passkeys, under **Settings → Users & teams**. When no administrator can sign in, use the
  `users` command inside the server container, as the user the app runs as (`PUID:PGID` from `.env`):

  ```sh
  docker exec -u 1000:1000 boxship boxship users list
  docker exec -u 1000:1000 boxship boxship users reset-2fa admin
  docker exec -u 1000:1000 boxship boxship users remove-passkeys admin
  docker exec -u 1000:1000 boxship boxship users make-admin sam
  printf %s 'a-new-long-password' | docker exec -i -u 1000:1000 boxship boxship users set-password admin
  ```

  `set-password` reads the new password from standard input (it refuses a terminal, so the password
  never shows on screen), signs that user out everywhere and asks for a new password at the next
  sign-in. The command refuses to run as a user that does not own the database, so it never leaves
  files the server cannot write. It is safe while the server runs.

## Known limitations

- GPU readings are live only: the charts cover the time the page has been open, nothing is stored, and there is no reading per container. Only NVIDIA GPUs.
- BoxShip manages standalone Docker engines: no Kubernetes and no Swarm.
- No image signature verification; no update schedules or maintenance windows (automatic updates
  run when the scheduled check finds a newer image), and no message when a newer image is found.
  [Email](#email) covers the result of automatic updates only. Stopped containers that are not part of a stack are not checked for updates.
- A rollback restores the previous image, never data: if a new version changed its data, rolling
  back does not undo that.
- A multi-platform image whose index changed only for another platform can show "Update" once.
- On Docker Desktop, host metrics are those of Docker's VM.
- Sub-path proxying (`https://example.com/docker/`) is not supported; serve BoxShip at the root of
  a (sub)domain.
- Image builds use the engine's classic builder (no BuildKit-only Dockerfile features).

© 2026 Fahed Alhammadi. All rights reserved.
