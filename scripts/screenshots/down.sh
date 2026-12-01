#!/bin/bash
# Stop exactly the processes up.sh/start-agent.sh started (by PID) and
# remove the run folder. KEEP=1 keeps run/ (logs, database).
TMP_BASE="${TMPDIR:-/tmp}"
WORK="${WORK:-${TMP_BASE%/}/boxship-screenshots}" # build output and run state, outside the repo
RUN="$WORK/run"
if [ -f "$RUN/pids" ]; then
  # Agent and server first, engines last.
  for pass in agent server engine; do
    while read -r pid name; do
      case "$name" in $pass*) ;; *) continue ;; esac
      if kill -0 "$pid" 2>/dev/null; then kill "$pid" && echo "stopped $name ($pid)"; fi
    done < "$RUN/pids"
    sleep 0.5
  done
  while read -r pid name; do
    if kill -0 "$pid" 2>/dev/null; then kill -9 "$pid"; echo "killed $name ($pid)"; fi
  done < "$RUN/pids"
  rm -f "$RUN/pids"
fi
if [ "${KEEP:-0}" != 1 ]; then rm -rf "$RUN" && echo "removed $RUN"; fi
