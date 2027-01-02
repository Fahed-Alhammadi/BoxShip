#!/usr/bin/env bash
# Starts an image on the data of the release before it, the way a user updates: a server and an
# agent of the old release are filled with data, then the server moves to the image, then the agent.
# Usage: scripts/docker-smoke-upgrade.sh IMAGE [OLD_IMAGE]
#   OLD_IMAGE: default ghcr.io/fahed-alhammadi/boxship:latest, which is the release before this one
#   until a release is published. PLATFORM (default linux/amd64) may be one the engine emulates.
# Needs docker (with compose), curl, jq, openssl and python3.
# Everything it creates is named after $PREFIX and removed again by exact name.
set -euo pipefail

IMAGE="${1:?usage: docker-smoke-upgrade.sh IMAGE [OLD_IMAGE]}"
OLD_IMAGE="${2:-ghcr.io/fahed-alhammadi/boxship:latest}"
PLATFORM="${PLATFORM:-linux/amd64}"
PREFIX="boxship-upgrade-$$"
WORK="$(mktemp -d)"

# What this test creates (removed in cleanup by exact name).
NET="${PREFIX}-net"
SERVER="${PREFIX}-app"
AGENT="${PREFIX}-agent"
DATA="${PREFIX}-data"
AGENTDATA="${PREFIX}-agentdata"
STACK="${PREFIX}-stack"
STACKS="$WORK/stacks"
PULLED=() # images that were not here before

PUID=1234
PGID=2345
PASSWORD="$(openssl rand -hex 16)"
USER_PASSWORD="$(openssl rand -hex 16)"
SECRET="$(openssl rand -hex 16)" # in the stack's .env, which the database holds sealed
PORT="$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')"
BASE="http://127.0.0.1:${PORT}"
JAR="$WORK/admin.jar"
CSRF=""

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    for c in "$SERVER" "$AGENT"; do
      echo "--- upgrade smoke test failed (exit $status); logs of $c:" >&2
      docker logs "$c" >&2 2>&1 || true
    done
  fi
  docker compose -p "$STACK" down --volumes --remove-orphans >/dev/null 2>&1 || true
  docker rm -fv "$AGENT" "$SERVER" >/dev/null 2>&1 || true
  docker volume rm -f "$DATA" "$AGENTDATA" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  # The stacks folder belongs to PUID.
  if docker image inspect busybox:latest >/dev/null 2>&1; then
    docker run --rm --network none -v "$WORK:/w" busybox:latest rm -rf /w/stacks >/dev/null 2>&1 || true
  fi
  rm -rf "$WORK" 2>/dev/null || true
  for i in ${PULLED[@]+"${PULLED[@]}"}; do docker rmi "$i" >/dev/null 2>&1 || true; done
  exit "$status"
}
trap cleanup EXIT

step() { echo "==> $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

# call METHOD PATH [curl args...]: one API request with the session in $JAR (and $CSRF unless
# GET). Sets CODE (000 when curl failed) and BODY. MAXT is the time limit in seconds.
call() {
  local method="$1" path="$2"
  shift 2
  local args=(-X "$method")
  [ "$method" = GET ] || args+=(-H "X-CSRF-Token: $CSRF")
  rm -f "$WORK/body"
  CODE="$(curl --max-time "${MAXT:-60}" -sS -b "$JAR" -c "$JAR" -H 'X-Requested-With: boxship' \
    -o "$WORK/body" -w '%{http_code}' "${args[@]}" "$@" "$BASE/api$path" || true)"
  BODY="$(cat "$WORK/body" 2>/dev/null || true)"
}
jcall() { call "$1" "$2" -H 'Content-Type: application/json' --data-binary "$3"; }
want() { [ "$CODE" = "$1" ] || fail "$2 returned $CODE, want $1: $BODY"; }
holds() { # JQ WHAT: the last answer fulfils JQ
  jq -e --arg h "${HOST_ID:-}" "$1" <<<"$BODY" >/dev/null || fail "$2: $BODY"
}

sign_in() { # JAR USER PASSWORD
  rm -f "$1"
  CODE="$(curl --max-time 60 -sS -c "$1" -H 'X-Requested-With: boxship' -H 'Content-Type: application/json' \
    -o "$WORK/login" -w '%{http_code}' --data-binary "$(jq -nc --arg u "$2" --arg p "$3" '{username:$u, password:$p}')" \
    "$BASE/api/auth/login" || true)"
  [ "$CODE" = 200 ] || fail "sign-in as $2 returned $CODE: $(cat "$WORK/login" 2>/dev/null)"
}

# The hardening of docker-compose.yaml and agent/docker-compose.yaml.
RUN=(docker run -d --platform "$PLATFORM" --network "$NET" --read-only --tmpfs /tmp
  --security-opt no-new-privileges:true --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID
  -e PUID="$PUID" -e PGID="$PGID" -v /var/run/docker.sock:/var/run/docker.sock)

run_server() { # IMAGE [docker args...]: on the same data each time; waits until it answers
  local image="$1"
  shift
  "${RUN[@]}" --name "$SERVER" -p "127.0.0.1:${PORT}:8080" -e "BOXSHIP_STACKS_DIR=$STACKS" \
    -v "$DATA:/data" -v "$STACKS:$STACKS" "$@" "$image" >/dev/null
  for _ in $(seq 1 120); do
    curl --max-time 5 -fsS "$BASE/api/health" >/dev/null 2>&1 && return 0
    [ "$(docker inspect -f '{{.State.Running}}' "$SERVER")" = true ] || fail "the server on $image stopped"
    sleep 1
  done
  fail "the server on $image does not answer"
}
run_agent() { # IMAGE [docker args...]
  local image="$1"
  shift
  "${RUN[@]}" --name "$AGENT" -e BOXSHIP_SERVER_URL="http://${SERVER}:8080" -e BOXSHIP_ALLOW_INSECURE_AGENT=true \
    -v "$AGENTDATA:/data" "$@" "$image" agent >/dev/null
}
agent_online() { # VERSION: the agent host is online and its agent has VERSION
  for _ in $(seq 1 120); do
    call GET /hosts
    if [ "$CODE" = 200 ] && jq -e --arg h "$HOST_ID" --arg v "$1" \
      'any(.[]; .id == $h and .status == "online" and .agent.version == $v)' <<<"$BODY" >/dev/null; then return 0; fi
    [ "$(docker inspect -f '{{.State.Running}}' "$AGENT")" = true ] || fail "the agent stopped"
    sleep 1
  done
  fail "the agent host is not online with $1: $BODY"
}
# Without the platform the engine looks at its own, which may not be there.
version_of() { docker image inspect --platform "$PLATFORM" -f '{{index .Config.Labels "org.opencontainers.image.version"}}' "$1"; }
server_version() { # VERSION
  call GET /health
  want 200 "health"
  [ "$(jq -r .version <<<"$BODY")" = "$1" ] || fail "the server reports $BODY, want $1"
}
deploy() { # the stack; its container must get the value from the sealed .env
  MAXT=300 call POST "/hosts/local/stacks/$STACK/deploy"
  want 200 "stack deploy"
  jq -se 'last | .type == "done"' <<<"$BODY" >/dev/null || fail "stack deploy: $BODY"
  local id
  id="$(docker ps -q --filter "label=com.docker.compose.project=$STACK")"
  [ "$(wc -w <<<"$id")" -eq 1 ] || fail "the stack has no running container"
  grep -qxF "TOKEN=$SECRET" <<<"$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$id")" ||
    fail "the stack's container has not the value of its .env"
}

step "pull $OLD_IMAGE ($PLATFORM)"
docker image inspect "$OLD_IMAGE" >/dev/null 2>&1 || PULLED+=("$OLD_IMAGE")
docker pull -q --platform "$PLATFORM" "$OLD_IMAGE" >/dev/null
docker image inspect busybox:latest >/dev/null 2>&1 || { PULLED+=(busybox:latest); docker pull -q busybox:latest >/dev/null; }
OLD="$(version_of "$OLD_IMAGE")"
NEW="$(version_of "$IMAGE")"
if [ -z "$OLD" ] || [ -z "$NEW" ]; then fail "an image has no version label"; fi
echo "from $OLD to $NEW"

step "a server of $OLD with a user, settings, a registry, a stack and an agent"
mkdir "$STACKS"
docker network create "$NET" >/dev/null
docker volume create "$DATA" >/dev/null
docker volume create "$AGENTDATA" >/dev/null
run_server "$OLD_IMAGE" -e BOXSHIP_ADMIN_USERNAME=smoke -e "BOXSHIP_ADMIN_PASSWORD=$PASSWORD"
sign_in "$JAR" smoke "$PASSWORD"
CSRF="$(jq -r .csrfToken "$WORK/login")"
server_version "$OLD"
jcall PUT /settings/server '{"updatesCheckEnabled":false,"updatesKeepRollbackDays":5}'
want 200 "settings"
jcall POST /users "$(jq -nc --arg p "$USER_PASSWORD" '{username:"smoke-user", password:$p, isAdmin:false}')"
want 201 "add a user"
jcall POST /registries '{"name":"Upgrade registry","kind":"v2","address":"registry.example.com","username":"smoke","password":"not-used","shared":false}'
want 201 "add a registry"
cat >"$WORK/stack.yaml" <<'EOF'
services:
  app:
    image: busybox:latest
    init: true
    command: ["sleep", "3600"]
    environment:
      TOKEN: ${TOKEN}
EOF
jcall POST /hosts/local/stacks "$(jq -nc --arg n "$STACK" --rawfile c "$WORK/stack.yaml" --arg e "TOKEN=$SECRET" \
  '{name:$n, compose:$c, env:($e + "\n")}')"
want 201 "add a stack"
deploy
jcall POST /hosts '{"name":"upgrade-agent"}'
want 201 "add a host"
HOST_ID="$(jq -r .host.id <<<"$BODY")"
run_agent "$OLD_IMAGE" -e BOXSHIP_JOIN_TOKEN="$(jq -r .joinToken <<<"$BODY")"
agent_online "$OLD"

step "the server moves to $NEW on the same data"
docker stop -t 30 "$SERVER" >/dev/null
docker rm "$SERVER" >/dev/null
run_server "$IMAGE"
call GET /auth/me
want 200 "the session from before the update"
server_version "$NEW"

step "everything is still there"
call GET /settings/server
want 200 "settings"
holds '[.. | objects | select(.updatesKeepRollbackDays? == 5 and .updatesCheckEnabled? == false)] | length > 0' "the settings changed"
call GET /users
want 200 "users"
holds 'any(.. | objects; .username? == "smoke-user" and .isAdmin == false)' "the user is gone"
call GET /registries
want 200 "registries"
holds 'any(.. | objects; .name? == "Upgrade registry" and .username? == "smoke")' "the registry is gone"
sign_in "$WORK/user.jar" smoke-user "$USER_PASSWORD"
sign_in "$WORK/again.jar" smoke "$PASSWORD"

step "the stack deploys again with the value of its .env"
docker rm -f "$(docker ps -q --filter "label=com.docker.compose.project=$STACK")" >/dev/null
deploy

step "the agent of $OLD works with the server of $NEW"
agent_online "$OLD"
call GET "/hosts/$HOST_ID/containers?all=1"
want 200 "containers through the agent of $OLD"

step "the agent moves to $NEW on the same key, without a join token"
docker stop -t 30 "$AGENT" >/dev/null
docker rm "$AGENT" >/dev/null
run_agent "$IMAGE"
agent_online "$NEW"
call GET "/hosts/$HOST_ID/containers?all=1"
want 200 "containers through the agent of $NEW"

step "server and agent are healthy, and a restart changes nothing"
docker restart -t 30 "$SERVER" >/dev/null
for c in "$SERVER" "$AGENT"; do
  for _ in $(seq 1 120); do
    [ "$(docker inspect -f '{{.State.Health.Status}}' "$c")" = healthy ] && break
    sleep 1
  done
  [ "$(docker inspect -f '{{.State.Health.Status}}' "$c")" = healthy ] || fail "$c: $(docker inspect -f '{{json .State.Health}}' "$c")"
done
agent_online "$NEW"
docker exec "$AGENT" boxship healthcheck --connected || fail "the agent's health check says it is not connected"

echo "OK: $OLD -> $NEW on $PLATFORM"
