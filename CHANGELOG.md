# Changelog

## 1.24.1 (2027-01-02)

**The health check of an agent is right on hosts that run for years without a restart.**

### Fixed

- **Agents on a host that is up for about three years or more:** the agent's health check worked out a wrong start time there, so
  it could take a status file left by an earlier process for its own.

## 1.24.0 (2026-12-27)

**A new look of glass and light, and a sheet that shows a container without leaving the page.**

### Added

- **The container sheet.** Click a container anywhere, in a list, on a stack's card, in the search, and it opens over the page: its
  state, Start, Stop, Restart, Pause and Remove, a waiting update, and tabs for the overview, logs, stats, console and inspect.
  The page below keeps its filters and its place. Escape or the browser's Back closes it. The full page with all tabs is one
  click away, and links to it work as before.
- **Stacks as cards**, on the dashboard and above the Containers list. Each shows how much of it runs, what it uses, which updates
  wait, and its containers. A click on a card's name shows only that stack in the list. The cards can be hidden.
- **Choose what to update.** Updates now shows the plan beside the list: tick the workloads you want, see what restarts and in
  which order, and start exactly that. Nothing changes before you press Update.
- **The Hosts page counts what all hosts have together:** hosts online, containers running, memory, and updates ready.
- **The search finds more:** hosts, containers, pages and a few actions, each with its own filter. A host whose name fits comes
  before the containers that run on it.
- **The stacks of a host stand beside the open one** on a wide screen, and what the check of a compose file found has its own panel.
- One switch above the Containers list for all, running, stopped and those with an update.
- Errors and warnings in logs are coloured.

### Changed

- **New look in light and dark:** glass panels on a soft field of colour, coloured symbols, and rings for CPU, memory and disk.
  All pages, functions and links are still there.
- **The menu floats at the left** and has the theme switch, your account and Sign out at its foot.
- **The actions for ticked rows** float at the bottom of the window as soon as you tick a row.
- **The dashboard starts with the state of the host in one line:** unhealthy containers, updates ready and what is stopped, each a
  link.
- **Values in a stack's `.env` stay hidden** until you choose Show and edit values.
- In the list of hosts, those that never connected come last, with a button to set up their agent.

### Fixed

- **Two administrators saving the same form at the same moment:** the second one no longer overwrites the first without a word.
  Nothing is saved, and the form shows the new value with a choice. This covers the server and email settings, registries, users
  and your own profile.
- **A container cannot be edited, renamed or removed while its stack is being deployed or updated**, or while an update or an edit
  of that container itself runs. The other way round, a stack waits until its containers are free.
- A stack's page opened in the middle of an operation says so at once.
- On a phone, Safari no longer zooms into the page when you tap a field.
- Closing a dialog no longer scrolls the page.
- An update of a single workload is named after it in the history, not "Update all".

## 1.23.0 (2026-12-26)

**A new, familiar look: the host and its pages in one box, a dashboard of tiles, and lists with their actions in view.**

### Changed

- **The menu starts with the host.** The host in view and all its pages stand in one box, with the way to all hosts above it and
  Administration below it. Registries moved to Administration, and Settings is the last entry there.
- **The Overview page is now the Dashboard.** It starts with what the host is and how busy it is, then a tile each for stacks,
  containers, updates, images, volumes, networks, published ports and GPUs. A click on a tile opens its list.
- **Start, Stop, Restart and Remove always show above a list** and switch on when you tick rows.
- **Logs, details, stats and the console are one click away in every row** of the Containers list. A click on a stack's name there
  shows only that stack.
- **Long lists have pages:** 10, 25 or 50 rows, or all of them. BoxShip remembers the number on this device. A container with a
  problem on another page is mentioned above the list.
- The Containers list is one plain list at first, with a column for the stack. Filters → Group by stack brings the groups back.
- States are coloured labels: green runs, amber waits, red is stopped or in trouble.
- The actions of a container or a stack have a panel of their own, which stays in view while you scroll.
- New colours in light and dark, and a new typeface (Figtree).

## 1.22.0 (2026-12-24)

**Pages that follow what happens, and a new look.**

### Before you update

- **Do your stacks use `~` or `${HOME}`?** Search their `compose.yaml` and `.env` for both. If not, there is nothing to do here.
  Up to 1.21 these did not mean your home folder: every deploy used a new temporary folder on the host,
  `/tmp/boxship-compose-...`, so files could seem to be lost after a deploy. This is fixed, and the stack's files move:
  - **Without a line `HOME=...` in the stack's `.env`**, BoxShip now refuses to save, deploy or update the stack (automatic
    updates too) and names the line. Containers that run are not touched. Add `HOME=/home/you`, or write the full path.
  - **With `HOME=/home/you` in `.env`**, nothing is refused: the next deploy really uses that folder. If it is empty, the app
    starts with empty data.
  - **In both cases, copy the files first.** The container's page shows the old folder under Mounts. Stop the stack, copy the
    files to the new place, then deploy. `/tmp` is often emptied when the host restarts, so do not wait.
- **Agents up to 1.21 must be updated before such a stack can be deployed on them.** BoxShip says so. Everything else keeps
  working with older agents.
- **Sessions end when they are not used, also with a tab left open.** Before, an open tab in the background kept a session
  alive. Now it ends after the session length in Settings → Server (7 days by default). A page you can see still counts as use.
- `${DOCKER_CONFIG}` in a compose file is refused: it is a temporary folder of BoxShip.

### Added

- **Pages change by themselves.** What you, another user, the `docker` command or another host changes shows on open pages
  within about two seconds, without a reload. The top bar says Live, Connecting, Reconnecting or Offline. If a proxy blocks the
  live connection, pages refresh on a timer instead ([what a proxy needs](https://github.com/Fahed-Alhammadi/BoxShip/blob/main/docs/guide.md#behind-a-reverse-proxy)).
- **A notice when the server cannot be reached**, with the time of the last known state, and one when BoxShip was updated. The
  page never reloads by itself.
- **Unsaved changes are safe.** Leaving a stack, a container form or a settings page asks first. If somebody else changes the
  same thing meanwhile, you choose which version to keep.
- **Logs, stats and activity connect again by themselves** after a break, and logs fetch the lines in between.
- **Interrupted work is finished or undone.** If BoxShip restarts or an agent drops out in the middle of an update or a
  container edit, the container is put back when the host answers again. The history says what was done.
- Search on a phone, from the top bar.

### Changed

- **A new look, in light and dark.** A navy menu, denser lists, one size for titles, and settings with their own menu. The menu
  has the same entries in the same groups; Settings is now at the bottom.
- **Overview** starts with CPU, memory, disk and network and their last hour, then what needs attention, your stacks and the
  recent activity.
- **Containers**: state and health are one column, each stack is a slim line, and a phone shows two lines per container. The
  bar for ticked rows takes the place of the search.
- **One action no longer blocks the list.** Only that row says "Stopping…"; the rest stays usable. Short messages say how it
  ended.
- **Stacks**: Deploy, Stop and Restart are at the top, and Remove is in the menu beside them. Save appears after a change, and
  Deploy waits until you saved. The output shows above the files.
- **Activity** leaves out health checks and BoxShip's own helpers, unless you ask for them.
- **Updates**: Review for all workloads is at the top of the page, on every tab.
- **Settings**: Save appears only after a change, and saves only what you changed.
- **Roll back on a stack undoes only its last update** and lists each service with its image now and after.
- "Update all" and automatic updates stop when an item could not be put back.
- The image from two updates ago is deleted after a successful update, instead of staying on the disk.
- Buttons that need the host are off while the host or the server is away.

### Fixed

- Stopping or updating BoxShip with a page open no longer takes 10 seconds.
- A container that did not stop in time during an edit or update could be left stopped. BoxShip now waits and starts it again,
  or says that its state is not known.
- Changing `PUID` or `PGID` works on the first start. Folders left behind by an earlier change are repaired.
- Adopt handles more kinds of relative paths, and warns about files that BoxShip cannot read.
- Deploy and update errors name the reason and the line.
- The email about an offline host is tried again when the mail server cannot be reached.
- The chart of running containers shows a gap instead of 0 when the engine did not answer.
- Disk use is measured again after something was removed, pulled or built.
- A database write waits longer for others before it fails with "database is locked".
- The background behind a dialog covers the whole window.

### Security

- Signing out, a password reset by an administrator and a lost role end that session's live updates at once. Open consoles and
  logs still end within 30 seconds.
- BoxShip's own container can no longer be renamed.
- Answers of the API are never kept in a browser or proxy cache.
- One user can have at most 16 live connections open, so one account cannot use them all up.
- The log names only the host of your template list, not its full address.

## 1.21.1 (2026-12-22)

**The Containers list fits laptop screens again, and the documentation is easier to use.**

### Fixed

- **The Containers list shows its last column again on laptop screens.** The menu at the end of each
  row was pushed out of view on windows up to about 1700 px wide. The quick buttons (stop, restart,
  logs, console) now float over the row when you point at it.
- The note about a newer BoxShip image said "BoxShip maintenance itself"; it says "BoxShip updates
  itself" again.

### Changed

- **A shorter README** with a quick start near the top. The details moved to guides:
  [installing](https://github.com/Fahed-Alhammadi/BoxShip/blob/main/docs/guides/install.md), [everyday use](https://github.com/Fahed-Alhammadi/BoxShip/blob/main/docs/guides/everyday.md),
  [all features](https://github.com/Fahed-Alhammadi/BoxShip/blob/main/docs/features.md) and [what was tested](https://github.com/Fahed-Alhammadi/BoxShip/blob/main/docs/tested.md), listed under
  [Documentation](https://github.com/Fahed-Alhammadi/BoxShip/blob/main/docs/README.md).

### Added

- **[Getting help](https://github.com/Fahed-Alhammadi/BoxShip/blob/main/SUPPORT.md)** with the usual problems and what to try, a
  [code of conduct](https://github.com/Fahed-Alhammadi/BoxShip/blob/main/CODE_OF_CONDUCT.md), and forms for bug reports and suggestions.

## 1.21.0 (2026-12-21)

**The admin sign-in can come from Docker secrets that only root can read.**

### Changed

- **Secret files are read when the container starts, while it is still root.** A Compose secret
  owned by root with mode `600` now works for `BOXSHIP_ADMIN_PASSWORD_FILE` and
  `BOXSHIP_JOIN_TOKEN_FILE`; before, the app read the file as `PUID:PGID` and stopped with "cannot
  be read". If root cannot read the file, it is tried again as `PUID:PGID`. The `_FILE` variables
  are removed before the app starts, and the value is never printed.
- **A variable and its `_FILE` form set together stop the container with exit code 64**, with a
  one-line error. A missing, unreadable or empty file also stops it with a clear error.

### Added

- **`BOXSHIP_ADMIN_USERNAME_FILE`**, so the admin username can come from a file too.

### Other

- Dependency updates: coder/websocket 1.8.17, golang.org/x/crypto 0.62.0, and minor and patch
  updates of the web UI's libraries (lucide-react 1.94, Vite 8.4.5, React Router 8.5.5 and others).

## 1.20.0 (2026-12-17)

**Colour that helps you find your way.**

### Changed

- **Each kind of resource has its own colour.** Containers are blue, stacks violet, images
  magenta, networks and ports teal, volumes ochre and updates orange. Every item in the menu has a
  coloured symbol, in light and dark. Tables stay neutral.
- **Lists show a small symbol tile before each name**: Containers, Stacks, Images, Networks,
  Volumes, Ports, Updates and the inventory on the host overview. The four figures on the
  overview have the same tiles.
- **Status badges carry a symbol**: Healthy, Unhealthy and Starting on containers; Done, Failed,
  Restored, Interrupted and Skipped in update jobs and their history.
- **Containers opens with the list first.** The project chart starts folded; if you opened it
  before in this browser, it stays open.

## 1.19.0 (2026-12-16)

**Updates you can trust, and a clearer layout.**

### Changed

- **A new layout.** The menu is grouped as Host (Overview, Containers, Stacks, Updates, Activity),
  Infrastructure (Images, Ports, Networks, Volumes, Resources, GPUs), Deployment (Templates,
  Registries) and Administration (Hosts, Maintenance, Users & teams, Settings). The top bar shows
  the host and whether it is online, and the page path sits above each title. Host settings moved
  into the host menu. Every old address still works.
- **Host overview leads with what needs a look**: four figures (containers, images, published
  ports, pending updates), the latest update with its job, host resources, the container
  inventory and recent events. A strip on top appears only when something is wrong.
- **Containers**: search and filters sit beside the list, active filters show as chips, other
  filters are in one Filters menu, and the project chart can be folded away.
- **The Updates page lists workloads, not images.** A container or a stack is one row; a stack
  opens to show its services. Tabs: Needs attention, All workloads, History. Image digests and
  registry messages are in each row's details.
- **Update all runs exactly what you reviewed.** The review lists the workloads that restart and
  the services that change, as the server plans them. If something changed since you opened it,
  BoxShip asks you to review again instead of updating more than you saw.
- **Settings → BoxShip updates is now BoxShip maintenance.**
- **The theme follows your device** (light or dark) until you pick one in Settings → Appearance.

### Added

- **Ports page**: every published port of the host with its address, host port, container port
  and protocol; ports bound to loopback are marked, and ports that are only exposed inside Docker
  have their own section.
- **Update history shows what ran**: the image before and after for each container and each stack
  service, and counts such as "1 updated · 1 failed · 1 restored".
- **Release images are signed** (keyless cosign). `SECURITY.md` shows how to verify one.
- **A failed BoxShip download is shown as such** on BoxShip maintenance, with the next try.
- **README: a safe first sign-in** over an SSH tunnel, a reverse proxy or built-in HTTPS.

### Fixed

- An update of several items could end as "rolled back" while an item had failed. The result now
  comes from every item: "rolled back" only when nothing was updated and every failure was undone.
- Automatic updates on a host with more than 500 updatable items never ran, even for one chosen
  item. The limit now counts only the items that run; a job over the limit fails with the reason
  in the history.
- A container that could not be read (an engine timeout, a lost agent) was skipped as if it had
  been removed, so a job could say "Nothing to update". Such a scan now says it was incomplete.
- A failed background download of a new BoxShip version was not tried again until a restart. It
  is now retried with a growing wait (5 minutes up to 6 hours).
- After Check now, a stack with two changed images counted twice as Automatic.
- Published-port links were broken when BoxShip was opened through an IPv6 address.
- The Update all confirmation said a failed update is rolled back, also when it failed before
  anything changed.

## 1.18.0 (2026-12-14)

### Changed

- **Check now only checks.** Clicking Check now (for a host, for every host or for one image) never
  updates anything, also for containers and stacks set to Automatic. Those update at the scheduled
  check (every 6 hours by default). When a Check now ends, the page says what it found, that nothing
  was updated, and when the Automatic ones will update.

### Added

- **The Updates pages change as things happen, without reloading.** The page learns at once when a
  check starts or ends and when an update starts or ends, also one started by the schedule or by
  another person: a bar with the update's progress appears, and the list, the counts and the
  containers change when it is done. It uses one light connection (`/api/updates/events`); if a
  proxy blocks it, the page falls back to refreshing every minute as before.

## 1.17.0 (2026-12-14)

### Changed

- **A new About page.** A shorter brand panel with the version (click it to copy the number) and
  who made BoxShip, then Support, Project and Legal sections: help, feedback, the website, the
  source code, the release notes of the installed version and the privacy policy. The footer is
  only the copyright line.

### Added

- **BoxShip's license and the third-party licenses, readable inside the app** (About → Software
  license and Third-party licenses), with no internet connection needed. The image build collects
  the license texts of every npm package in the web interface and every Go module in the server.

## 1.16.0 (2026-12-10)

### Changed

- **A calmer, more finished look for the whole web app.** Deep navy surfaces and one royal-blue
  colour for the button that acts, with a lighter blue for links and the page you are on. Cards
  have a title row with a thin line under it, rounder corners and more room inside; page titles and
  the large figures are bigger and bold. A running container is a green dot and word; only states
  that need a look (an update waiting, unhealthy) keep a coloured fill.
- **The Overview shows the host at a glance:** the four figures, a large CPU chart next to the
  current CPU, memory, disk and network, then updates and recent activity, containers and engine
  facts, and storage. GPU details stay on the Metrics and GPUs pages.
- **The container list sits in one panel** with its search and filters and a count of the results.
  The quick buttons of a row (start or stop, restart, logs, console) appear when you point at the
  row on a desktop screen; the "⋯" menu is always there, and on phones and tablets the buttons always
  show. Ports are plain text: published ones in blue with a globe.
- The website uses the same colours.

## 1.15.0 (2026-12-08)

### Security

- **Sessions end 30 days after sign-in**, however often they are used. Settings → Server has a new
  row "Sign in again after" (1-365 days). Sessions that exist when you update count from their last
  use.
- **`/api/health` names the version only to signed-in users.** Anyone who can reach the port still
  gets `{"status": "ok"}`; the version is no longer told without a session.
- **Agents must connect to the public address when one is set** (Settings → Email → Public address
  of BoxShip), or to an IP address of the server. An agent pointed at another name is refused, so a
  server that relays an agent's sign-in can no longer pose as that agent. Without a public address
  nothing changes. **Check before updating:** if you set a public address, every agent's
  `BOXSHIP_SERVER_URL` must use that name or an IP address.
- **Agent hosts use only shared registry logins, also for Docker Hub checks.** Before, an admin's
  unshared Docker Hub login was used for an agent host's check of a repository the server's own host
  also runs. A private repository there now shows that it needs a shared login.
- **Update jobs follow host access.** Starting a job no longer lets a user read it after their access
  to the host is taken away, and jobs that update BoxShip itself (the server or its agents) are shown
  to admins only.
- **User IDs are never reused.** A new user no longer gets the ID of a deleted one.

## 1.14.1 (2026-12-08)

### Added

- **Database backups in Settings → BoxShip updates.** The copies BoxShip makes before a server
  update are listed with their date and size, and can be downloaded or deleted (admins only).
  The guide explains how to restore one on the server.
- **The pre-update backup is optional.** The Update server confirmation has a switch "Back up the
  database first", on by default. Turned off, the update runs without a copy and its log says so;
  rolling back to the previous version still works.

### Fixed

- A release test checked too early that the updater container was gone after a BoxShip update
  (the job finishes just before the container is removed); it now waits a moment.

## 1.14.0 (not published)

Its release checks failed (the test above); 1.14.1 has its changes.

## 1.13.0 (2026-12-08)

### Removed

- **Settings → Branding.** The custom app name, logo, browser-tab icon, accent colour and sign-in
  banner are gone; BoxShip always shows its own name and logo. The `/api/branding` routes no
  longer exist, so the sign-in page reads nothing before you sign in except whether to offer
  "Forgot password?" and passkeys. Branding saved by an earlier version stays in the database
  unused and is no longer shown.

## 1.12.0 (2026-12-07)

### Added

- **Charts on the GPUs page.** Load, temperature, memory and power of each GPU are drawn as charts
  from the readings taken since you opened the page, one point every 10 seconds for up to an hour.
  They are kept in the page only and start again when you reload: BoxShip still reads the GPUs
  only while somebody looks, and stores nothing.

## 1.11.1 (2026-12-07)

### Fixed

- **GPU readings failed with "error during container init".** The helper that runs `nvidia-smi`
  allowed too few processes for the NVIDIA runtime's own start-up step, which runs inside the
  helper's limits. The limits are larger now (512 processes, 256 MiB).
- When the helper cannot start, the page shows the cause instead of only the engine's long lead-in
  to it.

## 1.11.0 (2026-12-07)

### Added

- **GPU load and temperature.** The GPUs page shows each NVIDIA GPU's load, temperature, memory in
  use, power draw and fan speed, read again every 10 seconds while the page is open. A value a GPU
  does not report is shown as "Not reported", never as zero. BoxShip reads them with the host's own
  `nvidia-smi`, in a short-lived helper container without network or privileges; nothing runs while
  nobody looks at the page, and no history is kept. Needs the NVIDIA Container Toolkit on the host,
  and on agent hosts an agent of this version.

### Changed

- **The image is built on Debian instead of Alpine**, because `nvidia-smi` needs Debian's C library.
  The image is larger; nothing changes in `docker-compose.yaml` or `.env`. The Docker, Compose and
  Buildx command lines in the image now come from Docker's own image.

## 1.10.0 (2026-12-07)

### Changed

- **A new look for the whole web interface.** BoxShip now opens in a dark theme; light and "same as
  the device" are under Settings → Appearance and with the button in the top bar. The menu is a
  sidebar the full height of the window, grouped into Workspace, Docker, Operations and
  Administration, and it folds down to icons. The top bar shows where you are, the host, the
  search and your account. Text is set in Inter, code in JetBrains Mono.
- **The host overview is a dashboard.** Four figures (containers, stacks, images, updates), the
  host's CPU, memory, disk and network with their history, the containers that need a look first,
  storage and recent activity.
- **Containers.** The list can be sorted by name, state, CPU and memory and filtered by stack and
  health; search and filters stay when you come back from a container. A container's page has the
  tabs Overview, Logs, Stats, Console, Processes, Inspect and Settings. Environment values are
  hidden until you choose to show them.
- **Images, Volumes, Networks and Registries** have sortable columns. Networks has a filter (in
  use, unused, built-in), Volumes links to the containers that use each volume, and Registries has
  a search.
- **Stacks** show where each one came from and when it was created.
- **Updates and Events** have a search, and Users has a filter for administrators, users and
  accounts without two-factor sign-in.
- **Metrics** starts with the host's system, kernel, Docker version, CPUs and memory.

### Added

- **A GPUs page** for hosts that report a GPU: each card's model, ID and PCI address, and whether
  containers can use it. The menu item appears only on such hosts. BoxShip still does not read a
  GPU's load, memory or temperature; the page says so instead of showing zeros.
- **The Compose lines for a GPU request.** A container's GPU section shows the same request as a
  Compose `deploy` block, with a Copy button.

### Fixed

- **Pages no longer scroll sideways on a phone.** Containers, Updates, Users, Registries and
  BoxShip updates did. Buttons in lists, column headings and menus are larger on a phone.

## 1.9.7 (2026-12-06)

### Fixed

- **BoxShip's previous image really goes after it updates itself.** On Docker with the containerd
  image store, an image BoxShip pulled by its digest keeps a `name@sha256:…` entry among its
  names. BoxShip took that for a tag of yours, removed only its own `boxship-rollback` name and
  left the image (while logging that it was removed). Such names no longer count as tags: the
  previous image goes when no real tag names it and no container uses it. The same goes for a
  container's previous image when the previous version is not kept. An image left by an earlier
  update can be removed under Images → Unused.

## 1.9.6 (2026-12-06)

### Fixed

- **A rolled-back version is always hidden.** After a rollback BoxShip hides the version it rolled
  back from, so it is not offered again. When BoxShip wrote something else to its database at the
  same moment (an update check, for example), hiding it failed and the version was offered again.
  Hiding a version and turning on automatic updates now wait for the other write instead of
  failing, and so does editing a registry.

### Changed

- **A release to try the 1.9.4 update fix.** Updating a 1.9.4 install to this version from the
  UI shows the 1.9.4 fix at work: with "Keep the previous version" off, the previous BoxShip image
  is removed within about a minute of the update.

## 1.9.5 (not published)

Its release checks failed (the rollback fix above); 1.9.6 has its changes.

## 1.9.4 (2026-12-06)

### Added

- **Check one image now.** Each image on a host's Updates page has its own check button, next to
  "Check now" for the whole host. It answers when that image is checked (at most once every
  10 seconds per image).

### Fixed

- **BoxShip's previous image goes after it updates itself, even when Docker is slow.** On a real
  install the image removal right after the update never got an answer from the engine; finishing
  the update then stopped there, and the image stayed until the hourly clean-up. Each removal now
  has a time limit and is tried again a few times, so the image goes within about a minute.
  Removing the previous image after a container update has the same time limit.
- **Lists and counts follow your actions without a reload.** After a prune, a removal, an update or
  any other change, the lists, counts and update states on screen are read again at once.
- **"Check now" results appear without a reload.** The page asked for the result before the check
  had started, saw nothing running and waited a minute before asking again. A check now counts as
  running from the moment it is accepted, so the page follows it until it ends.

## 1.9.3 (2026-12-06)

### Fixed

- **`docker compose up -d` no longer recreates a container BoxShip updated.** With Docker's
  containerd image store and Docker Compose v5, Compose records the digest of the image's
  platform manifest in `com.docker.compose.image`, and BoxShip wrote the image ID there, so
  Compose saw the updated container as outdated and recreated it. BoxShip now writes the value
  in the form Compose used for that container. This applies to container updates and rollbacks
  and to BoxShip's own updates.

## 1.9.2 (2026-12-06)

### Fixed

- **BoxShip's own previous image goes right after it updates itself.** With "Keep the previous
  version after an update" switched off, the previous BoxShip image (server or agent) is removed
  as soon as the new version runs, instead of at the next hourly clean-up. An image an earlier
  BoxShip update kept goes with it.

## 1.9.1 (2026-12-05)

### Fixed

- **The previous image is removed after an update.** With "Keep the previous version after an
  update" switched off, the old image stayed on the host as `<none>` after a successful update
  and had to be removed by hand: Docker kept it for its `repo@sha256:…` reference. BoxShip now
  removes the old image itself once the new one runs, unless another tag still names it or a
  container still uses it. The same applies when a kept previous version expires or is
  forgotten. Images left behind by earlier updates are not touched; remove them once from the
  Images page (filter "Unused").

## 1.9.0 (2026-12-05)

### Changed

- **A calmer look across the app.** The page is white, with panels drawn by a thin line instead
  of white cards on a grey background; the sidebar is lightly tinted and marks the current page
  with a white tile. Status chips are quiet when all is well ("Running", "Online", "Up to date"
  are outlined with a coloured dot) and filled only when something needs attention. Table
  headings have no background, and panels have slightly rounder corners.
- **Host overview.** The yard and the counts of containers, images, volumes and networks share
  one panel. The yard's legend shows how many containers are running, have an update ready, are
  unhealthy or are stopped.

## 1.8.1 (2026-12-04)

### Added

- **Secrets from files.** `BOXSHIP_ADMIN_PASSWORD_FILE` (server) and `BOXSHIP_JOIN_TOKEN_FILE`
  (agent) name a file that holds the value, for example a Docker secret under `/run/secrets`, so
  the password and the join token no longer need to be in `.env` or in the container's settings.
  Setting both the variable and its `_FILE` form is refused. See "Secrets from files" in the guide.

## 1.8.0 (2026-12-03)

### Changed

- **The Updates list is tidier.** The "Automatic" switch has its own column, so the switches line
  up, and Update, Roll back and the ignore button sit together on the right. The digest moved
  under the image name (old → new when an update is ready), an image used by several containers
  has one line for each, and long image names wrap after "/" and ":".
- **One look across the whole app.** Every screen was reviewed and the parts that differed from
  page to page now match:
  - **Settings pages** use two widths instead of five, so the back link and the title stay in the
    same place from page to page, and every section has the same shape: its title and one line of
    description above one panel (Email, Branding, BoxShip updates, Account, users, teams,
    registries).
  - **Dates** read "Dec 3, 2026, 3:38 PM" everywhere, without seconds; hover a date in a list or
    on a detail page for the time to the second.
  - **States are written as labels**: "Running", "Exited", "Online", not the engine's lower-case
    words. On the Events page the kind of object has a symbol instead of a status colour, because
    green and red there did not mean good and bad.
  - **Filters** are the same control in every list: a drop-down with counts (now also on Updates)
    and matching chips for "Show stopped" and "Only outdated".
  - **Waiting and empty lists**: a turning ring replaces the bare "Loading…" text, and an empty
    list says so under a symbol. Messages that something worked or failed have a symbol and a
    proper close button.
  - **Drop-down lists and tick boxes** look the same in every form and in both themes (tick
    boxes were grey in the dark theme); the Networks and Volumes lists use the same headers and
    spacing as the other lists; the name in a list is always dark and medium, and links to other
    things are in the accent colour.
  - **Events**: the time stays on one line and the column headings sit over their columns.
  - **Volumes**: a named volume is written like a network or container name; only an anonymous
    volume keeps the code font of an ID.

### Fixed

- **Detail pages on a phone.** The cards on a container's, image's, network's and volume's page,
  on the host overview and on Metrics ran off the right edge of a narrow screen; they now fit.
- **Text no longer breaks in the middle of a word**: the line under a page title, and image names
  in the Images list and on the BoxShip updates page (they wrap after "/" and ":"). Names and
  addresses in the Users list keep a readable width on a narrow screen.
- **The browser tab names the page**: "Containers · atlas · BoxShip" instead of only "BoxShip",
  so tabs, history and bookmarks say where they lead.

## 1.7.1 (2026-12-03)

### Fixed

- **Updates of large images no longer fail after 14 minutes.** An update had one time budget (the
  stack deploy timeout plus the health wait, 16 minutes by default) and the download had to fit in
  it, so a large image on a slower connection failed with "context deadline exceeded" every time.
  A download now takes as long as it needs while data keeps arriving, and is given up only when
  nothing has arrived for 10 minutes (or after 12 hours).
- **An automatic update whose download failed is tried again at the next check.** Before, the
  version was set aside as one that does not work, although it had never run.

## 1.7.0 (2026-12-03)

### Added

- **Update progress.** While a container, a stack or "update all" is updating, the update window
  shows a progress bar with the percentage done, the current step ("Step 1 of 3 · Downloading the
  new image") and how much has been downloaded. For "update all" it also says which item
  is running ("Item 2 of 5").

## 1.6.1 (2026-12-03)

### Fixed

- **"Check now" on the BoxShip updates page shows the result after one click.** The page used to
  reload before the registry had answered, so a new version appeared only on the second click.
  A check that gets no answer now says why instead of "Up to date".

## 1.6.0 (2026-12-03)

### Added

- **Three more app templates**: SubGen (subtitle generation), Cloudy (files and photos) and
  PassAuth (password manager), each saved as a stack with its admin sign-in, user and group ID
  and host port as fields.

- **Open a service from its port**: Host settings has a new "Address" field (an IP or a domain
  name). A published TCP port of a running container is then a link, in the Containers list and
  on the container's page, that opens `http://address:port` in a new tab (https for ports 443,
  8443 and 9443). The host BoxShip runs on uses the address you opened BoxShip with when the
  field is empty. Ports bound to 127.0.0.1 and UDP ports are not links.

### Changed

- **App templates show a symbol** for what the app is (database, cloud, password manager, …)
  instead of two letters. Logos are still never loaded from other sites.

- **Removing a running container works in one step**: Remove now stops the container the normal
  way and then deletes it, instead of ending in "stop the container before removing". The
  "Force" box is gone from the dialogs (list, selection bar and container page).
- **Filters are a drop-down list** on the Images and Volumes pages ("All images", "In use",
  "Unused", "Dangling"), with the number of items next to each choice, instead of a row of
  buttons.
- **Containers and Images lists are tighter**: one line per container (state and uptime side by
  side, the image name cut with "…" instead of wrapping, two ports shown and the rest behind
  "+N"); project headings show how many are running. Images show the short ID under the name,
  the day they were created and a small bar comparing sizes.
- **Settings → Server** is laid out as rows: each setting's name and help on the left, its value
  or switch on the right, with a list of the sections at the side on wide screens.

## 1.5.0 (2026-12-02)

### Added

- **Select several at once**: tick rows in the Containers, Images, Networks, Volumes and Stacks
  lists (or all of them with the box in the header) and start, stop, restart or remove them
  together. Each one is done in turn; one that fails does not stop the rest, and the result says
  which failed and why. BoxShip's own container and the built-in networks are left out.
- **Email** (Settings → Email): BoxShip sends short plain-text emails through your own mail
  server (SMTP with STARTTLS, TLS or none), with a "Send test email" button. The mail password
  is stored encrypted.
- **Notifications for administrators**: an automatic update failed (or worked, if you switch that
  on), and an agent host that stays offline for a set time, with one more email when it is back.
- **Forgot password**: the sign-in page can mail a link to choose a new password. The link works
  once and for one hour; two-factor sign-in still applies.
- **Welcome email** for a user an administrator creates, with the user name and the sign-in
  address (never the password).
- **Passkeys**: sign in with a fingerprint, face, device PIN or security key instead of a
  password. Add them under Account (up to 10); a passkey sign-in needs no password and no
  two-factor code. Passkeys need HTTPS or `localhost`. Administrators can remove a user's
  passkeys, and so can `boxship users remove-passkeys NAME`.
- **First name, last name and email address** on users, all optional. Administrators set them
  under Users and teams; users change their own in Account.

## 1.4.0 (2026-12-02)

### Added

- **CPU and memory in the Containers list**, from the stored metrics (the columns appear once
  history has samples).
- **Needs attention** on the host overview: containers that are unhealthy, keep restarting, are
  dead or stopped with an error. A container stopped on purpose is not listed.
- **Search finds containers on every online host**, and the hosts themselves; the current host's
  containers come first.

### Changed

- The Hosts page lists each host as one full-width row: name and status, its yard, then CPU,
  memory, disk and network.
- A host's Updates list is split into "Update ready", "Could not be checked" and "Up to date or
  ignored".

## 1.3.0 (2026-12-02)

### Changed

- **A new look built around the container yard.** Every container of a host is drawn as one small
  shipping box, piled by compose project: blue runs, amber has an update ready, red is unhealthy
  and a dashed outline is stopped. The yard is on the Containers page and the host overview, and
  in small on every host card. Clicking a box opens its container.
- A navy bar across the top holds the host switcher, the theme switch and your account; the
  sidebar is light and shows how many containers, images, networks and volumes the host has.
- **Search** in the top bar (also Ctrl+K or ⌘K) jumps to a container of the current host by name,
  image or project, or to one of the host's pages.
- The Containers list is grouped by project, with the image under each name; "Group by project"
  switches back to one flat list.
- A new typeface (Archivo) with larger, bolder page titles; squarer panels and buttons; on/off
  choices such as Automatic, Show stopped and Group by project are switches.
- The sign-in page shows the yard beside the form on wide screens.

## 1.2.0 (2026-12-02)

### Added

- **Automatic updates for the containers and stacks you choose.** On a host's Updates page an
  administrator can switch on **Automatic** for a container or a stack. When a check finds a newer
  image, BoxShip pulls it, deploys it and waits until it runs well, the same way as the Update
  button, and puts the old version back if the new one fails. A version that failed is not tried
  again; the next newer one is. Off by default for everything. BoxShip's own container still
  updates from Settings → BoxShip updates.
- Settings → Server → Image updates has a **Keep the previous version after an update** switch.
  On, the old image is kept for the number of days you set so that you can roll back; off, it is
  deleted as soon as an update has succeeded.

## 1.1.2 (2026-12-02)

### Fixed

- Containers in the same compose project as BoxShip itself can be updated again, one by one and
  with "Update all". Only BoxShip's own container still updates from Settings → BoxShip updates.

### Changed

- Ports published on the host are shown in blue with a globe icon, on the containers list and a
  container's page; ports reachable only from Docker networks stay grey.
- Image names, ports, IDs and other monospace text are one step larger.

## 1.1.1 (2026-12-02)

### Changed

- Larger, easier-to-read text across the web interface: body text is 15 px and the smallest
  labels, badges and table details are 13 px. The terminal and compose editor are one step larger.
- Refined colours: a cool, navy-tinted background and borders in the light theme, a deeper navy
  dark theme, and stronger contrast for secondary text in both.

## 1.1.0 (2026-12-01)

### Changed

- A new look for the web interface. Navigation moves into a sidebar in the brand navy, with a
  host switcher at the top and each host's areas grouped as Host, Workloads, Resources and
  Maintenance. Switching hosts keeps you in the same area. On small screens the sidebar opens as
  a drawer.
- Lists are denser and easier to scan: sentence-case column headers, page headers with a short
  summary and the actions on the right, a search field and filter switch under them, and row
  actions as icons with a "More actions" menu (container rows went from seven buttons to four
  icons and a menu).
- The host overview starts with one strip of counts (containers with a running, paused and
  stopped bar, images, volumes, networks); engine facts and GPUs move to a side column.
- Detail and form pages share one layout: a back link, the title with its status, the main
  actions on the right, and the content in titled cards. Long forms (create container, build
  image, server settings) keep Save and Cancel in a bar that stays in view. Destructive
  confirmations use a solid red button.
- Settings pages (server, branding, users and teams, registries, BoxShip updates) are split into
  titled sections with a one-line description each; the users and registries lists are tables.
- The containers list shows a port published on both IPv4 and IPv6 once.
- Off a host's pages the sidebar keeps showing the last host you opened (or the first host you may
  use), so its areas are always one click away.
- The sign-in page sits on the brand navy. Settings rows use drawn icons instead of text symbols.
- The interface uses IBM Plex Sans and IBM Plex Mono, served by BoxShip itself.
- A theme switch sits next to your name at the bottom of the sidebar.

## 1.0.1 (2026-12-01)

### Fixed

- Starting an update, rollback or another update action right after one finished could fail with
  "an update is already running on this host" (or "another operation is running on this stack").
  A finished job now lets go of its host and stack before it shows as done.

### Security

- Updated the OpenTelemetry Go modules, an indirect dependency of the Docker client, to v1.47.0
  (GO-2026-6974). BoxShip does not turn on tracing, so it was not exposed in practice.

## 1.0.0 (2026-12-01)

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
