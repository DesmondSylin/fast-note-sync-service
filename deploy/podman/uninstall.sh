#!/usr/bin/env bash
source "$(dirname "$0")/common.sh"
linux_user
require systemctl
[[ $# == 0 ]] || fail 'Usage: uninstall.sh (interactive)'
# Do not use storage_home: uninstall must never create a missing data directory.
exec python3 "$HERE/uninstall.py"
