#!/usr/bin/env bash
source "$(dirname "$0")/common.sh"
linux_user
require psql
storage_home
mkdir -p "$FNS_HOME"
exec 9>"$FNS_HOME/deploy.lock"
flock -n 9 || fail 'Another operation is running'
python3 "$HERE/configure.py" database "$FNS_HOME"
