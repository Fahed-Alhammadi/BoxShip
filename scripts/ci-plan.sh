#!/usr/bin/env bash
# Decides which jobs of .github/workflows/docker.yml a run needs, so that every change is
# tested once and starts only the jobs it can break. When unsure, everything runs.
#
#   scripts/ci-plan.sh             in CI: reads the GITHUB_* variables and BEFORE (what main was
#                                  before the push), writes to GITHUB_OUTPUT
#   scripts/ci-plan.sh --classify  reads changed paths from stdin, prints what they need
#
#   scripts/ci-plan.sh --release-gate  before a release is published: reads RESULTS (the "needs" of
#                                  that job as JSON) and fails unless everything really ran
#
# Result: go=true|false, web=true|false, image=none|basic|full, and in CI lint=true|false (the
# quick checks) and proof=RUN (the pull request run that stands for what is not repeated, or
# nothing). "basic" builds the image and runs the first smoke test, "full" runs all of them.
#
# - Manual run: everything, always.
# - Tag (release): the image and all its smoke tests, always. The other tests too, except those the
#   pull request of the release commit passed with the same files (as for main, below). A release
#   also needs a passed Security audit (security.yml) of the last day; it is not run again here.
# - Pull request, push to main: what the changes need since the last commit of main that is
#   proven, so a run that failed or was cancelled is made up for by the next one. Only texts,
#   pictures or the website: nothing, not even the quick checks.
# - Push to main of a merged pull request: not again what its run passed with the same files. Other
#   files may differ (a text, the website): the ones that the jobs in question do not need.
# - Push to main of a commit that has a version tag: nothing, that is for the tag's own run.
# Tested by scripts/ci-plan-test.sh.
set -euo pipefail

WORKFLOW=docker.yml
LAST_SMOKE_TEST="Smoke test of image updates" # how the name of that step in docker.yml begins
go=false web=false image=none lint=true proof=""

everything() { go=true web=true image=full; }
image_basic() { [ "$image" = full ] || image=basic; }

# text PATH: texts, pictures, the website. No test reads them, not even the quick checks, and the
# image leaves them out. On main a change of only these does not even start docker.yml
# (paths-ignore there).
text() {
  case "$1" in
    docs/* | Website/* | screenshots/* | assets/* | scripts/screenshots/README.md | \
      .github/ISSUE_TEMPLATE/* | .github/PULL_REQUEST_TEMPLATE.md | .github/dependabot.yml | \
      README.md | CHANGELOG.md | CONTRIBUTING.md | CODE_OF_CONDUCT.md | SECURITY.md | SUPPORT.md) ;;
    *) return 1 ;;
  esac
}

# only_texts: the paths on stdin are all texts, or there are none.
only_texts() {
  local f
  while IFS= read -r f; do [ -z "$f" ] || text "$f" || return 1; done
}

# classify: adds up what the paths on stdin need. The order matters: first match wins.
classify() {
  local f
  while IFS= read -r f; do
    if text "$f"; then continue; fi
    case "$f" in
      "") ;;
      # The weekly CodeQL scan: a pull request that changes it runs it, and lint checks it.
      .github/workflows/codeql.yml) ;;
      # Only tests: they run, and no image is built.
      web/src/*.test.ts | web/src/*.test.tsx | web/src/*.test.js) web=true ;;
      cmd/*_test.go | internal/*_test.go | cmd/*/testdata/* | internal/*/testdata/*) go=true ;;
      # A Go test checks the stack templates; the fake engine of the screenshots is Go.
      templates/* | scripts/screenshots/fakeengine/*) go=true ;;
      # The smoke tests themselves.
      scripts/docker-smoke*.sh | scripts/ws-probe.mjs) image=full ;;
      # The screenshot tools: no job runs them, lint checks the shell scripts.
      scripts/screenshots/*) ;;
      # The Node version of the web tests and of the smoke tests' probe.
      web/.nvmrc) everything ;;
      # The web interface is built into the image, but the smoke tests only use the API.
      web/*) web=true && image_basic ;;
      cmd/* | internal/* | go.mod | go.sum | scripts/notices/*) go=true image=full ;;
      # Dockerfile, compose files, agent/, docker/, VERSION, LICENSE, workflows, this script
      # and every path nobody thought of.
      *) everything ;;
    esac
  done
}

print() { printf 'go=%s\nweb=%s\nimage=%s\n' "$go" "$web" "$image"; }

# version_tag COMMIT: COMMIT has a tag that starts a release run.
version_tag() { grep -qE '^v[0-9].*\..*\.' <<<"$(git tag --points-at "$1")"; }

# release_commit COMMIT: made by scripts/release.sh. Known without its tag, which could be gone.
release_commit() { [[ "$(git log -1 --format=%s "$1")" == "release: v"* ]]; }

# passed_before: takes away what the run of the merged pull request already passed with the same
# files. GitHub ran it on the pull request's last commit merged into the main of that moment. All
# of this must hold, and whatever is unclear stays in the plan:
# - The files that differ between that commit and this one need no job (classify says so).
# - Neither do the files of any commit that main had and the pull request had not. Every commit
#   counts, not the sum: a change that was taken back may have been in the files that were tested.
# - The job really ran there and passed. A job that was skipped proves nothing.
passed_before() {
  local number pull others more id ran
  local merged='(\(#([0-9]+)\)|^Merge pull request #([0-9]+) from .*)$'
  [[ "${BEFORE:-}" =~ ^[0-9a-f]{40}$ ]] || return 0
  git merge-base --is-ancestor "$BEFORE" HEAD 2>/dev/null || return 0
  # A wrong number does no harm: the files decide.
  [[ "$(git log -1 --format=%s HEAD)" =~ $merged ]] || return 0
  number="${BASH_REMATCH[2]}${BASH_REMATCH[3]}"
  # The branch may be deleted; GitHub keeps its last commit under this name.
  git fetch --quiet --no-tags origin "refs/pull/$number/head" || return 0
  pull="$(git rev-parse --verify --quiet 'FETCH_HEAD^{commit}')" || return 0
  others="$(git -c core.quotePath=false diff --name-only --no-renames "$pull" HEAD)" || return 0
  more="$(git -c core.quotePath=false log -m --format= --name-only --no-renames "$pull..$BEFORE")" || return 0
  others+=$'\n'"$more"
  if [ "$(bash "${BASH_SOURCE[0]}" --classify <<<"$others")" != $'go=false\nweb=false\nimage=none' ]; then
    echo "Pull request $number was tested with other files."
    return 0
  fi
  id="$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/$WORKFLOW/runs?event=pull_request&status=success&head_sha=$pull&per_page=1" \
    --jq '.workflow_runs[0].id // empty')" || return 0
  # Only a number is a yes: on an error gh prints GitHub's answer here too.
  [[ "$id" =~ ^[0-9]+$ ]] || return 0
  # The jobs that passed, and their steps that did, one name per line.
  ran="$(gh api "repos/$GITHUB_REPOSITORY/actions/runs/$id/jobs?per_page=100" \
    --jq '.jobs[] | select(.conclusion == "success") | "job \(.name)", (.steps[] | select(.conclusion == "success") | "step \(.name)")')" || return 0
  echo "Pull request run $id passed with the same files. Not again what it ran:"
  proof="$id"
  grep '^job ' <<<"$ran" || true
  if grep -qx 'job go' <<<"$ran"; then go=false; fi
  if grep -qx 'job web' <<<"$ran"; then web=false; fi
  # The last smoke test runs only for "full".
  if grep -qx 'job docker' <<<"$ran" && { [ "$image" = basic ] || grep -q "^step $LAST_SMOKE_TEST" <<<"$ran"; }; then
    image=none
  fi
  # The quick checks also read files that no other job needs: only texts may differ for them.
  if grep -qx 'job lint' <<<"$ran" && only_texts <<<"$others"; then lint=false; fi
}

# proven_commit: prints the newest ancestor of HEAD that is proven. Passed runs of a tag or
# started by hand ran everything or had the proof of it; a passed run of main ran what was missing
# since the proven commit before it. The exception is a run of main that left the work to its tag's run.
proven_commit() {
  local event branch sha runs
  runs="$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/$WORKFLOW/runs?status=success&per_page=100" \
    --jq '.workflow_runs[] | select(.event != "pull_request") | "\(.event) \(.head_branch) \(.head_sha)"')" || return 1
  while read -r event branch sha; do
    [[ "$sha" =~ ^[0-9a-f]{40}$ ]] || continue
    git merge-base --is-ancestor "$sha" HEAD 2>/dev/null || continue
    if [ "$event" = push ] && [ "$branch" = main ] && { version_tag "$sha" || release_commit "$sha"; }; then continue; fi
    echo "$sha"
    return 0
  done <<<"$runs"
  return 1
}

# audited: the Security audit of this commit passed in the last day. scripts/release.sh asked for it
# before it made the tag.
audited() {
  local id
  id="$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/security.yml/runs?head_sha=$(git rev-parse HEAD)&status=success&per_page=1" \
    --jq '[.workflow_runs[] | select((.created_at | fromdate) > now - 86400) | .id] | first // empty')" || id=""
  if [[ "$id" =~ ^[0-9]+$ ]]; then
    echo "Security audit run $id passed."
    return 0
  fi
  echo "::error::No Security audit passed for $GITHUB_REF_NAME in the last day. Start one, then re-run this run: gh workflow run security.yml --ref $GITHUB_REF_NAME"
  return 1
}

# release_gate: every job passed in this run, or has the proof that it passed before. Only the quick
# checks, the Go and the web tests may have one: what is published is always built and tried here.
release_gate() {
  jq -r 'to_entries[] | "\(.key): \(.value.result)"' <<<"$RESULTS"
  jq -e '. as $jobs | .plan.outputs as $plan
    | def ran: $jobs[.].result == "success" and $plan[.] == "true";
      def proven: $jobs[.].result == "skipped" and $plan[.] == "false" and ($plan.proof | test("^[0-9]+$"));
    $plan.image == "full" and all("plan", "image", "docker"; $jobs[.].result == "success")
    and all("lint", "go", "web"; ran or proven)' <<<"$RESULTS" >/dev/null ||
    { echo "::error::Not every job of this release really ran and passed."; exit 1; }
}

plan() {
  local base files
  if [ "$GITHUB_REF_TYPE" = tag ]; then
    audited || exit 1
    everything
    # What main was before the release commit. Without a pull request behind it nothing is taken away.
    BEFORE="$(git rev-parse --verify --quiet HEAD^)" || BEFORE=""
    passed_before
    image=full
    return
  fi
  if [ "$GITHUB_EVENT_NAME" != push ] && [ "$GITHUB_EVENT_NAME" != pull_request ]; then
    echo "A manual run: everything."
    everything
    return
  fi
  if [ "$GITHUB_EVENT_NAME" = push ]; then
    if version_tag HEAD; then
      echo "This commit has a version tag: that is for the run of the tag."
      lint=false
      return
    fi
  fi
  if ! base="$(proven_commit)" || ! files="$(git -c core.quotePath=false diff --name-only --no-renames "$base" HEAD)"; then
    echo "No proven commit to compare with: everything."
    everything
  else
    echo "Changed since $base, the last commit that passed:"
    printf '%s\n' "${files:-(nothing)}"
    classify <<<"$files"
    if only_texts <<<"$files"; then lint=false; fi
  fi
  if [ "$GITHUB_EVENT_NAME" = push ]; then passed_before; fi
}

if [ "${1:-}" = --classify ]; then
  classify
  print
  exit 0
fi
if [ "${1:-}" = --release-gate ]; then
  release_gate
  exit 0
fi
plan
{ print && echo "lint=$lint" && echo "proof=$proof"; } | tee -a "$GITHUB_OUTPUT"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  printf 'Quick checks: %s, Go tests: %s, web tests: %s, image and smoke tests: %s\n' "$lint" "$go" "$web" "$image" >>"$GITHUB_STEP_SUMMARY"
fi
