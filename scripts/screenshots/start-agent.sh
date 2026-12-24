#!/bin/bash
# Start the media-nas agent with a join token (called by seed.mjs).
set -euo pipefail
TMP_BASE="${TMPDIR:-/tmp}"
WORK="${WORK:-${TMP_BASE%/}/boxship-screenshots}" # build output and run state, outside the repo
RUN="$WORK/run"
cd "$RUN"
set -m # a process group of its own: it outlives the shell
nohup env -i HOME="$RUN/agent" TMPDIR="${TMPDIR:-/tmp}" PATH="$RUN/bin:/usr/bin:/bin" \
  BOXSHIP_SERVER_URL="${BOXSHIP_URL:-http://127.0.0.1:18080}" BOXSHIP_JOIN_TOKEN="$1" BOXSHIP_ALLOW_INSECURE_AGENT=true \
  BOXSHIP_DATA_DIR=./agent BOXSHIP_DOCKER_HOST=unix://n.sock BOXSHIP_STACKS_DIR="$RUN/stacks-nas" \
  BOXSHIP_RIG_PROC="$RUN/proc-nas" BOXSHIP_RIG_MOUNTINFO="$RUN/mi-nas" \
  "$WORK/bin/boxship" agent </dev/null > logs/agent.log 2>&1 &
echo "$! agent" >> pids
echo "agent pid $!"
