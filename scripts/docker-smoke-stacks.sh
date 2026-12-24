#!/usr/bin/env bash
# Stacks smoke test on a real engine (Milestone 4): the server and agents run
# `docker compose` as PUID with no capabilities, on stacks folders mounted at
# the same path on the host and in the container. Covers deploy, actions,
# removal, a build, a private registry, Adopt, self-protection, an agent
# host, an agent without the mount and a template stack.
# Usage: scripts/docker-smoke-stacks.sh IMAGE   (e.g. boxship:ci)
# Needs docker with the compose plugin, curl, jq, openssl and python3 (all on
# GitHub's ubuntu runners). Network use: busybox, registry:2 and httpd:2-alpine
# from Docker Hub, and the built-in stack template from github.com.
# Everything it creates is named after $PREFIX and removed again by exact name
# (compose projects by their exact project label). Checks that depend on the
# network or on optional engine features (build, plain-HTTP registry login,
# GitHub fetch) are soft: they print the reason and do not fail the run.
set -euo pipefail

IMAGE="${1:?usage: docker-smoke-stacks.sh IMAGE}"
PREFIX="boxship-stacks-smoke-$$"
# Outside /tmp: the containers have a tmpfs there, and the stacks folders are
# mounted at their host path.
WORK="$(mktemp -d /var/tmp/boxship-stacks-smoke.XXXXXX)"
chmod 755 "$WORK"
STACKS="$WORK/stacks"           # the server's stacks folder (BOXSHIP_STACKS_DIR)
AGENTSTACKS="$WORK/agentstacks" # the agent's
EXT="$WORK/ext"                 # a compose project started by hand (Adopt)

# What this test creates (removed in cleanup by exact name).
NET="${PREFIX}-net"
SERVER="${PREFIX}-app"
AGENT="${PREFIX}-agent"
AGENT2="${PREFIX}-agent2" # no stacks mount
REG="${PREFIX}-registry"
DATA="${PREFIX}-data"
AGENTDATA="${PREFIX}-agentdata"
AGENTDATA2="${PREFIX}-agentdata2"
BUILT_IMG="${PREFIX}-built:1"
SELF="${PREFIX}self"       # the compose project the server's container claims
WEB="${PREFIX}web"         # stacks (= compose projects)
BUILDP="${PREFIX}build"
HOMEP="${PREFIX}home"
PRIVP="${PREFIX}priv"
EXTP="${PREFIX}ext"
AGENTP="${PREFIX}agentweb"
TPLP="${PREFIX}wp"
PROJECTS=("$WEB" "$HOMEP" "$BUILDP" "$PRIVP" "$EXTP" "$AGENTP" "$TPLP")
REG_IMG=""                 # the image pushed to the registry, once known
PULLED=()                  # public images this test pulled (removed at the end)
SOFT_FAILS=()

PUID=1234
PGID=2345
PASSWORD="$(openssl rand -hex 16)"
free_port() { python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])'; }
PORT="$(free_port)"
BASE="http://127.0.0.1:${PORT}"
JAR="$WORK/admin.jar"
CSRF=""

# as_root CMD...: run CMD as root in a busybox container that sees $WORK at
# its host path (the test runs as a normal user; stack folders belong to
# PUID and their data to root).
as_root() { docker run --rm --network none -v "$WORK:$WORK" busybox:latest "$@"; }

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    for c in "$SERVER" "$AGENT" "$AGENT2"; do
      echo "--- stacks smoke test failed (exit $status); logs of $c:" >&2
      docker logs "$c" >&2 2>&1 || true
    done
  fi
  for p in "${PROJECTS[@]}"; do
    docker compose -p "$p" down --volumes --remove-orphans >/dev/null 2>&1 || true
    # shellcheck disable=SC2046
    docker rm -fv $(docker ps -aq --filter "label=com.docker.compose.project=$p") >/dev/null 2>&1 || true
    # shellcheck disable=SC2046
    docker volume rm -f $(docker volume ls -q --filter "label=com.docker.compose.project=$p") >/dev/null 2>&1 || true
    # shellcheck disable=SC2046
    docker network rm $(docker network ls -q --filter "label=com.docker.compose.project=$p") >/dev/null 2>&1 || true
  done
  docker rm -f -v "$AGENT2" "$AGENT" "$SERVER" "$REG" >/dev/null 2>&1 || true
  docker volume rm -f "$DATA" "$AGENTDATA" "$AGENTDATA2" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  docker rmi "$BUILT_IMG" >/dev/null 2>&1 || true
  if [ -n "$REG_IMG" ]; then docker rmi "$REG_IMG" >/dev/null 2>&1 || true; fi
  # Files written by containers belong to root or PUID.
  if docker image inspect busybox:latest >/dev/null 2>&1; then
    # shellcheck disable=SC2016 # $1 is expanded by the container's shell
    as_root sh -c 'rm -rf "$1"/* "$1"/.[!.]*' sh "$WORK" >/dev/null 2>&1 || true
  fi
  rm -rf "$WORK" 2>/dev/null || true
  for i in "${PULLED[@]}"; do docker rmi "$i" >/dev/null 2>&1 || true; done
  exit "$status"
}
trap cleanup EXIT

step() { echo "==> $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
soft_fail() { echo "SOFT FAIL (continuing): $*" >&2; SOFT_FAILS+=("$*"); }

# call METHOD PATH [curl args...]: one API request with the session in $JAR
# (and $CSRF unless GET). Sets CODE (000 when curl failed) and BODY. MAXT is
# the time limit in seconds (default 30).
call() {
  local method="$1" path="$2"
  shift 2
  local args=(-X "$method")
  [ "$method" = GET ] || args+=(-H "X-CSRF-Token: $CSRF")
  rm -f "$WORK/body"
  CODE="$(curl --max-time "${MAXT:-30}" -sS -b "$JAR" -c "$JAR" -H 'X-Requested-With: boxship' \
    -o "$WORK/body" -w '%{http_code}' "${args[@]}" "$@" "$BASE/api$path" || true)"
  BODY="$(cat "$WORK/body" 2>/dev/null || true)"
}
jcall() { call "$1" "$2" -H 'Content-Type: application/json' --data-binary "$3"; }
want() { [ "$CODE" = "$1" ] || fail "$2 returned $CODE, want $1: $BODY"; }

# stack_try METHOD PATH [JSON]: a stack operation (NDJSON). Returns 0 when it
# ended with a done line; otherwise sets OP_ERR. The stream is in $WORK/op.ndjson.
stack_try() {
  local method="$1" path="$2" json="${3:-}"
  if [ -n "$json" ]; then
    MAXT=600 jcall "$method" "$path" "$json"
  else
    MAXT=600 call "$method" "$path"
  fi
  printf '%s\n' "$BODY" >"$WORK/op.ndjson"
  if [ "$CODE" != 200 ]; then
    OP_ERR="HTTP $CODE: $BODY"
    return 1
  fi
  if jq -se 'last | .type == "done"' "$WORK/op.ndjson" >/dev/null 2>&1; then
    return 0
  fi
  OP_ERR="$(jq -rs '((map(select(.type == "error")) | last | .message) // "no done line")
    + " | output: " + ([.[] | select(.type == "output") | .text] | .[-8:] | join(" | "))' "$WORK/op.ndjson" 2>/dev/null \
    || tail -c 800 "$WORK/op.ndjson")"
  return 1
}
stack_op() { stack_try "$@" || fail "$1 $2: $OP_ERR"; }

# create_stack NAME COMPOSE_FILE ENV [ADOPT]: POST /hosts/$STACK_HOST/stacks
# (default local); sets CODE and BODY.
create_stack() {
  local host="${STACK_HOST:-local}"
  jcall POST "/hosts/$host/stacks" "$(jq -nc --arg n "$1" --rawfile c "$2" --arg e "$3" --argjson a "${4:-false}" \
    '{name:$n, compose:$c, env:$e} + (if $a then {adopt:true} else {} end)')"
}

# cid PROJECT: the IDs of the project's containers (by its exact label).
cid() { docker ps -aq --no-trunc --filter "label=com.docker.compose.project=$1"; }
state() { docker inspect -f '{{.State.Status}}' "$1"; }
container_env() { docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$1"; }

# pull_public IMAGE: pull when missing and remember it for cleanup.
pull_public() {
  if ! docker image inspect "$1" >/dev/null 2>&1; then
    docker pull -q "$1" >/dev/null || return 1
    PULLED+=("$1")
  fi
}

# Same hardening as docker-compose.yaml and agent/docker-compose.yaml.
HARDEN=(--read-only --tmpfs /tmp --security-opt no-new-privileges:true
  --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID
  -e PUID="$PUID" -e PGID="$PGID" -v /var/run/docker.sock:/var/run/docker.sock)

# host_field ID JQ: a field of a host in the admin's host list.
host_field() {
  call GET /hosts
  [ "$CODE" = 200 ] || return 1
  jq -r --arg h "$1" ".[] | select(.id == \$h) | $2" <<<"$BODY"
}

# start_agent NAME VOLUME [docker args...]: add a host, run an agent for it,
# wait until it is online; sets AGENT_HOST.
start_agent() {
  local name="$1" vol="$2"
  shift 2
  jcall POST /hosts "$(jq -nc --arg n "$name" '{name:$n}')"
  want 201 "add host $name"
  AGENT_HOST="$(jq -r .host.id <<<"$BODY")"
  local token
  token="$(jq -r .joinToken <<<"$BODY")"
  docker volume create "$vol" >/dev/null
  docker run -d --name "$name" --network "$NET" "${HARDEN[@]}" \
    -e BOXSHIP_SERVER_URL="http://${SERVER}:8080" -e BOXSHIP_ALLOW_INSECURE_AGENT=true -e BOXSHIP_JOIN_TOKEN="$token" \
    -v "$vol:/data" "$@" "$IMAGE" agent >/dev/null
  for _ in $(seq 1 60); do
    [ "$(host_field "$AGENT_HOST" .status)" = online ] && [ -n "$(host_field "$AGENT_HOST" '.selfContainerId // empty')" ] && return 0
    [ "$(state "$name")" = running ] || fail "agent $name stopped"
    sleep 1
  done
  fail "agent $name is not online: $(host_field "$AGENT_HOST" .)"
}

step "prepare: busybox, the stacks folders, a stack data folder owned by uid 999"
pull_public busybox:latest
mkdir -p "$STACKS/old/data" "$AGENTSTACKS" "$EXT/x"
as_root chown 999:999 "$STACKS/old/data"

step "start the server as PUID $PUID with the stacks folder mounted at the same path (port $PORT)"
docker network create "$NET" >/dev/null
docker volume create "$DATA" >/dev/null
# The compose label makes the server's own container a compose project, as
# when it is started with `docker compose up` (self-protection checks).
docker run -d --name "$SERVER" --network "$NET" -p "127.0.0.1:${PORT}:8080" "${HARDEN[@]}" \
  --label "com.docker.compose.project=$SELF" --label com.docker.compose.service=boxship \
  -e BOXSHIP_ADMIN_USERNAME=smoke -e "BOXSHIP_ADMIN_PASSWORD=$PASSWORD" -e "BOXSHIP_STACKS_DIR=$STACKS" \
  -v "$DATA:/data" -v "$STACKS:$STACKS" "$IMAGE" >/dev/null
for _ in $(seq 1 60); do
  curl --max-time 5 -fsS "$BASE/api/health" >/dev/null 2>&1 && break
  [ "$(state "$SERVER")" = running ] || fail "the server stopped"
  sleep 1
done
curl --max-time 5 -fsS "$BASE/api/health" >/dev/null || fail "the server is not healthy"
rm -f "$JAR"
CODE="$(curl --max-time 30 -sS -c "$JAR" -H 'X-Requested-With: boxship' -H 'Content-Type: application/json' \
  -o "$WORK/body" -w '%{http_code}' -X POST --data-binary "$(jq -nc --arg p "$PASSWORD" '{username:"smoke", password:$p}')" \
  "$BASE/api/auth/login" || true)"
BODY="$(cat "$WORK/body")"
want 200 "admin sign-in"
CSRF="$(jq -r .csrfToken <<<"$BODY")"

step "the stacks folder and each stack folder belong to PUID; data folders keep their owner (no recursive chown)"
[ "$(stat -c %u:%g "$STACKS")" = "$PUID:$PGID" ] || fail "stacks folder owned by $(stat -c %u:%g "$STACKS")"
[ "$(stat -c %u "$STACKS/old")" = "$PUID" ] || fail "stack folder old owned by $(stat -c %u "$STACKS/old")"
[ "$(as_root stat -c %u:%g "$STACKS/old/data")" = 999:999 ] || fail "the entrypoint changed the owner of a stack's data folder: $(as_root stat -c %u:%g "$STACKS/old/data")"
status="$(docker exec "$SERVER" cat /proc/1/status)"
[ "$(awk '/^Uid:/ {print $2}' <<<"$status")" = "$PUID" ] || fail "server PID 1 is not uid $PUID"
[ "$(awk '/^CapEff:/ {print $2}' <<<"$status")" = "0000000000000000" ] || fail "server PID 1 kept capabilities"

step "the local host's runner is enabled with a compose version, on the stacks folder"
call GET /hosts/local/stacks
want 200 "stack list"
jq -e --arg d "$STACKS" '.runner.enabled == true and .runner.dir == $d and (.runner.composeVersion // "") != ""' <<<"$BODY" >/dev/null \
  || fail "runner: $(jq -c .runner <<<"$BODY")"
echo "    docker compose $(jq -r .runner.composeVersion <<<"$BODY")"

step "deploy $WEB: relative bind ./data and a .env variable, as non-root"
cat >"$WORK/web.yaml" <<'EOF'
services:
  app:
    image: busybox:latest
    init: true
    stop_grace_period: 2s
    environment:
      GREETING: ${GREETING}
    command: ["sh", "-c", "echo \"$$GREETING\" > /data/hello && trap 'exit 0' TERM && while :; do sleep 1; done"]
    volumes:
      - ./data:/data
      - cache:/cache
volumes:
  cache:
EOF
create_stack "$WEB" "$WORK/web.yaml" $'GREETING=hi\n'
want 201 "create $WEB"
stack_op POST "/hosts/local/stacks/$WEB/deploy"
WEB_CID="$(cid "$WEB")"
[ "$(wc -w <<<"$WEB_CID")" = 1 ] || fail "$WEB has $(wc -w <<<"$WEB_CID") containers"
for _ in $(seq 1 20); do as_root test -s "$STACKS/$WEB/data/hello" && break; sleep 0.5; done
[ "$(as_root cat "$STACKS/$WEB/data/hello")" = hi ] || fail "data/hello on the host is '$(as_root cat "$STACKS/$WEB/data/hello" 2>&1)', want hi"
grep -qx GREETING=hi <<<"$(container_env "$WEB_CID")" || fail "the .env value is not in the container's environment"
[ "$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$WEB_CID")" = "$STACKS/$WEB" ] \
  || fail "working_dir label: $(docker inspect -f '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$WEB_CID")"

step "compose.yaml and .env were written by PUID with mode 600; no registry login folder is left in /tmp"
for f in compose.yaml .env; do
  got="$(as_root stat -c '%u %a' "$STACKS/$WEB/$f")"
  [ "$got" = "$PUID 600" ] || fail "$f: owner and mode $got"
done
[ "$(docker exec "$SERVER" sh -c 'ls -d /tmp/boxship-compose-* 2>/dev/null | wc -l')" = 0 ] || fail "boxship-compose-* folders left in the server's /tmp"

step "compose reads its files from the database, never from the stack folder"
call GET "/hosts/local/stacks/$WEB"
want 200 "get $WEB"
UPDATED="$(jq -r .updatedAt <<<"$BODY")"
# A container (or a person on the host) changes the stack folder.
# shellcheck disable=SC2016 # $1 is expanded by the container's shell
as_root sh -c 'cd "$1" && printf "services:\n  app:\n    image: busybox:latest\n    command: [\"sh\", \"-c\", \"echo disk > /data/hello; sleep 3600\"]\n" > compose.yaml &&
  printf "GREETING=disk\n" > .env &&
  printf "services:\n  app:\n    environment:\n      GREETING: override\n    labels:\n      smoke.override: \"yes\"\n" > compose.override.yaml' sh "$STACKS/$WEB"
jcall PUT "/hosts/local/stacks/$WEB" "$(jq -nc --rawfile c "$WORK/web.yaml" --arg u "$UPDATED" '{compose:$c, env:"GREETING=bye\n", updatedAt:$u}')"
want 200 "update $WEB"
stack_op POST "/hosts/local/stacks/$WEB/deploy"
WEB_CID="$(cid "$WEB")"
[ "$(wc -w <<<"$WEB_CID")" = 1 ] || fail "$WEB has $(wc -w <<<"$WEB_CID") containers after the redeploy"
grep -qx GREETING=bye <<<"$(container_env "$WEB_CID")" || fail "the redeploy did not use the database's .env: $(container_env "$WEB_CID" | grep GREETING)"
[ -z "$(docker inspect -f '{{index .Config.Labels "smoke.override"}}' "$WEB_CID")" ] || fail "compose read compose.override.yaml from the stack folder"
for _ in $(seq 1 20); do [ "$(as_root cat "$STACKS/$WEB/data/hello")" = bye ] && break; sleep 0.5; done
[ "$(as_root cat "$STACKS/$WEB/data/hello")" = bye ] || fail "data/hello is '$(as_root cat "$STACKS/$WEB/data/hello")' after the redeploy, want bye"
[ "$(as_root cat "$STACKS/$WEB/compose.yaml")" = "$(cat "$WORK/web.yaml")" ] || fail "compose.yaml on disk was not rewritten from the database"

step "a home folder: refused without HOME in .env, the same host folder on every deploy with it"
cat >"$WORK/home.yaml" <<'EOF'
services:
  app:
    image: busybox:latest
    init: true
    command: ["sleep", "3600"]
    volumes:
      - ~/config:/config
      - ${HOME}/more:/more
EOF
create_stack "$HOMEP" "$WORK/home.yaml" ""
want 400 "create $HOMEP without HOME"
jq -e '[.errors[] | select(.code == "home" and .line > 0 and (.message | contains("HOME=/home/you")))] | length == 2' <<<"$BODY" >/dev/null || fail "the refusal does not say what to write: $BODY"
create_stack "$HOMEP" "$WORK/home.yaml" "HOME=$STACKS/home-of-smoke"$'\n'
want 201 "create $HOMEP"
for round in first second; do
  stack_op POST "/hosts/local/stacks/$HOMEP/deploy"
  HOME_CID="$(cid "$HOMEP")"
  got="$(docker inspect -f '{{range .Mounts}}{{.Source}}{{"\n"}}{{end}}' "$HOME_CID" | sed '/^$/d' | sort | tr '\n' ' ')"
  [ "$got" = "$STACKS/home-of-smoke/config $STACKS/home-of-smoke/more " ] || fail "$round deploy mounts: $got"
  if [ "$round" = first ]; then HOME_FIRST="$HOME_CID"; fi
done
[ "$HOME_CID" = "$HOME_FIRST" ] || fail "a second deploy of the same files recreated the container"
stack_op DELETE "/hosts/local/stacks/$HOMEP"

step "stop, start and restart find the project by name (its files removed from the folder first)"
as_root rm -f "$STACKS/$WEB/compose.yaml" "$STACKS/$WEB/.env" "$STACKS/$WEB/compose.override.yaml"
stack_op POST "/hosts/local/stacks/$WEB/stop"
[ "$(state "$WEB_CID")" = exited ] || fail "after stop: $(state "$WEB_CID")"
stack_op POST "/hosts/local/stacks/$WEB/start"
[ "$(state "$WEB_CID")" = running ] || fail "after start: $(state "$WEB_CID")"
stack_op POST "/hosts/local/stacks/$WEB/restart"
[ "$(state "$WEB_CID")" = running ] || fail "after restart: $(state "$WEB_CID")"

step "pull and redeploy writes the files again and ends with done"
stack_op POST "/hosts/local/stacks/$WEB/deploy" '{"pull":true}'
as_root test -f "$STACKS/$WEB/compose.yaml" || fail "compose.yaml was not written again"

step "a build: with dockerfile_inline (buildx in the image)"
cat >"$WORK/build.yaml" <<EOF
services:
  built:
    image: $BUILT_IMG
    init: true
    build:
      dockerfile_inline: |
        FROM busybox:latest
        RUN echo built > /built
    command: ["sh", "-c", "cat /built && trap 'exit 0' TERM && while :; do sleep 1; done"]
EOF
create_stack "$BUILDP" "$WORK/build.yaml" ""
build_created=""
[ "$CODE" = 201 ] && build_created=1
if [ -z "$build_created" ]; then
  soft_fail "build stack refused at create: $CODE $BODY"
elif ! stack_try POST "/hosts/local/stacks/$BUILDP/deploy"; then
  soft_fail "build: with dockerfile_inline: $OP_ERR"
elif [ "$(docker run --rm "$BUILT_IMG" cat /built 2>&1)" != built ]; then
  soft_fail "the built image lacks /built"
else
  echo "    built and started"
fi
if [ -n "$build_created" ]; then
  stack_try DELETE "/hosts/local/stacks/$BUILDP?volumes=1" || soft_fail "remove $BUILDP: $OP_ERR"
fi

step "private registry (registry:2, htpasswd, plain HTTP on 127.0.0.1): push, pull through BoxShip, deploy"
# registry_check returns 1 with REASON for what is outside BoxShip (soft);
# BoxShip's own mistakes fail the run.
registry_check() {
  local regport regpw regid
  regport="$(free_port)"
  regpw="$(openssl rand -hex 12)"
  pull_public httpd:2-alpine 2>/dev/null || { REASON="cannot pull httpd:2-alpine"; return 1; }
  pull_public registry:2 2>/dev/null || { REASON="cannot pull registry:2"; return 1; }
  mkdir -p "$WORK/auth"
  docker run --rm --entrypoint htpasswd httpd:2-alpine -Bbn smoke "$regpw" >"$WORK/auth/htpasswd" 2>/dev/null \
    || { REASON="htpasswd failed"; return 1; }
  docker run -d --name "$REG" -p "127.0.0.1:$regport:5000" -v "$WORK/auth:/auth:ro" \
    -e REGISTRY_AUTH=htpasswd -e REGISTRY_AUTH_HTPASSWD_REALM=smoke -e REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd \
    registry:2 >/dev/null || { REASON="cannot start registry:2"; return 1; }
  local c=""
  for _ in $(seq 1 30); do
    c="$(curl --max-time 2 -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$regport/v2/" || true)"
    [ "$c" = 401 ] && break
    sleep 1
  done
  [ "$c" = 401 ] || { REASON="the registry does not ask for a login (HTTP $c)"; return 1; }
  REG_IMG="127.0.0.1:$regport/smoke/busybox:1"
  mkdir -p "$WORK/dockercfg"
  printf '%s' "$regpw" | DOCKER_CONFIG="$WORK/dockercfg" docker login -u smoke --password-stdin "127.0.0.1:$regport" >/dev/null 2>&1 \
    || { REASON="docker login on the runner refused: plain-HTTP login to 127.0.0.1"; return 1; }
  docker tag busybox:latest "$REG_IMG"
  DOCKER_CONFIG="$WORK/dockercfg" docker push -q "$REG_IMG" >/dev/null 2>&1 || { REASON="docker push to the registry failed"; return 1; }
  docker rmi "$REG_IMG" >/dev/null # only the tag: the pull below must ask the registry

  # Without a saved registry the pull is refused by the registry.
  MAXT=120 jcall POST /hosts/local/images/pull "$(jq -nc --arg r "$REG_IMG" '{ref:$r}')"
  if [ "$CODE" = 200 ] && jq -se 'last | .done == true' <<<"$BODY" >/dev/null 2>&1; then
    fail "pulled $REG_IMG without a saved registry login"
  fi

  jcall POST /registries "$(jq -nc --arg a "127.0.0.1:$regport" --arg p "$regpw" \
    '{name:"Smoke registry", kind:"v2", address:$a, username:"smoke", password:$p, shared:false}')"
  want 201 "add the registry"
  regid="$(jq -r .id <<<"$BODY")"
  if grep -qF "$regpw" <<<"$BODY"; then fail "the registry answer contains the password"; fi
  MAXT=60 jcall POST /registries/test "$(jq -nc --argjson id "$regid" '{hostId:"local", id:$id}')"
  want 200 "registry test"
  jq -e '.ok == true' <<<"$BODY" >/dev/null || { REASON="the engine refused the login (Test): $(jq -r .message <<<"$BODY")"; return 1; }

  MAXT=120 jcall POST /hosts/local/images/pull "$(jq -nc --arg r "$REG_IMG" '{ref:$r}')"
  if [ "$CODE" != 200 ] || ! jq -se 'last | .done == true' <<<"$BODY" >/dev/null 2>&1; then
    REASON="pull with the saved login: HTTP $CODE $(jq -rs '[.[] | select(.error) | .error] | first // empty' <<<"$BODY" 2>/dev/null)"
    return 1
  fi
  docker image inspect "$REG_IMG" >/dev/null 2>&1 || { REASON="$REG_IMG is not on the engine after the pull"; return 1; }
  docker rmi "$REG_IMG" >/dev/null # the stack's pull must ask the registry again

  cat >"$WORK/priv.yaml" <<EOF
services:
  app:
    image: $REG_IMG
    init: true
    command: ["sh", "-c", "trap 'exit 0' TERM && while :; do sleep 1; done"]
EOF
  create_stack "$PRIVP" "$WORK/priv.yaml" ""
  want 201 "create $PRIVP"
  stack_try POST "/hosts/local/stacks/$PRIVP/deploy" '{"pull":true}' || { REASON="stack deploy with the private image: $OP_ERR"; return 1; }
  [ "$(wc -w <<<"$(cid "$PRIVP")")" = 1 ] || { REASON="$PRIVP has no container"; return 1; }
  [ "$(docker exec "$SERVER" sh -c 'ls -d /tmp/boxship-compose-* 2>/dev/null | wc -l')" = 0 ] || fail "a registry login folder is left in the server's /tmp"
  stack_op DELETE "/hosts/local/stacks/$PRIVP?volumes=1"
  call DELETE "/registries/$regid"
  want 204 "delete the registry"
}
REASON=""
if registry_check; then
  echo "    pulled and deployed $REG_IMG with the saved login"
else
  soft_fail "private registry: $REASON"
fi
docker rm -f -v "$REG" >/dev/null 2>&1 || true

step "external project started by hand: listed, stop/start through the API"
cat >"$EXT/compose.yaml" <<'EOF'
services:
  app:
    image: busybox:latest
    init: true
    command: ["sh", "-c", "trap 'exit 0' TERM && while :; do sleep 1; done"]
    volumes:
      - ./x:/x
EOF
docker compose -p "$EXTP" -f "$EXT/compose.yaml" up -d --quiet-pull >/dev/null 2>&1 || fail "docker compose up of $EXTP on the runner"
EXT_CID="$(cid "$EXTP")"
[ "$(wc -w <<<"$EXT_CID")" = 1 ] || fail "$EXTP has $(wc -w <<<"$EXT_CID") containers"
call GET /hosts/local/stacks
want 200 "stack list"
jq -e --arg p "$EXTP" --arg d "$EXT" 'any(.external[]; .project == $p and .workingDir == $d and .protected == false)' <<<"$BODY" >/dev/null \
  || fail "$EXTP is not listed as external with its folder: $(jq -c .external <<<"$BODY")"
MAXT=60 call POST "/hosts/local/external-stacks/$EXTP/stop"
want 200 "stop $EXTP"
[ "$(state "$EXT_CID")" = exited ] || fail "$EXTP after stop: $(state "$EXT_CID")"
MAXT=60 call POST "/hosts/local/external-stacks/$EXTP/start"
want 200 "start $EXTP"
[ "$(state "$EXT_CID")" = running ] || fail "$EXTP after start: $(state "$EXT_CID")"

step "adopt $EXTP: the preview reads the file on the host and makes ./x absolute; no duplicate containers"
MAXT=60 call POST "/hosts/local/external-stacks/$EXTP/adopt-preview"
want 200 "adopt preview"
[ "$(jq -r .source <<<"$BODY")" = host ] || fail "adopt preview source: $(jq -c '{source, warnings, unreadable}' <<<"$BODY")"
jq -r .compose <<<"$BODY" >"$WORK/adopt.yaml"
grep -qF -- "- $EXT/x:/x" "$WORK/adopt.yaml" || fail "./x was not rewritten to $EXT/x: $(cat "$WORK/adopt.yaml")"
[ -z "$(docker ps -aq --filter label=boxship.helper=volume-browse)" ] || fail "helper containers were left behind"
create_stack "$EXTP" "$WORK/adopt.yaml" "$(jq -r .env <<<"$BODY")" true
want 201 "adopt $EXTP"
stack_op POST "/hosts/local/stacks/$EXTP/deploy"
after="$(cid "$EXTP")"
[ "$(wc -w <<<"$after")" = 1 ] || fail "$EXTP has $(wc -w <<<"$after") containers after Adopt, want 1"
if [ "$after" = "$EXT_CID" ]; then echo "    same container kept"; else echo "    container recreated (its settings differed); still one"; fi
call GET /hosts/local/stacks
jq -e --arg p "$EXTP" 'any(.stacks[]; .name == $p) and (any(.external[]; .project == $p) | not)' <<<"$BODY" >/dev/null \
  || fail "$EXTP is not a BoxShip stack after Adopt"

step "self-protection: BoxShip's own project cannot be stopped, removed, adopted or taken"
call GET /hosts/local/stacks
jq -e --arg p "$SELF" 'any(.external[]; .project == $p and .protected == true)' <<<"$BODY" >/dev/null \
  || fail "the server's project is not listed as protected: $(jq -c .external <<<"$BODY")"
call POST "/hosts/local/external-stacks/$SELF/stop"
want 409 "stop of BoxShip's project"
call DELETE "/hosts/local/external-stacks/$SELF"
want 409 "remove of BoxShip's project"
call POST "/hosts/local/external-stacks/$SELF/adopt-preview"
want 409 "adopt of BoxShip's project"
create_stack "$SELF" "$WORK/web.yaml" ""
want 409 "a stack named like BoxShip's project"
[ "$(state "$SERVER")" = running ] || fail "the server is no longer running"

step "agent host with its stacks folder: deploy there, files in the agent's folder"
start_agent "$AGENT" "$AGENTDATA" -e "BOXSHIP_STACKS_DIR=$AGENTSTACKS" -v "$AGENTSTACKS:$AGENTSTACKS"
AH="$AGENT_HOST"
[ "$(stat -c %u "$AGENTSTACKS")" = "$PUID" ] || fail "the agent's stacks folder is owned by $(stat -c %u "$AGENTSTACKS")"
ok=""
for _ in $(seq 1 15); do
  call GET "/hosts/$AH/stacks"
  jq -e --arg d "$AGENTSTACKS" '.runner.enabled == true and .runner.dir == $d' <<<"$BODY" >/dev/null 2>&1 && { ok=1; break; }
  sleep 1
done
[ -n "$ok" ] || fail "agent runner: $(jq -c .runner <<<"$BODY")"
# shellcheck disable=SC2016 # a literal ${GREETING} in the file
sed 's/GREETING: \${GREETING}/GREETING: agent/' "$WORK/web.yaml" >"$WORK/agentweb.yaml"
STACK_HOST="$AH" create_stack "$AGENTP" "$WORK/agentweb.yaml" ""
want 201 "create $AGENTP on the agent host"
stack_op POST "/hosts/$AH/stacks/$AGENTP/deploy"
acid="$(cid "$AGENTP")"
[ "$(wc -w <<<"$acid")" = 1 ] || fail "$AGENTP has $(wc -w <<<"$acid") containers"
[ "$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$acid")" = "$AGENTSTACKS/$AGENTP" ] \
  || fail "the agent's stack is not in its folder"
for _ in $(seq 1 20); do [ "$(as_root cat "$AGENTSTACKS/$AGENTP/data/hello" 2>/dev/null)" = agent ] && break; sleep 0.5; done
[ "$(as_root cat "$AGENTSTACKS/$AGENTP/data/hello")" = agent ] || fail "data/hello of the agent's stack is not on the host"
[ "$(as_root stat -c '%u %a' "$AGENTSTACKS/$AGENTP/compose.yaml")" = "$PUID 600" ] || fail "the agent's compose.yaml is not PUID's with mode 600"
as_root test ! -e "$STACKS/$AGENTP" || fail "the agent's stack was written to the server's folder"
stack_op DELETE "/hosts/$AH/stacks/$AGENTP?volumes=1"
[ -z "$(cid "$AGENTP")" ] || fail "$AGENTP containers left after removal"

step "a second agent without the stacks mount reports stacks unavailable, with the line to add"
start_agent "$AGENT2" "$AGENTDATA2"
AH2="$AGENT_HOST"
reason=""
for _ in $(seq 1 20); do
  call GET "/hosts/$AH2/stacks"
  reason="$(jq -r 'if .runner.enabled then "" else .runner.reason end' <<<"$BODY" 2>/dev/null || true)"
  grep -qF "/opt/boxship/stacks:/opt/boxship/stacks" <<<"$reason" && break
  sleep 1
done
grep -qF "/opt/boxship/stacks:/opt/boxship/stacks" <<<"$reason" || fail "no mount reason for the second agent: $(jq -c .runner <<<"$BODY")"
echo "    $reason"
call DELETE "/hosts/$AH2"
want 204 "remove the second agent's host"
docker rm -fv "$AGENT2" >/dev/null

step "remove $WEB with volumes: containers and named volume gone, compose.yaml and .env gone, data/ kept and listed"
stack_op DELETE "/hosts/local/stacks/$WEB?volumes=1"
jq -se --arg d "$STACKS/$WEB/data" 'last | .kept // [] | index($d) != null' "$WORK/op.ndjson" >/dev/null \
  || fail "the removal did not list the kept data folder: $(tail -n 1 "$WORK/op.ndjson")"
[ -z "$(cid "$WEB")" ] || fail "$WEB containers left after removal"
[ -z "$(docker volume ls -q --filter "label=com.docker.compose.project=$WEB")" ] || fail "$WEB's named volume is left after removal with volumes"
as_root test ! -e "$STACKS/$WEB/compose.yaml" || fail "compose.yaml is left"
as_root test ! -e "$STACKS/$WEB/.env" || fail ".env is left"
[ "$(as_root cat "$STACKS/$WEB/data/hello")" = bye ] || fail "the data folder was not kept"
call GET "/hosts/local/stacks/$WEB"
want 404 "the removed stack"

step "template stack from the built-in list (fetched once from GitHub), reviewed, not deployed"
call GET /templates
want 200 "templates"
TPL_ID="$(jq -r '[.templates[] | select(.type == "stack" and .title == "WordPress with MariaDB")][0].id // empty' <<<"$BODY")"
[ -n "$TPL_ID" ] || fail "the built-in WordPress stack template is not listed"
jq -e 'any(.templates[]; .type == "container" and .title == "Nginx")' <<<"$BODY" >/dev/null || fail "the built-in container templates are not listed"
MAXT=60 jcall POST "/hosts/local/templates/$TPL_ID/stack" "$(jq -nc --arg n "$TPLP" --arg p "$(free_port)" \
  '{name:$n, env:{DB_PASSWORD:"smoke-db", DB_ROOT_PASSWORD:"smoke-root", WP_PORT:$p}}')"
if [ "$CODE" = 201 ]; then
  jq -e '.sourceKind == "git" and .deployedAt == null and (.compose | test("wordpress"))' <<<"$BODY" >/dev/null \
    || fail "template stack: $(jq -c '{sourceKind, sourceRef, deployedAt}' <<<"$BODY")"
  jq -e '.env | test("DB_PASSWORD=")' <<<"$BODY" >/dev/null || fail "the template's .env lacks DB_PASSWORD"
  [ -z "$(cid "$TPLP")" ] || fail "the template stack was deployed"
  jq -c '{name:.name, compose:.compose, env:.env}' <<<"$BODY" >"$WORK/tpl.json"
  call POST /hosts/local/stacks/validate -H 'Content-Type: application/json' --data-binary "@$WORK/tpl.json"
  want 200 "validate the template stack"
  [ "$(jq '.errors | length' <<<"$BODY")" = 0 ] || fail "the template stack has errors: $(jq -c .errors <<<"$BODY")"
  stack_op DELETE "/hosts/local/stacks/$TPLP"
elif [ "$CODE" = 502 ]; then
  soft_fail "template fetch from GitHub: $BODY"
else
  fail "stack from template returned $CODE: $BODY"
fi

if [ "${#SOFT_FAILS[@]}" -gt 0 ]; then
  echo "--- ${#SOFT_FAILS[@]} soft check(s) failed (not counted as failures):" >&2
  printf '  - %s\n' "${SOFT_FAILS[@]}" >&2
fi
echo "stacks smoke test passed"
