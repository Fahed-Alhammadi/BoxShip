#!/usr/bin/env bash
# Multi-host smoke test on a real engine: a BoxShip server and a second
# container from the same image in agent mode, connected over a private
# network (the agent publishes no port), plus users and two-factor sign-in.
# Usage: scripts/docker-smoke-agent.sh IMAGE   (e.g. boxship:ci)
# Needs docker (with compose), curl, jq, openssl, python3, tar and Node 22 or
# later (scripts/ws-probe.mjs), like scripts/docker-smoke.sh.
# Everything it creates is named after $PREFIX and removed again by exact name.
set -euo pipefail

IMAGE="${1:?usage: docker-smoke-agent.sh IMAGE}"
REPO="$(cd "$(dirname "$0")/.." && pwd)"
PROBE="$REPO/scripts/ws-probe.mjs"
PREFIX="boxship-agent-smoke-$$"
WORK="$(mktemp -d)"

# What this test creates (removed in cleanup by exact name).
NET="${PREFIX}-net"
SERVER="${PREFIX}-app"
AGENT="${PREFIX}-agent"
AGENT2="${PREFIX}-agent2"   # tries to reuse the join token
WORKLOAD="${PREFIX}-busybox" # container managed through the agent
DATA="${PREFIX}-data"
AGENTDATA="${PREFIX}-agentdata"
AGENTDATA2="${PREFIX}-agentdata2"
VOL="${PREFIX}-vol"         # created through the agent host
BUILD="${PREFIX}-build"     # image built through the agent host
BUILD_ID=""
PULLED=""                   # set when the pull check downloaded busybox:latest
LIVEBOX="${PREFIX}-live"     # made and removed with the docker CLI
EVENTS_PID=""
LIVE_PID=""                 # curl on the live stream
SOFT_FAILS=()

PUID=1234
PGID=2345
PASSWORD="$(openssl rand -hex 16)"
PORT="$(python3 -c 'import socket;s=socket.socket();s.bind(("",0));print(s.getsockname()[1])')"
BASE="http://127.0.0.1:${PORT}"
JAR="$WORK/admin.jar"
UJAR="$WORK/user.jar"
CSRF=""
UCSRF=""

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    for c in "$SERVER" "$AGENT" "$AGENT2"; do
      echo "--- smoke test failed (exit $status); logs of $c:" >&2
      docker logs "$c" >&2 2>&1 || true
    done
  fi
  if [ -n "$EVENTS_PID" ]; then kill "$EVENTS_PID" >/dev/null 2>&1 || true; fi
  if [ -n "$LIVE_PID" ]; then kill "$LIVE_PID" >/dev/null 2>&1 || true; fi
  docker rm -fv "$LIVEBOX" "$WORKLOAD" "$AGENT2" "$AGENT" "$SERVER" >/dev/null 2>&1 || true
  docker volume rm -f "$DATA" "$AGENTDATA" "$AGENTDATA2" "$VOL" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  docker rmi "$BUILD:1" >/dev/null 2>&1 || true
  if [ -n "$BUILD_ID" ]; then docker rmi "$BUILD_ID" >/dev/null 2>&1 || true; fi
  if [ -n "$PULLED" ]; then docker rmi busybox:latest >/dev/null 2>&1 || true; fi
  rm -rf "$WORK" 2>/dev/null || true
  exit "$status"
}
trap cleanup EXIT

step() { echo "==> $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
soft_fail() { echo "FAIL (continuing): $*" >&2; SOFT_FAILS+=("$*"); }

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

# as_user CMD...: run a request helper as smoke-user (its jar and token).
as_user() {
  local JAR="$UJAR" CSRF="$UCSRF"
  "$@"
}

# public JAR PATH JSON: POST to a public sign-in route, keeping the cookies in JAR.
public() {
  rm -f "$WORK/body"
  CODE="$(curl --max-time 30 -sS -b "$1" -c "$1" -H 'X-Requested-With: boxship' \
    -H 'Content-Type: application/json' -o "$WORK/body" -w '%{http_code}' \
    -X POST --data-binary "$3" "$BASE/api$2" || true)"
  BODY="$(cat "$WORK/body" 2>/dev/null || true)"
}

# login JAR USER PASSWORD: password step in a fresh jar.
login() {
  rm -f "$1"
  public "$1" /auth/login "$(jq -nc --arg u "$2" --arg p "$3" '{username:$u, password:$p}')"
}

has_session() { awk -F'\t' '$6 == "boxship_session" && $7 != "" {found=1} END {exit !found}' "$1"; }
cookie_of() { awk -F'\t' '$6 == "boxship_session" {print $7}' "$1"; }
# logs_have CONTAINER REGEX: the container's log has a line matching REGEX.
logs_have() { grep -q -- "$2" <<<"$(docker logs "$1" 2>&1)"; }

stream_ok() { # FILE WHAT: an NDJSON progress stream ended with done and has no error line
  local err
  err="$(jq -rs '[.[] | select(.error) | .error] | first // empty' "$1" 2>/dev/null || echo "unreadable stream")"
  [ -z "$err" ] || fail "$2: engine error: $err"
  jq -se 'last | .done == true' "$1" >/dev/null 2>&1 || fail "$2: stream did not end with a done line: $(tail -c 500 "$1")"
}

probe() { # mode path [options...]: the WebSocket probe as the admin
  local mode="$1" path="$2"
  shift 2
  BOXSHIP_COOKIE="$(cookie_of "$JAR")" BOXSHIP_CSRF="$CSRF" node "$PROBE" "$mode" "ws://127.0.0.1:${PORT}/api$path" "$@"
}

# ws_status JAR PATH: HTTP status of a same-origin WebSocket handshake (the
# refusal's body goes to $WORK/ws.body).
ws_status() {
  curl --max-time 10 -sS -o "$WORK/ws.body" -w '%{http_code}' -b "$1" \
    -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' \
    -H 'Sec-WebSocket-Key: c21va2UtdGVzdC1rZXktMQ==' -H "Origin: $BASE" "$BASE/api$2" || true
}

# totp SECRET [OFFSET_SECONDS]: RFC 6238 code (SHA-1, 6 digits, 30 s), stdlib only.
totp() {
  python3 - "$1" "${2:-0}" <<'PY'
import base64, hashlib, hmac, struct, sys, time
secret = sys.argv[1].strip().upper()
key = base64.b32decode(secret + "=" * (-len(secret) % 8))
step = int((time.time() + int(sys.argv[2])) // 30)
mac = hmac.new(key, struct.pack(">Q", step), hashlib.sha1).digest()
off = mac[-1] & 0x0F
print("%06d" % ((struct.unpack(">I", mac[off:off + 4])[0] & 0x7FFFFFFF) % 1000000))
PY
}

host_field() { # JQ: evaluate against the agent host in the admin's host list
  call GET /hosts
  [ "$CODE" = 200 ] || return 1
  jq -r --arg h "$HOST_ID" ".[] | select(.id == \$h) | $1" <<<"$BODY"
}

# run_agent NAME VOLUME TOKEN: the agent with the hardening of agent/docker-compose.yaml.
run_agent() {
  docker run -d --name "$1" --network "$NET" \
    --read-only --tmpfs /tmp --security-opt no-new-privileges:true \
    --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID \
    -e PUID="$PUID" -e PGID="$PGID" \
    -e BOXSHIP_SERVER_URL="http://${SERVER}:8080" -e BOXSHIP_ALLOW_INSECURE_AGENT=true -e BOXSHIP_JOIN_TOKEN="$3" \
    -v "$2:/data" -v /var/run/docker.sock:/var/run/docker.sock \
    "$IMAGE" agent >/dev/null
}

step "agent/docker-compose.yaml has the hardening this test runs the agent with"
mkdir -p "$WORK/agent"
cp "$REPO/agent/docker-compose.yaml" "$WORK/agent/docker-compose.yaml"
printf 'PUID=1000\nPGID=1000\nBOXSHIP_SERVER_URL=https://boxship.example.com\nBOXSHIP_JOIN_TOKEN=bsj_%s\n' \
  "$(printf '%043d' 0)" >"$WORK/agent/.env"
svc="$(docker compose -f "$WORK/agent/docker-compose.yaml" config --format json | jq -c '.services["boxship-agent"]')"
jq -e '.read_only == true and (.tmpfs | index("/tmp")) and .cap_drop == ["ALL"]
  and ((.cap_add | sort) == ["CHOWN", "SETGID", "SETUID"])
  and (.security_opt | index("no-new-privileges:true")) and .command == ["agent"] and (.ports == null)' \
  <<<"$svc" >/dev/null || fail "agent/docker-compose.yaml differs from the flags used here: $svc"

step "start the server on a private network (port $PORT)"
docker network create "$NET" >/dev/null
docker volume create "$DATA" >/dev/null
docker run -d --name "$SERVER" --network "$NET" -p "127.0.0.1:${PORT}:8080" \
  --read-only --tmpfs /tmp --security-opt no-new-privileges:true \
  --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID \
  -e PUID="$PUID" -e PGID="$PGID" -e BOXSHIP_ADMIN_USERNAME=smoke -e "BOXSHIP_ADMIN_PASSWORD=$PASSWORD" \
  -v "$DATA:/data" -v /var/run/docker.sock:/var/run/docker.sock "$IMAGE" >/dev/null
for _ in $(seq 1 60); do
  curl --max-time 5 -fsS "$BASE/api/health" >/dev/null 2>&1 && break
  [ "$(docker inspect -f '{{.State.Running}}' "$SERVER")" = true ] || fail "the server stopped"
  sleep 1
done
curl --max-time 5 -fsS "$BASE/api/health" >/dev/null || fail "the server is not healthy"
login "$JAR" smoke "$PASSWORD"
want 200 "admin sign-in"
VERSION="$(curl --max-time 5 -fsS -b "$JAR" "$BASE/api/health" | jq -r '.version // empty')"
[ -n "$VERSION" ] || fail "signed-in health has no version"
CSRF="$(jq -r .csrfToken <<<"$BODY")"
SERVER_ID="$(docker inspect -f '{{.Id}}' "$SERVER")"

step "add a host through the API: 201 with a join token shown once"
jcall POST /hosts '{"name":"smoke-agent"}'
want 201 "add host"
HOST_ID="$(jq -r .host.id <<<"$BODY")"
TOKEN="$(jq -r .joinToken <<<"$BODY")"
[[ "$TOKEN" =~ ^bsj_[A-Za-z0-9_-]{43}$ ]] || fail "join token has the wrong format"
[ "$(jq -r .host.status <<<"$BODY")" = pending ] || fail "a new host is not pending: $BODY"
call GET /hosts
if grep -qF "$TOKEN" <<<"$BODY"; then fail "the host list shows the join token"; fi

step "start the agent (same image, 'agent' command, read-only, no published port)"
docker volume create "$AGENTDATA" >/dev/null
run_agent "$AGENT" "$AGENTDATA" "$TOKEN"
AGENT_ID="$(docker inspect -f '{{.Id}}' "$AGENT")"

step "the host comes online within 60 s, same version as the server, same engine as local"
for _ in $(seq 1 60); do
  [ "$(host_field .status)" = online ] && [ "$(host_field '.selfContainerId // empty')" = "$AGENT_ID" ] && break
  [ "$(docker inspect -f '{{.State.Running}}' "$AGENT")" = true ] || fail "the agent container stopped"
  sleep 1
done
[ "$(host_field .status)" = online ] || fail "the agent host is not online: $(host_field '.')"
[ "$(host_field '.selfContainerId // empty')" = "$AGENT_ID" ] || fail "the agent's own container was not confirmed: $(host_field '.')"
[ "$(host_field .agent.version)" = "$VERSION" ] || fail "agent version $(host_field .agent.version), server $VERSION"
[ "$(host_field '.sameEngineAs // [] | index("local") != null')" = true ] || fail "the agent host is not seen as the server's engine: $(host_field '.')"
logs_have "$AGENT" "enrolled with the server" || fail "the agent did not log its enrolment"

step "agent runs as PUID:PGID with no capabilities; read-only root; key file 0600"
status="$(docker exec "$AGENT" cat /proc/1/status)"
[ "$(awk '/^Uid:/ {print $2}' <<<"$status")" = "$PUID" ] || fail "agent PID 1 is not uid $PUID: $(grep -E '^(Uid|Gid):' <<<"$status")"
[ "$(awk '/^Gid:/ {print $2}' <<<"$status")" = "$PGID" ] || fail "agent PID 1 is not gid $PGID"
[ "$(awk '/^CapEff:/ {print $2}' <<<"$status")" = "0000000000000000" ] || fail "agent PID 1 kept capabilities: $(grep ^Cap <<<"$status")"
[ "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$AGENT")" = true ] || fail "agent root file system is writable"
if docker exec "$AGENT" touch /dp-write-test 2>/dev/null; then fail "wrote to the agent's root file system"; fi
docker exec "$AGENT" touch /tmp/dp-write-test || fail "/tmp (tmpfs) is not writable in the agent"
[ "$(docker exec "$AGENT" stat -c '%a %u:%g' /data/agent.key)" = "600 $PUID:$PGID" ] \
  || fail "agent key: $(docker exec "$AGENT" stat -c '%a %u:%g' /data/agent.key)"
[ -z "$(docker port "$AGENT")" ] || fail "the agent publishes ports: $(docker port "$AGENT")"

step "the agent container becomes healthy (health check in agent mode)"
for _ in $(seq 1 90); do
  [ "$(docker inspect -f '{{.State.Health.Status}}' "$AGENT")" = healthy ] && break
  sleep 1
done
[ "$(docker inspect -f '{{.State.Health.Status}}' "$AGENT")" = healthy ] \
  || fail "agent health: $(docker inspect -f '{{json .State.Health}}' "$AGENT")"

AH="/hosts/$HOST_ID"

step "container list through the agent shows the server's and the agent's containers"
call GET "$AH/containers?all=1"
want 200 "container list through the agent"
jq -e --arg s "$SERVER_ID" --arg a "$AGENT_ID" '(map(.id) | index($s)) and (map(.id) | index($a))' <<<"$BODY" >/dev/null \
  || fail "list through the agent lacks the server or agent container"

step "cross-host self-protection: the agent's and the server's containers get 409 through the agent host"
for target in "$AGENT_ID" "$SERVER_ID"; do
  for action in stop kill pause; do
    call POST "$AH/containers/$target/$action"
    want 409 "$action of a BoxShip container through the agent host"
  done
done
call DELETE "$AH/containers/${AGENT}?force=1"
want 409 "remove of the agent's container"
for c in "$SERVER" "$AGENT"; do
  [ "$(docker inspect -f '{{.State.Status}}' "$c")" = running ] || fail "$c is no longer running"
done

step "pull busybox:latest through the agent streams progress and ends with done"
docker image inspect busybox:latest >/dev/null 2>&1 || PULLED=1
MAXT=300 jcall POST "$AH/images/pull" '{"ref":"busybox:latest"}'
want 200 "pull through the agent"
printf '%s\n' "$BODY" >"$WORK/pull.ndjson"
stream_ok "$WORK/pull.ndjson" "pull through the agent"
docker image inspect busybox:latest >/dev/null || fail "busybox:latest is not on the engine after the pull"

step "create volume $VOL through the agent host; start $WORKLOAD on it"
jcall POST "$AH/volumes" "$(jq -nc --arg n "$VOL" '{name:$n, driver:"local", labels:{}}')"
want 201 "volume create through the agent"
docker run -d --name "$WORKLOAD" --init --stop-timeout 2 -v "$VOL:/data" busybox:latest \
  sh -c 'echo out; echo err >&2; trap "exit 0" TERM; while :; do sleep 1; done' >/dev/null
sleep 2

step "logs through the agent hold stdout and stderr"
call GET "$AH/containers/$WORKLOAD/logs?tail=10"
want 200 "logs through the agent"
if ! grep -qx out <<<"$BODY" || ! grep -qx err <<<"$BODY"; then
  fail "logs through the agent lack stdout or stderr: $(cat -v <<<"$BODY")"
fi

step "console through the agent (ws-probe): /bin/sh runs and writes into the volume"
# shellcheck disable=SC2016
probe exec "$AH/containers/$WORKLOAD/exec" --send 'echo dp-$((40+2)) > /data/hello.txt; cat /data/hello.txt
' --expect dp-42 --timeout 30 || fail "console through the agent"
[ "$(docker exec "$WORKLOAD" cat /data/hello.txt)" = dp-42 ] || fail "the console did not write /data/hello.txt"

step "console hang-up: no /bin/sh is left after the console closed without 'exit'"
left=""
for _ in $(seq 1 10); do
  call GET "$AH/containers/$WORKLOAD/top"
  want 200 "top through the agent"
  left="$(jq '[.processes[] | select(.[-1] == "/bin/sh")] | length' <<<"$BODY")"
  [ "$left" = 0 ] && break
  sleep 0.5
done
[ "$left" = 0 ] || fail "$left console shell(s) still run after the console closed: $(jq -c '.processes' <<<"$BODY")"

step "stats through the agent (ws-probe)"
probe stats "$AH/containers/$WORKLOAD/stats" --timeout 30 || fail "no stats sample through the agent"

step "events through the agent see $WORKLOAD start again after a restart"
rm -f "$WORK/events.ready"
BOXSHIP_COOKIE="$(cookie_of "$JAR")" node "$PROBE" events "ws://127.0.0.1:${PORT}/api$AH/events?type=container" \
  --type container --action start --name "$WORKLOAD" --ready "$WORK/events.ready" --timeout 60 >"$WORK/events.out" 2>&1 &
EVENTS_PID=$!
for _ in $(seq 1 50); do [ -f "$WORK/events.ready" ] && break; sleep 0.2; done
[ -f "$WORK/events.ready" ] || fail "events socket through the agent did not open: $(cat "$WORK/events.out")"
sleep 1
MAXT=60 call POST "$AH/containers/$WORKLOAD/restart"
want 204 "restart through the agent"
if ! wait "$EVENTS_PID"; then
  EVENTS_PID=""
  fail "no start event through the agent: $(cat "$WORK/events.out")"
fi
EVENTS_PID=""

step "live stream: containers made and removed with the docker CLI arrive within 2 s, for both hosts"
live_open() { # appends, so emptying the file starts a clean one
  curl -sS -N --max-time 600 -b "$JAR" "$BASE/api/updates/events" >>"$WORK/live.raw" 2>/dev/null &
  LIVE_PID=$!
}
live_open
live() { sed -n 's/^data: //p' "$WORK/live.raw" | jq -c "$@" 2>/dev/null; }
# live_wait SECONDS JQ [ARGS]: one message matches within the time.
live_wait() {
  local end=$(($(date +%s%N) / 1000000 + $1 * 1000)) filter="$2"
  shift 2
  while :; do
    [ -z "$(live "$@" "select($filter)")" ] || return 0
    [ $(($(date +%s%N) / 1000000)) -lt "$end" ] || return 1
    sleep 0.05
  done
}
# shellcheck disable=SC2016
live_wait 10 '.type == "hello" and .version == $v' --arg v "$VERSION" || fail "the stream did not start with hello: $(cat "$WORK/live.raw")"
[ "$(live '.type' | head -n 1)" = '"hello"' ] || fail "hello is not the first message: $(head -c 500 "$WORK/live.raw")"
for h in local "$HOST_ID"; do
  # shellcheck disable=SC2016
  live_wait 20 '.type == "host" and .hostId == $h and .watching' --arg h "$h" || fail "the events of host $h are not read: $(cat "$WORK/live.raw")"
done
sleep 3 # the first message of all kinds is out
docker create --name "$LIVEBOX" busybox:latest true >"$WORK/live.id"
for what in created removed; do
  [ "$what" = created ] || { sleep 3; : >"$WORK/live.raw"; docker rm "$LIVEBOX" >/dev/null; }
  for h in local "$HOST_ID"; do
    # shellcheck disable=SC2016
    live_wait 2 '.type == "engine" and .hostId == $h and (.kinds | index("container")) and ((.ids // []) | index($id))' \
      --arg h "$h" --arg id "$(cat "$WORK/live.id")" || fail "no engine message within 2 s for a container $what on $h: $(cat "$WORK/live.raw")"
  done
done

step "image build through the agent (Dockerfile mode)"
printf 'FROM busybox:latest\nRUN echo built > /built\n' >"$WORK/Dockerfile"
code="$(curl --max-time 300 -sS -b "$JAR" -H 'X-Requested-With: boxship' -H "X-CSRF-Token: $CSRF" \
  -o "$WORK/build.ndjson" -w '%{http_code}' -X POST \
  --form-string "options=$(jq -nc --arg t "$BUILD:1" '{mode:"dockerfile", tags:[$t]}')" \
  -F "dockerfile=@$WORK/Dockerfile" "$BASE/api$AH/images/build" || true)"
err="$(jq -rs '[.[] | select(.error) | .error] | first // empty' "$WORK/build.ndjson" 2>/dev/null || echo unreadable)"
if [ "$code" = 200 ] && [ -z "$err" ] && jq -se 'last | .done == true' "$WORK/build.ndjson" >/dev/null 2>&1; then
  BUILD_ID="$(jq -rs 'last | .imageId' "$WORK/build.ndjson")"
  [ "$(docker run --rm "$BUILD:1" cat /built)" = built ] || soft_fail "the image built through the agent lacks /built"
else
  soft_fail "build through the agent: HTTP $code: ${err:-$(tail -c 300 "$WORK/build.ndjson")}"
fi

step "export and import through the agent keep the image"
BB_ID="$(docker image inspect -f '{{.Id}}' busybox:latest)"
code="$(curl --max-time 120 -sS -b "$JAR" -H 'X-Requested-With: boxship' -D "$WORK/exp.headers" \
  -o "$WORK/exp.tar" -w '%{http_code}' "$BASE/api$AH/images/${BB_ID#sha256:}/export" || true)"
[ "$code" = 200 ] || fail "export through the agent returned $code"
grep -qi '^content-disposition: attachment' "$WORK/exp.headers" || fail "export is not an attachment"
grep -qx manifest.json <<<"$(tar -tf "$WORK/exp.tar")" || fail "export through the agent has no manifest.json"
MAXT=120 call POST "$AH/images/import" -H 'Content-Type: application/x-tar' --data-binary "@$WORK/exp.tar"
want 200 "import through the agent"
printf '%s\n' "$BODY" >"$WORK/import.ndjson"
stream_ok "$WORK/import.ndjson" "import through the agent"

step "volume browse through the agent: the helper (agent's image) lists and downloads the console's file"
MAXT=60 call GET "$AH/volumes/$VOL/files?path="
want 200 "volume listing through the agent"
jq -e 'any(.entries[]; .name == "hello.txt" and .type == "file")' <<<"$BODY" >/dev/null || fail "listing lacks hello.txt: $BODY"
MAXT=60 call GET "$AH/volumes/$VOL/files/content?path=hello.txt"
want 200 "download through the agent"
[ "$BODY" = dp-42 ] || fail "downloaded hello.txt is '$BODY'"
[ -z "$(docker ps -aq --filter label=boxship.helper=volume-browse)" ] || fail "volume helper containers were left behind"

step "the join token is single use: a second agent with it is refused, the host keeps its key"
FINGERPRINT="$(host_field .agent.fingerprint)"
docker volume create "$AGENTDATA2" >/dev/null
run_agent "$AGENT2" "$AGENTDATA2" "$TOKEN"
for _ in $(seq 1 30); do
  logs_have "$AGENT2" "join token rejected" && break
  sleep 1
done
logs_have "$AGENT2" "join token rejected" || fail "the second agent was not refused: $(docker logs "$AGENT2" 2>&1 | tail -5)"
[ "$(host_field .status)" = online ] && [ "$(host_field .agent.fingerprint)" = "$FINGERPRINT" ] \
  || fail "the host changed after the reused token: $(host_field '.')"
docker rm -f "$AGENT2" >/dev/null

step "the agent reconnects with its key after a restart"
CONNECTED="$(host_field .agent.connectedAt)"
docker restart "$AGENT" >/dev/null
for _ in $(seq 1 60); do
  [ "$(host_field .status)" = online ] && [ "$(host_field .agent.connectedAt)" != "$CONNECTED" ] && break
  sleep 1
done
[ "$(host_field .status)" = online ] && [ "$(host_field .agent.connectedAt)" != "$CONNECTED" ] \
  || fail "the agent did not reconnect after a restart: $(host_field '.')"

step "users: create smoke-user (forced password change) with access to the agent host only"
UPW1="$(openssl rand -hex 12)"
UPW2="$(openssl rand -hex 12)"
jcall POST /users "$(jq -nc --arg p "$UPW1" '{username:"smoke-user", password:$p, isAdmin:false}')"
want 201 "create user"
USER_ID="$(jq -r .id <<<"$BODY")"
jcall PUT "/users/$USER_ID/hosts" "$(jq -nc --arg h "$HOST_ID" --arg v "$(jq -r .hostsVersion <<<"$BODY")" '{hostIds:[$h], version:$v}')"
want 200 "grant the agent host"

step "smoke-user must change the password first (403 password_change_required)"
login "$UJAR" smoke-user "$UPW1"
want 200 "smoke-user sign-in"
UCSRF="$(jq -r .csrfToken <<<"$BODY")"
[ "$(jq -r .user.mustChangePassword <<<"$BODY")" = true ] || fail "mustChangePassword is not set: $BODY"
as_user call GET /hosts
want 403 "hosts before the password change"
[ "$(jq -r .code <<<"$BODY")" = password_change_required ] || fail "403 without code password_change_required: $BODY"

step "after the change smoke-user sees only the agent host; local is 404"
as_user jcall POST /account/password "$(jq -nc --arg c "$UPW1" --arg n "$UPW2" '{current:$c, new:$n}')"
want 200 "password change"
as_user call GET /hosts
want 200 "smoke-user host list"
[ "$(jq -c 'map(.id)' <<<"$BODY")" = "[\"$HOST_ID\"]" ] || fail "smoke-user sees $(jq -c 'map(.id)' <<<"$BODY")"
as_user call GET /hosts/local/containers
want 404 "smoke-user on the local host"
as_user call GET "$AH/containers"
want 200 "smoke-user on the agent host"

step "smoke-user gets no console in BoxShip's containers (403); a denied host is 404"
for c in "$SERVER" "$AGENT"; do
  code="$(ws_status "$UJAR" "$AH/containers/$c/exec")"
  if [ "$code" != 403 ] || ! grep -q "only administrators" "$WORK/ws.body"; then
    fail "smoke-user console in $c: $code $(cat "$WORK/ws.body"), want 403 for administrators only"
  fi
done
code="$(ws_status "$UJAR" "/hosts/local/containers/$SERVER/exec")"
[ "$code" = 404 ] || fail "smoke-user console on the local host: $code, want 404"

step "two-factor: set up and turn on with a TOTP code computed from the secret"
as_user jcall POST /account/two-factor/setup "$(jq -nc --arg p "$UPW2" '{password:$p}')"
want 200 "two-factor setup"
SECRET="$(jq -r .secret <<<"$BODY")"
[[ "$(jq -r .qr <<<"$BODY")" == data:image/png\;base64,* ]] || fail "setup has no QR data URL"
as_user jcall POST /account/two-factor/enable "$(jq -nc --arg c "$(totp "$SECRET")" '{code:$c}')"
want 200 "two-factor enable"
[ "$(jq '.recoveryCodes | length' <<<"$BODY")" = 10 ] || fail "enable did not return 10 recovery codes"
RC1="$(jq -r '.recoveryCodes[0]' <<<"$BODY")"
RC2="$(jq -r '.recoveryCodes[1]' <<<"$BODY")"
RC3="$(jq -r '.recoveryCodes[2]' <<<"$BODY")"
as_user call POST /auth/logout
want 204 "sign out"

step "two-factor: the password alone gives a challenge, no session; a wrong code is 401"
login "$UJAR" smoke-user "$UPW2"
want 200 "password step"
CHALLENGE="$(jq -r '.twoFactor.challenge // empty' <<<"$BODY")"
[ -n "$CHALLENGE" ] || fail "no two-factor challenge: $BODY"
if has_session "$UJAR"; then fail "the password step set a session cookie"; fi
WRONG=000000
for off in -30 0 30; do [ "$(totp "$SECRET" "$off")" != "$WRONG" ] || WRONG=111111; done
public "$UJAR" /auth/login/2fa "$(jq -nc --arg ch "$CHALLENGE" --arg c "$WRONG" '{challenge:$ch, code:$c}')"
want 401 "wrong TOTP code"

step "two-factor: the right code (next time step, past the one used to turn it on) signs in"
public "$UJAR" /auth/login/2fa "$(jq -nc --arg ch "$CHALLENGE" --arg c "$(totp "$SECRET" 30)" '{challenge:$ch, code:$c}')"
want 200 "TOTP sign-in"
has_session "$UJAR" || fail "no session after the TOTP step"
UCSRF="$(jq -r .csrfToken <<<"$BODY")"
as_user call POST /auth/logout
want 204 "sign out"

step "two-factor: a recovery code signs in once; used again it is refused"
login "$UJAR" smoke-user "$UPW2"
CHALLENGE="$(jq -r .twoFactor.challenge <<<"$BODY")"
public "$UJAR" /auth/login/2fa "$(jq -nc --arg ch "$CHALLENGE" --arg r "$RC1" '{challenge:$ch, recoveryCode:$r}')"
want 200 "recovery code sign-in"
UCSRF="$(jq -r .csrfToken <<<"$BODY")"
as_user call POST /auth/logout
want 204 "sign out"
login "$UJAR" smoke-user "$UPW2"
CHALLENGE="$(jq -r .twoFactor.challenge <<<"$BODY")"
public "$UJAR" /auth/login/2fa "$(jq -nc --arg ch "$CHALLENGE" --arg r "$RC1" '{challenge:$ch, recoveryCode:$r}')"
want 401 "reused recovery code"
public "$UJAR" /auth/login/2fa "$(jq -nc --arg ch "$CHALLENGE" --arg r "$RC2" '{challenge:$ch, recoveryCode:$r}')"
want 200 "second recovery code"
UCSRF="$(jq -r .csrfToken <<<"$BODY")"

step "smoke-user deletes their own account (password + recovery code); it is gone"
as_user jcall DELETE /account "$(jq -nc --arg p "$UPW2" --arg c "$RC3" '{password:$p, code:$c}')"
want 204 "delete own account"
call GET /users
want 200 "user list"
if jq -e 'any(.[]; .username == "smoke-user")' <<<"$BODY" >/dev/null; then fail "smoke-user is still listed"; fi

step "last admin: deleting the only admin's account and self-demotion are refused (409)"
call GET /auth/me
want 200 "me"
ADMIN_ID="$(jq -r .user.id <<<"$BODY")"
jcall DELETE /account "$(jq -nc --arg p "$PASSWORD" '{password:$p}')"
want 409 "delete the last admin's account"
jcall PATCH "/users/$ADMIN_ID" '{"isAdmin":false}'
want 409 "self-demotion of the last admin"

step "users CLI in the server container: refuses root, lists users, set-password from stdin"
if out="$(docker exec "$SERVER" boxship users list 2>&1)"; then fail "the users CLI ran as root: $out"; fi
grep -q "docker exec -u $PUID:$PGID" <<<"$out" || fail "the root refusal does not say how to run it: $out"
out="$(docker exec -u "$PUID:$PGID" "$SERVER" boxship users list)" || fail "users list: $out"
grep -Eq '^[0-9]+ +smoke +admin' <<<"$out" || fail "users list lacks the admin smoke: $out"
CLIPW1="$(openssl rand -hex 12)"
CLIPW2="$(openssl rand -hex 12)"
jcall POST /users "$(jq -nc --arg p "$CLIPW1" '{username:"smoke-cli", password:$p, isAdmin:false}')"
want 201 "create smoke-cli"
CLI_ID="$(jq -r .id <<<"$BODY")"
printf '%s\n' "$CLIPW2" | docker exec -i -u "$PUID:$PGID" "$SERVER" boxship users set-password smoke-cli >/dev/null \
  || fail "users set-password failed"
login "$WORK/cli.jar" smoke-cli "$CLIPW2"
want 200 "sign-in with the password set by the CLI"
[ "$(jq -r .user.mustChangePassword <<<"$BODY")" = true ] || fail "the CLI password does not force a change: $BODY"
call DELETE "/users/$CLI_ID"
want 204 "delete smoke-cli"

step "removing the host ends the agent's session (4001); the host is gone"
call DELETE "$AH"
want 204 "remove host"
for _ in $(seq 1 30); do
  logs_have "$AGENT" "this host was removed from BoxShip" && break
  sleep 1
done
logs_have "$AGENT" 'this host was removed from BoxShip.*"code":4001' \
  || fail "the agent did not log the removal (4001): $(docker logs "$AGENT" 2>&1 | tail -5)"
call GET /hosts
if jq -e --arg h "$HOST_ID" 'any(.[]; .id == $h)' <<<"$BODY" >/dev/null; then fail "the removed host is still listed"; fi
call GET "$AH/containers"
want 404 "a removed host"

step "docker stop with an open live stream ends within 5 s, exit code 0, and ends the stream"
kill "$LIVE_PID" 2>/dev/null || true
wait "$LIVE_PID" 2>/dev/null || true
: >"$WORK/live.raw"
live_open
live_wait 10 '.type == "hello"' || fail "the live stream did not open: $(cat "$WORK/live.raw")"
before="$(date +%s%N)"
docker stop -t 30 "$SERVER" >/dev/null
took=$((($(date +%s%N) - before) / 1000000))
echo "stopped after $took ms"
[ "$took" -lt 5000 ] || fail "docker stop took $took ms with an open stream"
[ "$(docker inspect -f '{{.State.ExitCode}}' "$SERVER")" = 0 ] || fail "exit code $(docker inspect -f '{{.State.ExitCode}}' "$SERVER") after docker stop"
wait "$LIVE_PID" || true
LIVE_PID=""

if [ "${#SOFT_FAILS[@]}" -gt 0 ]; then
  echo "--- ${#SOFT_FAILS[@]} check(s) failed:" >&2
  printf '  - %s\n' "${SOFT_FAILS[@]}" >&2
  exit 1
fi
echo "agent smoke test passed"
