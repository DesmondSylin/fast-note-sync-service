#!/usr/bin/env bash
set -Eeuo pipefail
[[ $EUID == 0 ]] || { echo 'Run with sudo'; exit 1; }
source /etc/os-release
[[ $ID == debian && $VERSION_ID == 13 ]] || { echo 'Debian 13 required'; exit 1; }
apt-get update
apt-get install -y podman uidmap dbus-user-session slirp4netns passt python3 python3-yaml postgresql-client curl git
id fns >/dev/null 2>&1 || useradd --create-home --shell /bin/bash fns
loginctl enable-linger fns
systemctl start "user@$(id -u fns).service"
echo 'Use a login session as fns for the remaining commands. Existing account and data were preserved.'
