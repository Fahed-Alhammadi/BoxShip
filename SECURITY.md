# Security policy

## Supported versions

| Version | Supported |
|---|---|
| 1.x (newest release) | Yes |
| Older releases | No; update first |

Security fixes go into the newest release. Update BoxShip from **Settings → BoxShip updates**, or
with `docker compose pull && docker compose up -d` in its folder (agents the same way in theirs).

## Reporting a vulnerability

Please report security problems privately through GitHub's private vulnerability reporting:
open the [Security tab of Fahed-Alhammadi/BoxShip](https://github.com/Fahed-Alhammadi/BoxShip/security)
and choose **Report a vulnerability**
([direct link](https://github.com/Fahed-Alhammadi/BoxShip/security/advisories/new)). Do not open a
public issue.

Include the BoxShip version, how it is deployed (server, agents, reverse proxy) and the steps to
reproduce. You will get an answer as soon as possible, and a fix is released before the details are
made public.

## Scope

Keep in mind what BoxShip is: it holds the Docker socket, so anyone who can sign in and use a host
can run containers that control that host. The "Security notes" in the [README](README.md#security-notes)
and the [architecture overview](docs/architecture.md#security-model-in-brief) describe what is by
design. Reports that someone with access to a host can control that host are expected behaviour;
reports that someone gains access they were not given (another host, another user's account, the
server from an agent) are exactly what we want to hear about.

© 2026 Fahed Alhammadi. All rights reserved.
