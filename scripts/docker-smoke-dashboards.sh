#!/usr/bin/env bash
# Dashboards smoke test on a real engine (Milestone 5): host and container
# metrics with the server running as PUID with no capabilities and the
# host's /proc mounted read-only (and without that mount), the disk helper,
# history, the live socket, an agent host, a GPU request on a host without a
# GPU, and branding.
# Usage: scripts/docker-smoke-dashboards.sh IMAGE   (e.g. boxship:ci)
# Needs docker, curl, jq, openssl, python3, base64 and Node 22 or later
# (scripts/ws-probe.mjs), like the other smoke tests. Network use: busybox
# from Docker Hub.
# Everything it creates is named after $PREFIX and removed again by exact
# name (disk helpers, which the servers name themselves, by the exact IDs
# seen). Checks that depend on what the engine allows (a GPU request on a
# runner without a GPU) are soft where the engine may refuse: they print the
# reason and do not fail the run.
set -euo pipefail

IMAGE="${1:?usage: docker-smoke-dashboards.sh IMAGE}"
REPO="$(cd "$(dirname "$0")/.." && pwd)"
PROBE="$REPO/scripts/ws-probe.mjs"
PREFIX="boxship-dash-smoke-$$"
WORK="$(mktemp -d)"

# What this test creates (removed in cleanup by exact name).
NET="${PREFIX}-net"
SERVER="${PREFIX}-app"       # /proc:/host/proc:ro
SERVER2="${PREFIX}-noproc"   # without the /proc mount
AGENT="${PREFIX}-agent"      # /proc:/host/proc:ro
BUSY="${PREFIX}-busy"        # half a CPU of busy loop
IDLE="${PREFIX}-idle"
GPU="${PREFIX}-gpu"          # created with a GPU request
DATA="${PREFIX}-data"
DATA2="${PREFIX}-data2"
AGENTDATA="${PREFIX}-agentdata"
PULLED=""                    # set when this test pulled busybox:latest
WATCH_PID=""
SOFT_FAILS=()

PUID=1234
PGID=2345
TICK=15 # metricsIntervalSeconds (the smallest the settings allow)
PASSWORD="$(openssl rand -hex 16)"
free_port() { python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])'; }
PORT="$(free_port)"
PORT2="$(free_port)"
BASE="http://127.0.0.1:${PORT}"
BASE2="http://127.0.0.1:${PORT2}"
JAR="$WORK/admin.jar"
JAR2="$WORK/admin2.jar"
CSRF=""
CSRF2=""

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    for c in "$SERVER" "$SERVER2" "$AGENT"; do
      echo "--- dashboards smoke test failed (exit $status); logs of $c:" >&2
      docker logs "$c" >&2 2>&1 || true
    done
  fi
  if [ -n "$WATCH_PID" ]; then kill "$WATCH_PID" >/dev/null 2>&1 || true; fi
  docker rm -f "$GPU" "$BUSY" "$IDLE" "$AGENT" "$SERVER2" "$SERVER" >/dev/null 2>&1 || true
  # A recreate that failed half-way keeps the old container as <name>-bs-old-<hex>.
  for id in $(docker ps -aq --filter "name=^/${GPU}-bs-old-" 2>/dev/null || true); do
    docker rm -f "$id" >/dev/null 2>&1 || true
  done
  # Disk helpers the watcher saw (the servers remove them themselves).
  if [ -f "$WORK/helpers" ]; then
    while read -r id _; do docker rm -f "$id" >/dev/null 2>&1 || true; done <"$WORK/helpers"
  fi
  docker volume rm -f "$DATA" "$DATA2" "$AGENTDATA" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  if [ -n "$PULLED" ]; then docker rmi busybox:latest >/dev/null 2>&1 || true; fi
  rm -rf "$WORK" 2>/dev/null || true
  exit "$status"
}
trap cleanup EXIT

step() { echo "==> $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
soft_fail() { echo "SOFT FAIL (continuing): $*" >&2; SOFT_FAILS+=("$*"); }

# call METHOD PATH [curl args...]: one API request with the session in $JAR
# (and $CSRF unless GET) against $BASE. Sets CODE (000 when curl failed) and
# BODY. MAXT is the time limit in seconds (default 30).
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

# on2 CMD...: run a request helper against the second server.
on2() {
  local BASE="$BASE2" JAR="$JAR2" CSRF="$CSRF2"
  "$@"
}

# anon METHOD PATH [curl args...]: a request without a session; headers in
# $WORK/anon.h, body in $WORK/anon.body. Sets CODE and BODY.
anon() {
  local method="$1" path="$2"
  shift 2
  rm -f "$WORK/anon.h" "$WORK/anon.body"
  local how=(-X "$method")
  [ "$method" = HEAD ] && how=(-I)
  CODE="$(curl --max-time 30 -sS "${how[@]}" -D "$WORK/anon.h" -o "$WORK/anon.body" -w '%{http_code}' "$@" "$BASE/api$path" || true)"
  BODY="$(cat "$WORK/anon.body" 2>/dev/null || true)"
}
# header NAME: a header of the last anon answer (lower-case name, no CR).
header() { awk -v n="$1" '{ sub(/\r$/, "") } tolower($0) ~ "^" n ":" { sub(/^[^:]*:[ \t]*/, ""); print; exit }' "$WORK/anon.h"; }

cookie_of() { awk -F'\t' '$6 == "boxship_session" {print $7}' "$1"; }
probe() { # mode path [options...]: the WebSocket probe as the admin of the first server
  local mode="$1" path="$2"
  shift 2
  BOXSHIP_COOKIE="$(cookie_of "$JAR")" BOXSHIP_CSRF="$CSRF" node "$PROBE" "$mode" "ws://127.0.0.1:${PORT}/api$path" "$@"
}

# login: sign in as the admin of $BASE into $JAR; prints the CSRF token.
login() {
  rm -f "$JAR"
  CODE="$(curl --max-time 30 -sS -c "$JAR" -H 'X-Requested-With: boxship' -H 'Content-Type: application/json' \
    -o "$WORK/body" -w '%{http_code}' -X POST \
    --data-binary "$(jq -nc --arg p "$PASSWORD" '{username:"smoke", password:$p}')" "$BASE/api/auth/login" || true)"
  BODY="$(cat "$WORK/body" 2>/dev/null || true)"
  want 200 "admin sign-in on $BASE"
  jq -r .csrfToken <<<"$BODY"
}

wait_healthy() { # CONTAINER BASE
  for _ in $(seq 1 60); do
    curl --max-time 5 -fsS "$2/api/health" >/dev/null 2>&1 && return 0
    [ "$(docker inspect -f '{{.State.Running}}' "$1")" = true ] || fail "$1 stopped"
    sleep 1
  done
  fail "$1 is not healthy"
}

# Same hardening as docker-compose.yaml.
HARDEN=(--read-only --tmpfs /tmp --security-opt no-new-privileges:true
  --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID
  -e PUID="$PUID" -e PGID="$PGID" -v /var/run/docker.sock:/var/run/docker.sock)
PROC_MOUNT=(-v /proc:/host/proc:ro)

# metrics_of [ON] HOST: GET /hosts/HOST/metrics?range=1h (ON = on2 for the
# second server).
metrics_of() {
  if [ "$1" = on2 ]; then
    on2 call GET "/hosts/$2/metrics?range=1h"
  else
    call GET "/hosts/$1/metrics?range=1h"
  fi
}

step "prepare: busybox, the network, a watcher for disk helper containers"
if ! docker image inspect busybox:latest >/dev/null 2>&1; then
  docker pull -q busybox:latest >/dev/null
  PULLED=1
fi
docker network create "$NET" >/dev/null
IMAGE_ID="$(docker image inspect -f '{{.Id}}' "$IMAGE")"
touch "$WORK/helpers" "$WORK/watching"
# Every helper container that appears (it lives about a second) is
# inspected once: ID, user, network mode, read-only root, capabilities.
(
  while [ -f "$WORK/watching" ]; do
    for id in $(docker ps -aq --no-trunc --filter label=boxship.helper=volume-browse 2>/dev/null); do
      grep -q "^$id " "$WORK/helpers" 2>/dev/null && continue
      docker inspect -f '{{.Id}} {{.Config.User}} {{.HostConfig.NetworkMode}} {{.HostConfig.ReadonlyRootfs}} {{json .HostConfig.CapAdd}} {{.Image}}' \
        "$id" >>"$WORK/helpers" 2>/dev/null || true
    done
    sleep 0.2
  done
) &
WATCH_PID=$!

step "start the server as PUID $PUID with /proc:/host/proc:ro (port $PORT), and one without the mount (port $PORT2)"
docker volume create "$DATA" >/dev/null
docker volume create "$DATA2" >/dev/null
docker run -d --name "$SERVER" --network "$NET" -p "127.0.0.1:${PORT}:8080" "${HARDEN[@]}" "${PROC_MOUNT[@]}" \
  -e BOXSHIP_ADMIN_USERNAME=smoke -e "BOXSHIP_ADMIN_PASSWORD=$PASSWORD" -v "$DATA:/data" "$IMAGE" >/dev/null
docker run -d --name "$SERVER2" -p "127.0.0.1:${PORT2}:8080" "${HARDEN[@]}" \
  -e BOXSHIP_ADMIN_USERNAME=smoke -e "BOXSHIP_ADMIN_PASSWORD=$PASSWORD" -v "$DATA2:/data" "$IMAGE" >/dev/null
wait_healthy "$SERVER" "$BASE"
wait_healthy "$SERVER2" "$BASE2"
CSRF="$(login)"
CSRF2="$(on2 login)"
[ -n "$CSRF2" ] && [ "$CSRF2" != null ] || fail "no CSRF token from the second server"
status="$(docker exec "$SERVER" cat /proc/1/status)"
[ "$(awk '/^Uid:/ {print $2}' <<<"$status")" = "$PUID" ] || fail "the server does not run as $PUID: $(grep -E '^(Uid|Gid):' <<<"$status")"
[ "$(awk '/^CapEff:/ {print $2}' <<<"$status")" = "0000000000000000" ] || fail "the server kept capabilities: $(grep ^Cap <<<"$status")"

step "Settings → Server: metrics every ${TICK} s, disk check every minute (second server: no disk check)"
jcall PUT /settings/server "{\"metricsEnabled\":true,\"metricsIntervalSeconds\":$TICK,\"metricsDiskMinutes\":1}"
want 200 "metrics settings"
jq -e ".values.metricsIntervalSeconds == $TICK and .values.metricsDiskMinutes == 1" <<<"$BODY" >/dev/null || fail "settings not applied: $BODY"
jcall PUT /settings/server '{"metricsIntervalSeconds":1}'
want 400 "an interval below 15 s"
on2 jcall PUT /settings/server "{\"metricsIntervalSeconds\":$TICK,\"metricsDiskMinutes\":0}"
want 200 "metrics settings on the second server"
# The collector picks up a new interval within 5 s; the restart also proves
# the settings are kept and the session (in the database) survives.
docker restart "$SERVER" >/dev/null
wait_healthy "$SERVER" "$BASE"
call GET /auth/me
want 200 "the session after a restart"

step "start a busy container (--cpus 0.5), an idle one, and an agent with /proc:/host/proc:ro"
docker run -d --name "$BUSY" --cpus 0.5 busybox:latest sh -c 'while :; do :; done' >/dev/null
docker run -d --name "$IDLE" --init busybox:latest sleep 600 >/dev/null
jcall POST /hosts '{"name":"smoke-agent"}'
want 201 "add host"
AGENT_HOST="$(jq -r .host.id <<<"$BODY")"
token="$(jq -r .joinToken <<<"$BODY")"
docker volume create "$AGENTDATA" >/dev/null
docker run -d --name "$AGENT" --network "$NET" "${HARDEN[@]}" "${PROC_MOUNT[@]}" \
  -e BOXSHIP_SERVER_URL="http://${SERVER}:8080" -e BOXSHIP_ALLOW_INSECURE_AGENT=true -e BOXSHIP_JOIN_TOKEN="$token" \
  -v "$AGENTDATA:/data" "$IMAGE" agent >/dev/null
online=""
for _ in $(seq 1 60); do
  call GET /hosts
  [ "$(jq -r --arg h "$AGENT_HOST" '.[] | select(.id == $h) | .status' <<<"$BODY")" = online ] && online=1 && break
  [ "$(docker inspect -f '{{.State.Running}}' "$AGENT")" = true ] || fail "the agent stopped"
  sleep 1
done
[ -n "$online" ] || fail "the agent is not online: $BODY"

# Checks that need no ticks run while the collector gathers history.

step "branding: a PNG logo is served to anyone as image/png with nosniff and a sandbox CSP"
base64 -d >"$WORK/logo.png" <<<'iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAIAAACQkWg2AAAAFklEQVR42mNQTX5NEmIY1TCqYfhqAAB2SXMQ7LkbdQAAAABJRU5ErkJggg=='
anon GET /branding/logo
want 404 "the logo before an upload"
call PUT /branding/logo -H 'Content-Type: image/png' --data-binary "@$WORK/logo.png"
want 200 "logo upload"
jq -e '.width == 16 and .height == 16 and (.url | startswith("/api/branding/logo?v="))' <<<"$BODY" >/dev/null || fail "logo answer: $BODY"
LOGO_URL="$(jq -r .url <<<"$BODY")"
anon GET /branding/logo
want 200 "anonymous GET of the logo"
[ "$(header content-type)" = image/png ] || fail "logo Content-Type: $(header content-type)"
[ "$(header x-content-type-options)" = nosniff ] || fail "logo without nosniff: $(cat "$WORK/anon.h")"
[[ "$(header content-security-policy)" == *sandbox* ]] || fail "logo CSP: $(header content-security-policy)"
[ "$(head -c 4 "$WORK/anon.body" | tail -c 3)" = PNG ] || fail "the logo is not a PNG"
anon GET "${LOGO_URL#/api}"
want 200 "versioned logo"
[[ "$(header cache-control)" == *immutable* ]] || fail "versioned logo Cache-Control: $(header cache-control)"
anon HEAD /branding/logo
want 200 "HEAD of the logo"
[ "$(header content-type)" = image/png ] || fail "HEAD Content-Type: $(header content-type)"

step "branding: SVG is refused with 415; changes need an admin session"
call PUT /branding/logo -H 'Content-Type: image/svg+xml' \
  --data-binary '<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>'
want 415 "SVG upload"
call PUT /branding/logo -H 'Content-Type: image/png' \
  --data-binary '<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>'
want 415 "SVG declared as PNG"
anon PUT /branding/logo -H 'X-Requested-With: boxship' -H 'Content-Type: image/png' --data-binary "@$WORK/logo.png"
want 401 "anonymous upload"

step "branding: the name is public; reset to BoxShip"
jcall PUT /branding '{"appName":"Smoke Ops","loginBanner":"Smoke test only","accentColor":"#AA3300"}'
want 200 "set the branding text"
anon GET /branding
want 200 "anonymous GET /api/branding"
jq -e '.appName == "Smoke Ops" and .loginBanner == "Smoke test only" and .accentColor == "#aa3300" and .logo.width == 16' \
  <<<"$BODY" >/dev/null || fail "public branding: $BODY"
call DELETE /branding/logo
want 204 "remove the logo"
jcall PUT /branding '{"appName":"BoxShip","loginBanner":"","accentColor":""}'
want 200 "reset the branding text"
anon GET /branding
jq -e '.appName == "BoxShip" and .logo == null and .favicon == null' <<<"$BODY" >/dev/null || fail "after reset: $BODY"
anon GET /branding/logo
want 404 "the logo after reset"

step "GPU: this host reports no GPU support, with a reason"
call GET "/hosts/local/gpus?refresh=1"
want 200 "GET gpus"
GPU_AVAILABLE="$(jq -r .available <<<"$BODY")"
jq -e '(.devices | type == "array") and (.cdi | type == "array")' <<<"$BODY" >/dev/null || fail "gpus answer: $BODY"
if [ "$GPU_AVAILABLE" = false ]; then
  jq -e '(.reason | length) > 0 and (.devices | length) == 0' <<<"$BODY" >/dev/null || fail "no GPU but no reason: $BODY"
else
  soft_fail "this runner reports GPU support ($BODY); the no-GPU checks below are skipped"
fi

step "GPU: readings answer with a note on a host without GPU support"
call GET "/hosts/local/gpus/readings"
want 200 "GET gpus/readings"
jq -e '(.readings | type == "array") and (.at | type == "number")' <<<"$BODY" >/dev/null || fail "gpus/readings answer: $BODY"
if [ "$GPU_AVAILABLE" = false ]; then
  jq -e '(.readings | length) == 0 and (.note | length) > 0' <<<"$BODY" >/dev/null || fail "no GPU support but readings or no note: $BODY"
fi

step "GPU: a container created with a GPU request has it on inspect"
jcall POST /hosts/local/containers "$(jq -nc --arg n "$GPU" \
  '{spec: {image: "busybox:latest", name: $n, cmd: ["sleep", "600"], gpu: {mode: "all"}}, pull: "never", start: false}')"
GPU_CREATED=""
if [ "$CODE" = 201 ]; then
  GPU_CREATED=1
else
  soft_fail "the engine refused to create a container with a GPU request: $CODE $BODY"
fi
if [ -n "$GPU_CREATED" ]; then
  req1="$(docker inspect -f '{{json .HostConfig.DeviceRequests}}' "$GPU" | jq -cS .)"
  jq -e 'length == 1 and .[0].Driver == "nvidia" and .[0].Count == -1 and (.[0].Capabilities[0] | index("gpu"))' \
    <<<"$req1" >/dev/null || fail "device requests after create: $req1"
  old_id="$(docker inspect -f '{{.Id}}' "$GPU")"

  step "GPU: edit (memory limit) and recreate keep the GPU request"
  call GET "/hosts/local/containers/$GPU/spec"
  want 200 "spec of $GPU"
  jq -e '.gpu.mode == "all"' <<<"$BODY" >/dev/null || fail "the spec does not show the GPU request: $BODY"
  jcall POST "/hosts/local/containers/$GPU/recreate" "$(jq -c '{spec: (.resources.memoryBytes = 67108864), pull: "never"}' <<<"$BODY")"
  want 200 "recreate $GPU"
  new_id="$(docker inspect -f '{{.Id}}' "$GPU")"
  [ "$new_id" != "$old_id" ] || fail "recreate kept the old container"
  req2="$(docker inspect -f '{{json .HostConfig.DeviceRequests}}' "$GPU" | jq -cS .)"
  [ "$req2" = "$req1" ] || fail "recreate changed the device requests: $req1 → $req2"
  [ "$(docker inspect -f '{{.HostConfig.Memory}}' "$GPU")" = 67108864 ] || fail "the memory limit was not applied"

  step "GPU: starting it shows the engine's error, and the request stays"
  call POST "/hosts/local/containers/$GPU/start"
  if [ "${CODE:0:1}" = 2 ]; then
    soft_fail "the engine started a GPU container on this runner"
  else
    err="$(jq -r '.error // empty' <<<"$BODY" 2>/dev/null || true)"
    [ -n "$err" ] && [ "$err" != "internal error" ] || fail "start of $GPU returned $CODE without the engine's error: $BODY"
    grep -qiE 'device driver|nvidia|gpu' <<<"$err" || soft_fail "the start error does not mention the GPU: $err"
    echo "    start refused ($CODE): $err"
  fi
  req3="$(docker inspect -f '{{json .HostConfig.DeviceRequests}}' "$GPU" | jq -cS .)"
  [ "$req3" = "$req1" ] || fail "the device requests changed after the failed start: $req3"
fi

step "GPU: a stack with a GPU reservation gets the gpu-unavailable warning"
cat >"$WORK/gpu-compose.yaml" <<'YAML'
services:
  train:
    image: busybox:latest
    deploy:
      resources:
        reservations:
          devices:
            - driver: nvidia
              count: 1
              capabilities: [gpu]
YAML
jcall POST /hosts/local/stacks/validate "$(jq -nc --rawfile c "$WORK/gpu-compose.yaml" '{name: "train", compose: $c}')"
want 200 "stack validate"
if [ "$GPU_AVAILABLE" = false ]; then
  jq -e 'any(.warnings[]; .code == "gpu-unavailable")' <<<"$BODY" >/dev/null || fail "no gpu-unavailable warning: $BODY"
fi

step "history: host samples with CPU, memory and network as PUID through /host/proc (≤ 150 s)"
ok=""
for _ in $(seq 1 75); do
  metrics_of local
  if [ "$CODE" = 200 ] && jq -e '.source == "host" and ([.host.points[] | select((.cpu // 0) > 0 and (.memUsed // 0) > 0 and .netRx != null and .netTx != null)] | length) >= 2' \
    <<<"$BODY" >/dev/null; then
    ok=1
    break
  fi
  sleep 2
done
[ -n "$ok" ] || fail "no host history with network rates: $BODY"
jq -e '(.notes | map(select(test("host/proc"))) | length) == 0' <<<"$BODY" >/dev/null || fail "notes ask for the /proc mount: $BODY"

step "disk: the helper measured the Docker data root and / (≤ 150 s)"
ok=""
for _ in $(seq 1 75); do
  metrics_of local
  if jq -e '(.disk | length) >= 1 and all(.disk[]; .used > 0 and .total >= .used) and any(.host.points[]; (.diskTotal // 0) > 0)' \
    <<<"$BODY" >/dev/null 2>&1; then
    ok=1
    break
  fi
  sleep 2
done
[ -n "$ok" ] || fail "no disk result: $BODY"
echo "    $(jq -c '[.disk[] | {path, used, total}]' <<<"$BODY")"

step "disk: the helper runs as nobody without network or capabilities, and none is left behind"
jcall PUT /settings/server '{"metricsDiskMinutes":0}'
want 200 "disk check off"
left=""
for _ in $(seq 1 30); do
  left="$(docker ps -aq --filter label=boxship.helper=volume-browse --filter "ancestor=$IMAGE_ID")"
  [ -z "$left" ] && break
  sleep 1
done
[ -z "$left" ] || fail "helper containers left behind: $left"
if [ -s "$WORK/helpers" ]; then
  while read -r id user netmode ro capadd image; do
    [ "$image" = "$IMAGE_ID" ] || continue
    case "$user $netmode $ro $capadd" in
      "65534:65534 none true null" | "65534:65534 none true []") ;;
      *) fail "helper ${id:0:12}: user $user, network $netmode, read-only $ro, cap_add $capadd" ;;
    esac
  done <"$WORK/helpers"
  echo "    helpers seen: $(wc -l <"$WORK/helpers")"
else
  soft_fail "the watcher saw no helper container (it lives about a second); its lockdown is not checked here"
fi

step "containers: the busy container uses about half a CPU; history by name"
ok=""
for _ in $(seq 1 30); do
  call GET /hosts/local/metrics/containers
  cpu="$(jq -r --arg n "$BUSY" '.[] | select(.name == $n) | .latest.cpu // empty' <<<"$BODY" 2>/dev/null || true)"
  [ -n "$cpu" ] && ok=1 && break
  sleep 2
done
[ -n "$ok" ] || fail "no row for $BUSY: $BODY"
python3 -c "import sys; c=float(sys.argv[1]); sys.exit(0 if 25 <= c <= 75 else 1)" "$cpu" \
  || fail "$BUSY uses $cpu % CPU, want about 50"
echo "    $BUSY: ${cpu} % CPU"
call GET "/hosts/local/metrics/containers/$BUSY?range=1h"
want 200 "history of $BUSY"
jq -e '(.points | length) >= 1 and all(.points[]; .memUsed != null)' <<<"$BODY" >/dev/null || fail "history of $BUSY: $BODY"

step "live: two samples from the host's /proc over the WebSocket"
probe live /hosts/local/metrics/live --frames 2 --source host --timeout 10

step "agent host: host metrics through the tunnel"
ok=""
for _ in $(seq 1 45); do
  metrics_of "$AGENT_HOST"
  if [ "$CODE" = 200 ] && jq -e '.source == "host" and any(.host.points[]; .cpu != null and .netRx != null)' <<<"$BODY" >/dev/null; then
    ok=1
    break
  fi
  sleep 2
done
[ -n "$ok" ] || fail "no host metrics from the agent: $BODY"

step "without the /proc mount: CPU and memory, no network, and a note naming the compose line"
ok=""
for _ in $(seq 1 60); do
  metrics_of on2 local
  if [ "$CODE" = 200 ] && jq -e '.source == "container" and any(.host.points[]; .cpu != null and .memUsed != null)' <<<"$BODY" >/dev/null; then
    ok=1
    break
  fi
  sleep 2
done
[ -n "$ok" ] || fail "no history on the server without the mount: $BODY"
jq -e 'all(.host.points[]; .netRx == null and .netTx == null)' <<<"$BODY" >/dev/null || fail "network rates without the mount: $BODY"
jq -e 'any(.notes[]; contains("/proc:/host/proc:ro"))' <<<"$BODY" >/dev/null || fail "no note naming the compose line: $BODY"
echo "    note: $(jq -r '.notes[0]' <<<"$BODY")"

step "history off, then Delete history: nothing is stored any more"
jcall PUT /settings/server '{"metricsEnabled":false}'
want 200 "history off"
sleep "$((TICK + 2))"
call DELETE /metrics
want 204 "delete history"
metrics_of local
jq -e '(.host.points | length) == 0' <<<"$BODY" >/dev/null || fail "history after delete: $BODY"
sleep "$((2 * TICK + 2))"
metrics_of local
jq -e '(.host.points | length) == 0' <<<"$BODY" >/dev/null || fail "new history while it is off: $BODY"
call GET "/hosts/local/metrics/containers/$BUSY?range=1h"
jq -e '(.points | length) == 0' <<<"$BODY" >/dev/null || fail "container history while it is off: $BODY"
call GET /metrics/summary
jq -e '.enabled == false' <<<"$BODY" >/dev/null || fail "summary says history is on: $BODY"

rm -f "$WORK/watching"
if [ "${#SOFT_FAILS[@]}" -gt 0 ]; then
  echo "Dashboards smoke test passed with ${#SOFT_FAILS[@]} soft failure(s):"
  printf '  - %s\n' "${SOFT_FAILS[@]}"
else
  echo "Dashboards smoke test passed."
fi
