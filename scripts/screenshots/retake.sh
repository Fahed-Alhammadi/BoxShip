#!/bin/bash
# Retake every screenshots/web/*.png from the current working tree:
# build → up → seed → capture (3 phases, in the order that keeps state clean) → down.
# Usage: scripts/screenshots/retake.sh [outdir]   (default: <repo>/screenshots/web)
# Needs Go, Node 22+, npm and a global Playwright install (see README.md here).
set -euo pipefail
RIG="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$RIG/../.." && pwd)"
OUT="${1:-$REPO/screenshots/web}"
cd "$RIG"

./build.sh
./up.sh
trap './down.sh' EXIT
node seed.mjs
# The hosts page sparklines need a live tail: let the collector take a few samples.
sleep 100
node tools/capture.mjs "$OUT" main
node seed.mjs reset-settings
node tools/capture.mjs "$OUT" settings
node tools/capture.mjs "$OUT" job
echo "screenshots written to $OUT"
# The pictures of the README (docs/assets) are cut from these.
node readme.mjs "$OUT"
