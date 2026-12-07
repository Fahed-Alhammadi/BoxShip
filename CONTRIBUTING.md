# Contributing to BoxShip

Thank you for helping improve BoxShip. Issues and pull requests are welcome.

- Open an [issue](https://github.com/Fahed-Alhammadi/BoxShip/issues) first for larger changes, so we
  can agree on the approach before you write the code.
- Keep each pull request focused, and write commit messages in the
  [Conventional Commits](https://www.conventionalcommits.org) style (`fix(stacks): …`, `feat(web): …`).
- Make sure the checks below pass, and describe how you tested.
- Never include credentials, tokens or real server addresses.
- Report security problems privately as described in [SECURITY.md](SECURITY.md), not in a public issue.

## Development setup

Requirements: Go 1.27, Node.js 24, and Docker for the image and smoke tests.

```bash
# Web UI dev server on :5173 (proxies /api to :8080)
cd web && npm ci && npm run dev

# Server against your local Docker engine
BOXSHIP_DATA_DIR=./data BOXSHIP_ADMIN_USERNAME=admin BOXSHIP_ADMIN_PASSWORD='a-long-dev-password' \
  go run ./cmd/boxship

# An agent for a second engine (add the host in the UI first for the join token)
BOXSHIP_SERVER_URL=http://127.0.0.1:8080 BOXSHIP_ALLOW_INSECURE_AGENT=true BOXSHIP_JOIN_TOKEN=bsj_... \
  BOXSHIP_DATA_DIR=./agent-data BOXSHIP_DOCKER_HOST=unix:///path/to/other.sock go run ./cmd/boxship agent
```

## Checks

These are the same checks CI runs on every pull request:

```bash
go vet ./... && go test -race ./...
gofmt -l .                      # must print nothing
cd web && npm run lint && npm run typecheck && npm test -- --run
shellcheck scripts/*.sh docker/*.sh
```

Image and end-to-end smoke tests (need Docker and Node.js):

```bash
docker build -t boxship:dev .
bash scripts/docker-smoke.sh boxship:dev
bash scripts/docker-smoke-agent.sh boxship:dev
bash scripts/docker-smoke-stacks.sh boxship:dev
bash scripts/docker-smoke-dashboards.sh boxship:dev
bash scripts/docker-smoke-updates.sh boxship:dev
```

## Tech stack

| Part | Technology |
| --- | --- |
| Server | Go 1.27, [chi](https://github.com/go-chi/chi), official Docker SDK (`moby/moby/client`), [coder/websocket](https://github.com/coder/websocket) |
| Agent tunnel | [hashicorp/yamux](https://github.com/hashicorp/yamux) over one WebSocket, Ed25519 agent keys |
| Stacks | `docker compose` CLI on each host; server-side checks with [compose-go](https://github.com/compose-spec/compose-go) |
| Storage | SQLite ([modernc.org/sqlite](https://modernc.org/sqlite), no cgo); secrets sealed with AES-256-GCM |
| Auth | Argon2id, database-backed sessions, TOTP (RFC 6238) |
| Web UI | React 19, TypeScript, Vite, Tailwind CSS 4, TanStack Query, React Router, xterm.js, CodeMirror 6, Lucide icons, Archivo and IBM Plex Mono |
| Image | Debian (slim), multi-stage, multi-arch via Buildx |
| CI | GitHub Actions: tests, image build, smoke tests, weekly dependency audit, release to ghcr.io |

## Project structure

```text
cmd/boxship/          CLI: server, agent, users (lock-out recovery), healthcheck, version
internal/
  server/             HTTP API, middleware, WebSockets (logs, console, stats, events)
  docker/             Docker Engine API wrapper: containers, recreate, images, networks, volumes
  agent/  tunnel/     the agent, its connection loop, and the yamux tunnel with its handshake
  hosts/              local engine and agent sessions, host status
  stacks/  compose/   stack runner (docker compose) and compose file checks, Adopt
  updates/            image update checks, update and rollback jobs
  selfupdate/         BoxShip and agent updates through the updater container
  metrics/  hostprobe/  metrics collector and history; host counters read from /proc
  auth/  secret/      passwords, sessions, TOTP, recovery codes; data/secret.key sealing
  store/              SQLite store and migrations
  templates/          app templates; safefetch/ is their guarded HTTPS client
  branding/  settings/  Settings → Branding and Settings → Server
  config/  validate/  webui/  environment, input checks, the embedded UI
  e2e/                in-process end-to-end tests: server, real agents and fake engines
web/                  React + TypeScript UI (built into internal/webui/dist and embedded)
agent/                the agent's docker-compose.yaml and .env.example
docker/entrypoint.sh  container start: hand /data to PUID:PGID, drop root
templates/stacks/     compose files of the built-in stack templates
scripts/              release script and Docker smoke tests
docs/                 user guide and architecture overview
Website/              project website (GitHub Pages)
screenshots/          current interface screenshots
```

See the [architecture overview](docs/architecture.md) for how the parts fit together.

## Conventions

- Database migrations are additive within a major version (new tables, new columns with defaults),
  so a rolled-back server still runs on a newer database.
- Behaviour and limits belong in **Settings → Server**, not in new environment variables.
- The web UI uses the shared primitives in `web/src/ui.tsx` and colour tokens only (no raw hex);
  check light and dark mode and a phone width.
- GitHub Actions are pinned by commit SHA.

## License

By contributing, you agree that your contributions are licensed under the [MIT License](LICENSE).

© 2026 Fahed Alhammadi. All rights reserved.
