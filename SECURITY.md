# Security Policy

BoxShip holds the Docker socket of every host it manages, so security reports get priority. Thank you for helping
keep BoxShip and its users safe.

## Supported versions

Only the latest release gets security fixes. Please update before you report, and check that the problem still
exists there.

| Version | Supported |
|---|---|
| 1.x (newest release) | Yes |
| Older releases | No; update first |

Update BoxShip from **Settings → Maintenance**, or with `docker compose pull && docker compose up -d` in its
folder (agents the same way in theirs). Release notes are in [CHANGELOG.md](CHANGELOG.md).

## Reporting a vulnerability

**Please don't open a public issue for security problems.**

Report it privately through GitHub:
[**Report a vulnerability**](https://github.com/Fahed-Alhammadi/BoxShip/security/advisories/new)
(Security tab → *Report a vulnerability*). Only the maintainer can see it.

Please include:

- the BoxShip version (Settings → About BoxShip, or `docker exec boxship boxship version`);
- how it is deployed: server only or with agents, reverse proxy or built-in HTTPS;
- what an attacker can do, and what access they need (none, a join token, a normal account with or without host
  access, an admin account, control of an agent host);
- steps to reproduce, ideally against a fresh test install;
- any proof-of-concept code or requests.

Please **don't** include real passwords, tokens, server addresses or other people's data. Test only against
installs and hosts you own.

## What happens next

- You get an answer within a few days, saying whether the report is confirmed.
- Confirmed issues are fixed in a new release, usually together with a GitHub security advisory. Fixes are listed
  in [CHANGELOG.md](CHANGELOG.md).
- With your permission, you're credited in the advisory.
- Please keep the details private until a fixed release is out.

## Scope

Keep in mind what BoxShip is: anyone who can sign in and use a host can run containers that control that host.
The [Security notes](docs/guide.md#security-notes) in the guide and the
[architecture overview](docs/architecture.md#security-model-in-brief) describe what is by design.

In scope, and exactly what we want to hear about:

- gaining access you were not given: another host, another user's account, admin rights, the server from an agent;
- sign-in, sessions, two-factor codes, recovery codes, join tokens and the agent handshake;
- the JSON API, WebSockets (console, stats, events), the live stream and the web UI served by the server;
- reading secrets you should not see: registry passwords, stack `.env` files, `secret.key`, other users' data;
- server-side requests (templates, Git fetches) reaching addresses they should not;
- the update and self-update flow, the container image and its start-up script;
- the release workflows in this repository.

Out of scope:

- someone with access to a host controlling that host (containers, consoles, stacks: this is the product);
- problems that need an admin account to harm the same install (admins already control it);
- installs that ignore the setup advice below, for example served over plain HTTP on the internet;
- your reverse proxy, TLS setup, Docker engine or operating system;
- denial of service through sheer traffic volume;
- reports from automated scanners without a working example.

## Running BoxShip safely

BoxShip is self-hosted, so the admin's setup matters as much as the code:

- **Use HTTPS.** Put BoxShip behind a reverse proxy with TLS (see
  [Behind a reverse proxy](docs/guide.md#behind-a-reverse-proxy)) or use the built-in `BOXSHIP_TLS_CERT` /
  `BOXSHIP_TLS_KEY`, and set `BOXSHIP_TRUSTED_PROXIES` to that proxy's address only.
- **Don't expose the HTTP port directly.** With the proxy on the same host, publish it only there:
  `"127.0.0.1:8080:8080"` in the ports line of `docker-compose.yaml`.
- **Set a strong `BOXSHIP_ADMIN_PASSWORD`** in `.env` before the first start (the example value is refused).
- **Turn on two-factor authentication** for every admin account, and give users only the hosts they need.
- **Keep the hardened container settings** from `docker-compose.yaml` (`read_only`, `cap_drop: [ALL]`, the three
  `cap_add` capabilities, `no-new-privileges`).
- **Connect agents over HTTPS.** `BOXSHIP_ALLOW_INSECURE_AGENT` is for testing on a trusted network only; agents
  trust the server address they are given.
- **Keep BoxShip and its agents updated**, and read the changelog before you update.
- **Back up `/data`** and keep the backups private: `secret.key` and the database unlock registry passwords and
  stack secrets.
- **Keep `.env` private.** It holds your passwords; never commit it or share it.

## Verify an image

Release images are signed with [cosign](https://docs.sigstore.dev/cosign/) keyless signing. The release
workflow signs the image after its tests pass. The signature says the image was built by `docker.yml` in this
repository on a version tag. Releases from before signing was added have no signature.

To check an image yourself, install cosign and run:

```sh
cosign verify \
  --certificate-identity-regexp '^https://github\.com/Fahed-Alhammadi/BoxShip/\.github/workflows/docker\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  ghcr.io/fahed-alhammadi/boxship:X.Y.Z
```

Replace `X.Y.Z` with the version. A good image prints the verified signature; any other result means the image
did not come from this repository's release workflow. BoxShip's own update in Settings does not check the
signature yet.

© 2026 Fahed Alhammadi. All rights reserved.
