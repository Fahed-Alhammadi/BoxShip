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

# --- docker.yml does not start for these at all: none of them may need a job here
texts="$(awk '/paths-ignore: &texts/ { on = 1; next } on && /^ *- "/ { gsub(/^ *- "|"$/, ""); print; next } { on = 0 }' \
  "$(dirname "$PLAN")/../.github/workflows/docker.yml")"
[ -n "$texts" ] || { echo "FAIL  no paths-ignore list found in docker.yml" >&2; failed=1; }
while IFS= read -r text; do paths "$NOTHING" "${text//\*\*/a/b.txt}"; done <<<"$texts"

# --- which commit is proven, and when nothing runs again
mkdir "$WORK/bin" "$WORK/repo"
# The fake gh: FAKE_PR, FAKE_RUNS and FAKE_COMPARE are the filtered answers, "error" is a failed call.
cat >"$WORK/bin/gh" <<'FAKE'
#!/usr/bin/env bash
case "$2" in
  *"/docker.yml/runs?event=pull_request&status=success"*) answer="$FAKE_PR" ;;
  *"/docker.yml/runs?status=success"*) answer="$FAKE_RUNS" ;;
  *"/security.yml/runs?head_sha=$AUDITED&status=success"*) answer=4712 ;;
  *"/security.yml/runs?head_sha="*) answer="$FAKE_AUDIT" ;;
  "repos/o/r/compare/$BEFORE...$PR_HEAD") answer="$FAKE_COMPARE" ;;
  *) echo "unexpected: $*" >&2; exit 2 ;;
esac
if [ "$answer" = error ]; then echo '{"message":"Server Error"}'; exit 1; fi
# The question about the same files must be about the tree that is checked out.
if [[ "$2" == *event=pull_request* ]] && [[ "$4" != *"$(git rev-parse 'HEAD^{tree}')"* ]]; then exit 2; fi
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
    expect "$1" "$2" "$(one_line <"$WORK/out")"
  else
    [ "$2" = "$FAILS" ] || cat "$WORK/log" >&2
    expect "$1" "$2" "$FAILS"
  fi
}
FAILS="the script failed"
export FAKE_PR="" FAKE_RUNS="" FAKE_COMPARE=ahead FAKE_AUDIT="" AUDITED=none
export BEFORE=1111111111111111111111111111111111111111 PR_HEAD=2222222222222222222222222222222222222222

A="$(commit internal/a.go web/src/a.tsx README.md)"
B="$(commit internal/a.go)"
C="$(commit README.md)"
OTHER=0123456789012345678901234567890123456789

FAKE_RUNS="push main $B"
run "text after a proven commit" "$NOTHING" push branch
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
run "the same commit again" "$NOTHING" push branch

FAKE_RUNS="push main $A" FAKE_PR="4711 $PR_HEAD"
run "a pull request passed with the same files" "$DONE" push branch
run "that never counts for a pull request itself" "go=true web=false image=full" pull_request branch
AUDITED="$C" run "nor for a release" "$ALL" push tag
for FAKE_COMPARE in diverged behind error ""; do
  run "not when the pull request was not up to date with main ($FAKE_COMPARE)" "go=true web=false image=full" push branch
done
FAKE_COMPARE=identical
run "a pull request merged as it is" "$DONE" push branch
BEFORE="" run "not without knowing what main was before" "go=true web=false image=full" push branch
FAKE_PR=error
run "an error is no yes" "go=true web=false image=full" push branch
FAKE_PR='{"message":"Not Found"}'
run "an error text is no yes" "go=true web=false image=full" push branch
FAKE_PR=""

D="$(commit VERSION)"
g tag -a v1.2.3 -m v1.2.3
FAKE_RUNS="push main $C"
run "a commit with a version tag is left to the tag's run" "$DONE" push branch
E="$(commit docs/a.md)"
FAKE_RUNS="push main $D"$'\n'"push main $C"
run "that run of main proves nothing" "$ALL" push branch
FAKE_RUNS="push main $D"$'\n'"push v1.2.3 $D"$'\n'"push main $C"
run "the tag's run does" "$NOTHING" push branch
FAKE_RUNS="workflow_dispatch main $D"
run "and so does a manual run" "$NOTHING" push branch
g commit -q --allow-empty -m "release: v1.2.4"
R="$(g rev-parse HEAD)"
AUDITED="$E" run "for a release commit the audit of the commit before it counts" "$ALL" push tag
AUDITED="$D" run "but no older one" "$FAILS" push tag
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

[ "$failed" = 0 ] || { echo "ci-plan test failed" >&2; exit 1; }
echo "ci-plan test passed"
