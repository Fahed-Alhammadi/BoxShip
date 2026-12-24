#!/bin/bash
# Build the screenshot rig from the CURRENT repo:
#   1. fresh copy of the repo in $WORK/src (never touches the repo)
#   2. three rig-only patches (fake /proc, fake mountinfo, local probe on macOS)
#   3. web UI build in the copy, then the boxship binary (server + agent)
#   4. the fake Docker Engine API (fakeengine/)
# Needs Go (on PATH, or GOENV=<file to source>), Node 22+ and npm.
# Usage: ./build.sh            (VERSION from the repo's VERSION file by default)
#        VERSION=1.0.2 ./build.sh
set -euo pipefail
RIG="$(cd "$(dirname "$0")" && pwd)"
REPO="${REPO:-$(cd "$RIG/../.." && pwd)}"
TMP_BASE="${TMPDIR:-/tmp}"
WORK="${WORK:-${TMP_BASE%/}/boxship-screenshots}" # build output and run state, outside the repo
VERSION="${VERSION:-$(tr -d '[:space:]' <"$REPO/VERSION")}"
if [ -n "${GOENV:-}" ]; then
  # shellcheck disable=SC1090
  source "$GOENV"
fi
command -v go >/dev/null || { echo "go not found: install Go or set GOENV" >&2; exit 1; }
export GOCACHE="${GOCACHE:-$WORK/.gocache}"
SRC="$WORK/src"
mkdir -p "$WORK/bin"

mkdir -p "$SRC"
if [ "${SNAPSHOT:-worktree}" = head ]; then
  # The last commit instead of the working tree (when the tree is mid-edit).
  echo "== copy $REPO (git HEAD) -> $SRC"
  find "$SRC" -mindepth 1 -maxdepth 1 ! -name web -exec rm -rf {} +
  find "$SRC/web" -mindepth 1 -maxdepth 1 ! -name node_modules -exec rm -rf {} + 2>/dev/null || true
  git -C "$REPO" archive HEAD | tar -x -C "$SRC" --exclude screenshots --exclude Website
else
  echo "== copy $REPO (working tree) -> $SRC"
  rsync -a --delete \
    --exclude .git --exclude web/node_modules --exclude Keys --exclude screenshots \
    --exclude 'internal/webui/dist/*' --exclude Website --exclude docs/plans --exclude /_vm/ --exclude /CLAUDE.md --exclude .env \
    "$REPO/" "$SRC/"
fi
mkdir -p "$SRC/internal/webui/dist" && touch "$SRC/internal/webui/dist/.gitkeep"

echo "== patch the copy (rig only)"
# 1. hostprobe.HostProcPath from BOXSHIP_RIG_PROC (fake proc tree).
sed -i.rig '/^[[:space:]]*HostProcPath = "\/host\/proc"$/d' "$SRC/internal/hostprobe/hostprobe.go"
cat > "$SRC/internal/hostprobe/rig.go" <<'EOF'
package hostprobe

import "os"

// HostProcPath (rig patch): the fake proc tree in BOXSHIP_RIG_PROC.
var HostProcPath = func() string {
	if p := os.Getenv("BOXSHIP_RIG_PROC"); p != "" {
		return p
	}
	return "/host/proc"
}()
EOF
# 2. proc/self/mountinfo from BOXSHIP_RIG_MOUNTINFO ("runs in a container").
sed -i.rig 's|f, err := fsys.Open("proc/self/mountinfo")|f, err := rigMountinfo(fsys)|' "$SRC/internal/docker/self.go"
grep -q rigMountinfo "$SRC/internal/docker/self.go"
cat > "$SRC/internal/docker/rig.go" <<'EOF'
package docker

import (
	"io/fs"
	"os"
)

// rigMountinfo (rig patch): a fake mountinfo from BOXSHIP_RIG_MOUNTINFO.
func rigMountinfo(fsys fs.FS) (fs.File, error) {
	if p := os.Getenv("BOXSHIP_RIG_MOUNTINFO"); p != "" {
		return os.Open(p)
	}
	return fsys.Open("proc/self/mountinfo")
}
EOF
# 3. the local host probe also on macOS when the fake proc tree is set.
sed -i.rig 's|if runtime.GOOS == "linux" {|if runtime.GOOS == "linux" \|\| os.Getenv("BOXSHIP_RIG_PROC") != "" {|' "$SRC/cmd/boxship/server.go"
grep -q BOXSHIP_RIG_PROC "$SRC/cmd/boxship/server.go"

rm -f "$SRC/internal/hostprobe/hostprobe.go.rig" "$SRC/internal/docker/self.go.rig" "$SRC/cmd/boxship/server.go.rig"

echo "== web UI"
cd "$SRC/web"
npm ci --no-audit --no-fund --loglevel=error
if ! npm run build; then
  echo "!! npm run build failed (type check?); falling back to a plain vite build" >&2
  npx vite build
fi

echo "== boxship $VERSION"
cd "$SRC"
go build -ldflags "-X github.com/fahed-alhammadi/boxship/internal/version.Version=$VERSION" -o "$WORK/bin/boxship" ./cmd/boxship

echo "== fake engine"
cd "$RIG/fakeengine"
go build -o "$WORK/bin/fakeengine" .
echo "built: $WORK/bin/boxship ($VERSION), $WORK/bin/fakeengine"
