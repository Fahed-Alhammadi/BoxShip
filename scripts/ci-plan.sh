#!/usr/bin/env bash
# Decides which jobs of .github/workflows/docker.yml a run needs, so that every change is
# tested once and starts only the jobs it can break. When unsure, everything runs.
#
#   scripts/ci-plan.sh             in CI: reads the GITHUB_* variables and BEFORE (what main was
#                                  before the push), writes to GITHUB_OUTPUT
#   scripts/ci-plan.sh --classify  reads changed paths from stdin, prints what they need
#
# Result: go=true|false, web=true|false, image=none|basic|full, and in CI lint=true|false (the
# quick checks). "basic" builds the image and runs the first smoke test, "full" runs all five.
#
# - Tag (release) or manual run: everything, always. A release also needs a passed Security
#   audit (security.yml) of the last day; it is not run a second time here.
# - Pull request, push to main: what the changes need since the last commit of main that is
#   proven, so a run that failed or was cancelled is made up for by the next one.
# - Push to main with exactly the files a pull request run has passed with: nothing again.
# - Push to main of a commit that has a version tag: nothing, the tag's own run tests it all.
# Tested by scripts/ci-plan-test.sh.
set -euo pipefail

WORKFLOW=docker.yml
go=false web=false image=none lint=true

everything() { go=true web=true image=full; }
image_basic() { [ "$image" = full ] || image=basic; }

# classify: adds up what the paths on stdin need. The order matters: first match wins.
classify() {
  local f
  while IFS= read -r f; do
    case "$f" in
      "") ;;
      # Texts, pictures, the website. No test reads them and the image leaves them out. A change of
      # only these does not even start docker.yml (paths-ignore there); here they come with others.
      docs/* | Website/* | screenshots/* | assets/* | scripts/screenshots/README.md | \
        .github/ISSUE_TEMPLATE/* | .github/PULL_REQUEST_TEMPLATE.md | .github/dependabot.yml | \
        README.md | CHANGELOG.md | CONTRIBUTING.md | CODE_OF_CONDUCT.md | SECURITY.md | SUPPORT.md) ;;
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

# same_files: a pull request run passed with exactly these files (the same git tree). GitHub
# tells the files of the pull request's own commit, but the run tested them merged into main.
# Both are the same only when that commit already held all of main, so this asks for that too.
same_files() {
  local tree answer id head
  tree="$(git rev-parse 'HEAD^{tree}')" || return 1
  answer="$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/$WORKFLOW/runs?event=pull_request&status=success&per_page=30" \
    --jq "[.workflow_runs[] | select(.head_commit.tree_id == \"$tree\") | \"\(.id) \(.head_sha)\"] | first // empty")" || return 1
  # Only a number and a commit are a yes: on an error gh prints GitHub's answer here too.
  [[ "$answer" =~ ^[0-9]+\ [0-9a-f]{40}$ ]] || return 1
  read -r id head <<<"$answer"
  [[ "${BEFORE:-}" =~ ^[0-9a-f]{40}$ ]] || return 1
  case "$(gh api "repos/$GITHUB_REPOSITORY/compare/$BEFORE...$head" --jq .status || true)" in
    ahead | identical) echo "Pull request run $id passed with the same files." ;;
    *) return 1 ;;
  esac
}

# proven_commit: prints the newest ancestor of HEAD that is proven. Passed runs of a tag or
# started by hand ran everything; a passed run of main ran what was missing since the proven
# commit before it. The exception is a run of main that left the work to its tag's run.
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

# audited: the Security audit of this release passed in the last day. scripts/release.sh asked for
# it before it made the release commit, so the commit before that one counts too.
audited() {
  local commit id commits=(HEAD)
  if release_commit HEAD; then commits+=(HEAD^); fi
  for commit in "${commits[@]}"; do
    id="$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/security.yml/runs?head_sha=$(git rev-parse "$commit")&status=success&per_page=1" \
      --jq '[.workflow_runs[] | select((.created_at | fromdate) > now - 86400) | .id] | first // empty')" || continue
    [[ "$id" =~ ^[0-9]+$ ]] || continue
    echo "Security audit run $id passed."
    return 0
  done
  echo "::error::No Security audit passed for $GITHUB_REF_NAME in the last day. Start one, then re-run this run: gh workflow run security.yml --ref $GITHUB_REF_NAME"
  return 1
}

plan() {
  local base files
  if [ "$GITHUB_REF_TYPE" = tag ]; then audited || exit 1; fi
  if [ "$GITHUB_REF_TYPE" = tag ] || { [ "$GITHUB_EVENT_NAME" != push ] && [ "$GITHUB_EVENT_NAME" != pull_request ]; }; then
    echo "A release or a manual run: everything."
    everything
    return
  fi
  if [ "$GITHUB_EVENT_NAME" = push ]; then
    if version_tag HEAD; then
      echo "This commit has a version tag: the run of the tag tests everything."
      lint=false
      return
    fi
    if same_files; then
      lint=false
      return
    fi
  fi
  if ! base="$(proven_commit)" || ! files="$(git -c core.quotePath=false diff --name-only --no-renames "$base" HEAD)"; then
    echo "No proven commit to compare with: everything."
    everything
    return
  fi
  echo "Changed since $base, the last commit that passed:"
  printf '%s\n' "${files:-(nothing)}"
  classify <<<"$files"
}

if [ "${1:-}" = --classify ]; then
  classify
  print
  exit 0
fi
plan
{ print && echo "lint=$lint"; } | tee -a "$GITHUB_OUTPUT"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  printf 'Quick checks: %s, Go tests: %s, web tests: %s, image and smoke tests: %s\n' "$lint" "$go" "$web" "$image" >>"$GITHUB_STEP_SUMMARY"
fi
