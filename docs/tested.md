# What was tested

So you know what to rely on, and where to look twice. As of BoxShip 1.24.

## On every change

GitHub Actions runs these for changes to the app. A release is published only when all of them pass:

- the Go tests, with the race detector, among them a server with real agents and hostile ones, against a stand-in for Docker
- the tests, type check and lint of the web interface
- the image, built for `linux/amd64` and `linux/arm64`
- the `linux/amd64` image on a real Docker engine:
  - the server, with sign-in, containers, images, networks and volumes, and secrets from files
  - an agent, with pairing, reconnecting, users, two-factor sign-in and removal of the host
  - live updates: a container made or removed with the `docker` command is announced within two seconds, on the server's own host
    and through an agent
  - stacks, with deploy, build, a private registry, home folders, Adopt and an agent host
  - metrics of the host and its containers
  - the data of the release before: a server and an agent of that release are filled with data, then moved to the new image,
    also with the `linux/arm64` image on an emulated ARM processor
  - updates and rollback of containers and stacks, updates of BoxShip and its agents, and a broken release that has to go back

The dependencies are checked for known security problems on every change to them, and once a week.

After a release, the published image is pulled again and started as a last check.

## By hand for 1.24

- The new look: 30 pages in Chrome with sample data, in light and dark, at widths from 360 to 1920 pixels, with a measurement of
  the contrast of the text, and an automatic accessibility check (axe) of 25 pages
- Clicking through the lists, the container sheet with its logs, stats and console, the search, updates and stacks
- Safari on an iPhone simulator: sign-in, the menu, the container list and the sheet
- On a real Docker engine with 127 containers, behind a reverse proxy (Caddy) with HTTPS:
  - the main pages in the engines of Firefox and Safari, with the live connection and the console
  - an agent that connects through the proxy, with its join token from a file
  - emails through a mail server with STARTTLS and a sign-in: the test email, a password reset, an automatic update, a host that
    went offline
  - an update of BoxShip from its own page, with the database backup switched off
  - signing in with a passkey, with a virtual security key
  - a click on a published port
  - the app templates for SubGen, Cloudy and PassAuth
- The `linux/arm64` image, started on an emulated ARM processor: sign-in, containers and Docker Compose

## By hand for 1.24.1

- The agent's health check on a simulated host that is up for 2, 4 and 7 years: a status file left by an earlier process is refused,
  the one of the running agent is accepted

## On a real server

- Daily use on a Linux server behind a reverse proxy with HTTPS, now with 1.24
- BoxShip updating itself from one release to the next, with the database copy, and downloading and deleting such a copy
- GPU readings on a host with an NVIDIA card. That card does not report its power, so BoxShip shows "Not reported"
- The commands under [Quick start](../README.md#quick-start), on an x86-64 Linux server with a new, empty folder

## Not tested yet

- The image on real ARM hardware
- Emails through a mail provider on the internet
- Passkeys with a real security key, phone or computer
- GPU readings on an agent host, and on a host with only the older NVIDIA runtime
- A person using the interface with a screen reader

If you use one of these, a short [report](https://github.com/Fahed-Alhammadi/BoxShip/issues/new/choose) helps, also when it just
works.
