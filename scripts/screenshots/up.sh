#!/bin/bash
# Start the rig: two fake engines (atlas, media-nas), the BoxShip server on
# 127.0.0.1:18080. The agent is started by seed.mjs (it needs a join token)
# through start-agent.sh. Every PID goes to run/pids; down.sh stops exactly those.
set -euo pipefail
RIG="$(cd "$(dirname "$0")" && pwd)"
TMP_BASE="${TMPDIR:-/tmp}"
WORK="${WORK:-${TMP_BASE%/}/boxship-screenshots}" # build output and run state, outside the repo
RUN="$WORK/run"
PORT=${RIG_PORT:-18080}  # another port: RIG_PORT=NNNNN and BOXSHIP_URL=http://127.0.0.1:NNNNN
# The shots show the version being released (the repo's VERSION file) and offer the next patch.
VERSION="${VERSION:-$(tr -d '[:space:]' <"$RIG/../../VERSION")}"
NEWVERSION="${NEWVERSION:-${VERSION%.*}.$((${VERSION##*.} + 1))}"
export ADMIN_PASSWORD="${ADMIN_PASSWORD:-Harbor-Light-2026}"

[ -x "$WORK/bin/boxship" ] && [ -x "$WORK/bin/fakeengine" ] || { echo "run ./build.sh first" >&2; exit 1; }
if lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1; then
  echo "port $PORT is in use:" >&2; lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >&2; exit 1
fi
if [ -e "$RUN/pids" ]; then echo "run/pids exists: run ./down.sh first" >&2; exit 1; fi
rm -rf "$RUN"
mkdir -p "$RUN"/{server,agent,stacks,stacks-nas,bin,logs}
cd "$RUN"

sed "s|@STACK_DIRS@|$RUN/stacks $RUN/stacks-nas|" "$RIG/tools/docker.in" > bin/docker
chmod +x bin/docker

start() { # name, command...
  local name="$1"; shift
  "$@" > "logs/$name.log" 2>&1 &
  echo "$! $name" >> pids
}
start engine-atlas "$WORK/bin/fakeengine" -profile atlas -sock l.sock -proc proc-atlas -mountinfo mi-atlas \
  -stacks "$RUN/stacks" -version "$VERSION" -newversion "$NEWVERSION"
start engine-nas "$WORK/bin/fakeengine" -profile nas -sock n.sock -proc proc-nas -mountinfo mi-nas \
  -stacks "$RUN/stacks-nas" -version "$VERSION" -newversion "$NEWVERSION"
for s in l.sock n.sock proc-atlas/stat proc-nas/stat mi-atlas mi-nas; do
  for _ in $(seq 50); do [ -e "$s" ] && break; sleep 0.1; done
  [ -e "$s" ] || { echo "fake engine did not create $s (see run/logs)" >&2; exit 1; }
done

start server env -i HOME="$RUN/server" TMPDIR="${TMPDIR:-/tmp}" PATH="$RUN/bin:/usr/bin:/bin" \
  BOXSHIP_DATA_DIR=./server BOXSHIP_LISTEN="127.0.0.1:$PORT" BOXSHIP_DOCKER_HOST=unix://l.sock \
  BOXSHIP_STACKS_DIR="$RUN/stacks" BOXSHIP_ADMIN_USERNAME=admin BOXSHIP_ADMIN_PASSWORD="$ADMIN_PASSWORD" \
  BOXSHIP_RIG_PROC="$RUN/proc-atlas" BOXSHIP_RIG_MOUNTINFO="$RUN/mi-atlas" \
  "$WORK/bin/boxship" server
for _ in $(seq 100); do curl -fsS "http://127.0.0.1:$PORT/api/health" >/dev/null 2>&1 && break; sleep 0.1; done
curl -fsS "http://127.0.0.1:$PORT/api/health" >/dev/null || { echo "server did not start (run/logs/server.log)" >&2; tail -20 logs/server.log >&2; exit 1; }
echo "rig up: http://127.0.0.1:$PORT  (admin / $ADMIN_PASSWORD); next: node seed.mjs"
