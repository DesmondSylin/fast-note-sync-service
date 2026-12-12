#!/usr/bin/env bash
source "$(dirname "$0")/common.sh"
linux_user
require flock
require psql
require curl
[[ $# == 1 ]] || fail 'Usage: deploy.sh LOCAL_IMAGE'
[[ -f "$FNS_HOME/database.json" ]] || fail 'Run init-postgres.sh first'
mkdir -p "$FNS_HOME"/{config,storage,backups}
exec 9>"$FNS_HOME/deploy.lock"
flock -n 9 || fail 'Another operation is running'
ID=$(podman image inspect --format '{{.Id}}' "$1")
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
CID=$(podman create "$ID")
podman cp "$CID:/defaults/config.yaml" "$TMP/template.yaml" || { podman rm "$CID"; exit 1; }
podman rm "$CID" >/dev/null
python3 "$HERE/configure.py" config "$FNS_HOME" "$TMP/template.yaml"
PORT=${FNS_PORT:-9000}
[[ $PORT =~ ^[0-9]+$ && $PORT -ge 1024 && $PORT -le 65535 ]] || fail 'Invalid non-root host port'
[[ $FNS_HOME != *$'\n'* && $FNS_HOME != *'%'* && $FNS_HOME != *'"'* && $FNS_HOME != *' '* ]] || fail 'Deployment path must not contain whitespace, quotes or percent signs'
QDIR="$HOME/.config/containers/systemd"
QFILE="$QDIR/$UNIT.container"
mkdir -p "$QDIR"
cat >"$TMP/$UNIT.container" <<UNIT
[Unit]
Description=Fast Note Sync
[Container]
Image=$ID
Pull=never
ContainerName=$UNIT
PublishPort=127.0.0.1:$PORT:9000
Volume=$FNS_HOME/config:/fast-note-sync/config
Volume=$FNS_HOME/storage:/fast-note-sync/storage
ReadOnly=true
Tmpfs=/tmp
[Service]
Restart=on-failure
RestartSec=10
TimeoutStartSec=300
TimeoutStopSec=60
[Install]
WantedBy=default.target
UNIT
healthy() {
 curl --fail --silent --max-time 5 "http://127.0.0.1:$PORT/api/health" |
 python3 -c 'import json,sys; d=json.load(sys.stdin); d=d.get("data",d); sys.exit(0 if d.get("status")=="healthy" else 1)' 2>/dev/null
}
HASH=$(cat "$TMP/$UNIT.container" "$FNS_HOME/config/config.yaml" | sha256sum | cut -d' ' -f1)
if [[ -f "$QFILE" && ! -f "$FNS_HOME/deployment.json" ]]; then
 fail 'Existing unmanaged Quadlet; refusing to overwrite'
fi
if [[ -f "$FNS_HOME/desired.sha256" && $(cat "$FNS_HOME/desired.sha256") == "$HASH" ]] && cmp -s "$TMP/$UNIT.container" "$QFILE" && systemctl --user is-active --quiet "$UNIT.service" && healthy; then
 echo 'Unchanged and healthy; no restart required.'; exit 0
fi
# Check generator compatibility before touching the running service.
QUADLET_UNIT_DIRS="$TMP" /usr/lib/systemd/system-generators/podman-system-generator --user --dryrun >"$TMP/generated" 2>"$TMP/errors"
grep -q 'ExecStart=' "$TMP/generated" || fail 'Quadlet validation failed'
if [[ -f "$FNS_HOME/deployment.json" ]]; then
 python3 - "$FNS_HOME" <<'PYSPACE'
import os,shutil,sys
from pathlib import Path
p=Path(sys.argv[1]); needed=0
for name in ('config','storage'):
    for base,dirs,files in os.walk(p/name):
        for f in files:
            q=Path(base)/f
            if not q.is_symlink(): needed += q.stat().st_size
if shutil.disk_usage(p).free < needed + 64*1024*1024:
    raise SystemExit('Insufficient free space for an update backup')
PYSPACE
 systemctl --user stop "$UNIT.service"
 BACKUP="$FNS_HOME/backups/$(date -u +%Y%m%dT%H%M%SZ)-$$"
 mkdir "$BACKUP"
 # Any failure leaves the old version stopped and data intact.
 tar -C "$FNS_HOME" -czf "$BACKUP/files.tar.gz" config storage
 cp "$QFILE" "$BACKUP/previous.container"
 cp "$FNS_HOME/deployment.json" "$BACKUP/deployment.json"
fi
cp "$TMP/$UNIT.container" "$QFILE.tmp"
mv "$QFILE.tmp" "$QFILE"
# Record ownership before first start so a failed initial start is recoverable.
python3 - "$FNS_HOME/deployment.json" "$ID" <<'PY'
import json,sys
from pathlib import Path
p=Path(sys.argv[1]); t=p.with_suffix('.tmp')
t.write_text(json.dumps({'image':sys.argv[2], 'status':'pending'})); t.replace(p)
PY
systemctl --user daemon-reload
if systemctl --user start "$UNIT.service"; then
 for ((i=0;i<60;i++)); do
  if systemctl --user is-active --quiet "$UNIT.service" && healthy && python3 "$HERE/configure.py" config "$FNS_HOME" "$TMP/template.yaml"; then
   printf '%s\n' "$HASH" >"$FNS_HOME/desired.sha256"
   python3 - "$FNS_HOME/deployment.json" <<'PY'
import json,sys
from pathlib import Path
p=Path(sys.argv[1]); d=json.loads(p.read_text()); d['status']='healthy'; p.write_text(json.dumps(d))
PY
   echo 'Deployment healthy.'; exit 0
  fi
  sleep 2
 done
fi
systemctl --user stop "$UNIT.service"
fail 'Deployment failed and stopped. Inspect service.sh logs. Database migrations may have run; no automatic rollback was attempted.'
