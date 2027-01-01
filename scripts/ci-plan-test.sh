#!/usr/bin/env bash
# Tests scripts/ci-plan.sh, which decides what CI runs: a mistake there would skip tests and
# nobody would see it. Needs bash and git; GitHub's answers are faked. Usage: scripts/ci-plan-test.sh
set -euo pipefail

PLAN="$(cd "$(dirname "$0")" && pwd)/ci-plan.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
failed=0
ALL="go=true web=true image=full"
NOTHING="go=false web=false image=none"
DONE="$NOTHING lint=false" # not even the quick checks

expect() { # NAME WANT GOT
  if [ "$2" = "$3" ]; then echo "ok    $1"; else
    echo "FAIL  $1: want $2, got $3" >&2
    failed=1
  fi
}
one_line() { tr '\n' ' ' | sed 's/ $//'; }

# --- which jobs a path needs
paths() { # WANT PATH...
  local want="$1"
  shift
  expect "$*" "$want" "$(printf '%s\n' "$@" | bash "$PLAN" --classify | one_line)"
}
paths "$NOTHING" README.md docs/guide.md docs/assets/header.png Website/index.html screenshots/web/01.png \
  assets/brand/README.md CHANGELOG.md .github/dependabot.yml .github/ISSUE_TEMPLATE/config.yml
paths "$NOTHING" scripts/screenshots/tools/capture.mjs scripts/screenshots/up.sh scripts/screenshots/README.md
paths "$NOTHING" .github/workflows/codeql.yml
paths "go=true web=false image=none" internal/server/access_test.go
paths "go=true web=false image=none" cmd/boxship/dockerfile_test.go internal/hostprobe/testdata/a/stat
paths "go=true web=false image=none" templates/stacks/gitea/compose.yaml
paths "go=true web=false image=none" scripts/screenshots/fakeengine/main.go
paths "go=true web=false image=full" internal/server/access.go
paths "go=true web=false image=full" go.sum
paths "go=true web=false image=full" internal/store/migrations/0012_x.sql internal/server/access_test.go
paths "go=true web=false image=full" scripts/notices/main.go
paths "go=false web=true image=none" web/src/pages/LoginPage.test.tsx web/src/api/stream.test.ts web/src/components/a.test.js
paths "go=false web=true image=basic" web/src/pages/LoginPage.tsx
paths "go=false web=true image=basic" web/package-lock.json web/src/test-utils.tsx
paths "go=false web=false image=full" scripts/docker-smoke-updates.sh
paths "go=false web=false image=full" scripts/ws-probe.mjs
paths "go=false web=true image=full" scripts/docker-smoke.sh web/src/main.tsx
paths "go=false web=true image=full" web/src/main.tsx scripts/docker-smoke.sh
paths "go=true web=true image=full" web/src/main.tsx internal/server/access.go docs/guide.md
for f in Dockerfile .dockerignore docker-compose.yaml .env.example agent/docker-compose.yaml agent/.env.example \
  docker/entrypoint.sh web/.nvmrc LICENSE VERSION scripts/release.sh scripts/ci-plan.sh scripts/ci-plan-test.sh \
  .github/workflows/docker.yml .gitattributes something-new.txt new-folder/README.md 'odd "name".go'; do
  paths "$ALL" README.md "$f"
done

# --- on main docker.yml does not start for these at all: none of them may need a job here
texts="$(awk '/paths-ignore:$/ { on = 1; next } on && /^ *- "/ { gsub(/^ *- "|"$/, ""); print; next } { on = 0 }' \
  "$(dirname "$PLAN")/../.github/workflows/docker.yml")"
[ -n "$texts" ] || { echo "FAIL  no paths-ignore list found in docker.yml" >&2; failed=1; }
while IFS= read -r text; do paths "$NOTHING" "${text//\*\*/a/b.txt}"; done <<<"$texts"

step="$(sed -n 's/^LAST_SMOKE_TEST="\(.*\)".*/\1/p' "$PLAN")"
expect "docker.yml has the last smoke test under its name" 1 \
  "$(grep -c "^      - name: ${step:-missing}" "$(dirname "$PLAN")/../.github/workflows/docker.yml")"

# --- which commit is proven, and when nothing runs again
mkdir "$WORK/bin" "$WORK/repo"
# The fake gh: FAKE_PR, FAKE_JOBS and FAKE_RUNS are the filtered answers, "error" is a failed call.
cat >"$WORK/bin/gh" <<'FAKE'
#!/usr/bin/env bash
case "$2" in
  *"/docker.yml/runs?event=pull_request&status=success&head_sha=$PR_HEAD&"*) answer="$FAKE_PR" ;;
  *"/runs/4711/jobs?"*) answer="$FAKE_JOBS" ;;
  *"/docker.yml/runs?status=success"*) answer="$FAKE_RUNS" ;;
  *"/security.yml/runs?head_sha=$AUDITED&status=success"*) answer=4712 ;;
  *"/security.yml/runs?head_sha="*) answer="$FAKE_AUDIT" ;;
  *) echo "unexpected: $*" >&2; exit 2 ;;
esac
if [ "$answer" = error ]; then echo '{"message":"Server Error"}'; exit 1; fi
printf '%s\n' "$answer"
FAKE
chmod +x "$WORK/bin/gh"
cd "$WORK/repo"
g() { git -c user.name=test -c user.email=test@example.com -c commit.gpgsign=false -c tag.gpgsign=false "$@"; }
g init -q -b main .
commit() { # FILE...
  local f
  for f in "$@"; do
    mkdir -p "$(dirname "$f")"
    echo "$RANDOM $RANDOM" >>"$f"
  done
  g add -A
  g commit -qm "$*"
  g rev-parse HEAD
}
run() { # NAME WANT EVENT REF_TYPE, with FAKE_PR, FAKE_RUNS and AUDITED. The quick checks run unless WANT says so.
  local want="$2"
  case "$want" in *lint=* | "$FAILS") ;; *) want="$want lint=true" ;; esac
  set -- "$1" "$want" "$3" "$4"
  : >"$WORK/out"
  if PATH="$WORK/bin:$PATH" GITHUB_REPOSITORY=o/r GITHUB_EVENT_NAME="$3" GITHUB_REF_TYPE="$4" GITHUB_REF_NAME=v1.2.3 \
    GITHUB_OUTPUT="$WORK/out" GITHUB_STEP_SUMMARY="" bash "$PLAN" >"$WORK/log" 2>&1; then
    expect "$1" "$2" "$(grep -v '^proof=' "$WORK/out" | one_line)"
  else
    [ "$2" = "$FAILS" ] || cat "$WORK/log" >&2
    expect "$1" "$2" "$FAILS"
  fi
}
FAILS="the script failed"
export FAKE_PR="" FAKE_JOBS="" FAKE_RUNS="" FAKE_AUDIT="" AUDITED=none BEFORE="" PR_HEAD=none

A="$(commit internal/a.go web/src/a.tsx README.md)"
B="$(commit internal/a.go)"
C="$(commit README.md)"
OTHER=0123456789012345678901234567890123456789

FAKE_RUNS="push main $B"
run "text after a proven commit" "$DONE" push branch
run "a pull request of only texts" "$DONE" pull_request branch
run "a manual run" "$ALL" workflow_dispatch branch
AUDITED="$C" run "a release" "$ALL" push tag
AUDITED="$B" run "a release without a Security audit of its commit" "$FAILS" push tag
for FAKE_AUDIT in error '{"message":"Not Found"}'; do
  run "a release when GitHub does not say if there was an audit ($FAKE_AUDIT)" "$FAILS" push tag
done
FAKE_AUDIT=""
run "an unknown event" "$ALL" schedule branch
FAKE_RUNS="push main $A"
run "text after a failed Go change makes up for it" "go=true web=false image=full" push branch
run "a pull request makes up for it too" "go=true web=false image=full" pull_request branch
FAKE_RUNS="push main $OTHER"$'\n'"push main $A"
run "a run of a commit that is not in this history is passed over" "go=true web=false image=full" push branch
FAKE_RUNS=""
run "no passed run" "$ALL" push branch
FAKE_RUNS="push main $OTHER"
run "no passed run in this history" "$ALL" push branch
FAKE_RUNS=error
run "GitHub gives no answer" "$ALL" push branch
FAKE_RUNS="push main $C"
run "the same commit again" "$DONE" push branch

# --- a merged pull request is not tested again with the same files
g init -q --bare "$WORK/origin"
g remote add origin "$WORK/origin"
pr=0
# merge MAIN PULL...: a pull request that changes the files PULL, merged after main got one commit for
# each word of MAIN ("" is none; "undo" takes the last one back). Sets BEFORE and PR_HEAD.
merge() {
  local main="$1" f
  shift
  pr=$((pr + 1))
  g switch -qc "pr$pr"
  PR_HEAD="$(commit "$@")"
  g push -q origin "HEAD:refs/pull/$pr/head"
  g switch -q main
  for f in $main; do
    if [ "$f" = undo ]; then g revert --no-edit HEAD >/dev/null; else commit "$f" >/dev/null; fi
  done
  BEFORE="$(g rev-parse HEAD)"
  g merge -q --squash "pr$pr" >/dev/null 2>&1
  g commit -qm "a change (#$pr)"
  g branch -qD "pr$pr"
  # As in CI: the commit of the pull request is not in the clone.
  g reflog expire --expire=now --all
  g gc -q --prune=now
}
FAKE_PR=4711
SMOKE="job docker"$'\n'"step $step (local registry)"
FAKE_JOBS="job plan"$'\n'"job lint"$'\n'"job go"$'\n'"$SMOKE"
FAKE_RUNS="push main $C"
GO="go=true web=false image=full"
merge "" internal/a.go
run "a merged pull request" "$DONE" push branch
run "that never counts for a pull request itself" "$GO" pull_request branch
AUDITED="$(g rev-parse HEAD)" run "a release after it builds and tries only the image" "go=false web=true image=full lint=false" push tag
expect "and names the proof" proof=4711 "$(grep '^proof=' "$WORK/out")"
BEFORE="" run "not without knowing what main was before" "$GO" push branch
BEFORE="$OTHER" run "nor when that commit is not there" "$GO" push branch
for FAKE_PR in "" error '{"message":"Not Found"}'; do
  run "no passed run of the pull request ($FAKE_PR)" "$GO" push branch
done
FAKE_PR=4711
for FAKE_JOBS in "" error "job plan"$'\n'"job web" "job golang"$'\n'"step go"; do
  run "its run did not run these jobs ($(one_line <<<"$FAKE_JOBS"))" "$GO" push branch
done
AUDITED="$(g rev-parse HEAD)" run "a release whose pull request did not run the tests" "$ALL" push tag
expect "has no proof to name" proof= "$(FAKE_PR="" AUDITED="$(g rev-parse HEAD)" run x "$ALL" push tag >/dev/null; grep '^proof=' "$WORK/out")"
FAKE_JOBS="job lint"$'\n'"job go"$'\n'"job docker"
run "its run did not run all smoke tests" "go=false web=false image=full lint=false" push branch
FAKE_JOBS="job go"$'\n'"$SMOKE"
run "its run did not run the quick checks" "$NOTHING" push branch
FAKE_JOBS="job lint"$'\n'"$FAKE_JOBS"
FAKE_RUNS=""
run "without a proven commit only what it ran" "go=false web=true image=none lint=false" push branch
g push -q origin ":refs/pull/$pr/head"
FAKE_RUNS="push main $C"
run "the commit of the pull request is not found" "$GO" push branch

next() { FAKE_RUNS="push main $(g rev-parse HEAD)"; } # all of main so far is proven
next
merge "README.md Website/index.html" internal/a.go docs/x.md
run "texts and the website changed on main in between" "$DONE" push branch
next
merge "scripts/screenshots/up.sh" internal/a.go
run "a file that only the quick checks read changed in between" "$NOTHING" push branch
next
merge "internal/b.go" internal/a.go
run "code changed in between" "$GO" push branch
next
merge "internal/b.go undo" internal/a.go
expect "taken back means the same files" "" "$(g diff --name-only "$BEFORE~2" "$BEFORE")"
run "code changed in between and was taken back" "$GO" push branch
AUDITED="$(g rev-parse HEAD)" run "nor is that a proof for a release" "$ALL" push tag
next
merge "" internal/a.go
echo more >>internal/a.go
g commit -qa --amend --no-edit
run "the merged commit has other code than the pull request" "$GO" push branch
next
merge "docs/y.md" internal/a.go
g commit -q --amend -m "a change without a number"
run "a commit that names no pull request" "$GO" push branch
g commit -q --amend -m "Merge pull request #$pr from o/branch"
run "a merge commit names it too" "$DONE" push branch
next
merge "docs/z.md" web/src/a.tsx
FAKE_JOBS="job lint"$'\n'"job web"$'\n'"job docker"
run "the web interface with its one smoke test" "$DONE" push branch
FAKE_PR="" FAKE_JOBS="" BEFORE=""
C="$(g rev-parse HEAD)"

D="$(commit VERSION)"
g tag -a v1.2.3 -m v1.2.3
FAKE_RUNS="push main $C"
run "a commit with a version tag is left to the tag's run" "$DONE" push branch
E="$(commit docs/a.md)"
FAKE_RUNS="push main $D"$'\n'"push main $C"
run "that run of main proves nothing" "$ALL" push branch
FAKE_RUNS="push main $D"$'\n'"push v1.2.3 $D"$'\n'"push main $C"
run "the tag's run does" "$DONE" push branch
FAKE_RUNS="workflow_dispatch main $D"
run "and so does a manual run" "$DONE" push branch
g commit -q --allow-empty -m "release: v1.2.4"
R="$(g rev-parse HEAD)"
AUDITED="$R" run "a release commit without a pull request" "$ALL" push tag
AUDITED="$E" run "the audit of the commit before it does not count" "$FAILS" push tag
commit docs/b.md >/dev/null
FAKE_RUNS="push main $R"$'\n'"push main $A"
run "a release commit whose tag is gone proves nothing" "$ALL" push branch
g tag notes
FAKE_RUNS="push main $E"
F="$(commit web/src/a.tsx)"
run "another tag is no release" "go=false web=true image=basic" push branch
g mv web/src/a.tsx docs/a.tsx
g commit -qm move
FAKE_RUNS="push main $F"
run "a file that moved counts where it was" "go=false web=true image=basic" push branch

# --- what a release needs before it is published
gate() { # NAME WANT JOB=RESULT:OUTPUT...
  local name="$1" want="$2" got=passes job
  shift 2
  local json='{"plan":{"result":"success","outputs":{"go":"true","web":"true","lint":"true","image":"full","proof":""}}}'
  for job in lint=success go=success web=success image=success docker=success "$@"; do
    json="$(jq -c --arg j "${job%%=*}" --arg v "${job#*=}" '($v / ":") as $v | if $j == "proof" then .plan.outputs.proof = $v[0]
      else .[$j].result = $v[0] | if $v[1] then .plan.outputs[$j] = $v[1] else . end end' <<<"$json")"
  done
  RESULTS="$json" bash "$PLAN" --release-gate >/dev/null 2>&1 || got=stops
  expect "$name" "$want" "$got"
}
gate "everything ran" passes
gate "the pull request is the proof" passes go=skipped:false web=skipped:false lint=skipped:false proof=4711
gate "one of them had to run again" passes go=skipped:false lint=skipped:false proof=4711
gate "a job was skipped without a proof" stops go=skipped:false
gate "a job was skipped although it was needed" stops web=skipped proof=4711
for result in failure cancelled abandoned ""; do
  for job in plan lint go web image docker; do gate "$job ended as '$result'" stops "$job=$result" proof=4711; done
done
gate "the image was not built" stops image=skipped proof=4711
gate "the image was not tried" stops docker=skipped proof=4711
gate "not all smoke tests ran" stops image=success:basic proof=4711

[ "$failed" = 0 ] || { echo "ci-plan test failed" >&2; exit 1; }
echo "ci-plan test passed"
