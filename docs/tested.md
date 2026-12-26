# What was tested

So you know what to rely on, and where to look twice. As of BoxShip 1.23.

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
  - updates and rollback of containers and stacks, updates of BoxShip and its agents, and a broken release that has to go back

The dependencies are checked for known security problems on every change to them, and once a week.

After a release, the published image is pulled again and started as a last check.

## By hand for 1.23

- The new look: 30 pages in Chrome with sample data, in light and dark, at widths from 360 to 1920 pixels, with a measurement of
  the contrast of the text
- Stopping, starting and restarting containers from the list and from their page, on the sample setup

## By hand for 1.22

- Changes made from outside, on both hosts of the sample setup, showed up on open pages

## On a real server

- Daily use on a Linux server behind a reverse proxy with HTTPS
- BoxShip updating itself from one release to the next, with the database copy, and downloading and deleting such a copy
- GPU readings on a host with an NVIDIA card. That card does not report its power, so BoxShip shows "Not reported"
- The commands under [Quick start](../README.md#quick-start), on an x86-64 Linux server with a new, empty folder

The notes above are from versions up to 1.21. Versions 1.22 and 1.23 have not run on that server yet.

## Not tested yet

- The pages since 1.22 in Safari and Firefox, and on a list of a hundred containers or more
- The live connection behind a real reverse proxy
- The `linux/arm64` image is built for every release, but not started on ARM hardware by the tests
- Emails through a real mail server
- Passkeys with a real security key, phone or computer
- GPU readings on an agent host, and on a host with only the older NVIDIA runtime
- The interface with a screen reader, and in a browser on a real phone
- The app templates for SubGen, Cloudy and PassAuth on a real engine

If you use one of these, a short [report](https://github.com/Fahed-Alhammadi/BoxShip/issues/new/choose) helps, also when it just
works.
