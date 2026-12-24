#!/bin/bash
# Start the BoxShip server of the rig (called by up.sh). Run again after a new
# build it replaces the running server and keeps everything else: the engines,
# the agent, the database and the sessions.
set -euo pipefail
TMP_BASE="${TMPDIR:-/tmp}"
WORK="${WORK:-${TMP_BASE%/}/boxship-screenshots}" # build output and run state, outside the repo
RUN="$WORK/run"
PORT=${RIG_PORT:-18080}
cd "$RUN"

old="$(awk '$2 == "server" {print $1}' pids 2>/dev/null || true)"
if [ -n "$old" ]; then
  if kill "$old" 2>/dev/null; then
    for _ in $(seq 150); do kill -0 "$old" 2>/dev/null || break; sleep 0.1; done
    kill -0 "$old" 2>/dev/null && { echo "server $old does not stop" >&2; exit 1; }
    echo "stopped server ($old)"
  fi
  grep -v ' server$' pids > pids.new || true
  mv pids.new pids
fi
if lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1; then
  echo "port $PORT is in use:" >&2; lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >&2; exit 1
fi

# In a process group of its own and without a terminal, so it outlives the shell.
set -m
nohup env -i HOME="$RUN/server" TMPDIR="${TMPDIR:-/tmp}" PATH="$RUN/bin:/usr/bin:/bin" \
  BOXSHIP_DATA_DIR=./server BOXSHIP_LISTEN="127.0.0.1:$PORT" BOXSHIP_DOCKER_HOST=unix://l.sock \
  BOXSHIP_STACKS_DIR="$RUN/stacks" BOXSHIP_ADMIN_USERNAME=admin BOXSHIP_ADMIN_PASSWORD="${ADMIN_PASSWORD:-Harbor-Light-2026}" \
  BOXSHIP_RIG_PROC="$RUN/proc-atlas" BOXSHIP_RIG_MOUNTINFO="$RUN/mi-atlas" \
  "$WORK/bin/boxship" server </dev/null >>logs/server.log 2>&1 &
echo "$! server" >> pids
set +m
for _ in $(seq 100); do curl -fsS "http://127.0.0.1:$PORT/api/health" >/dev/null 2>&1 && break; sleep 0.1; done
curl -fsS "http://127.0.0.1:$PORT/api/health" >/dev/null || { echo "server did not start (run/logs/server.log)" >&2; tail -20 logs/server.log >&2; exit 1; }
echo "server up: http://127.0.0.1:$PORT"
