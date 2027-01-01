#!/usr/bin/env bash
# Tests scripts/ci-passed.sh: a mistake there would let a pull request in untested, or none at all.
# Needs bash and jq; GitHub's answers are faked. Usage: scripts/ci-passed-test.sh
set -euo pipefail

SCRIPT="$(cd "$(dirname "$0")" && pwd)/ci-passed.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
failed=0
mkdir "$WORK/bin"
# The fake gh gives one line of answers for each call, "|" between runs, and the last one for ever.
cat >"$WORK/bin/gh" <<'FAKE'
#!/usr/bin/env bash
[[ "$2" == "repos/o/r/actions/runs?head_sha=abc&event=pull_request&"* ]] || { echo "unexpected: $*" >&2; exit 2; }
line="$(head -n 1 "$ANSWERS")"
if [ "$(wc -l <"$ANSWERS")" -gt 1 ]; then sed 1d "$ANSWERS" >"$ANSWERS.new" && mv "$ANSWERS.new" "$ANSWERS"; fi
if [ "$line" = error ]; then echo '{"message":"Server Error"}'; exit 1; fi
[ -z "$line" ] || tr '|' '\n' <<<"$line"
FAKE
chmod +x "$WORK/bin/gh"

check() { # NAME WANT(0|1) PLAN GO ANSWER...
  local name="$1" want="$2" results got=0
  results="{\"plan\":{\"result\":\"$3\",\"outputs\":{\"go\":\"true\"}},\"go\":{\"result\":\"$4\",\"outputs\":{}}}"
  shift 4
  printf '%s\n' "$@" >"$WORK/answers"
  PATH="$WORK/bin:$PATH" ANSWERS="$WORK/answers" WAIT=0 GITHUB_REPOSITORY=o/r COMMIT=abc RESULTS="$results" \
    bash "$SCRIPT" >"$WORK/log" 2>&1 || got=$?
  if [ "$got" = "$want" ]; then echo "ok    $name"; else
    echo "FAIL  $name: want $want, got $got" >&2
    cat "$WORK/log" >&2
    failed=1
  fi
}
check "every job passed" 0 success success ""
check "a job was not needed" 0 success skipped ""
for result in failure cancelled abandoned ""; do check "a job ended as '$result'" 1 success "$result" ""; done
check "the plan failed and the rest was skipped" 1 failure skipped ""
check "no plan at all" 1 skipped skipped ""
check "another workflow passed" 0 success success "completed success CodeQL"
check "another workflow is waited for" 0 success success "queued null CodeQL" "in_progress null CodeQL" "completed success CodeQL"
check "and then failed" 1 success success "in_progress null CodeQL" "completed failure CodeQL"
check "one of two failed" 1 success success "completed success A|completed cancelled B"
check "one of two still runs, then fails" 1 success success "completed success A|waiting null B" "completed success A|completed timed_out B"
check "another workflow never ends" 1 success success "queued null CodeQL"
check "GitHub gives no answer" 1 success success error

[ "$failed" = 0 ] || { echo "ci-passed test failed" >&2; exit 1; }
echo "ci-passed test passed"
