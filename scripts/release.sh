#!/usr/bin/env bash
# Make a release, in two steps. Neither pushes anything; each prints the commands for what comes next.
#
#   scripts/release.sh X.Y.Z        (or X.Y.Z-rc.1) Bumps VERSION and web/package.json, writes the
#       version's CHANGELOG.md section and commits "release: vX.Y.Z" on the branch release-vX.Y.Z.
#       It goes to main through a pull request, whose run tests everything.
#   scripts/release.sh --tag X.Y.Z  Once that is merged: tags its commit on main. Needs the gh CLI: it
#       refuses a commit whose "Security audit" has not passed in the last day.
#
# The CHANGELOG.md section, in this order of preference:
#   1. a hand-written "## Unreleased" section: renamed to "## X.Y.Z (YYYY-MM-DD)";
#   2. a hand-written "## X.Y.Z" section: kept, with the date added if it has none;
#   3. otherwise a new section made of the commit subjects since the last tag.
# CI publishes that section as the GitHub release notes, so it must not be empty.
set -euo pipefail

tagging=false
if [ "${1:-}" = --tag ]; then
  tagging=true
  shift
fi
VERSION="${1:?usage: release.sh [--tag] X.Y.Z[-prerelease]}"
if ! [[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "error: '$VERSION' is not X.Y.Z or X.Y.Z-prerelease" >&2
  exit 1
fi
TAG="v$VERSION"
BRANCH="release-$TAG"

cd "$(git rev-parse --show-toplevel)"

if [ -n "$(git status --porcelain)" ]; then
  echo "error: working tree is not clean" >&2
  exit 1
fi
if [ "$(git rev-parse --abbrev-ref HEAD)" != "main" ]; then
  echo "error: releases are cut from main" >&2
  exit 1
fi
if git rev-parse -q --verify "refs/tags/$TAG" >/dev/null; then
  echo "error: tag $TAG already exists" >&2
  exit 1
fi

git fetch --quiet origin main --tags
if [ "$(git rev-parse HEAD)" != "$(git rev-parse origin/main)" ]; then
  echo "error: main here is not main on GitHub" >&2
  exit 1
fi

if $tagging; then
  # Usually the newest commit. One that came after it is not part of the release.
  COMMIT="$(git log --format='%H %s' | awk -v t="$TAG" '!c && $2 == "release:" && $3 == t { c = $1 } END { print c }')"
  if [ -z "$COMMIT" ] || [ "$(git show "$COMMIT:VERSION" | tr -d '[:space:]')" != "$VERSION" ]; then
    echo "error: main has no commit \"release: $TAG\" with that VERSION" >&2
    exit 1
  fi
  # The release run asks for the same audit, but then the tag exists, and a tag is final: ask first.
  # The merge started one, because it changed web/package.json.
  if [ "$(gh run list --workflow security.yml --commit "$COMMIT" --status success --limit 1 --json createdAt \
    --jq '[.[] | select((.createdAt | fromdate) > now - 86400)] | length')" != 1 ]; then
    echo "error: no \"Security audit\" passed for ${COMMIT:0:8} in the last day. Wait for it, or start one while it is the newest commit:" >&2
    echo "  gh workflow run security.yml --ref main" >&2
    exit 1
  fi
  git tag -a "$TAG" -m "$TAG" "$COMMIT"
  echo "Tagged $(git log -1 --format='%h %s' "$COMMIT"). Publish it with:"
  echo "  git push origin $TAG"
  exit 0
fi

TODAY="$(date -u +%Y-%m-%d)"
[ -f CHANGELOG.md ] || printf '# Changelog\n' >CHANGELOG.md

# has_section NAME: CHANGELOG.md has a "## NAME" heading (NAME alone or followed by a space).
has_section() {
  awk -v n="$1" '$1 == "##" && $2 == n { found = 1 } END { exit !found }' CHANGELOG.md
}
# section_has_text NAME: the "## NAME" section has at least one non-blank line.
section_has_text() {
  awk -v n="$1" '
    $1 == "##" { inside = ($2 == n); next }
    inside && NF { found = 1 }
    END { exit !found }' CHANGELOG.md
}
# At most one heading for the version (a duplicate would publish the wrong notes).
count="$(awk -v n="$VERSION" '$1 == "##" && $2 == n { c++ } END { print c + 0 }' CHANGELOG.md)"
if [ "$count" -gt 1 ]; then
  echo "error: CHANGELOG.md has $count \"## $VERSION\" sections" >&2
  exit 1
fi

if has_section Unreleased; then
  if [ "$count" -gt 0 ]; then
    echo "error: CHANGELOG.md has both \"## Unreleased\" and \"## $VERSION\"; merge them first" >&2
    exit 1
  fi
  if ! section_has_text Unreleased; then
    echo "error: the \"## Unreleased\" section of CHANGELOG.md is empty" >&2
    exit 1
  fi
  # Rename the first "## Unreleased" heading only.
  awk -v h="## $VERSION ($TODAY)" '
    !done && $1 == "##" && $2 == "Unreleased" { print h; done = 1; next }
    { print }' CHANGELOG.md >CHANGELOG.md.new
  echo "CHANGELOG.md: \"## Unreleased\" is now \"## $VERSION ($TODAY)\""
elif [ "$count" -eq 1 ]; then
  if ! section_has_text "$VERSION"; then
    echo "error: the \"## $VERSION\" section of CHANGELOG.md is empty" >&2
    exit 1
  fi
  # Add the date when the heading is just "## X.Y.Z".
  awk -v n="$VERSION" -v h="## $VERSION ($TODAY)" '
    $1 == "##" && $2 == n && NF == 2 { print h; next }
    { print }' CHANGELOG.md >CHANGELOG.md.new
  echo "CHANGELOG.md: using the hand-written \"## $VERSION\" section"
else
  # Commits since the last tag; the first release has no tag, so use the full history.
  if last="$(git describe --tags --abbrev=0 --match 'v[0-9]*' 2>/dev/null)"; then
    range="$last..HEAD"
  else
    range="HEAD"
  fi
  notes="$(git log --pretty='- %s' "$range")"
  if [ -z "$notes" ]; then
    echo "error: no commits in $range and no hand-written CHANGELOG.md section" >&2
    exit 1
  fi
  {
    head -n 1 CHANGELOG.md
    printf '\n## %s (%s)\n\n%s\n' "$VERSION" "$TODAY" "$notes"
    tail -n +2 CHANGELOG.md
  } >CHANGELOG.md.new
  echo "CHANGELOG.md: new \"## $VERSION\" section from the commit subjects (edit it before pushing if you like)"
fi
mv CHANGELOG.md.new CHANGELOG.md

printf '%s\n' "$VERSION" >VERSION
(cd web && npm version --no-git-tag-version --allow-same-version "$VERSION" >/dev/null)

git switch --quiet --create "$BRANCH"
git add VERSION web/package.json web/package-lock.json CHANGELOG.md
git commit -m "release: $TAG"

echo "Release $TAG prepared on the branch $BRANCH. Bring it to main with:"
echo "  git push -u origin $BRANCH && gh pr create --fill && gh pr merge --auto --squash"
echo "Once it is merged and the Security audit of main has passed:"
echo "  git switch main && git pull --ff-only && scripts/release.sh --tag $VERSION"
