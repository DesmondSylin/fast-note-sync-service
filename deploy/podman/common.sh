#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
UNIT=fast-note-sync
fail() { echo "$*" >&2; exit 1; }
require() { command -v "$1" >/dev/null || fail "Missing dependency: $1"; }
storage_home() {
 require python3
 FNS_HOME=$(python3 "$HERE/storage_home.py") || exit 1
 export FNS_HOME
}
linux_user() {
 [[ $(uname -s) == Linux && $EUID != 0 ]] || fail 'Run as the dedicated non-root Linux account.'
 require podman
 require python3
}
