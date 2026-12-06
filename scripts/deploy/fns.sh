#!/usr/bin/env bash
#
# fns.sh — 啟停 fast-note-sync-service（直接執行 binary + 設定檔，不使用 Docker / systemd）
#
# 由 install.sh 複製到安裝目錄；路徑一律由本檔所在位置推得，搬動整個目錄後仍可使用。
#
#   ./fns.sh start | stop | restart | status | logs
#
set -u

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN="$DIR/fast-note-sync-service"
CONF="$DIR/config/config.yaml"
PIDFILE="$DIR/fns.pid"
OUT="$DIR/storage/logs/stdout.log"
APPLOG="$DIR/storage/logs/log.log"
START_WAIT=30
STOP_WAIT=30

# 服務的 PostgreSQL DSN 固定 TimeZone=Asia/Shanghai（internal/dao/dao.go），
# 行程時區必須一致，否則時間欄位的寫入與比較會位移。官方 Docker 映像以 ENV TZ 達成同一件事。
if grep -qE '^  type: *"?postgres' "$CONF" 2>/dev/null; then
	export TZ=Asia/Shanghai
fi

# 解析 server.http-port（":9000"、"9000" 或 "127.0.0.1:9000"）→ LHOST / LPORT（供就緒檢查用）
parse_listen() {
	local v
	v="$(grep -E '^  http-port:' "$CONF" 2>/dev/null | head -n 1 \
		| sed -e 's/^[^:]*:[[:space:]]*//' -e 's/[[:space:]]*#.*$//' -e "s/[\"']//g" -e 's/[[:space:]]*$//')"
	case "$v" in
		*:*) LHOST="${v%:*}"; LPORT="${v##*:}" ;;
		*)   LHOST="";        LPORT="$v" ;;
	esac
	case "$LHOST" in ''|0.0.0.0|'[::]'|'::') LHOST=127.0.0.1 ;; esac
	[ -n "$LPORT" ] || LPORT=9000
}

port_open() { (exec 3<>"/dev/tcp/$1/$2") 2>/dev/null; }

is_running() {
	local pid args
	[ -f "$PIDFILE" ] || return 1
	pid="$(cat "$PIDFILE" 2>/dev/null)"
	[ -n "$pid" ] || return 1
	kill -0 "$pid" 2>/dev/null || return 1
	# 確認 pid 沒有被別的程式重用
	args="$(ps -p "$pid" -o args= 2>/dev/null)"
	case "$args" in *"$BIN"*) return 0 ;; esac
	return 1
}

do_start() {
	if is_running; then
		echo "已在執行 (pid $(cat "$PIDFILE"))"
		return 0
	fi
	[ -x "$BIN" ]  || { echo "找不到可執行檔：$BIN" >&2; return 1; }
	[ -f "$CONF" ] || { echo "找不到設定檔：$CONF" >&2; return 1; }
	mkdir -p "$DIR/storage/logs"
	parse_listen

	( cd "$DIR" && exec nohup "$BIN" run -c config/config.yaml </dev/null >>"$OUT" 2>&1 ) &
	echo $! >"$PIDFILE"

	local i=0 pid
	pid="$(cat "$PIDFILE")"
	while [ "$i" -lt "$START_WAIT" ]; do
		sleep 1
		i=$((i + 1))
		if ! kill -0 "$pid" 2>/dev/null; then
			echo "啟動失敗：process 已結束。stdout.log 最後 30 行：" >&2
			tail -n 30 "$OUT" >&2
			rm -f "$PIDFILE"
			return 1
		fi
		if port_open "$LHOST" "$LPORT"; then
			echo "已啟動 (pid $pid)，監聽 $LHOST:$LPORT"
			return 0
		fi
	done
	echo "process 仍在執行 (pid $pid)，但 ${START_WAIT} 秒內 $LHOST:$LPORT 尚未開放；請看 ./fns.sh logs" >&2
	return 1
}

do_stop() {
	if ! is_running; then
		rm -f "$PIDFILE"
		echo "未在執行"
		return 0
	fi
	local pid i=0
	pid="$(cat "$PIDFILE")"
	kill -TERM "$pid"
	while [ "$i" -lt "$STOP_WAIT" ]; do
		if ! kill -0 "$pid" 2>/dev/null; then
			rm -f "$PIDFILE"
			echo "已停止"
			return 0
		fi
		sleep 1
		i=$((i + 1))
	done
	echo "${STOP_WAIT} 秒內沒有結束 (pid $pid)；服務可能仍在優雅關閉。確認無誤後可自行 kill -9 $pid" >&2
	return 1
}

do_status() {
	parse_listen
	if is_running; then
		if port_open "$LHOST" "$LPORT"; then
			echo "執行中 (pid $(cat "$PIDFILE"))，監聽 $LHOST:$LPORT"
		else
			echo "process 執行中 (pid $(cat "$PIDFILE"))，但 $LHOST:$LPORT 沒有回應"
			return 2
		fi
	else
		echo "未執行"
		return 3
	fi
}

case "${1:-}" in
	start)   do_start ;;
	stop)    do_stop ;;
	restart) do_stop && do_start ;;
	status)  do_status ;;
	logs)    exec tail -n 100 -F "$OUT" "$APPLOG" ;;
	*)       echo "用法：$0 {start|stop|restart|status|logs}" >&2; exit 64 ;;
esac
