#!/usr/bin/env bash
# The answer of the check "CI passed" (.github/workflows/docker.yml), the one main asks for before a
# merge. Fails when a job of this run failed or was cancelled, or when another workflow that the same
# pull request started (CodeQL, when its own file changes) did; waits while one of those still runs.
# Needs gh with a token that may read Actions, RESULTS (the "needs" of the job as JSON), COMMIT (the
# pull request's last commit), GITHUB_REPOSITORY. Tested by scripts/ci-passed-test.sh.
set -euo pipefail

echo "This run:"
jq -r 'to_entries[] | "\(.key): \(.value.result)"' <<<"$RESULTS"
jq -e '.plan.result == "success" and all(.[]; .result == "success" or .result == "skipped")' <<<"$RESULTS" >/dev/null ||
  { echo "::error::A job did not pass."; exit 1; }

# The newest run of every other workflow: "status conclusion name". Waits for 45 minutes at most, the
# time limit of CodeQL.
for ((try = 1; ; try++)); do
  others="$(gh api "repos/$GITHUB_REPOSITORY/actions/runs?head_sha=$COMMIT&event=pull_request&per_page=100" --jq \
    '[.workflow_runs[] | select(.path != ".github/workflows/docker.yml")] | group_by(.path)[] | max_by(.run_number) | "\(.status) \(.conclusion) \(.name)"')" ||
    { echo "::error::GitHub did not say which other workflows ran. Re-run this job."; exit 1; }
  running="$(grep -v '^completed ' <<<"$others" || true)"
  if [ -z "$running" ]; then break; fi
  echo "Still running: $running"
  [ "$try" -lt 135 ] || { echo "::error::Waited too long. Re-run this job when it has ended."; exit 1; }
  sleep "${WAIT:-20}"
done
echo "Other workflows:"
echo "${others:-none}"
if [ -n "$(grep -vE '^completed (success|skipped) ' <<<"$others" || true)" ]; then
  echo "::error::Another workflow did not pass. Re-run its failed job first, then this one."
  exit 1
fi
