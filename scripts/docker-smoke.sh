#!/usr/bin/env bash
# End-to-end smoke test of a built BoxShip image against a real engine.
# Usage: scripts/docker-smoke.sh IMAGE   (e.g. boxship:ci)
# Needs docker, curl, jq, openssl, python3, tar (all present on GitHub's ubuntu runners)
# and Node 22 or later for the WebSocket checks (scripts/ws-probe.mjs).
# Everything it creates is named after $PREFIX and removed again by exact name.
# Host-wide actions (image prune) only run when CI=true, i.e. on a throwaway runner.
set -euo pipefail

IMAGE="${1:?usage: docker-smoke.sh IMAGE}"
PREFIX="boxship-smoke-$$"
WORK="$(mktemp -d)"
# Named volumes start root-owned; the entrypoint hands /data to PUID:PGID.
DATA="${PREFIX}-data"
EMPTY="${PREFIX}-empty"
SECRETS="${PREFIX}-secrets" # root-only secret files (Docker secrets check)
SDATA="${PREFIX}-sdata"     # data of the server started from secret files
docker volume create "$DATA" >/dev/null
docker volume create "$EMPTY" >/dev/null
JAR="$WORK/cookies.txt"

PROBE="$(cd "$(dirname "$0")" && pwd)/ws-probe.mjs"
# Names of what the milestone 2 checks create (removed in cleanup by exact name).
VOL="${PREFIX}-vol"
NET="${PREFIX}-net"
IMG="${PREFIX}-img"     # fixture images :a and :b (docker commit), tag :exp
BUILD="${PREFIX}-build" # image built through the API
MADE="${PREFIX}-made"   # container created through the API
ANON_VOL=""             # its anonymous volume, once known
BUILD_ID1=""            # first build, made dangling by the second
PULLED=""               # set when the pull check downloaded busybox:1.36
EVENTS_PID=""
SOFT_FAILS=()           # checks that failed without stopping the run (reported at the end)

PASSWORD="$(openssl rand -hex 16)"
PORT="$(python3 -c 'import socket;s=socket.socket();s.bind(("",0));print(s.getsockname()[1])')"
BASE="http://127.0.0.1:${PORT}"

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    echo "--- smoke test failed (exit $status); logs of ${PREFIX}-app:" >&2
    docker logs "${PREFIX}-app" >&2 2>&1 || true
  fi
  if [ -n "$EVENTS_PID" ]; then kill "$EVENTS_PID" >/dev/null 2>&1 || true; fi
  # shellcheck disable=SC2046
  docker rm -fv $(docker ps -aq --filter "name=${PREFIX}") >/dev/null 2>&1 || true
  # shellcheck disable=SC2046
  docker rm -fv $(docker ps -aq --filter "label=boxship-smoke=${PREFIX}") >/dev/null 2>&1 || true
  docker volume rm -f "$DATA" "$EMPTY" "$VOL" "$SECRETS" "$SDATA" >/dev/null 2>&1 || true
  if [ -n "$ANON_VOL" ]; then docker volume rm -f "$ANON_VOL" >/dev/null 2>&1 || true; fi
  docker network rm "$NET" >/dev/null 2>&1 || true
  docker rmi "$IMG:a" "$IMG:b" "$IMG:exp" "$BUILD:1" >/dev/null 2>&1 || true
  if [ -n "$BUILD_ID1" ]; then docker rmi "$BUILD_ID1" >/dev/null 2>&1 || true; fi
  if [ -n "$PULLED" ]; then docker rmi busybox:1.36 >/dev/null 2>&1 || true; fi
  rm -rf "$WORK" 2>/dev/null || true
  exit "$status"
}
trap cleanup EXIT

step() { echo "==> $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

PUID=1234
PGID=2345

# Same hardening as docker-compose.yaml.
run_app() { # name, data volume, extra docker args...
  local name="$1" dir="$2"
  shift 2
  docker run -d --name "$name" \
    --read-only --tmpfs /tmp --security-opt no-new-privileges:true \
    --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID \
    -e PUID="$PUID" -e PGID="$PGID" \
    -v "$dir:/data" -v /var/run/docker.sock:/var/run/docker.sock \
    "$@" "$IMAGE" >/dev/null
}

wait_healthy() { # name
  for _ in $(seq 1 60); do
    if curl --max-time 10 -fsS "$BASE/api/health" >/dev/null 2>&1; then
      return 0
    fi
    if [ "$(docker inspect -f '{{.State.Running}}' "$1")" != "true" ]; then
      fail "container $1 stopped before becoming healthy"
    fi
    sleep 1
  done
  fail "container $1 not healthy within 60s"
}

api() { # extra curl args...; prints the body, then the HTTP status on its own line
  curl --max-time 10 -sS -b "$JAR" -c "$JAR" -H 'X-Requested-With: boxship' -w '\n%{http_code}' "$@"
}

# call METHOD PATH [extra curl args...]: one API request with the session (and the
# CSRF token unless GET). Sets CODE (000 when curl failed) and BODY. MAXT sets the
# time limit in seconds (default 30): `MAXT=120 call …`.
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

# jcall METHOD PATH JSON: call with a JSON body.
jcall() {
  local method="$1" path="$2" json="$3"
  call "$method" "$path" -H 'Content-Type: application/json' --data-binary "$json"
}

want() { # code what: fail unless the last call returned code
  [ "$CODE" = "$1" ] || fail "$2 returned $CODE, want $1: $BODY"
}

# stream_ok FILE WHAT: an NDJSON progress stream ended with a done line and has no
# error line; otherwise fail with the engine's message.
stream_ok() {
  local f="$1" what="$2" err
  err="$(jq -rs '[.[] | select(.error) | .error] | first // empty' "$f" 2>/dev/null || echo "unreadable stream")"
  [ -z "$err" ] || fail "$what: engine error: $err"
  jq -se 'last | .done == true' "$f" >/dev/null 2>&1 || fail "$what: stream did not end with a done line: $(tail -c 500 "$f")"
}

soft_fail() { # message: record a failure, keep going, fail at the end
  echo "FAIL (continuing): $*" >&2
  SOFT_FAILS+=("$*")
}

cookie() { awk -F'\t' '$6 == "boxship_session" {print $7}' "$JAR"; }

probe() { # mode path [options...]: run the WebSocket probe against $BASE
  local mode="$1" path="$2"
  shift 2
  BOXSHIP_COOKIE="$(cookie)" BOXSHIP_CSRF="$CSRF" node "$PROBE" "$mode" "ws://127.0.0.1:${PORT}/api$path" "$@"
}

step "start BoxShip on port $PORT"
run_app "${PREFIX}-app" "$DATA" -p "127.0.0.1:${PORT}:8080" \
  -e BOXSHIP_ADMIN_USERNAME=smoke -e "BOXSHIP_ADMIN_PASSWORD=$PASSWORD"
wait_healthy "${PREFIX}-app"

step "runs as PUID:PGID with no capabilities, and owns /data"
status="$(docker exec "${PREFIX}-app" cat /proc/1/status)"
[ "$(awk '/^Uid:/ {print $2}' <<<"$status")" = "$PUID" ] || fail "PID 1 is not uid $PUID: $(grep -E '^(Uid|Gid):' <<<"$status")"
[ "$(awk '/^Gid:/ {print $2}' <<<"$status")" = "$PGID" ] || fail "PID 1 is not gid $PGID"
[ "$(awk '/^CapEff:/ {print $2}' <<<"$status")" = "0000000000000000" ] || fail "PID 1 kept capabilities: $(grep ^Cap <<<"$status")"
[ "$(docker exec "${PREFIX}-app" stat -c %u:%g /data)" = "$PUID:$PGID" ] || fail "/data not owned by $PUID:$PGID"

step "health answers without a session, but tells no version"
health="$(curl --max-time 10 -fsS "$BASE/api/health")"
[ "$(jq -r .status <<<"$health")" = "ok" ] || fail "health status: $health"
[ -z "$(jq -r '.version // empty' <<<"$health")" ] || fail "health tells the version without a session: $health"

step "login with the right password"
resp="$(api -X POST "$BASE/api/auth/login" -H 'Content-Type: application/json' \
  -d "$(jq -n --arg p "$PASSWORD" '{username:"smoke",password:$p}')")"
code="${resp##*$'\n'}"
body="${resp%$'\n'*}"
[ "$code" = "200" ] || fail "login returned $code: $body"
CSRF="$(jq -r '.csrfToken // empty' <<<"$body")"
[ -n "$CSRF" ] || fail "login returned no csrfToken: $body"
grep -q boxship_session "$JAR" || fail "no boxship_session cookie set"

step "health reports the version to a signed-in caller"
health="$(curl --max-time 10 -fsS -b "$JAR" "$BASE/api/health")"
[ -n "$(jq -r '.version // empty' <<<"$health")" ] || fail "signed-in health has no version: $health"

step "login with a wrong password"
code="$(curl --max-time 10 -sS -o /dev/null -w '%{http_code}' -X POST "$BASE/api/auth/login" \
  -H 'X-Requested-With: boxship' -H 'Content-Type: application/json' \
  -d '{"username":"smoke","password":"definitely-wrong-password"}')"
[ "$code" = "401" ] || fail "wrong password returned $code, want 401"

step "local host is online"
resp="$(api "$BASE/api/hosts")"
[ "${resp##*$'\n'}" = "200" ] || fail "hosts returned: $resp"
[ "$(jq -r '.[] | select(.id=="local") | .status' <<<"${resp%$'\n'*}")" = "online" ] \
  || fail "local host not online: $resp"

step "start a labelled busybox container"
docker run -d --name "${PREFIX}-busybox" --init --stop-timeout 2 --label boxship-smoke="${PREFIX}" busybox \
  sh -c 'echo out; echo err >&2; sleep 300' >/dev/null
CID="$(docker inspect -f '{{.Id}}' "${PREFIX}-busybox")"

step "container list contains it"
resp="$(api "$BASE/api/hosts/local/containers?all=1")"
[ "${resp##*$'\n'}" = "200" ] || fail "container list returned: $resp"
jq -e --arg id "$CID" '.[] | select(.id==$id)' <<<"${resp%$'\n'*}" >/dev/null \
  || fail "container $CID not listed"

step "its logs hold stdout and stderr, demultiplexed"
sleep 2
LOGS="$WORK/logs.txt"
code="$(api -o "$LOGS" "$BASE/api/hosts/local/containers/$CID/logs?tail=10")"
code="${code##*$'\n'}"
[ "$code" = "200" ] || fail "logs returned $code: $(cat "$LOGS")"
grep -aqx out "$LOGS" || fail "logs lack stdout line: $(cat -v "$LOGS")"
grep -aqx err "$LOGS" || fail "logs lack stderr line: $(cat -v "$LOGS")"
if grep -aq $'^[\x01\x02]' "$LOGS"; then
  fail "logs contain stdcopy frame headers: $(cat -v "$LOGS")"
fi

step "stop it"
code="$(api -o /dev/null -X POST -H "X-CSRF-Token: $CSRF" "$BASE/api/hosts/local/containers/$CID/stop")"
code="${code##*$'\n'}"
[ "$code" = "204" ] || fail "stop returned $code, want 204"

step "force-remove it"
code="$(api -o /dev/null -X DELETE -H "X-CSRF-Token: $CSRF" "$BASE/api/hosts/local/containers/$CID?force=1")"
code="${code##*$'\n'}"
[ "$code" = "204" ] || fail "remove returned $code, want 204"

# ---------------------------------------------------------------------------
# Milestone 2: the whole single-host API against the real engine.
H="/hosts/local"
SELF_ID="$(docker inspect -f '{{.Id}}' "${PREFIX}-app")"

step "BoxShip finds its own container"
call GET /hosts
want 200 "hosts"
got="$(jq -r '.[] | select(.id=="local") | .selfContainerId // empty' <<<"$BODY")"
[ "$got" = "$SELF_ID" ] || fail "selfContainerId is '$got', want $SELF_ID (self detection failed: self-protection and volume browsing are off)"

step "host overview and disk usage"
call GET "$H/overview"
want 200 "overview"
[ -n "$(jq -r '.info.serverVersion // empty' <<<"$BODY")" ] || fail "overview has no serverVersion: $BODY"
MAXT=120 call GET "$H/disk-usage"
want 200 "disk usage"
jq -e '.images.count >= 1' <<<"$BODY" >/dev/null || fail "disk usage counts no images: $BODY"

step "self-protection: stop, kill, pause, remove, recreate and disconnect of its own container are refused"
for action in stop kill pause; do
  call POST "$H/containers/$SELF_ID/$action"
  want 409 "$action of BoxShip's own container"
done
call DELETE "$H/containers/${PREFIX}-app?force=1"
want 409 "remove of BoxShip's own container (by name)"
jcall POST "$H/containers/$SELF_ID/recreate" '{"spec":{"image":"busybox"}}'
want 409 "recreate of BoxShip's own container"
jcall POST "$H/networks/bridge/disconnect" "$(jq -nc --arg c "$SELF_ID" '{container:$c}')"
want 409 "disconnect of BoxShip's own container"
[ "$(docker inspect -f '{{.State.Status}}' "${PREFIX}-app")" = running ] || fail "BoxShip's container is no longer running"

step "pull busybox:1.36 with streamed progress"
docker image inspect busybox:1.36 >/dev/null 2>&1 || PULLED=1
code="$(api --max-time 300 -o "$WORK/pull.ndjson" -X POST -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' -d '{"ref":"busybox:1.36"}' "$BASE/api$H/images/pull" || true)"
code="${code##*$'\n'}"
[ "$code" = 200 ] || fail "pull returned $code: $(cat "$WORK/pull.ndjson")"
stream_ok "$WORK/pull.ndjson" "pull busybox:1.36"
[ "$(jq -rs 'last | .tags[0]' "$WORK/pull.ndjson")" = "busybox:1.36" ] || fail "pull done line: $(tail -n1 "$WORK/pull.ndjson")"
jq -se 'any(.[]; (.status // "") != "")' "$WORK/pull.ndjson" >/dev/null || fail "pull streamed no progress lines"
if [ -n "$PULLED" ]; then
  jq -se 'any(.[]; (.id // "") != "" and (.status // "") != "")' "$WORK/pull.ndjson" >/dev/null \
    || fail "a fresh pull streamed no per-layer progress: $(head -c 1000 "$WORK/pull.ndjson")"
fi
docker image inspect busybox:1.36 >/dev/null || fail "busybox:1.36 is not on the engine after the pull"

step "fixture images $IMG:a and $IMG:b (different ENV and LABEL)"
docker create --name "${PREFIX}-imgsrc" busybox >/dev/null
docker commit --change 'CMD ["sh"]' --change 'ENV BOXSHIP_IMG=a' --change 'LABEL boxship-smoke-img=a' "${PREFIX}-imgsrc" "$IMG:a" >/dev/null
docker commit --change 'CMD ["sh"]' --change 'ENV BOXSHIP_IMG=b' --change 'LABEL boxship-smoke-img=b' "${PREFIX}-imgsrc" "$IMG:b" >/dev/null
docker rm "${PREFIX}-imgsrc" >/dev/null

step "create volume $VOL through the API"
jcall POST "$H/volumes" "$(jq -nc --arg n "$VOL" --arg p "$PREFIX" '{name:$n, driver:"local", labels:{"boxship-smoke":$p}}')"
want 201 "volume create"
[ "$(jq -r .name <<<"$BODY")" = "$VOL" ] || fail "volume create answered: $BODY"

step "event stream: connect (waits for the start of $MADE)"
rm -f "$WORK/events.ready"
# node itself in the background (not the probe function), so $! is its PID.
BOXSHIP_COOKIE="$(cookie)" node "$PROBE" events "ws://127.0.0.1:${PORT}/api$H/events?type=container" \
  --type container --action start --name "$MADE" --ready "$WORK/events.ready" --timeout 60 >"$WORK/events.out" 2>&1 &
EVENTS_PID=$!
for _ in $(seq 1 50); do [ -f "$WORK/events.ready" ] && break; sleep 0.2; done
[ -f "$WORK/events.ready" ] || fail "events socket did not open: $(cat "$WORK/events.out")"
sleep 1 # the server subscribes to the engine right after the handshake

step "create $MADE from a spec (named + anonymous volume, env, label, restart policy) and start it"
# sh as PID 1 with a TERM trap, so a stop (recreate) takes about a second.
spec="$(jq -nc --arg img "$IMG:a" --arg name "$MADE" --arg vol "$VOL" --arg p "$PREFIX" '{
  spec: {
    image: $img, name: $name,
    cmd: ["sh", "-c", "trap \"exit 0\" TERM; while :; do sleep 1; done"],
    env: ["BOXSHIP_SMOKE=one"], labels: {"boxship-smoke": $p},
    mounts: [{type: "volume", source: $vol, target: "/data"}, {type: "volume", source: "", target: "/anon"}],
    restart: {name: "unless-stopped"}
  },
  pull: "never", start: true}')"
MAXT=60 jcall POST "$H/containers" "$spec"
want 201 "container create"
MADE_ID="$(jq -r .id <<<"$BODY")"
[ "$(docker inspect -f '{{.Id}} {{.State.Status}}' "$MADE")" = "$MADE_ID running" ] || fail "$MADE is not running under the returned ID"
ANON_VOL="$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/anon"}}{{.Name}}{{end}}{{end}}' "$MADE")"
[ -n "$ANON_VOL" ] || fail "$MADE has no anonymous volume on /anon"

step "the event stream saw $MADE start"
if ! wait "$EVENTS_PID"; then
  EVENTS_PID=""
  fail "no start event for $MADE: $(cat "$WORK/events.out")"
fi
EVENTS_PID=""
cat "$WORK/events.out"

step "inspect $MADE by name"
call GET "$H/containers/$MADE"
want 200 "inspect"
jq -e --arg id "$MADE_ID" --arg n "/$MADE" '.Id == $id and .Name == $n and (.Config.Env | index("BOXSHIP_SMOKE=one"))' <<<"$BODY" >/dev/null \
  || fail "inspect does not show $MADE with BOXSHIP_SMOKE=one: $(head -c 500 <<<"$BODY")"

step "console: without the auth frame the socket is closed and no exec is created"
execs() { docker inspect -f '{{json .ExecIDs}}' "$MADE" | jq length; }
[ "$(execs)" = 0 ] || fail "$MADE already has exec instances"
probe noauth "$H/containers/$MADE/exec" --timeout 20 || fail "console without auth frame was not closed with 1008"

step "console: a cross-site Origin is refused (403)"
code="$(curl --max-time 10 -sS -o /dev/null -w '%{http_code}' -b "$JAR" \
  -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' \
  -H 'Sec-WebSocket-Key: c21va2UtdGVzdC1rZXktMQ==' -H 'Origin: http://evil.example' \
  "$BASE/api$H/containers/$MADE/exec" || true)"
[ "$code" = 403 ] || fail "console handshake with a foreign Origin returned $code, want 403"
[ "$(execs)" = 0 ] || fail "a refused console created an exec: $(docker inspect -f '{{json .ExecIDs}}' "$MADE")"

step "console: /bin/sh runs in the container (auth frame, TTY, stdin; the custom detach keys are accepted)"
# The arithmetic runs in the container's shell: the TTY echo of the input shows
# "dp-$((40+2))", only the shell's output shows dp-42.
# shellcheck disable=SC2016
probe exec "$H/containers/$MADE/exec" --send 'echo dp-$((40+2)) > /data/hello.txt; cat /data/hello.txt
' --expect dp-42 --timeout 30 || fail "console check failed"
[ "$(docker exec "$MADE" cat /data/hello.txt)" = dp-42 ] || fail "the console did not write /data/hello.txt in $MADE"

step "console hang-up: no /bin/sh is left after the socket closed without 'exit'"
# The server hangs the shell up (Ctrl-C, Ctrl-D) when the console closes.
left=""
for _ in $(seq 1 10); do
  call GET "$H/containers/$MADE/top"
  want 200 "top"
  left="$(jq '[.processes[] | select(.[-1] == "/bin/sh")] | length' <<<"$BODY")"
  [ "$left" = 0 ] && break
  sleep 0.5
done
[ "$left" = 0 ] || fail "$left console shell(s) still run in $MADE after the console closed: $(jq -c '[.processes[] | select(.[-1] == "/bin/sh")]' <<<"$BODY")"

step "stats socket sends a sample; top lists the sleep process"
probe stats "$H/containers/$MADE/stats" --timeout 30 || fail "no stats sample"
call GET "$H/containers/$MADE/top"
want 200 "top"
jq -e '.titles | length > 0' <<<"$BODY" >/dev/null || fail "top has no titles: $BODY"
jq -e 'any(.processes[]; .[-1] | test("sleep"))' <<<"$BODY" >/dev/null || fail "top lists no sleep process: $BODY"

step "edit (recreate): change an env var; named and anonymous volume data survive"
docker exec "$MADE" sh -c 'echo anon-ok > /anon/keep.txt'
call GET "$H/containers/$MADE/spec"
want 200 "spec"
jq -e --arg v "$ANON_VOL" 'any(.mounts[]; .target == "/anon" and .source == $v)' <<<"$BODY" >/dev/null \
  || fail "spec does not pin the anonymous volume $ANON_VOL: $BODY"
jq -e '(.env | index("BOXSHIP_IMG=a")) == null' <<<"$BODY" >/dev/null || fail "spec repeats the image's ENV (image defaults frozen): $BODY"
spec="$(jq -c '{spec: (.env = ((.env // []) | map(select(startswith("BOXSHIP_SMOKE=") | not)) + ["BOXSHIP_SMOKE=two"])), pull: "never"}' <<<"$BODY")"
MAXT=120 jcall POST "$H/containers/$MADE/recreate" "$spec"
want 200 "recreate (env)"
NEW_ID="$(jq -r .id <<<"$BODY")"
[ "$NEW_ID" != "$MADE_ID" ] || fail "recreate kept the old ID"
[ "$(docker inspect -f '{{.Id}} {{.State.Status}}' "$MADE")" = "$NEW_ID running" ] || fail "$MADE is not the new, running container"
docker inspect -f '{{json .Config.Env}}' "$MADE" | jq -e 'index("BOXSHIP_SMOKE=two") and (index("BOXSHIP_SMOKE=one") | not)' >/dev/null \
  || fail "env after recreate: $(docker inspect -f '{{json .Config.Env}}' "$MADE")"
[ "$(docker exec "$MADE" cat /anon/keep.txt)" = anon-ok ] || fail "the anonymous volume's data did not survive the recreate"
[ "$(docker exec "$MADE" cat /data/hello.txt)" = dp-42 ] || fail "the named volume's data did not survive the recreate"
[ -z "$(docker ps -aq --filter "name=${MADE}-bs-old-")" ] || fail "an old container was left behind: $(docker ps -a --filter "name=${MADE}-bs-old-")"
MADE_ID="$NEW_ID"

step "edit (recreate): a new image tag brings the new image's defaults (ENV, LABEL)"
call GET "$H/containers/$MADE/spec"
want 200 "spec"
spec="$(jq -c --arg img "$IMG:b" '{spec: (.image = $img), pull: "never"}' <<<"$BODY")"
MAXT=120 jcall POST "$H/containers/$MADE/recreate" "$spec"
want 200 "recreate (image a → b)"
env="$(docker inspect -f '{{json .Config.Env}}' "$MADE")"
jq -e 'index("BOXSHIP_IMG=b") and (index("BOXSHIP_IMG=a") | not) and index("BOXSHIP_SMOKE=two")' <<<"$env" >/dev/null \
  || fail "env after the image change (want BOXSHIP_IMG=b, no BOXSHIP_IMG=a, BOXSHIP_SMOKE=two): $env"
[ "$(docker inspect -f '{{index .Config.Labels "boxship-smoke-img"}}' "$MADE")" = b ] || fail "image label frozen: $(docker inspect -f '{{json .Config.Labels}}' "$MADE")"
[ "$(docker exec "$MADE" cat /anon/keep.txt)" = anon-ok ] || fail "the anonymous volume's data did not survive the image change"
MADE_ID="$(docker inspect -f '{{.Id}}' "$MADE")"

step "edit (recreate): a dependant (--network container:) gives 409 unless force"
docker run -d --name "${PREFIX}-dep" --label boxship-smoke="${PREFIX}" --network "container:$MADE" busybox sleep 300 >/dev/null
call GET "$H/containers/$MADE/spec"
want 200 "spec"
spec="$(jq -c '{spec: ., pull: "never"}' <<<"$BODY")"
MAXT=120 jcall POST "$H/containers/$MADE/recreate" "$spec"
want 409 "recreate with a dependant"
[ "$(jq -r .field <<<"$BODY")" = force ] || fail "409 without field=force: $BODY"
[ "$(docker inspect -f '{{.Id}}' "$MADE")" = "$MADE_ID" ] || fail "a refused recreate changed the container"
MAXT=120 jcall POST "$H/containers/$MADE/recreate" "$(jq -c '.force = true' <<<"$spec")"
want 200 "recreate with force"
jq -e --arg d "${PREFIX}-dep" 'any(.warnings[]; contains($d))' <<<"$BODY" >/dev/null || fail "force recreate does not warn about the dependant: $BODY"
docker rm -f "${PREFIX}-dep" >/dev/null
old="$(docker ps -aq --filter "name=${MADE}-bs-old-")"
if [ -n "$old" ]; then
  # Allowed (reported as a warning), but say so: the engine kept the old container.
  echo "    NOTE: the old container was kept after the forced recreate: $(jq -c .warnings <<<"$BODY")"
  docker rm -f "$old" >/dev/null
fi
MADE_ID="$(docker inspect -f '{{.Id}}' "$MADE")"

step "volume browser: list, download, refuse '..' and symlinks; no helper or volume left behind"
docker exec "$MADE" ln -s /etc/passwd /data/pw
docker exec "$MADE" ln -s ../../../../etc/passwd /data/up
dangling_before="$(docker volume ls -q --filter dangling=true | sort)"
MAXT=60 call GET "$H/volumes/$VOL/files?path="
want 200 "volume listing"
jq -e 'any(.entries[]; .name == "hello.txt" and .type == "file")' <<<"$BODY" >/dev/null || fail "listing lacks hello.txt: $BODY"
jq -e 'any(.entries[]; .name == "pw" and .type == "symlink" and .target == "/etc/passwd")' <<<"$BODY" >/dev/null \
  || fail "listing does not show the symlink pw with its target: $BODY"
MAXT=60 call GET "$H/volumes/$VOL/files/content?path=hello.txt" -D "$WORK/dl.headers"
want 200 "file download"
[ "$BODY" = dp-42 ] || fail "downloaded hello.txt is '$BODY', want dp-42"
grep -qi '^content-disposition: attachment' "$WORK/dl.headers" || fail "download is not an attachment: $(cat "$WORK/dl.headers")"
call GET "$H/volumes/$VOL/files?path=../etc"
want 400 "listing with '..'"
for link in pw up; do
  MAXT=60 call GET "$H/volumes/$VOL/files/content?path=$link"
  case "$CODE" in 4??) ;; *) fail "reading the symlink $link returned $CODE, want 4xx: $(head -c 200 <<<"$BODY")" ;; esac
  if grep -q 'root:' <<<"$BODY"; then fail "the symlink $link leaked a passwd file"; fi
done
[ -z "$(docker ps -aq --filter label=boxship.helper=volume-browse)" ] || fail "helper containers left: $(docker ps -a --filter label=boxship.helper=volume-browse)"
[ -z "$(docker ps -aq --filter name=boxship-helper-)" ] || fail "boxship-helper-* containers left: $(docker ps -a --filter name=boxship-helper-)"
dangling_after="$(docker volume ls -q --filter dangling=true | sort)"
[ "$dangling_before" = "$dangling_after" ] || fail "browsing changed the dangling volumes (helper leak?): $(diff <(echo "$dangling_before") <(echo "$dangling_after") || true)"

step "rename $MADE to ${PREFIX}-renamed"
jcall POST "$H/containers/$MADE/rename" "$(jq -nc --arg n "${PREFIX}-renamed" '{name:$n}')"
want 204 "rename"
MADE="${PREFIX}-renamed"
[ "$(docker inspect -f '{{.Id}}' "$MADE")" = "$MADE_ID" ] || fail "rename did not keep the container"

step "networks: create a bridge with a subnet, connect with a static IP, disconnect, remove"
jcall POST "$H/networks" "$(jq -nc --arg n "$NET" --arg p "$PREFIX" \
  '{name:$n, driver:"bridge", ipam:[{subnet:"10.231.0.0/24", gateway:"10.231.0.1", ipRange:""}], labels:{"boxship-smoke":$p}}')"
want 201 "network create"
jcall POST "$H/networks/$NET/connect" "$(jq -nc --arg c "$MADE" '{container:$c, ipv4:"10.99.0.10"}')"
want 400 "connect with an IP outside the subnet"
jcall POST "$H/networks/$NET/connect" "$(jq -nc --arg c "$MADE" '{container:$c, aliases:["smoke-alias"], ipv4:"10.231.0.10"}')"
want 204 "network connect"
call GET "$H/networks/$NET"
want 200 "network inspect"
jq -e --arg n "$MADE" 'any(.endpoints[]; .name == $n and (.ipv4 | startswith("10.231.0.10")))' <<<"$BODY" >/dev/null \
  || fail "network does not list $MADE at 10.231.0.10: $BODY"
jcall POST "$H/networks/$NET/disconnect" "$(jq -nc --arg c "$MADE" '{container:$c}')"
want 204 "network disconnect"
call DELETE "$H/networks/$NET"
want 204 "network remove"
call DELETE "$H/networks/bridge"
want 409 "removing the built-in bridge network"

step "images: history, tag, export, untag, import round trip"
A_ID="$(docker image inspect -f '{{.Id}}' "$IMG:a")"
A_HEX="${A_ID#sha256:}"
call GET "$H/images/$A_HEX/history"
want 200 "image history"
jq -e 'length > 0' <<<"$BODY" >/dev/null || fail "empty history: $BODY"
jcall POST "$H/images/$A_HEX/tag" "$(jq -nc --arg r "$IMG:exp" '{ref:$r}')"
want 204 "image tag"
docker image inspect "$IMG:exp" >/dev/null 2>&1 || fail "tag $IMG:exp is not on the engine"
code="$(api --max-time 120 -D "$WORK/exp.headers" -o "$WORK/exp.tar" "$BASE/api$H/images/$A_HEX/export" || true)"
code="${code##*$'\n'}"
[ "$code" = 200 ] || fail "image export returned $code: $(head -c 300 "$WORK/exp.tar")"
grep -qi '^content-disposition: attachment' "$WORK/exp.headers" || fail "export is not an attachment"
grep -qx manifest.json <<<"$(tar -tf "$WORK/exp.tar")" || fail "export has no manifest.json: $(tar -tf "$WORK/exp.tar" | head)"
call DELETE "$H/images/$A_HEX" -G --data-urlencode "ref=$IMG:exp"
want 200 "untag"
if docker image inspect "$IMG:exp" >/dev/null 2>&1; then fail "untag left $IMG:exp"; fi
docker image inspect "$IMG:a" >/dev/null 2>&1 || fail "untag removed the image instead of one tag"
code="$(api --max-time 120 -o "$WORK/import.ndjson" -X POST -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/x-tar' --data-binary "@$WORK/exp.tar" "$BASE/api$H/images/import" || true)"
code="${code##*$'\n'}"
[ "$code" = 200 ] || fail "import returned $code: $(cat "$WORK/import.ndjson")"
stream_ok "$WORK/import.ndjson" "import"
jq -se --arg t "$IMG:exp" 'last | .tags | index($t)' "$WORK/import.ndjson" >/dev/null || fail "import done line lacks $IMG:exp: $(tail -n1 "$WORK/import.ndjson")"
docker image inspect "$IMG:exp" >/dev/null 2>&1 || fail "import did not bring back $IMG:exp"

# build_image NAME DOCKERFILE_TEXT: build through the API (Dockerfile mode). Prints the
# image ID; on failure prints the exact engine error to stderr and returns 1.
build_image() {
  local out="$WORK/build.ndjson" code err
  printf '%s\n' "$2" >"$WORK/Dockerfile"
  code="$(api --max-time 300 -o "$out" -X POST -H "X-CSRF-Token: $CSRF" \
    --form-string "options=$(jq -nc --arg t "$1" '{mode:"dockerfile", tags:[$t]}')" \
    -F "dockerfile=@$WORK/Dockerfile" "$BASE/api$H/images/build" || true)"
  code="${code##*$'\n'}"
  if [ "$code" != 200 ]; then
    echo "build returned HTTP $code: $(cat "$out")" >&2
    return 1
  fi
  err="$(jq -rs '[.[] | select(.error) | .error] | first // empty' "$out" 2>/dev/null || echo "unreadable stream: $(head -c 500 "$out")")"
  if [ -n "$err" ]; then
    echo "engine error: $err" >&2
    echo "last build output:" >&2
    jq -rs '[.[] | .stream // empty] | .[-15:] | join("")' "$out" >&2 || true
    return 1
  fi
  jq -rs 'last | select(.done == true) | .imageId // empty' "$out"
}

step "images: build from a Dockerfile (classic builder through the API)"
build_ok=""
if BUILD_ID1="$(build_image "$BUILD:1" "$(printf 'FROM busybox:latest\nRUN echo built > /built')" 2>"$WORK/build.err")" && [ -n "$BUILD_ID1" ]; then
  build_ok=1
  [ "$(docker run --rm --name "${PREFIX}-buildrun" "$BUILD:1" cat /built)" = built ] || soft_fail "the built image $BUILD:1 lacks /built"
else
  BUILD_ID1=""
  echo "BUILD FAILED. Engine response:" >&2
  sed 's/^/    /' "$WORK/build.err" >&2
  if [ "${GITHUB_ACTIONS:-}" = true ]; then
    echo "::error title=Image build through the API failed::$(tr '\n' ' ' <"$WORK/build.err" | head -c 900)"
  fi
  soft_fail "image build through the API (classic builder): $(tr '\n' ' ' <"$WORK/build.err" | head -c 300)"
fi

if [ -n "$build_ok" ]; then
  step "images: a second build under the same tag leaves the first dangling; remove the build"
  if BUILD_ID2="$(build_image "$BUILD:1" "$(printf 'FROM busybox:latest\nRUN echo again > /built')" 2>"$WORK/build.err")" && [ -n "$BUILD_ID2" ]; then
    [ "$BUILD_ID2" != "$BUILD_ID1" ] || fail "second build returned the same image"
    [ "$(docker image inspect -f '{{json .RepoTags}}' "$BUILD_ID1" | jq length)" = 0 ] || fail "first build is not dangling"
    if [ "${CI:-}" = true ]; then
      step "images: prune dangling images (CI only: host-wide)"
      MAXT=120 jcall POST "$H/images/prune" '{"all":false}'
      want 200 "image prune"
      if docker image inspect "$BUILD_ID1" >/dev/null 2>&1; then fail "prune left the dangling build $BUILD_ID1: $BODY"; fi
      BUILD_ID1=""
    else
      echo "    (prune skipped: CI is not true)"
    fi
    call DELETE "$H/images/${BUILD_ID2#sha256:}?force=1"
    want 200 "image remove"
    jq -e '.deleted | length > 0' <<<"$BODY" >/dev/null || fail "image remove deleted nothing: $BODY"
    if docker image inspect "$BUILD:1" >/dev/null 2>&1; then fail "image remove left $BUILD:1"; fi
  else
    soft_fail "second build: $(tr '\n' ' ' <"$WORK/build.err" | head -c 300)"
  fi
fi

step "Settings → Server: validation, then session length and upload limit applied without a restart"
call GET /settings/server
want 200 "server settings"
SETTINGS="$BODY"
jcall PUT /settings/server "$(jq -c '.values | .sessionTtlHours = 0' <<<"$SETTINGS")"
want 400 "settings with sessionTtlHours=0"
[ "$(jq -r .field <<<"$BODY")" = sessionTtlHours ] || fail "settings 400 without the field: $BODY"
jcall PUT /settings/server "$(jq -c '.values | .sessionTtlHours = 1 | .uploadLimitMb = 1' <<<"$SETTINGS")"
want 200 "settings update"
jq -e '.values.sessionTtlHours == 1 and .values.uploadLimitMb == 1' <<<"$BODY" >/dev/null || fail "settings not stored: $BODY"
curl --max-time 10 -sS -o /dev/null -c "$WORK/jar2" -D "$WORK/login2.headers" -X POST "$BASE/api/auth/login" \
  -H 'X-Requested-With: boxship' -H 'Content-Type: application/json' \
  -d "$(jq -n --arg p "$PASSWORD" '{username:"smoke",password:$p}')"
grep -qi 'max-age=3600' <<<"$(grep -i '^set-cookie: boxship_session=' "$WORK/login2.headers")" \
  || fail "new sign-in cookie lacks Max-Age=3600: $(grep -i '^set-cookie' "$WORK/login2.headers")"
head -c 2097152 /dev/urandom >"$WORK/big.bin"
tar -cf "$WORK/big.tar" -C "$WORK" big.bin
code="$(api --max-time 60 -o "$WORK/big.out" -X POST -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/x-tar' --data-binary "@$WORK/big.tar" "$BASE/api$H/images/import" || true)"
code="${code##*$'\n'}"
if [ "$code" = 413 ]; then
  :
elif [ "$code" = 200 ] && jq -se 'any(.[]; (.error // "") | contains("upload larger than 1 MB"))' "$WORK/big.out" >/dev/null 2>&1; then
  :
else
  fail "a 2 MiB import with a 1 MB limit returned $code: $(head -c 300 "$WORK/big.out")"
fi
rm -f "$WORK/big.bin" "$WORK/big.tar"
jcall PUT /settings/server "$(jq -c '.defaults' <<<"$SETTINGS")"
want 200 "settings reset"
jq -e '.values == .defaults' <<<"$BODY" >/dev/null || fail "settings not back to the defaults: $BODY"

step "remove $MADE and its anonymous volume, then $VOL and the fixture images, through the API"
call DELETE "$H/containers/$MADE?force=1&volumes=1"
want 204 "container remove"
if docker inspect "$MADE" >/dev/null 2>&1; then fail "$MADE still exists"; fi
# Recreate pinned the anonymous volume by name, so the engine may keep it on
# `rm -v`; remove it through the API (404 = the engine removed it already).
call DELETE "$H/volumes/$ANON_VOL"
case "$CODE" in 204 | 404) ;; *) fail "removing the anonymous volume $ANON_VOL returned $CODE: $BODY" ;; esac
ANON_VOL=""
call DELETE "$H/volumes/$VOL"
want 204 "volume remove"
B_ID="$(docker image inspect -f '{{.Id}}' "$IMG:b")"
call DELETE "$H/images/${B_ID#sha256:}"
want 200 "remove image $IMG:b"
call DELETE "$H/images/$A_HEX?force=1"
want 200 "remove image $IMG:a (two tags, force)"
if docker image inspect "$A_ID" >/dev/null 2>&1; then fail "image $IMG:a still on the engine"; fi

step "restart of its own container is allowed; the session survives"
started="$(docker inspect -f '{{.State.StartedAt}}' "${PREFIX}-app")"
# The server goes down while it answers, so the connection may break instead of a 204.
MAXT=90 call POST "$H/containers/$SELF_ID/restart"
case "$CODE" in 204 | 000 | 502) ;; *) fail "restart of its own container returned $CODE: $BODY" ;; esac
for _ in $(seq 1 60); do
  [ "$(docker inspect -f '{{.State.StartedAt}}' "${PREFIX}-app")" != "$started" ] && break
  sleep 1
done
[ "$(docker inspect -f '{{.State.StartedAt}}' "${PREFIX}-app")" != "$started" ] || fail "BoxShip's container did not restart"
wait_healthy "${PREFIX}-app"
call GET /auth/me
want 200 "session after the restart"
# ---------------------------------------------------------------------------

step "restart without admin env against the same data dir"
docker rm -f "${PREFIX}-app" >/dev/null
run_app "${PREFIX}-app" "$DATA" -p "127.0.0.1:${PORT}:8080"
wait_healthy "${PREFIX}-app"

step "another PUID takes over everything in /data, private folders included"
# backups/ and self-update/ are 0700: root in the container, without the
# capability to override file permissions, cannot look into them.
docker exec -u "$PUID:$PGID" "${PREFIX}-app" sh -c \
  'mkdir -p -m 700 /data/backups /data/self-update/deep && echo b >/data/backups/.hidden && echo r >"/data/self-update/deep/a file" && ln -s /etc/passwd /data/backups/link' ||
  fail "cannot prepare /data"
docker rm -f "${PREFIX}-app" >/dev/null
OLD_PUID="$PUID"
not_owned() { # name uid:gid: what in /data belongs to somebody else (asked as that user)
  docker exec -u "$2" "$1" find /data ! \( -user "${2%:*}" -group "${2#*:}" \) 2>&1
}
PUID=4321
run_app "${PREFIX}-app" "$DATA" -p "127.0.0.1:${PORT}:8080"
wait_healthy "${PREFIX}-app"
[ "$(docker inspect -f '{{.RestartCount}}' "${PREFIX}-app")" = 0 ] || fail "the first start with another PUID failed"
left="$(not_owned "${PREFIX}-app" "$PUID:$PGID")"
[ -z "$left" ] || fail "still owned by somebody else after the change of PUID: $left"
[ "$(docker exec -u "$PUID:$PGID" "${PREFIX}-app" stat -c '%a' /data/backups)" = 700 ] || fail "the mode of /data/backups changed"
[ "$(docker exec "${PREFIX}-app" stat -c %u:%g /etc/passwd)" = 0:0 ] || fail "a symlink in /data was followed"

step "a data folder left half handed over by an earlier version is repaired"
docker rm -f "${PREFIX}-app" >/dev/null
docker run --rm -v "$DATA:/d" busybox chown -R "$OLD_PUID:$PGID" /d/backups /d/self-update
run_app "${PREFIX}-app" "$DATA" -p "127.0.0.1:${PORT}:8080"
wait_healthy "${PREFIX}-app"
left="$(not_owned "${PREFIX}-app" "$PUID:$PGID")"
[ -z "$left" ] || fail "not repaired: $left"
docker exec -u "$PUID:$PGID" "${PREFIX}-app" rm -rf /data/backups/link /data/backups/.hidden /data/self-update/deep
PUID="$OLD_PUID"

step "empty data dir and no admin env refuses to start"
run_app "${PREFIX}-empty" "$EMPTY"
exit_code="$(timeout 60 docker wait "${PREFIX}-empty")"
[ "$exit_code" != "0" ] || fail "server started with no admin user"
grep -q "no admin user" <<<"$(docker logs "${PREFIX}-empty" 2>&1)" || fail "logs lack 'no admin user'"

step "secrets from files: root-only files (mode 600) are read before the switch to PUID:PGID"
# The files live in a volume, written by root in a throwaway container, so they
# are owned by root with mode 600 like a Compose secret from a root-owned file.
SPASS="$(openssl rand -hex 16)"
docker run --rm -v "$SECRETS:/s" -e "SPASS=$SPASS" busybox sh -c \
  'printf "fileadmin\r\n" >/s/user && printf "%s\n" "$SPASS" >/s/password && : >/s/empty && chown 0:0 /s/* && chmod 600 /s/*' ||
  fail "could not write the secret files"
SPORT="$(python3 -c 'import socket;s=socket.socket();s.bind(("",0));print(s.getsockname()[1])')"
run_app "${PREFIX}-secret" "$SDATA" -p "127.0.0.1:${SPORT}:8080" -v "$SECRETS:/run/secrets:ro" \
  -e BOXSHIP_ADMIN_USERNAME_FILE=/run/secrets/user -e BOXSHIP_ADMIN_PASSWORD_FILE=/run/secrets/password
for _ in $(seq 1 60); do
  curl --max-time 10 -fsS "http://127.0.0.1:${SPORT}/api/health" >/dev/null 2>&1 && break
  [ "$(docker inspect -f '{{.State.Running}}' "${PREFIX}-secret")" = "true" ] ||
    fail "server with secret files stopped: $(docker logs "${PREFIX}-secret" 2>&1 | tail -5)"
  sleep 1
done
code="$(curl --max-time 10 -sS -o /dev/null -w '%{http_code}' -X POST "http://127.0.0.1:${SPORT}/api/auth/login" \
  -H 'X-Requested-With: boxship' -H 'Content-Type: application/json' \
  -d "$(jq -n --arg p "$SPASS" '{username:"fileadmin",password:$p}')")"
[ "$code" = "200" ] || fail "sign-in with the admin from secret files returned $code"
[ "$(docker exec "${PREFIX}-secret" awk '/^Uid:/ {print $2}' /proc/1/status)" = "$PUID" ] ||
  fail "server with secret files does not run as $PUID"
# Read as PUID:PGID: root in the container has no capabilities to read another user's process.
app_env="$(docker exec -u "$PUID:$PGID" "${PREFIX}-secret" cat /proc/1/environ | tr '\0' '\n')" ||
  fail "cannot read the app's environment"
grep -q '^BOXSHIP_DATA_DIR=' <<<"$app_env" || fail "the app's environment looks empty"
if grep -q '_FILE=' <<<"$app_env"; then
  fail "the _FILE variables are still set in the app's environment"
fi
docker rm -fv "${PREFIX}-secret" >/dev/null

# secret_refused NAME WANT_EXIT LOG_TEXT docker-args...: the container must stop
# with WANT_EXIT ("nonzero" = any failure) and say LOG_TEXT.
secret_refused() {
  local name="$1" want="$2" text="$3" logs
  shift 3
  run_app "$name" "$SDATA" -v "$SECRETS:/run/secrets:ro" "$@"
  exit_code="$(timeout 60 docker wait "$name")"
  case "$want" in
    nonzero) [ "$exit_code" != "0" ] || fail "$name: started, want a refusal" ;;
    *) [ "$exit_code" = "$want" ] || fail "$name: exit $exit_code, want $want" ;;
  esac
  logs="$(docker logs "$name" 2>&1)"
  grep -q "$text" <<<"$logs" || fail "$name: logs lack '$text': $(tail -3 <<<"$logs")"
  if grep -q "$SPASS" <<<"$logs"; then fail "$name: the secret appears in the logs"; fi
  docker rm -fv "$name" >/dev/null
}

step "secrets from files: a variable and its _FILE set together are refused (exit 64)"
secret_refused "${PREFIX}-sboth" 64 "are both set" \
  -e BOXSHIP_ADMIN_PASSWORD=something-else -e BOXSHIP_ADMIN_PASSWORD_FILE=/run/secrets/password

step "secrets from files: a missing file and an empty file are refused"
secret_refused "${PREFIX}-smissing" nonzero "does not exist" -e BOXSHIP_ADMIN_PASSWORD_FILE=/run/secrets/nope
secret_refused "${PREFIX}-sempty" nonzero "is empty" -e BOXSHIP_ADMIN_PASSWORD_FILE=/run/secrets/empty

step "missing capabilities give a clear error"
docker run -d --name "${PREFIX}-nocaps" --read-only --tmpfs /tmp --cap-drop ALL \
  -v "$EMPTY:/data" "$IMAGE" >/dev/null
exit_code="$(timeout 60 docker wait "${PREFIX}-nocaps")"
[ "$exit_code" != "0" ] || fail "started without CHOWN/SETUID/SETGID"
grep -q "missing capabilities" <<<"$(docker logs "${PREFIX}-nocaps" 2>&1)" || fail "logs lack 'missing capabilities'"

if [ "${#SOFT_FAILS[@]}" -gt 0 ]; then
  echo "--- ${#SOFT_FAILS[@]} check(s) failed:" >&2
  printf '  - %s\n' "${SOFT_FAILS[@]}" >&2
  exit 1
fi
echo "smoke test passed"
