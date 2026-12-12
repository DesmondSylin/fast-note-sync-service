#!/usr/bin/env bash
source "$(dirname "$0")/common.sh"
linux_user
case $(uname -m) in x86_64|aarch64) ;; *) fail 'Only amd64 and arm64 are supported';; esac
SRC=$(cd "$HERE/../.." && pwd)
REV=$(git -C "$SRC" rev-parse --short=12 HEAD)
[[ -z $(git -C "$SRC" status --porcelain) ]] || REV="$REV-dirty"
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
IMAGE="localhost/fast-note-sync:$REV-$STAMP"
podman image exists "$IMAGE" && fail "Image tag already exists; retry in a second"
# Build from a filtered temporary context: never include runtime credentials/databases.
CTX=$(mktemp -d)
trap 'rm -rf "$CTX"' EXIT
python3 "$HERE/configure.py" context "$SRC" "$CTX"
podman build -f "$HERE/Containerfile" --build-arg "REVISION=$REV" --build-arg "BUILD_TIME=$STAMP" -t "$IMAGE" "$CTX"
echo "$IMAGE"
