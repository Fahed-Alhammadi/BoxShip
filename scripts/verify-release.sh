#!/usr/bin/env bash
# Check a published BoxShip release the way a new user gets it: without a registry login.
# Usage: scripts/verify-release.sh X.Y.Z [IMAGE]   (IMAGE default ghcr.io/fahed-alhammadi/boxship)
#
#  1. the tag can be read without a login and lists linux/amd64 and linux/arm64;
#  2. the PLATFORM image (default linux/amd64) is pulled anonymously; its OCI labels are
#     title "BoxShip", source https://github.com/Fahed-Alhammadi/BoxShip and version X.Y.Z;
#  3. it starts with only PUID, PGID, BOXSHIP_ADMIN_USERNAME and BOXSHIP_ADMIN_PASSWORD and the
#     hardened flags of docker-compose.yaml (read-only root, /tmp tmpfs, no-new-privileges, all
#     capabilities dropped except CHOWN/SETUID/SETGID for the start), a data volume and the
#     Docker socket; /api/health reports X.Y.Z; it runs as PUID:PGID with no capabilities;
#     sign-in works over plain HTTP (cookie without Secure) and the local host is online.
# Everything it creates is named boxship-verify-<pid>-* and removed again by exact name; the
# image is removed only if it was not on this machine before.
# Needs docker, curl, jq, openssl and python3. Run it on any machine with a Docker engine, or
# from Actions → "Verify release" (started by the tag run once the release is published).
set -euo pipefail

VERSION="${1:?usage: verify-release.sh X.Y.Z [IMAGE]}"
REPO="${2:-ghcr.io/fahed-alhammadi/boxship}"
PLATFORM="${PLATFORM:-linux/amd64}"
WANT_TITLE="BoxShip"
WANT_SOURCE="https://github.com/Fahed-Alhammadi/BoxShip"
if ! [[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "error: '$VERSION' is not X.Y.Z or X.Y.Z-prerelease" >&2
  exit 2
fi
REF="$REPO:$VERSION"

PREFIX="boxship-verify-$$"
NAME="${PREFIX}-app"
DATA="${PREFIX}-data"
WORK="$(mktemp -d)"
JAR="$WORK/cookies.txt"
PUID=1234
PGID=2345
USERNAME="admin"
PASSWORD="$(openssl rand -hex 16)"
HAD_IMAGE=""
CREATED_VOLUME=""

step() { echo "==> $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

# Keep talking to the same engine, then hide every saved registry login: a separate, empty
# Docker config makes every pull below anonymous without signing anyone out.
if [ -z "${DOCKER_HOST:-}" ]; then
  DOCKER_HOST="$(docker context inspect -f '{{.Endpoints.docker.Host}}' 2>/dev/null || true)"
  [ -n "$DOCKER_HOST" ] && export DOCKER_HOST
fi
mkdir -p "$WORK/docker-config"
printf '{}\n' >"$WORK/docker-config/config.json"
export DOCKER_CONFIG="$WORK/docker-config"
unset DOCKER_CONTEXT

cleanup() {
  status=$?
  if [ "$status" -ne 0 ] && docker inspect "$NAME" >/dev/null 2>&1; then
    echo "--- logs of $NAME:" >&2
    docker logs "$NAME" >&2 2>&1 || true
  fi
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  if [ -n "$CREATED_VOLUME" ]; then docker volume rm -f "$DATA" >/dev/null 2>&1 || true; fi
  if [ -z "$HAD_IMAGE" ]; then docker rmi "$REF" >/dev/null 2>&1 || true; fi
  rm -rf "$WORK" 2>/dev/null || true
  if [ "$status" -eq 0 ]; then echo "OK: $REF verified"; fi
  exit "$status"
}
trap cleanup EXIT

if docker image inspect "$REF" >/dev/null 2>&1; then HAD_IMAGE=1; fi

# ghcr.io answers an anonymous manifest request only for a public package; say so plainly
# instead of failing later with "denied" or "not found".
if [[ "$REPO" == ghcr.io/* ]]; then
  step "the tag is readable without a login"
  name="${REPO#ghcr.io/}"
  token="$(curl -fsS --max-time 20 "https://ghcr.io/token?scope=repository:${name}:pull" 2>/dev/null | jq -r '.token // empty' || true)"
  auth=()
  [ -n "$token" ] && auth=(-H "Authorization: Bearer $token")
  accept='application/vnd.oci.image.index.v1+json,application/vnd.docker.distribution.manifest.list.v2+json,application/vnd.oci.image.manifest.v1+json,application/vnd.docker.distribution.manifest.v2+json'
  code="$(curl -sS --max-time 20 -o /dev/null -w '%{http_code}' -I ${auth[@]+"${auth[@]}"} -H "Accept: $accept" \
    "https://ghcr.io/v2/${name}/manifests/${VERSION}" || true)"
  case "$code" in
    200) ;;
    401 | 403 | 404)
      fail "$REF cannot be read without a login (HTTP $code). Either the package is still private
      (GitHub → your profile → Packages → $(basename "$REPO") → Package settings → Change visibility → Public,
      then run this again) or the tag $VERSION was not published (check the tag run's release job)." ;;
    *) fail "ghcr.io answered HTTP $code for $REF" ;;
  esac
fi

step "$REF lists linux/amd64 and linux/arm64"
manifest="$(docker manifest inspect "$REF")" || fail "docker manifest inspect $REF failed (not public, or not published?)"
platforms="$(jq -r '[.manifests[]? | select(.platform.os != "unknown") | "\(.platform.os)/\(.platform.architecture)"] | unique | join(" ")' <<<"$manifest")"
for p in linux/amd64 linux/arm64; do
  [[ " $platforms " == *" $p "* ]] || fail "$REF has no $p image (has: ${platforms:-none})"
done
echo "platforms: $platforms"

step "pull $PLATFORM anonymously"
docker pull --platform "$PLATFORM" "$REF"

step "OCI labels"
labels="$(docker image inspect -f '{{json .Config.Labels}}' "$REF")"
label() { jq -r --arg k "org.opencontainers.image.$1" '.[$k] // empty' <<<"$labels"; }
[ "$(label title)" = "$WANT_TITLE" ] || fail "title label is '$(label title)', want '$WANT_TITLE'"
[ "$(label source)" = "$WANT_SOURCE" ] || fail "source label is '$(label source)', want '$WANT_SOURCE'"
[ "$(label version)" = "$VERSION" ] || fail "version label is '$(label version)', want '$VERSION'"
echo "title=$(label title) source=$(label source) version=$(label version)"

PORT="$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')"
BASE="http://127.0.0.1:${PORT}"

step "start it with only the required settings and the hardened flags (port $PORT)"
docker volume create "$DATA" >/dev/null
CREATED_VOLUME=1
# The flags of docker-compose.yaml; the stacks folder and /proc mounts are optional and left out.
docker run -d --name "$NAME" --platform "$PLATFORM" \
  -p "127.0.0.1:${PORT}:8080" \
  -e PUID="$PUID" -e PGID="$PGID" \
  -e BOXSHIP_ADMIN_USERNAME="$USERNAME" -e BOXSHIP_ADMIN_PASSWORD="$PASSWORD" \
  -v "$DATA:/data" -v /var/run/docker.sock:/var/run/docker.sock \
  --read-only --tmpfs /tmp --security-opt no-new-privileges:true \
  --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID \
  "$REF" >/dev/null

health=""
for _ in $(seq 1 90); do
  if health="$(curl --max-time 5 -fsS "$BASE/api/health" 2>/dev/null)"; then break; fi
  health=""
  [ "$(docker inspect -f '{{.State.Running}}' "$NAME")" = "true" ] || fail "$NAME stopped before answering"
  sleep 1
done
[ -n "$health" ] || fail "/api/health did not answer within 90 s"

step "/api/health answers without a session and tells no version"
[ "$(jq -r .status <<<"$health")" = "ok" ] || fail "health: $health"
[ -z "$(jq -r '.version // empty' <<<"$health")" ] || fail "health tells the version without a session: $health"

step "runs as $PUID:$PGID with no capabilities, hardened"
status="$(docker exec "$NAME" cat /proc/1/status)"
[ "$(awk '/^Uid:/ {print $2}' <<<"$status")" = "$PUID" ] || fail "PID 1 is not uid $PUID: $(grep -E '^(Uid|Gid):' <<<"$status")"
[ "$(awk '/^Gid:/ {print $2}' <<<"$status")" = "$PGID" ] || fail "PID 1 is not gid $PGID"
[ "$(awk '/^CapEff:/ {print $2}' <<<"$status")" = "0000000000000000" ] || fail "PID 1 kept capabilities: $(grep ^Cap <<<"$status")"
[ "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$NAME")" = "true" ] || fail "root filesystem is not read-only"

step "sign in over plain HTTP"
code="$(curl --max-time 15 -sS -c "$JAR" -o "$WORK/login.json" -w '%{http_code}' \
  -X POST "$BASE/api/auth/login" -H 'X-Requested-With: boxship' -H 'Content-Type: application/json' \
  -d "$(jq -n --arg u "$USERNAME" --arg p "$PASSWORD" '{username:$u,password:$p}')" || true)"
[ "$code" = "200" ] || fail "sign-in returned $code: $(cat "$WORK/login.json" 2>/dev/null)"
[ -n "$(jq -r '.csrfToken // empty' "$WORK/login.json")" ] || fail "sign-in returned no csrfToken"
# Cookie jar columns: domain, subdomains, path, secure, expiry, name, value.
secure="$(awk -F'\t' '$6 == "boxship_session" {print $4}' "$JAR")"
[ -n "$secure" ] || fail "no boxship_session cookie"
[ "$secure" = "FALSE" ] || fail "the session cookie is Secure on plain HTTP, so browsers would drop it"

step "/api/health reports $VERSION to a signed-in caller"
health="$(curl --max-time 10 -fsS -b "$JAR" "$BASE/api/health" || true)"
[ "$(jq -r '.version // empty' <<<"$health")" = "$VERSION" ] || fail "health reports '$(jq -r '.version // empty' <<<"$health")', want $VERSION"

step "the session works and the local host is online"
code="$(curl --max-time 15 -sS -b "$JAR" -o "$WORK/hosts.json" -w '%{http_code}' \
  -H 'X-Requested-With: boxship' "$BASE/api/hosts" || true)"
[ "$code" = "200" ] || fail "hosts returned $code: $(cat "$WORK/hosts.json" 2>/dev/null)"
[ "$(jq -r '.[] | select(.id=="local") | .status' "$WORK/hosts.json")" = "online" ] \
  || fail "local host not online: $(cat "$WORK/hosts.json")"
