#!/usr/bin/env bash
# Image updates and self-update smoke test on a real engine (Milestone 6).
# A local registry (registry:2 on 127.0.0.1, which the engine treats as
# insecure, so plain HTTP works) publishes versions of a tiny test image and
# of BoxShip itself; "publishing" a version moves the registry's
# :latest manifest with the registry API, so nothing on the engine changes
# until BoxShip pulls. BoxShip runs under `docker compose` as PUID
# with the hardened flags and the stacks and /proc mounts of
# docker-compose.yaml. Covers: the checker, a container update, the
# automatic rollback to the same container, a manual rollback, the rollback
# tag, a stack with `pull_policy: always` (the no-pull redeploy) and a
# one-shot service, Update all, recovery after the server is killed during
# an update, a server installed by digest (image: name@sha256:...) that is
# then switched to the tag, its own update (the image it was installed from
# goes; and a broken release), and agents.
# Usage: scripts/docker-smoke-updates.sh IMAGE   (e.g. boxship:ci)
# Needs docker with the compose plugin, curl, jq, openssl and python3 (all on
# GitHub's ubuntu runners). Network use: busybox and registry:2 from Docker
# Hub; one soft check reads Docker Hub's rate-limit headers.
# Everything it creates is named after $PREFIX (or recorded by ID while it
# runs) and removed again by exact name or ID.
set -euo pipefail

IMAGE="${1:?usage: docker-smoke-updates.sh IMAGE}"
PREFIX="boxship-upd-smoke-$$"
# Outside /tmp: the server's stacks folder is mounted at its host path.
WORK="$(mktemp -d /var/tmp/boxship-upd-smoke.XXXXXX)"
chmod 755 "$WORK"
STACKS="$WORK/stacks"
DPDIR="$WORK/dp" # the server's compose project folder (./data is its /data)

NET="${PREFIX}-net"
REGC="${PREFIX}-registry"
SERVER="${PREFIX}-server"
PROJECT="${PREFIX}dp"      # the server's compose project
APPC="${PREFIX}-app"       # the container that is updated
KEEP="${PREFIX}-keep"      # runs v1 by image ID (keeps it in use)
ALLA="${PREFIX}-all-a"     # Update all: first item (fails)
ALLB="${PREFIX}-all-b"     # Update all: skipped
HUBC="${PREFIX}-hub"       # a Docker Hub image (soft check)
STACKP="${PREFIX}stack"    # a BoxShip stack
CPROJ="${PREFIX}capp"      # a compose project started by hand (not a BoxShip stack)
CAPPC="${PREFIX}-capp"     # its container, updated like any container
AGENT1="${PREFIX}-agent1"
AGENT2="${PREFIX}-agent2"
AGENTVOL1="${PREFIX}-agentdata1"
AGENTVOL2="${PREFIX}-agentdata2"
CONTAINERS=("$APPC" "$KEEP" "$ALLA" "$ALLB" "$HUBC" "$AGENT1" "$AGENT2")
IMAGE_IDS=()  # every image this test built or pulled (removed by ID)
TAGS=()       # every local tag this test made or caused (removed by name)
PULLED=()     # public images this test pulled
SOFT_FAILS=()

PUID=1234
PGID=2345
PASSWORD="$(openssl rand -hex 16)"
free_port() { python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])'; }
RPORT="$(free_port)"
REG="127.0.0.1:${RPORT}"
APP="$REG/$PREFIX/app"         # the test image
CAPP="$REG/$PREFIX/composeapp" # the same versions, for the compose project
SAPP="$REG/$PREFIX/stackapp"   # the same versions, for the stack
DP="$REG/$PREFIX/boxship" # BoxShip versions
PORT="$(free_port)"
BASE="http://127.0.0.1:${PORT}"
JAR="$WORK/admin.jar"
CSRF=""
ACCEPT='application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json'

as_root() { docker run --rm --network none -v "$WORK:$WORK" busybox:latest "$@"; }
compose() { docker compose -p "$PROJECT" -f "$DPDIR/docker-compose.yaml" "$@"; }
capp_compose() { docker compose -p "$CPROJ" -f "$WORK/capp/docker-compose.yaml" "$@"; }

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    for c in "$SERVER" "$AGENT1" "$AGENT2"; do
      echo "--- updates smoke test failed (exit $status); logs of $c:" >&2
      docker logs --tail 200 "$c" >&2 2>&1 || true
    done
    docker ps -a >&2 || true
  fi
  # Updater helpers of this run: they target our containers only.
  for id in $(docker ps -aq --filter label=boxship.helper=self-update 2>/dev/null); do
    target="$(docker inspect -f '{{index .Config.Labels "boxship.update.target"}}' "$id" 2>/dev/null || true)"
    tname="$(docker inspect -f '{{.Name}}' "$target" 2>/dev/null || true)"
    case "$tname" in "/$PREFIX"*) docker rm -fv "$id" >/dev/null 2>&1 || true ;; esac
  done
  if [ -f "$DPDIR/docker-compose.yaml" ]; then compose down -v --remove-orphans >/dev/null 2>&1 || true; fi
  if [ -f "$WORK/capp/docker-compose.yaml" ]; then capp_compose down -v --remove-orphans >/dev/null 2>&1 || true; fi
  for p in "$STACKP" "$PROJECT" "$CPROJ"; do
    # shellcheck disable=SC2046
    docker rm -fv $(docker ps -aq --filter "label=com.docker.compose.project=$p") >/dev/null 2>&1 || true
    # shellcheck disable=SC2046
    docker network rm $(docker network ls -q --filter "label=com.docker.compose.project=$p") >/dev/null 2>&1 || true
  done
  # Old containers a failed run may have left (<name>-bs-old-…).
  for id in $(docker ps -aq --filter "name=^${PREFIX}" 2>/dev/null); do docker rm -fv "$id" >/dev/null 2>&1 || true; done
  docker rm -f -v "${CONTAINERS[@]}" "$SERVER" "$REGC" >/dev/null 2>&1 || true
  docker volume rm -f "$AGENTVOL1" "$AGENTVOL2" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  # Rollback tags this run created, while they name one of its images.
  for t in "boxship-rollback:c.$APPC" "boxship-rollback:c.$ALLA" "boxship-rollback:s.$STACKP.app" \
    "boxship-rollback:s.$STACKP.migrate" boxship-rollback:server boxship-rollback:agent; do
    id="$(docker image inspect -f '{{.Id}}' "$t" 2>/dev/null || true)"
    for own in "${IMAGE_IDS[@]}"; do
      if [ -n "$id" ] && [ "$id" = "$own" ]; then docker rmi "$t" >/dev/null 2>&1 || true; fi
    done
  done
  for t in "${TAGS[@]}"; do docker rmi "$t" >/dev/null 2>&1 || true; done
  for id in "${IMAGE_IDS[@]}"; do docker rmi -f "$id" >/dev/null 2>&1 || true; done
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
# (and $CSRF unless GET). Sets CODE (000 when curl failed), BODY and the
# response headers in $WORK/headers. MAXT is the time limit (default 30 s).
call() {
  local method="$1" path="$2"
  shift 2
  local args=(-X "$method")
  [ "$method" = GET ] || args+=(-H "X-CSRF-Token: $CSRF")
  rm -f "$WORK/body" "$WORK/headers"
  CODE="$(curl --max-time "${MAXT:-30}" -sS -b "$JAR" -c "$JAR" -H 'X-Requested-With: boxship' \
    -D "$WORK/headers" -o "$WORK/body" -w '%{http_code}' "${args[@]}" "$@" "$BASE/api$path" 2>/dev/null || true)"
  BODY="$(cat "$WORK/body" 2>/dev/null || true)"
}
jcall() { call "$1" "$2" -H 'Content-Type: application/json' --data-binary "$3"; }
want() { [ "$CODE" = "$1" ] || fail "$2 returned $CODE, want $1: $BODY"; }

state() { docker inspect -f '{{.State.Status}}' "$1" 2>/dev/null || echo missing; }
cid() { docker inspect -f '{{.Id}}' "$1" 2>/dev/null || true; }
runs() { docker inspect -f '{{.Image}}' "$1" 2>/dev/null || true; }
img_id() { docker image inspect -f '{{.Id}}' "$1" 2>/dev/null || true; }
health() { docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{end}}' "$1" 2>/dev/null || true; }
uid_of() { docker exec "$1" cat /proc/1/status | awk '/^Uid:/ {print $2}'; }
capeff_of() { docker exec "$1" cat /proc/1/status | awk '/^CapEff:/ {print $2}'; }
no_old() {
  local left
  left="$(docker ps -a --format '{{.Names}}' | grep -F -- '-bs-old-' | grep -F -- "$PREFIX" || true)"
  [ -z "$left" ] || fail "old containers left: $left"
}
record_image() { local id; id="$(img_id "$1")"; [ -z "$id" ] || IMAGE_IDS+=("$id"); }

pull_public() {
  if ! docker image inspect "$1" >/dev/null 2>&1; then
    docker pull -q "$1" >/dev/null || return 1
    PULLED+=("$1")
  fi
}

# reg_digest REPO TAG: the digest the registry has for REPO:TAG (REPO
# without the registry address).
reg_digest() {
  curl -fsS -I -H "Accept: $ACCEPT" "http://$REG/v2/$1/manifests/$2" | tr -d '\r' |
    awk 'tolower($1) == "docker-content-digest:" {print $2}'
}
# reg_tag REPO FROM TO: points REPO:TO in the registry at REPO:FROM (the
# same manifest bytes, so the same digest). Nothing on the engine changes.
reg_tag() {
  local ct
  ct="$(curl -fsS -H "Accept: $ACCEPT" -o "$WORK/manifest" -w '%{content_type}' "http://$REG/v2/$1/manifests/$2")"
  curl -fsS -X PUT -H "Content-Type: $ct" --data-binary @"$WORK/manifest" "http://$REG/v2/$1/manifests/$3" >/dev/null
  [ "$(reg_digest "$1" "$3")" = "$(reg_digest "$1" "$2")" ] || fail "the registry's $1:$3 is not $2"
}
reg_latest() { reg_tag "$1" "$2" latest; }

# wait_job ID [SECONDS]: polls the job until it ends (the server may be
# restarting meanwhile); sets JOB (the job JSON) and JOB_STATUS.
wait_job() {
  local id="$1" limit="${2:-300}"
  for _ in $(seq 1 "$limit"); do
    call GET "/updates/jobs/$id"
    if [ "$CODE" = 200 ]; then
      JOB="$BODY"
      JOB_STATUS="$(jq -r .status <<<"$JOB")"
      case "$JOB_STATUS" in done | failed | rolled-back | interrupted) return 0 ;; esac
    fi
    sleep 1
  done
  fail "job $id did not end within ${limit}s: $BODY"
}
job_steps() { jq -r '.steps[] | "    [\(.level)] \(.text)"' <<<"$JOB" | tail -n 25; }
expect_job() {
  [ "$JOB_STATUS" = "$1" ] || { job_steps >&2; fail "$2: job $JOB_STATUS (error: $(jq -r .error <<<"$JOB")), want $1"; }
}
start_job() {
  if [ -n "${3:-}" ]; then jcall POST "$1" "$3"; else call POST "$1"; fi
  want 202 "$2"
  JOB_ID="$(jq -r .jobId <<<"$BODY")"
}

# targets_of NAME: the local update row(s) whose containers include NAME.
row_of() { jq -c --arg n "$1" '[.targets[] | select(any(.containers[]; .name == $n))] | first // empty' <<<"$BODY"; }

# check_until NAME JQ WHAT: Check now on the local host (once a minute at
# most: a 429 is waited out) until the row of container NAME satisfies JQ.
check_until() {
  local name="$1" cond="$2" what="$3" next=0 row=""
  for _ in $(seq 1 200); do
    if [ "$(date +%s)" -ge "$next" ]; then
      call POST /hosts/local/updates/check
      case "$CODE" in
        202) next=$(($(date +%s) + 61)) ;;
        429)
          ra="$(awk 'tolower($1) == "retry-after:" {print $2}' "$WORK/headers" | tr -d '\r')"
          next=$(($(date +%s) + ${ra:-10})) ;;
        *) fail "check now: $CODE $BODY" ;;
      esac
    fi
    call GET /hosts/local/updates
    want 200 "update status"
    row="$(row_of "$name")"
    if [ -n "$row" ] && jq -e "$cond" <<<"$row" >/dev/null; then
      return 0
    fi
    sleep 1
  done
  fail "$what: the row of $name is ${row:-missing}"
}

wait_health() {
  for _ in $(seq 1 "${1:-90}"); do
    curl --max-time 3 -fsS "$BASE/api/health" >/dev/null 2>&1 && return 0
    sleep 1
  done
  fail "the server is not healthy"
}
wait_container_health() { # NAME
  for _ in $(seq 1 30); do [ "$(health "$1")" = healthy ] && return 0; sleep 1; done
  fail "$1 is not healthy: $(health "$1") ($(state "$1"))"
}

HARDEN=(--read-only --tmpfs /tmp --security-opt no-new-privileges:true
  --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID
  -e PUID="$PUID" -e PGID="$PGID" -v /var/run/docker.sock:/var/run/docker.sock)

host_field() {
  call GET /hosts
  [ "$CODE" = 200 ] || return 1
  jq -r --arg h "$1" ".[] | select(.id == \$h) | $2" <<<"$BODY"
}
wait_agent() { # HOST CONTAINER
  for _ in $(seq 1 90); do
    [ "$(host_field "$1" .status)" = online ] && [ "$(host_field "$1" '.selfContainerId // empty')" = "$(cid "$2")" ] && return 0
    sleep 1
  done
  fail "agent $2 is not online with its container: $(host_field "$1" .)"
}

# ---------------------------------------------------------------------------

step "start a local registry; publish app v1, v2, v3 (failing health check) and v4 (health check never ends its start period)"
pull_public busybox:latest
pull_public registry:2
docker network create "$NET" >/dev/null
docker run -d --name "$REGC" -p "127.0.0.1:${RPORT}:5000" registry:2 >/dev/null
for _ in $(seq 1 30); do curl -fsS "http://$REG/v2/" >/dev/null 2>&1 && break; sleep 1; done
curl -fsS "http://$REG/v2/" >/dev/null || fail "the registry does not answer"
mkdir -p "$WORK/ctx" "$STACKS" "$DPDIR"
for v in 1 2 3 4; do
  check='["true"]'
  opts="--interval=2s --timeout=2s --retries=2"
  [ "$v" = 3 ] && check='["false"]'
  [ "$v" = 4 ] && opts="--interval=300s --timeout=2s --start-period=600s"
  cat >"$WORK/ctx/Dockerfile" <<EOF
FROM busybox:latest
RUN echo v$v > /version
HEALTHCHECK $opts CMD $check
CMD ["sh", "-c", "trap 'exit 0' TERM; while :; do sleep 1; done"]
EOF
  docker build -q -t "$APP:v$v" "$WORK/ctx" >/dev/null
  record_image "$APP:v$v"
  docker tag "$APP:v$v" "$SAPP:v$v"
  docker tag "$APP:v$v" "$CAPP:v$v"
  docker push -q "$APP:v$v" >/dev/null
  docker push -q "$SAPP:v$v" >/dev/null
  docker push -q "$CAPP:v$v" >/dev/null
  docker rmi "$APP:v$v" "$SAPP:v$v" "$CAPP:v$v" >/dev/null
done
D1="$(reg_digest "$PREFIX/app" v1)"
D2="$(reg_digest "$PREFIX/app" v2)"
D3="$(reg_digest "$PREFIX/app" v3)"
D4="$(reg_digest "$PREFIX/app" v4)"
for d in "$D1" "$D2" "$D3" "$D4"; do [[ "$d" =~ ^sha256:[0-9a-f]{64}$ ]] || fail "registry digest '$d'"; done
reg_latest "$PREFIX/app" v1
TAGS+=("$APP:latest" "$SAPP:latest" "$CAPP:latest" "$DP:latest" "$DP:old")

step "derive BoxShip 9.9.8, 9.9.9 and a broken 9.9.10 from $IMAGE and publish them"
for v in 9.9.8 9.9.9 9.9.10; do
  {
    echo "FROM $IMAGE"
    echo "LABEL org.opencontainers.image.version=$v"
    if [ "$v" = 9.9.10 ]; then
      # Starts, but its health check fails: the update must roll back.
      echo 'HEALTHCHECK --interval=2s --timeout=2s --retries=1 CMD ["false"]'
      echo 'ENTRYPOINT ["sleep"]'
      echo 'CMD ["600"]'
    fi
  } >"$WORK/ctx/Dockerfile"
  docker build -q -t "$DP:$v" "$WORK/ctx" >/dev/null
  record_image "$DP:$v"
  docker push -q "$DP:$v" >/dev/null
  docker rmi "$DP:$v" >/dev/null
done
DP998="$(reg_digest "$PREFIX/boxship" 9.9.8)"
DP999="$(reg_digest "$PREFIX/boxship" 9.9.9)"
DP9910="$(reg_digest "$PREFIX/boxship" 9.9.10)"
reg_latest "$PREFIX/boxship" 9.9.8
reg_tag "$PREFIX/boxship" 9.9.8 old # the agents' tag

step "start BoxShip 9.9.8, installed by digest, with docker compose as PUID $PUID, hardened, with the stacks and /proc mounts (port $PORT)"
write_compose() { # IMAGE
  cat >"$DPDIR/docker-compose.yaml" <<EOF
services:
  boxship:
    image: $1
    container_name: $SERVER
    restart: unless-stopped
    ports:
      - "127.0.0.1:$PORT:8080"
    env_file: .env
    volumes:
      - ./data:/data
      - /var/run/docker.sock:/var/run/docker.sock
      - $STACKS:$STACKS
      - /proc:/host/proc:ro
    read_only: true
    tmpfs: [/tmp]
    security_opt: [no-new-privileges:true]
    cap_drop: [ALL]
    cap_add: [CHOWN, SETUID, SETGID]
    networks: [smoke]
networks:
  smoke:
    name: $NET
    external: true
EOF
}
write_compose "$DP@$DP998"
printf 'PUID=%s\nPGID=%s\nBOXSHIP_ADMIN_USERNAME=smoke\nBOXSHIP_ADMIN_PASSWORD=%s\nBOXSHIP_STACKS_DIR=%s\n' "$PUID" "$PGID" "$PASSWORD" "$STACKS" >"$DPDIR/.env"
compose_up() { compose up -d --quiet-pull >"$WORK/compose.log" 2>&1 || { cat "$WORK/compose.log" >&2; fail "docker compose up -d"; }; }
compose_up
BOXSHIP_V998="$(img_id "$DP@$DP998")"
IMAGE_IDS+=("$BOXSHIP_V998")
wait_health
rm -f "$JAR"
CODE="$(curl --max-time 30 -sS -c "$JAR" -H 'X-Requested-With: boxship' -H 'Content-Type: application/json' \
  -o "$WORK/body" -w '%{http_code}' -X POST --data-binary "$(jq -nc --arg p "$PASSWORD" '{username:"smoke", password:$p}')" \
  "$BASE/api/auth/login" || true)"
BODY="$(cat "$WORK/body")"
want 200 "admin sign-in"
CSRF="$(jq -r .csrfToken <<<"$BODY")"
# Short health waits; scheduled checks off (Check now still works).
jcall PUT /settings/server '{"updatesCheckEnabled":false,"updatesHealthSeconds":30,"updatesStableSeconds":5,"selfUpdateHealthSeconds":30,"updatesKeepRollbackDays":7}'
want 200 "update settings"

step "the server runs as PUID $PUID with no capabilities"
[ "$(uid_of "$SERVER")" = "$PUID" ] || fail "server PID 1 is not uid $PUID"
[ "$(capeff_of "$SERVER")" = "0000000000000000" ] || fail "server PID 1 kept capabilities"

step "installed by digest: the server says why it cannot update itself, refuses to, and compose leaves it alone"
PINNED_SERVER="$(cid "$SERVER")"
[ "$(docker inspect -f '{{.Config.Image}}' "$SERVER")" = "$DP@$DP998" ] || fail "the server was not started by digest"
[ "$(runs "$SERVER")" = "$BOXSHIP_V998" ] || fail "the server runs $(runs "$SERVER"), want 9.9.8 $BOXSHIP_V998"
call GET /system/update
want 200 "self-update status of a server installed by digest"
jq -e '.supported == false and (.reason | contains("digest")) and (.available == null)' <<<"$BODY" >/dev/null ||
  fail "self-update status, installed by digest: $(jq -c '{supported, reason, current, available}' <<<"$BODY")"
jcall POST /system/update "{\"digest\":\"$DP999\"}"
want 409 "a self-update of a server installed by digest"
[[ "$BODY" == *digest* ]] || fail "the refusal does not say why: $BODY"
compose_up
[ "$(cid "$SERVER")" = "$PINNED_SERVER" ] || { cat "$WORK/compose.log" >&2; fail "docker compose recreated the server installed by digest"; }

step "switched to $DP:latest (the same image): the same data, and the sign-in still works"
write_compose "$DP:latest"
compose_up
wait_health
[ "$(cid "$SERVER")" != "$PINNED_SERVER" ] || fail "docker compose did not switch the server to the tag"
[ "$(runs "$SERVER")" = "$BOXSHIP_V998" ] || fail "the tag is another image: $(runs "$SERVER"), want $BOXSHIP_V998"
call GET /settings/server
want 200 "the settings after the switch"
jq -e '.values.selfUpdateHealthSeconds == 30' <<<"$BODY" >/dev/null || fail "the settings are gone after the switch"

step "self-update is available here: compose-started container, socket mounted, image from a registry (9.9.8's digest)"
call GET /system/update
want 200 "self-update status"
jq -e --arg d "$DP998" '.supported == true and .current.digest == $d' <<<"$BODY" >/dev/null ||
  fail "self-update status: $(jq -c '{supported, reason, current}' <<<"$BODY")"

step "the checker sees v2 for $APPC, which runs v1"
docker pull -q "$APP:latest" >/dev/null
V1="$(img_id "$APP:latest")"
IMAGE_IDS+=("$V1")
docker run -d --name "$APPC" "$APP:latest" >/dev/null
docker run -d --name "$KEEP" "$V1" >/dev/null # by image ID: never checked, keeps v1 in use
wait_container_health "$APPC"
reg_latest "$PREFIX/app" v2
check_until "$APPC" "(.status == \"available\") and (.remoteDigest == \"$D2\") and (.imageId == \"$V1\")" "check for v2"

step "update $APPC to v2: pulled by digest, healthy, v1 kept as boxship-rollback:c.$APPC"
start_job "/hosts/local/containers/$APPC/update" "update to v2" "{\"digest\":\"$D2\"}"
wait_job "$JOB_ID"
expect_job "done" "update to v2"
V2="$(img_id "$APP@$D2")"
IMAGE_IDS+=("$V2")
[ -n "$V2" ] && [ "$V2" != "$V1" ] || fail "v2 was not pulled by digest"
[ "$(runs "$APPC")" = "$V2" ] || fail "$APPC runs $(runs "$APPC"), want v2 $V2"
[ "$(state "$APPC")" = running ] || fail "$APPC is $(state "$APPC")"
wait_container_health "$APPC"
[ "$(img_id "$APP:latest")" = "$V2" ] || fail "$APP:latest is not v2"
[ "$(img_id "boxship-rollback:c.$APPC")" = "$V1" ] || fail "the rollback tag does not name v1"
APP_ID2="$(cid "$APPC")"
no_old

step "update $APPC to v3 (failing health check): rolled back, the same container runs v2 again"
reg_latest "$PREFIX/app" v3
start_job "/hosts/local/containers/$APPC/update" "update to v3" "{\"digest\":\"$D3\"}"
wait_job "$JOB_ID"
expect_job rolled-back "update to v3"
[ "$(cid "$APPC")" = "$APP_ID2" ] || fail "$APPC is a different container after the rollback: $(cid "$APPC"), want $APP_ID2"
[ "$(runs "$APPC")" = "$V2" ] || fail "$APPC runs $(runs "$APPC") after the rollback, want v2"
[ "$(state "$APPC")" = running ] || fail "$APPC is $(state "$APPC") after the rollback"
[ "$(img_id "$APP:latest")" = "$V2" ] || fail "$APP:latest is not back on v2"
record_image "$APP@$D3"
no_old

step "manual rollback of $APPC to v1: v2 is hidden, the rollback tag is removed, v1 (in use) stays"
start_job "/hosts/local/containers/$APPC/rollback" "manual rollback"
wait_job "$JOB_ID"
expect_job "done" "manual rollback"
[ "$(runs "$APPC")" = "$V1" ] || fail "$APPC runs $(runs "$APPC") after the manual rollback, want v1"
[ "$(img_id "$APP:latest")" = "$V1" ] || fail "$APP:latest is not back on v1"
jq -e '[.steps[].text] | any(test("hidden"))' <<<"$JOB" >/dev/null || { job_steps >&2; fail "the rolled-back version was not hidden"; }
[ -z "$(img_id "boxship-rollback:c.$APPC")" ] || fail "the rollback tag is still there after the manual rollback"
[ -n "$(img_id "$V1")" ] && [ "$(state "$KEEP")" = running ] || fail "v1 was removed while in use"
no_old

step "forget a kept rollback: its tag goes, the image another container uses stays"
reg_latest "$PREFIX/app" v2
start_job "/hosts/local/containers/$APPC/update" "update to v2 again" "{\"digest\":\"$D2\"}"
wait_job "$JOB_ID"
expect_job "done" "update to v2 again"
[ "$(img_id "boxship-rollback:c.$APPC")" = "$V1" ] || fail "no rollback tag after the second update"
call DELETE "/hosts/local/containers/$APPC/rollback"
want 204 "forget the rollback"
[ -n "$(img_id "$V1")" ] || fail "forgetting the rollback removed v1, which $KEEP uses"
[ "$(state "$KEEP")" = running ] || fail "$KEEP is $(state "$KEEP")"
if [ -n "$(img_id "boxship-rollback:c.$APPC")" ]; then
  # The engine refuses to untag the last tag of an image a container uses
  # (classic image store); the image is kept either way.
  echo "    the engine kept the tag of the in-use image (it refuses to untag it)"
fi
call DELETE "/hosts/local/containers/$APPC/rollback"
want 404 "forget a rollback twice"

step "a container started with docker compose: after its update, docker compose up -d changes nothing"
reg_latest "$PREFIX/composeapp" v1
mkdir -p "$WORK/capp"
cat >"$WORK/capp/docker-compose.yaml" <<EOF
services:
  app:
    image: $CAPP:latest
    container_name: $CAPPC
    restart: unless-stopped
    environment:
      GREETING: hello
    volumes:
      - data:/data
    networks: [front, back]
networks:
  front:
  back:
volumes:
  data:
EOF
capp_compose up -d --quiet-pull >"$WORK/capp.log" 2>&1 || { cat "$WORK/capp.log" >&2; fail "docker compose up -d (compose app)"; }
record_image "$CAPP:latest"
wait_container_health "$CAPPC"
CAPP_V1_CID="$(cid "$CAPPC")"
capp_compose up -d >"$WORK/capp.log" 2>&1
[ "$(cid "$CAPPC")" = "$CAPP_V1_CID" ] || { cat "$WORK/capp.log" >&2; fail "docker compose recreated the untouched compose app"; }
reg_latest "$PREFIX/composeapp" v2
check_until "$CAPPC" "(.status == \"available\") and (.remoteDigest == \"$D2\")" "check for compose app v2"
start_job "/hosts/local/containers/$CAPPC/update" "update the compose app" "{\"digest\":\"$D2\"}"
wait_job "$JOB_ID"
expect_job "done" "update the compose app"
record_image "$CAPP:latest"
CAPP_V2_CID="$(cid "$CAPPC")"
[ "$CAPP_V2_CID" != "$CAPP_V1_CID" ] || fail "the compose app was not recreated by the update"
capp_compose up -d >"$WORK/capp.log" 2>&1 || { cat "$WORK/capp.log" >&2; fail "docker compose up -d after the update"; }
if [ "$(cid "$CAPPC")" != "$CAPP_V2_CID" ]; then
  cat "$WORK/capp.log" >&2
  fail "docker compose recreated the container BoxShip updated"
fi
start_job "/hosts/local/containers/$CAPPC/rollback" "roll the compose app back"
wait_job "$JOB_ID"
expect_job "done" "roll the compose app back"
CAPP_V1B_CID="$(cid "$CAPPC")"
capp_compose up -d >"$WORK/capp.log" 2>&1 || { cat "$WORK/capp.log" >&2; fail "docker compose up -d after the rollback"; }
if [ "$(cid "$CAPPC")" != "$CAPP_V1B_CID" ]; then
  cat "$WORK/capp.log" >&2
  fail "docker compose recreated the container BoxShip rolled back"
fi
capp_compose down -v --remove-orphans >/dev/null 2>&1 || true
docker rmi "boxship-rollback:c.$CAPPC" >/dev/null 2>&1 || true

step "stack $STACKP (pull_policy: always, a one-shot service on the same image): the update redeploys without pulling"
reg_latest "$PREFIX/stackapp" v1
cat >"$WORK/stack.yaml" <<EOF
services:
  app:
    image: $SAPP:latest
    pull_policy: always
    init: true
    stop_grace_period: 2s
  migrate:
    image: $SAPP:latest
    pull_policy: always
    command: ["sh", "-c", "cat /version"]
    restart: "no"
  side:
    image: busybox:latest
    init: true
    stop_grace_period: 2s
    command: ["sh", "-c", "trap 'exit 0' TERM; while :; do sleep 1; done"]
EOF
jcall POST /hosts/local/stacks "$(jq -nc --arg n "$STACKP" --rawfile c "$WORK/stack.yaml" '{name:$n, compose:$c, env:""}')"
want 201 "create $STACKP"
MAXT=600 call POST "/hosts/local/stacks/$STACKP/deploy"
want 200 "deploy $STACKP"
jq -se 'last | .type == "done"' <<<"$BODY" >/dev/null 2>&1 || fail "deploy $STACKP: $(tail -c 600 <<<"$BODY")"
SAPP_C="$STACKP-app-1"
SIDE_C="$STACKP-side-1"
wait_container_health "$SAPP_C"
SV1="$(runs "$SAPP_C")"
SIDE_ID="$(cid "$SIDE_C")"
[ "$SV1" = "$V1" ] || fail "the stack's app runs $SV1, want v1"
reg_latest "$PREFIX/stackapp" v2
check_until "$SAPP_C" "(.status == \"available\") and (.remoteDigest == \"$D2\")" "check $STACKP for v2"
# The registry now offers v3: a redeploy that pulled would install it.
reg_latest "$PREFIX/stackapp" v3
start_job "/hosts/local/stacks/$STACKP/update" "stack update to v2" "{\"services\":{\"app\":\"$D2\"}}"
wait_job "$JOB_ID"
expect_job "done" "stack update to v2"
[ "$(runs "$SAPP_C")" = "$V2" ] || fail "the stack's app runs $(runs "$SAPP_C"), want v2 (v3 means the redeploy pulled)"
wait_container_health "$SAPP_C"
[ "$(runs "$STACKP-migrate-1")" = "$V2" ] || fail "the one-shot service runs $(runs "$STACKP-migrate-1"), want v2"
[ "$(state "$STACKP-migrate-1")" = exited ] || fail "the one-shot service is $(state "$STACKP-migrate-1")"
[ "$(cid "$SIDE_C")" = "$SIDE_ID" ] || fail "the side service was recreated"
no_old

step "stack update to v3 (failing health check): the services are put back on v2"
start_job "/hosts/local/stacks/$STACKP/update" "stack update to v3" "{\"services\":{\"app\":\"$D3\"}}"
wait_job "$JOB_ID"
expect_job rolled-back "stack update to v3"
[ "$(runs "$SAPP_C")" = "$V2" ] || fail "the stack's app runs $(runs "$SAPP_C") after the rollback, want v2"
[ "$(state "$SAPP_C")" = running ] || fail "the stack's app is $(state "$SAPP_C")"
[ "$(img_id "$SAPP:latest")" = "$V2" ] || fail "$SAPP:latest is not back on v2"
[ "$(cid "$SIDE_C")" = "$SIDE_ID" ] || fail "the side service was recreated"
no_old

step "stack rollback: the app is back on v1"
start_job "/hosts/local/stacks/$STACKP/rollback" "stack rollback"
wait_job "$JOB_ID"
expect_job "done" "stack rollback"
[ "$(runs "$SAPP_C")" = "$V1" ] || fail "the stack's app runs $(runs "$SAPP_C") after the stack rollback, want v1"
[ "$(img_id "$SAPP:latest")" = "$V1" ] || fail "$SAPP:latest is not back on v1"

step "Update all: the first item (v3, unhealthy) rolls back, everything after it is skipped"
docker run -d --name "$ALLA" "$APP:latest" >/dev/null # v2, like $APPC
docker run -d --name "$ALLB" "$APP:latest" >/dev/null
ALLA_ID="$(cid "$ALLA")"
reg_latest "$PREFIX/app" v3
check_until "$ALLA" "(.status == \"available\") and (.remoteDigest == \"$D3\") and ((.containers | length) == 3)" "check for Update all"
# Only this test's own items, as confirmed in the review: the engine may be
# shared, and Update all without a list updates everybody's containers.
call GET /hosts/local/updates/plan
want 200 "the plan of Update all"
MINE="$(jq -c --arg p "$PREFIX" '{items: [.items[] | select(.target | startswith($p)) | {kind, target, digest}]}' <<<"$BODY")"
start_job /hosts/local/updates/all "Update all" "$MINE"
wait_job "$JOB_ID" 600
[ "$(jq -r '.items[0].target' <<<"$JOB")" = "$ALLA" ] || fail "Update all started with $(jq -c '.items[0]' <<<"$JOB")"
[ "$(jq -r '.items[0].status' <<<"$JOB")" = rolled-back ] || { job_steps >&2; fail "Update all, first item: $(jq -c '.items[0]' <<<"$JOB")"; }
jq -e '(.items | length) >= 3 and ([.items[1:][] | .status == "skipped"] | all)' <<<"$JOB" >/dev/null ||
  fail "Update all did not stop at the first failure: $(jq -c .items <<<"$JOB")"
[ "$(cid "$ALLA")" = "$ALLA_ID" ] && [ "$(runs "$ALLA")" = "$V2" ] && [ "$(state "$ALLA")" = running ] ||
  fail "$ALLA after Update all: $(cid "$ALLA") on $(runs "$ALLA") ($(state "$ALLA"))"
[ "$(runs "$ALLB")" = "$V2" ] || fail "$ALLB was updated"
no_old

step "the server is killed while an update waits for health: the restarted server restores the container or explains"
reg_latest "$PREFIX/app" v4
APP_BEFORE="$(cid "$APPC")"
start_job "/hosts/local/containers/$APPC/update" "update to v4" "{\"digest\":\"$D4\"}"
REC_JOB="$JOB_ID"
NEW_ID=""
for _ in $(seq 1 120); do
  id="$(cid "$APPC")"
  if [ -n "$id" ] && [ "$id" != "$APP_BEFORE" ] && [ "$(state "$id")" = running ] &&
    grep -q -- "^$APPC-bs-old-" <<<"$(docker ps -a --format '{{.Names}}')"; then
    NEW_ID="$id"
    break
  fi
  sleep 0.5
done
[ -n "$NEW_ID" ] || fail "the update to v4 never reached its health wait"
docker kill "$SERVER" >/dev/null
docker kill "$NEW_ID" >/dev/null 2>&1 || true # the new version dies while the server is down
sleep 2
[ "$(state "$SERVER")" = running ] || docker start "$SERVER" >/dev/null
wait_health
for _ in $(seq 1 60); do
  call GET "/updates/jobs/$REC_JOB"
  [ "$CODE" = 200 ] && [ "$(jq -r .status <<<"$BODY")" = interrupted ] && [ "$(jq -r .error <<<"$BODY")" != "" ] && break
  sleep 1
done
want 200 "the interrupted job (the session survived the restart)"
REC_ERR="$(jq -r .error <<<"$BODY")"
echo "    $REC_ERR"
if [[ "$REC_ERR" == *"was restored"* ]]; then
  [ "$(cid "$APPC")" = "$APP_BEFORE" ] && [ "$(runs "$APPC")" = "$V2" ] && [ "$(state "$APPC")" = running ] ||
    fail "$APPC after recovery: $(cid "$APPC") on $(runs "$APPC") ($(state "$APPC")), want $APP_BEFORE on v2 running"
  [ "$(img_id "$APP:latest")" = "$V2" ] || fail "$APP:latest is not back on v2 after recovery"
  no_old
elif [[ "$REC_ERR" == *"To go back"* ]]; then
  # The new container was still running when the server came back: the
  # job names the kept container; follow its steps to go back.
  OLD_NAME="$(docker ps -a --filter "id=$APP_BEFORE" --format '{{.Names}}')"
  [[ "$REC_ERR" == *"$OLD_NAME"* ]] || fail "the job does not name the kept container $OLD_NAME"
  docker rm -fv "$APPC" >/dev/null && docker rename "$OLD_NAME" "$APPC" && docker start "$APPC" >/dev/null
  docker tag "$V2" "$APP:latest"
else
  fail "the interrupted update was neither restored nor explained: $REC_ERR"
fi
record_image "$APP@$D4"

step "update the server 9.9.8 -> 9.9.9 from the UI: same container settings, compose labels and data; the previous image is not kept"
reg_latest "$PREFIX/boxship" 9.9.9
jcall PUT /settings/server '{"updatesKeepRollbackDays":0}'
want 200 "do not keep the previous version"
OLD_SERVER="$(cid "$SERVER")"
OLD_LABEL="$(docker inspect -f '{{index .Config.Labels "com.docker.compose.image"}}' "$SERVER")"
snapshot() { # NAME → the settings that must survive an update
  docker inspect "$1" | jq -S '.[0] | {
    mounts: ([.Mounts[] | {Type, Source, Destination, RW}] | sort_by(.Destination)),
    labels: (.Config.Labels | with_entries(select(.key | startswith("com.docker.compose.")))
      | del(.["com.docker.compose.image"])),
    user: .Config.User, env: (.Config.Env | sort), name: .Name,
    host: (.HostConfig | {ReadonlyRootfs, CapDrop, CapAdd, SecurityOpt, PortBindings, RestartPolicy, Tmpfs, Binds, Mounts, NetworkMode}),
    networks: (.NetworkSettings.Networks | keys)}'
}
snapshot "$SERVER" >"$WORK/server-before.json"
call POST /system/update/check
# 200 once the registry answered, 202 when the answer takes long.
[ "$CODE" = 200 ] || want 202 "check for a new BoxShip version"
for _ in $(seq 1 120); do
  call GET /system/update
  jq -e --arg d "$DP999" '.available.digest == $d and .available.downloaded == true and .available.version == "9.9.9"' <<<"$BODY" >/dev/null && break
  sleep 1
done
jq -e --arg d "$DP999" '.available.digest == $d and .available.downloaded == true' <<<"$BODY" >/dev/null ||
  fail "9.9.9 is not offered: $(jq -c '{supported, reason, current, available}' <<<"$BODY")"
start_job /system/update "server update to 9.9.9" "{\"digest\":\"$DP999\"}"
SERVER_JOB="$JOB_ID"
for _ in $(seq 1 180); do
  id="$(cid "$SERVER")"
  [ -n "$id" ] && [ "$id" != "$OLD_SERVER" ] && [ "$(state "$SERVER")" = running ] &&
    curl --max-time 3 -fsS "$BASE/api/health" >/dev/null 2>&1 && break
  sleep 1
done
wait_job "$SERVER_JOB" 240
expect_job "done" "server update to 9.9.9"
NEW_SERVER="$(cid "$SERVER")"
BOXSHIP_V999="$(img_id "$DP@$DP999")"
IMAGE_IDS+=("$BOXSHIP_V999")
[ "$NEW_SERVER" != "$OLD_SERVER" ] || fail "the server's container was not replaced"
[ "$(runs "$SERVER")" = "$BOXSHIP_V999" ] || fail "the server runs $(runs "$SERVER"), want 9.9.9 $BOXSHIP_V999"
[ "$(img_id "$DP:latest")" = "$BOXSHIP_V999" ] || fail "$DP:latest is not 9.9.9"
snapshot "$SERVER" >"$WORK/server-after.json"
diff "$WORK/server-before.json" "$WORK/server-after.json" >&2 || fail "the server's container settings changed (diff above)"
# The image ID, or the platform manifest's digest on the containerd image
# store (docker compose v5): whichever form compose wrote; the next step
# checks that compose agrees.
NEW_LABEL="$(docker inspect -f '{{index .Config.Labels "com.docker.compose.image"}}' "$SERVER")"
[ -n "$NEW_LABEL" ] && [ "$NEW_LABEL" != "$OLD_LABEL" ] || fail "com.docker.compose.image was not rewritten for the new image"
[ "$(uid_of "$SERVER")" = "$PUID" ] || fail "the updated server does not run as uid $PUID"
[ "$(capeff_of "$SERVER")" = "0000000000000000" ] || fail "the updated server kept capabilities"
ls "$DPDIR"/data/backups/backup-*-to-9.9.9-*.db >/dev/null 2>&1 ||
  as_root sh -c "ls $DPDIR/data/backups/backup-*-to-9.9.9-*.db" >/dev/null 2>&1 || fail "no pre-update backup in /data/backups"
call GET "/hosts/local/stacks/$STACKP"
want 200 "the stack after the update (the database was kept)"
for _ in $(seq 1 20); do
  [ -z "$(docker ps -aq --filter label=boxship.helper=self-update)" ] && break
  sleep 1
done
[ -z "$(docker ps -aq --filter label=boxship.helper=self-update)" ] || fail "an updater container is left"

for _ in $(seq 1 30); do [ -z "$(img_id boxship-rollback:server)" ] && break; sleep 1; done
[ -z "$(img_id boxship-rollback:server)" ] || { docker logs "$SERVER" >&2; fail "the previous BoxShip image is still kept as boxship-rollback:server"; }
# Pulled by digest at the install, so the containerd image store lists it as
# name@sha256:... too: that is no tag of the user's and must not keep it.
for _ in $(seq 1 30); do [ -z "$(img_id "$BOXSHIP_V998")" ] && break; sleep 1; done
[ -z "$(img_id "$BOXSHIP_V998")" ] ||
  fail "the image the server was installed from is left: $(docker image inspect -f '{{.RepoTags}} {{.RepoDigests}}' "$BOXSHIP_V998")"
jcall PUT /settings/server '{"updatesKeepRollbackDays":7}'
want 200 "keep the previous version again"

step "docker compose up -d afterwards changes nothing"
compose_up
[ "$(cid "$SERVER")" = "$NEW_SERVER" ] || { cat "$WORK/compose.log" >&2; fail "docker compose recreated the updated container"; }

step "a broken 9.9.10 rolls back to the same 9.9.9 container"
reg_latest "$PREFIX/boxship" 9.9.10
call POST /system/update/check
# 200 once the registry answered, 202 when the answer takes long.
[ "$CODE" = 200 ] || want 202 "check for 9.9.10"
for _ in $(seq 1 120); do
  call GET /system/update
  jq -e --arg d "$DP9910" '.available.digest == $d and .available.downloaded == true' <<<"$BODY" >/dev/null && break
  sleep 1
done
jq -e --arg d "$DP9910" '.available.digest == $d and .available.downloaded == true' <<<"$BODY" >/dev/null ||
  fail "9.9.10 is not offered: $(jq -c '{supported, reason, current, available}' <<<"$BODY")"
record_image "$DP@$DP9910"
start_job /system/update "server update to 9.9.10" "{\"digest\":\"$DP9910\"}"
wait_job "$JOB_ID" 300
expect_job rolled-back "server update to 9.9.10"
wait_health
[ "$(cid "$SERVER")" = "$NEW_SERVER" ] || fail "the server is a different container after the rollback"
[ "$(runs "$SERVER")" = "$BOXSHIP_V999" ] || fail "the server runs $(runs "$SERVER") after the rollback, want 9.9.9"
[ "$(img_id "$DP:latest")" = "$BOXSHIP_V999" ] || fail "$DP:latest is not back on 9.9.9"
compose_up
[ "$(cid "$SERVER")" = "$NEW_SERVER" ] || { cat "$WORK/compose.log" >&2; fail "docker compose recreated the restored container"; }

step "agents on 9.9.8: update one, then Update all agents updates the other"
docker pull -q "$DP:old" >/dev/null
record_image "$DP:old"
AGENT_HOSTS=()
for a in "$AGENT1" "$AGENT2"; do
  jcall POST /hosts "$(jq -nc --arg n "$a" '{name:$n}')"
  want 201 "add host $a"
  hid="$(jq -r .host.id <<<"$BODY")"
  token="$(jq -r .joinToken <<<"$BODY")"
  vol="$AGENTVOL1"
  [ "$a" = "$AGENT2" ] && vol="$AGENTVOL2"
  docker volume create "$vol" >/dev/null
  docker run -d --name "$a" --network "$NET" --restart unless-stopped "${HARDEN[@]}" \
    -e BOXSHIP_SERVER_URL="http://${SERVER}:8080" -e BOXSHIP_ALLOW_INSECURE_AGENT=true -e BOXSHIP_JOIN_TOKEN="$token" \
    -v "$vol:/data" "$DP:old" agent >/dev/null
  wait_agent "$hid" "$a"
  AGENT_HOSTS+=("$hid")
done
A1_OLD="$(cid "$AGENT1")"
start_job "/hosts/${AGENT_HOSTS[0]}/agent/update" "update $AGENT1"
wait_job "$JOB_ID" 300
expect_job "done" "update $AGENT1"
[ "$(cid "$AGENT1")" != "$A1_OLD" ] && [ "$(runs "$AGENT1")" = "$BOXSHIP_V999" ] || fail "$AGENT1 runs $(runs "$AGENT1"), want 9.9.9"
wait_agent "${AGENT_HOSTS[0]}" "$AGENT1"
[ "$(uid_of "$AGENT1")" = "$PUID" ] || fail "the updated agent does not run as uid $PUID"
start_job /agents/update "Update all agents"
wait_job "$JOB_ID" 300
expect_job "done" "Update all agents"
[ "$(runs "$AGENT2")" = "$BOXSHIP_V999" ] || fail "$AGENT2 runs $(runs "$AGENT2"), want 9.9.9"
wait_agent "${AGENT_HOSTS[1]}" "$AGENT2"
[ "$(uid_of "$AGENT2")" = "$PUID" ] || fail "the updated agent does not run as uid $PUID"
[ -z "$(docker ps -aq --filter label=boxship.helper=self-update)" ] || fail "an updater container is left"
no_old

step "Docker Hub checks use HEAD only: the anonymous pull allowance is unchanged (soft)"
hub_remaining() {
  local token
  token="$(curl --max-time 15 -fsS "https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/busybox:pull" | jq -r .token)" || return 1
  curl --max-time 15 -fsS -I -H "Authorization: Bearer $token" -H "Accept: $ACCEPT" \
    "https://registry-1.docker.io/v2/library/busybox/manifests/latest" | tr -d '\r' |
    awk -F'[:;]' 'tolower($1) == "ratelimit-remaining" {gsub(/ /, "", $2); print $2}'
}
docker run -d --name "$HUBC" busybox:latest sleep 600 >/dev/null
before="$(hub_remaining || true)"
if [ -z "$before" ]; then
  soft_fail "Docker Hub sent no ratelimit-remaining header (or is not reachable)"
else
  check_until "$HUBC" '.source == "hub" and (.status == "current" or .status == "available" or .status == "error")' "check of busybox:latest"
  after="$(hub_remaining || true)"
  if [ "$after" != "$before" ]; then
    soft_fail "ratelimit-remaining went from $before to $after (other users of this address may pull too)"
  else
    echo "    ratelimit-remaining $before before and after"
  fi
fi

echo "OK: updates smoke test passed${SOFT_FAILS[*]:+ with ${#SOFT_FAILS[@]} soft failure(s)}"
