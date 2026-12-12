#!/usr/bin/env bash
source "$(dirname "$0")/common.sh"
linux_user
case ${1:-} in
 start|stop|restart|status) exec systemctl --user "$1" "$UNIT.service";;
 logs) exec journalctl --user -u "$UNIT.service" -n 100 -f;;
 *) fail 'Usage: service.sh start|stop|restart|status|logs';;
esac
