#!/bin/sh
# BoxShip container entrypoint.
#
# Started as root (the default), it prepares the app's own data folder (and
# the stacks folder, when mounted) for PUID:PGID, then runs boxship as PUID:PGID with no capabilities left.
# The Docker socket's group is added as a supplementary group, so the app can
# reach the engine without being root. Started as non-root (compose `user:`),
# it runs boxship directly.
set -eu

fail() {
  echo "boxship entrypoint: $*" >&2
  exit 1
}

if [ "$(id -u)" != "0" ]; then
  exec boxship "$@"
fi

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
case "$PUID$PGID" in
  *[!0-9]*) fail "PUID and PGID must be numbers, got PUID=$PUID PGID=$PGID" ;;
esac

# CAP_CHOWN (bit 0), CAP_SETGID (bit 6) and CAP_SETUID (bit 7) are needed to
# hand the data folder over and switch user.
cap_eff="$(awk '/^CapEff:/ {print $2}' /proc/self/status)"
need=$(((1 << 0) | (1 << 6) | (1 << 7)))
if [ $((0x$cap_eff & need)) -ne "$need" ]; then
  fail "missing capabilities: add 'cap_add: [CHOWN, SETUID, SETGID]' to docker-compose.yaml (they are used only at startup)"
fi

# Secrets from files (Docker and Compose secrets): read NAME_FILE while still
# root, so a secret file only root can read works, and hand the value to the
# app as NAME. When root cannot read it (no capabilities to override file
# permissions), try again as PUID:PGID. The value is never printed.
cr="$(printf '\r')"
file_env() {
  var="$1"
  file_var="${1}_FILE"
  eval "file=\${$file_var:-}"
  eval "val=\${$var:-}"
  [ -n "$file" ] || return 0
  if [ -n "$val" ]; then
    echo "boxship entrypoint: $var and $file_var are both set: use only one" >&2
    exit 64
  fi
  case "$file" in
    /*) ;;
    *) fail "$file_var must be an absolute path such as /run/secrets/name, got '$file'" ;;
  esac
  [ -f "$file" ] || fail "$file_var: $file does not exist or is not a file"
  if ! content="$(head -c 4097 -- "$file" 2>/dev/null)"; then
    content="$(setpriv --reuid="$PUID" --regid="$PGID" --clear-groups head -c 4097 -- "$file" 2>/dev/null)" ||
      fail "$file_var: $file cannot be read by root or by $PUID:$PGID (PUID:PGID)"
  fi
  [ "${#content}" -le 4096 ] || fail "$file_var: $file is larger than 4096 bytes"
  content="${content%"$cr"}"
  [ -n "$content" ] || fail "$file_var: $file is empty"
  export "$var=$content"
  unset "$file_var"
}
file_env BOXSHIP_ADMIN_USERNAME
file_env BOXSHIP_ADMIN_PASSWORD
file_env BOXSHIP_JOIN_TOKEN
unset cr var file_var file val content

# The app's own data folder; the user's other folders are never touched.
data_dir="${BOXSHIP_DATA_DIR:-/data}"
mkdir -p "$data_dir"

# hand_over gives a folder and everything in it to PUID:PGID. Root has no
# capability here to look into another user's private folder (backups/ and
# self-update/ are 0700), so `chown -R` cannot: each folder is first taken
# over as root, then its content handed on, and the folder itself last. An
# interrupted run therefore leaves the top folder with root, and the next
# start repeats it. Symlinks change owner themselves and are never followed.
hand_over() {
  chown -h 0:0 "$1" || return 1
  find "$1" -mindepth 1 -maxdepth 1 ! -type d -exec chown -h "$PUID:$PGID" {} + || return 1
  for entry in "$1"/* "$1"/.[!.]* "$1"/..?*; do
    if [ -d "$entry" ] && [ ! -L "$entry" ]; then
      hand_over "$entry" || return 1
    fi
  done
  chown -h "$PUID:$PGID" "$1"
}

# owned: does the folder $1 belong to PUID:PGID? Asked as that user, who may
# look into the data folder when root may not. One that is missing counts as
# owned.
owned() {
  owner="$(setpriv --reuid="$PUID" --regid="$PGID" --clear-groups stat -c %u:%g "$1" 2>/dev/null)" || return 0
  [ "$owner" = "$PUID:$PGID" ]
}

# The two private folders are checked too: up to 1.21 a changed PUID left
# them with the old user.
if [ "$(stat -c %u:%g "$data_dir")" != "$PUID:$PGID" ] ||
  ! owned "$data_dir/backups" || ! owned "$data_dir/self-update"; then
  echo "boxship entrypoint: giving $data_dir to $PUID:$PGID"
  hand_over "$data_dir" || fail "cannot give $data_dir to $PUID:$PGID"
fi

# The stacks folder, when it is mounted (without it the app explains what to
# add). Never recursive: only the folder itself, each stack's folder and
# BoxShip's own two files in it change owner; the data the stacks'
# containers keep there (often owned by other users) is left alone.
# Symlinks are skipped and never followed. A failed chown only warns: the
# app then reports the folder as not writable.
own() {
  if [ "$(stat -c %u:%g "$1")" != "$PUID:$PGID" ]; then
    chown -h "$PUID:$PGID" "$1" || echo "boxship entrypoint: warning: cannot chown $1 to $PUID:$PGID" >&2
  fi
}
stacks_dir="${BOXSHIP_STACKS_DIR:-/opt/boxship/stacks}"
if [ -d "$stacks_dir" ] && [ ! -L "$stacks_dir" ]; then
  own "$stacks_dir"
  for stack in "$stacks_dir"/*; do
    if [ -L "$stack" ] || [ ! -d "$stack" ]; then
      continue
    fi
    own "$stack"
    for f in "$stack/compose.yaml" "$stack/.env"; do
      if [ -f "$f" ] && [ ! -L "$f" ]; then
        own "$f"
      fi
    done
  done
fi

# Supplementary group of the Docker socket, when the local engine is a socket.
groups="$PGID"
docker_host="${BOXSHIP_DOCKER_HOST:-unix:///var/run/docker.sock}"
case "$docker_host" in
  unix://*)
    sock="${docker_host#unix://}"
    if [ -S "$sock" ]; then
      sock_gid="$(stat -c %g "$sock")"
      groups="$PGID,$sock_gid"
      # Connecting needs write permission on the socket for that group.
      if [ "$(stat -c %u "$sock")" != "$PUID" ] && [ "$(($(stat -c '0%a' "$sock") & 020))" -eq 0 ]; then
        echo "boxship entrypoint: warning: $sock is not group-writable (mode $(stat -c %a "$sock")); the local host will show as unreachable. Set PUID=0 in .env to run as root on this host." >&2
      fi
    fi
    ;;
esac

exec setpriv --reuid="$PUID" --regid="$PGID" --groups="$groups" --inh-caps=-all \
  boxship "$@"
