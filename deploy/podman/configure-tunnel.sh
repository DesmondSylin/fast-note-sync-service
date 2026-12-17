#!/usr/bin/env bash
source "$(dirname "$0")/common.sh"
linux_user
require flock
[[ $# == 0 ]] || fail 'Usage: configure-tunnel.sh (interactive; no token arguments)'
storage_home
[[ -f "$FNS_HOME/config/config.yaml" ]] || fail 'Run deploy.sh first to create the service configuration.'
exec 9>"$FNS_HOME/deploy.lock"
flock -n 9 || fail 'Another operation is running'
python3 "$HERE/tunnel.py" "$FNS_HOME"
