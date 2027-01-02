# Contributing to BoxShip

Thank you for wanting to help. You do not have to write code for that: a clear bug report, or a word that confused you, is just as
useful.

| You want to | Do this |
| --- | --- |
| report a bug | [Open a bug report](https://github.com/Fahed-Alhammadi/BoxShip/issues/new?template=bug_report.yml) |
| suggest something | [Open a suggestion](https://github.com/Fahed-Alhammadi/BoxShip/issues/new?template=feature_request.yml) |
| report a security problem | [Report it privately](https://github.com/Fahed-Alhammadi/BoxShip/security/advisories/new), never in an issue |
| fix a text or a guide | Send a pull request right away |
| change how BoxShip works | Open an issue first, so that we agree on the way before you spend an evening on it |

## Set up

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

To build the image from source you need only Docker:

```bash
git clone https://github.com/Fahed-Alhammadi/BoxShip.git && cd BoxShip
docker build -t boxship:dev .
```

## Check your change

CI runs these checks on every pull request, the ones your change can break (`scripts/ci-plan.sh` decides). After
the merge, `main` does not repeat what passed there with the same files. A pull request can be merged when its check
`CI passed` is green; for a change of only texts that takes seconds. So run the checks of the part you changed:

```bash
go vet ./... && go test -race ./...
gofmt -l .                      # must print nothing
cd web && npm run lint && npm run typecheck && npm test -- --run
shellcheck scripts/*.sh scripts/screenshots/*.sh docker/*.sh
```

Image and end-to-end smoke tests (need Docker and Node.js):

```bash
docker build -t boxship:dev .
bash scripts/docker-smoke.sh boxship:dev
bash scripts/docker-smoke-agent.sh boxship:dev
bash scripts/docker-smoke-stacks.sh boxship:dev
bash scripts/docker-smoke-dashboards.sh boxship:dev
bash scripts/docker-smoke-updates.sh boxship:dev
bash scripts/docker-smoke-upgrade.sh boxship:dev   # starts it on data of the latest release
```

## What a good pull request looks like

- **One thing at a time.** Two small pull requests are easier than one big one.
- **A test that fails without your change**, if the project has tests for that part.
- **Say how you tried it**, not only that the tests pass.
- **A line in [CHANGELOG.md](CHANGELOG.md)** under "Unreleased" when users notice the change.
- **Commit messages** in the [Conventional Commits](https://www.conventionalcommits.org) style: `fix(stacks): ...`,
  `feat(web): ...`.
- **No secrets**, real addresses or names of real people in code, tests or pictures.

## How BoxShip is made

- Database migrations are additive within a major version (new tables, new columns with defaults),
  so a rolled-back server still runs on a newer database.
- Behaviour and limits belong in **Settings → Server**, not in new environment variables.
- The web UI uses the shared primitives in `web/src/components/ui.tsx` and colour tokens only (no raw hex);
  check light and dark mode and a phone width.
- A new API route that changes something gets a line in `internal/server/live_routes.go`, so that open pages hear of it (a test
  checks this).
- GitHub Actions are pinned by commit SHA.

| Part | Technology |
| --- | --- |
| Server | Go 1.27, [chi](https://github.com/go-chi/chi), official Docker SDK (`moby/moby/client`), [coder/websocket](https://github.com/coder/websocket) |
| Agent tunnel | [hashicorp/yamux](https://github.com/hashicorp/yamux) over one WebSocket, Ed25519 agent keys |
| Stacks | `docker compose` CLI on each host; server-side checks with [compose-go](https://github.com/compose-spec/compose-go) |
| Storage | SQLite ([modernc.org/sqlite](https://modernc.org/sqlite), no cgo); secrets sealed with AES-256-GCM |
| Auth | Argon2id, database-backed sessions, TOTP (RFC 6238) |
| Web UI | React 19, TypeScript, Vite, Tailwind CSS 4, TanStack Query, React Router, xterm.js, CodeMirror 6, Lucide icons, Figtree and JetBrains Mono |
| Image | Debian (slim), multi-stage, multi-arch via Buildx |
| CI | GitHub Actions: tests, image build, smoke tests, weekly dependency audit and CodeQL scan, release to ghcr.io |

## Where things are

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
  settings/           Settings → Server
  config/  validate/  webui/  environment, input checks, the embedded UI
  e2e/                in-process end-to-end tests: server, real agents and fake engines
web/                  React + TypeScript UI (built into internal/webui/dist and embedded)
agent/                the agent's docker-compose.yaml and .env.example
docker/entrypoint.sh  container start: hand /data to PUID:PGID, drop root
templates/stacks/     compose files of the built-in stack templates
scripts/              release script, Docker smoke tests and the screenshot rig
docs/                 guides, architecture overview and the README pictures (assets/)
Website/              project website (GitHub Pages)
screenshots/          current interface screenshots
```

The [architecture overview](docs/architecture.md) says how the parts fit together. The pictures are made by a script:
[scripts/screenshots](scripts/screenshots/README.md).

## License

What you contribute is released under the [MIT License](LICENSE), like the rest of BoxShip.

© 2026 Fahed Alhammadi. All rights reserved.
