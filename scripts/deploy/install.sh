#!/usr/bin/env bash
#
# install.sh — 在 Linux 主機上「取得原始碼 → 準備 Go → 編譯 → 安裝 → 啟動」fast-note-sync-service
#              （直接執行 binary + 設定檔，不使用 Docker）
#
# 兩種用法：
#   1. 在已 clone 的 repo 內：   scripts/deploy/install.sh
#   2. 只把本檔放到伺服器：      ./install.sh        （會詢問 git 位址並自行 clone）
#
#   ./install.sh [--src DIR] [--binary PATH]
#     --src DIR      指定原始碼目錄（預設：本腳本所在的 repo；不在 repo 內則 clone）
#     --binary PATH  跳過準備 Go 與編譯，直接安裝這個已編好的執行檔（原始碼仍用來取得設定檔範本）
#
# 所有問題都可用環境變數預先回答（非互動執行）：
#   FNS_REPO_URL FNS_REPO_REF FNS_SRC_DIR            原始碼（只在 clone 時使用）
#   FNS_GO_FETCH FNS_CN FNS_TOOLCHAIN_DIR            Go 工具鏈與下載來源
#   FNS_DIR FNS_PORT FNS_DB_TYPE FNS_EXISTING        安裝位置與服務
#   FNS_PG_HOST FNS_PG_PORT FNS_PG_DB FNS_PG_USER FNS_PG_PASSWORD FNS_PG_SSLMODE
#   FNS_HISTORY_MODE FNS_HISTORY_N FNS_FORCE FNS_CRON FNS_CONFIRM
#
# 相容 bash 3.2（macOS 內建）。
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MODULE_PATH="github.com/haierkeys/fast-note-sync-service"
BIN_NAME="fast-note-sync-service"
SRC_DIR=""
PREBUILT=""
TOOLCHAIN_ROOT="${FNS_TOOLCHAIN_DIR:-$HOME/.cache/fns-go}"
BINARY=""
TMP_DIR=""
TMP_RULES=""
TMP_CONF=""
DIED=""

# ---------------------------------------------------------------- 輸出 / 結束

info() { printf '  %s\n' "$*"; }
step() { printf '\n== %s\n' "$*"; }
warn() { printf '  [警告] %s\n' "$*" >&2; }
die()  { DIED=1; printf '\n[錯誤] %s\n' "$*" >&2; exit 1; }

on_exit() {
	local rc=$?
	[ -z "${TMP_DIR}" ]   || rm -rf "${TMP_DIR}"
	[ -z "${TMP_RULES}" ] || rm -f "${TMP_RULES}"
	[ -z "${TMP_CONF}" ]  || rm -f "${TMP_CONF}"
	if [ "${rc}" -ne 0 ] && [ -z "${DIED}" ]; then
		printf '\n[錯誤] 腳本異常結束（結束碼 %s）\n' "${rc}" >&2
	fi
}
trap on_exit EXIT

usage() { sed -n '2,21p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; }

while [ $# -gt 0 ]; do
	case "$1" in
		--src)     [ $# -ge 2 ] || die "--src 需要目錄";   SRC_DIR="$2";  shift 2 ;;
		--binary)  [ $# -ge 2 ] || die "--binary 需要路徑"; PREBUILT="$2"; shift 2 ;;
		-h|--help) usage; exit 0 ;;
		*)         die "未知參數：$1（--help 查看用法）" ;;
	esac
done

# ---------------------------------------------------------------- 問答工具

# ask VAR "提示" [預設] [驗證函式]：VAR 已在環境中（即使是空字串）就直接採用，仍會驗證
ask() {
	local var="$1" prompt="$2" def="${3:-}" check="${4:-}" ans
	if [ -n "${!var+x}" ]; then
		ans="${!var}"
		if [ -n "${check}" ] && ! "${check}" "${ans}"; then die "環境變數 ${var} 的值不合法"; fi
		info "${prompt}: ${ans}（來自環境變數 ${var}）"
		return 0
	fi
	while :; do
		if [ -n "${def}" ]; then printf '%s [%s]: ' "${prompt}" "${def}"; else printf '%s: ' "${prompt}"; fi
		IFS= read -r ans || die "stdin 已結束，無法取得「${prompt}」；非互動執行請預先設定環境變數 ${var}"
		[ -n "${ans}" ] || ans="${def}"
		if [ -z "${check}" ] || "${check}" "${ans}"; then
			printf -v "${var}" '%s' "${ans}"
			return 0
		fi
	done
}

# ask_secret VAR "提示" [驗證函式]：輸入不回顯，也不會印出
ask_secret() {
	local var="$1" prompt="$2" check="${3:-}" ans
	if [ -n "${!var:-}" ]; then
		ans="${!var}"
		if [ -n "${check}" ] && ! "${check}" "${ans}"; then die "環境變數 ${var} 的值不合法"; fi
		info "${prompt}: ********（來自環境變數 ${var}）"
		return 0
	fi
	while :; do
		printf '%s: ' "${prompt}"
		if [ -t 0 ]; then
			IFS= read -r -s ans || die "stdin 已結束，無法取得「${prompt}」"
			printf '\n'
		else
			IFS= read -r ans || die "stdin 已結束，無法取得「${prompt}」；非互動執行請預先設定環境變數 ${var}"
		fi
		if [ -z "${check}" ] || "${check}" "${ans}"; then
			printf -v "${var}" '%s' "${ans}"
			return 0
		fi
	done
}

# ask_yn VAR "提示" 預設(y|n)
ask_yn() {
	local var="$1" prompt="$2" def="$3" hint ans
	if [ "${def}" = y ]; then hint="Y/n"; else hint="y/N"; fi
	while :; do
		if [ -n "${!var:-}" ]; then
			ans="${!var}"
			info "${prompt}: ${ans}（來自環境變數 ${var}）"
		else
			printf '%s [%s]: ' "${prompt}" "${hint}"
			IFS= read -r ans || die "stdin 已結束，無法回答「${prompt}」；非互動執行請預先設定環境變數 ${var}"
		fi
		[ -n "${ans}" ] || ans="${def}"
		case "$(printf '%s' "${ans}" | tr 'A-Z' 'a-z')" in
			y|yes) printf -v "${var}" '%s' y; return 0 ;;
			n|no)  printf -v "${var}" '%s' n; return 0 ;;
		esac
		[ -z "${!var:-}" ] || die "${var} 必須是 y 或 n"
		warn "請輸入 y 或 n"
	done
}

# ---------------------------------------------------------------- 驗證函式（失敗時自己印原因）

v_nonempty() { [ -n "$1" ] || { warn "不可為空"; return 1; }; }

v_port() {
	case "$1" in ''|*[!0-9]*) warn "請輸入 1–65535 的整數"; return 1 ;; esac
	if [ "${#1}" -gt 5 ] || [ "$1" -lt 1 ] || [ "$1" -gt 65535 ]; then warn "請輸入 1–65535 的整數"; return 1; fi
}

v_dir() {
	case "$1" in
		'') warn "不可為空"; return 1 ;;
		*[!A-Za-z0-9._/+@:~-]*) warn "路徑只允許英數與 . _ / + @ : ~ -（不可含空白或 shell 特殊字元）"; return 1 ;;
	esac
}

v_url() {
	case "$1" in
		'') warn "不可為空"; return 1 ;;
		-*|*[[:space:]]*) warn "位址不可含空白，也不可以 - 開頭"; return 1 ;;
	esac
}

v_ref() {
	case "$1" in
		'') return 0 ;;
		-*|*[!A-Za-z0-9._/-]*) warn "分支或 tag 只允許英數與 . _ / -，且不可以 - 開頭"; return 1 ;;
	esac
}

v_dbtype()   { case "$1" in postgres|sqlite) ;; *) warn "請輸入 postgres 或 sqlite"; return 1 ;; esac; }
v_sslmode()  { case "$1" in disable|allow|prefer|require|verify-ca|verify-full) ;; *) warn "請輸入 disable / allow / prefer / require / verify-ca / verify-full"; return 1 ;; esac; }
v_123()      { case "$1" in 1|2|3) ;; *) warn "請輸入 1、2 或 3"; return 1 ;; esac; }
v_existing() { case "$1" in u|r|a) ;; *) warn "請輸入 u、r 或 a"; return 1 ;; esac; }

v_hist_n() {
	case "$1" in ''|*[!0-9]*) warn "請輸入整數（≥ 100）"; return 1 ;; esac
	if [ "${#1}" -gt 9 ] || [ "$1" -lt 100 ]; then warn "上限必須 ≥ 100（服務也會拒絕更小的值）"; return 1; fi
}

# 服務以未加引號的 key=value DSN 連線（internal/dao/dao.go），空白、單引號、反斜線會讓 DSN 解析錯誤
v_pgtext() {
	case "$1" in
		'') warn "不可為空"; return 1 ;;
		*[[:space:]]*|*\'*|*\\*) warn "不可含空白、單引號或反斜線（服務的連線字串未加引號，會解析錯誤）"; return 1 ;;
	esac
}

port_open() { (exec 3<>"/dev/tcp/$1/$2") 2>/dev/null; }

own_running() {
	local pid args
	[ -f "${FNS_DIR}/fns.pid" ] || return 1
	pid="$(cat "${FNS_DIR}/fns.pid" 2>/dev/null)" || return 1
	[ -n "${pid}" ] || return 1
	kill -0 "${pid}" 2>/dev/null || return 1
	args="$(ps -p "${pid}" -o args= 2>/dev/null)" || return 1
	case "${args}" in *"${FNS_DIR}/${BIN_NAME}"*) return 0 ;; esac
	return 1
}

v_port_avail() {
	v_port "$1" || return 1
	if port_open 127.0.0.1 "$1" && ! own_running; then
		warn "埠 $1 已被其他程式佔用，請換一個"
		return 1
	fi
}

# ---------------------------------------------------------------- 其他工具

norm_path() { # norm_path VAR：展開 ~、轉絕對路徑、去尾端斜線
	local v="${!1}"
	case "${v}" in "~"|"~/"*) v="${HOME}${v#\~}" ;; esac
	case "${v}" in /*) ;; *) v="${PWD}/${v}" ;; esac
	while [ "${#v}" -gt 1 ] && [ "${v%/}" != "${v}" ]; do v="${v%/}"; done
	printf -v "$1" '%s' "${v}"
}

yaml_dq() { # 輸出 YAML 雙引號字串
	local s="$1"
	s="${s//\\/\\\\}"
	s="${s//\"/\\\"}"
	printf '"%s"' "${s}"
}

random_hex() {
	if command -v openssl >/dev/null 2>&1; then
		openssl rand -hex 32
	else
		head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n'
	fi
}

have_http() { command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1; }

http_get() { # http_get URL OUT
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 2 --connect-timeout 10 -o "$2" "$1"
	else
		wget -q -T 15 -O "$2" "$1"
	fi
}

http_reachable() { # http_reachable URL（任何 HTTP 回應都算可達）
	local code
	if command -v curl >/dev/null 2>&1; then
		code="$(curl -s -m 6 -o /dev/null -w '%{http_code}' "$1" 2>/dev/null || true)"
		[ -n "${code}" ] && [ "${code}" != 000 ]
	else
		wget -q -T 6 --spider "$1" 2>/dev/null
	fi
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'
	else shasum -a 256 "$1" | awk '{print $1}'; fi
}

mm_num() { printf '%s' "$1" | awk -F. '{print $1 * 1000 + $2}'; }   # 1.26(.x) → 1026

is_src_root() { [ -f "$1/go.mod" ] && grep -qx "module ${MODULE_PATH}" "$1/go.mod"; }

stop_existing() {
	if own_running; then
		info "停止目前執行中的服務..."
		if [ -x "${FNS_DIR}/fns.sh" ]; then "${FNS_DIR}/fns.sh" stop || die "舊服務未能停止，請先處理後再重跑"
		else kill -TERM "$(cat "${FNS_DIR}/fns.pid")" && sleep 3; fi
	fi
}

# ---------------------------------------------------------------- 原始碼 / Go / 編譯

sync_source() { # 取得或更新 FNS_SRC_DIR 的原始碼（不覆蓋未提交的變更）
	local d="${FNS_SRC_DIR}"
	if [ -d "${d}/.git" ]; then
		is_src_root "${d}" || die "${d} 不是 ${MODULE_PATH} 的原始碼"
		[ -z "$(git -C "${d}" status --porcelain)" ] || die "${d} 有未提交的變更，腳本不會覆蓋；請先處理"
		info "更新既有原始碼：${d}"
		git -C "${d}" fetch --tags --prune origin
		[ -z "${FNS_REPO_REF}" ] || git -C "${d}" checkout --quiet "${FNS_REPO_REF}"
		if git -C "${d}" symbolic-ref -q HEAD >/dev/null && git -C "${d}" rev-parse --abbrev-ref '@{u}' >/dev/null 2>&1; then
			git -C "${d}" merge --ff-only --quiet '@{u}' || die "無法 fast-forward 到遠端最新，請到 ${d} 手動處理"
		fi
	else
		if [ -e "${d}" ] && [ -n "$(ls -A "${d}" 2>/dev/null)" ]; then die "${d} 已存在且不是 git repo"; fi
		info "clone 原始碼到 ${d}（repo 約 285 MB，視網路可能需要數分鐘）..."
		if ! git clone --quiet --filter=blob:none -- "${FNS_REPO_URL}" "${d}" 2>/dev/null; then
			rm -rf "${d}"
			git clone --quiet -- "${FNS_REPO_URL}" "${d}" \
				|| die "git clone 失敗。私有 repo 需先在這台主機設定 SSH key，或在 https 位址中使用 token"
		fi
		[ -z "${FNS_REPO_REF}" ] || git -C "${d}" checkout --quiet "${FNS_REPO_REF}"
	fi
	is_src_root "${d}" || die "${d} 不是 ${MODULE_PATH} 的原始碼（git 位址或分支不對？）"
}

# 本機可用的 Go：版本 ≥ go.mod 要求。設定 GO_LOCAL / GO_LOCAL_VER
detect_local_go() {
	GO_LOCAL=""
	GO_LOCAL_VER=""
	local v
	if command -v go >/dev/null 2>&1; then
		v="$(go version 2>/dev/null | sed -nE 's/^go version go([0-9]+\.[0-9]+).*/\1/p')"
		if [ -n "${v}" ] && [ "$(mm_num "${v}")" -ge "${NEED_NUM}" ]; then
			GO_LOCAL="$(command -v go)"
			GO_LOCAL_VER="${v}"
		fi
	fi
}

cached_go() { # 印出快取中最新（patch 數字比較）的 go 執行檔路徑，無則不印
	local d best=""
	best="$(for d in "${TOOLCHAIN_ROOT}"/go${NEED_MM}.*; do
		[ -x "${d}/go/bin/go" ] && printf '%s\n' "${d##*/}"
	done | sort -t. -k3,3n | tail -n 1)" || true
	[ -z "${best}" ] || printf '%s/%s/go/bin/go' "${TOOLCHAIN_ROOT}" "${best}"
}

fetch_go() { # 從官方（或鏡像）下載並驗證 Go ${NEED_MM}.x，設定 GO_BIN
	local json="${TMP_DIR}/godl.json" hit fname sha got tgz ver dest
	info "查詢 Go ${NEED_MM}.x 最新版本（${GO_DL_BASE}）..."
	http_get "${GO_DL_BASE}/?mode=json&include=all" "${json}" \
		|| die "無法取得 Go 版本清單（${GO_DL_BASE}）。網路不通？中國大陸請回答使用鏡像（FNS_CN=y）"
	# JSON 由新到舊排列，第一個符合的就是最新 patch 版；rc/beta 版名稱沒有「.」接在 minor 後，不會被選到
	hit="$(awk -v pre="go${NEED_MM}." -v suf=".${HOST_OS}-${HOST_ARCH}.tar.gz" '
		/"filename"/ { f = $2; gsub(/[",]/, "", f) }
		/"sha256"/   { s = $2; gsub(/[",]/, "", s)
			if (index(f, pre) == 1 && substr(f, length(f) - length(suf) + 1) == suf \
				&& substr(f, length(pre) + 1) ~ /^[0-9]+\./) { print f, s; exit } }
	' "${json}")"
	[ -n "${hit}" ] || die "官方清單中找不到 Go ${NEED_MM}.x 的 ${HOST_OS}-${HOST_ARCH} 套件"
	fname="${hit% *}"
	sha="${hit#* }"
	ver="${fname%.${HOST_OS}-${HOST_ARCH}.tar.gz}"
	dest="${TOOLCHAIN_ROOT}/${ver}"
	tgz="${TMP_DIR}/${fname}"

	info "下載 ${fname}（約 70 MB）..."
	http_get "${GO_DL_BASE}/${fname}" "${tgz}" || die "下載失敗：${GO_DL_BASE}/${fname}"
	got="$(sha256_of "${tgz}")"
	[ "${got}" = "${sha}" ] || die "sha256 不符，已中止（預期 ${sha}，實際 ${got}）"
	info "sha256 驗證通過"

	rm -rf "${dest}.tmp"
	mkdir -p "${dest}.tmp"
	tar -xzf "${tgz}" -C "${dest}.tmp"
	rm -rf "${dest}"
	mv "${dest}.tmp" "${dest}"
	rm -f "${tgz}"
	GO_BIN="${dest}/go/bin/go"
	info "已安裝 ${ver} 到 ${dest}（不影響系統的 Go）"
}

prepare_go() {
	local c
	if [ "${USE_PRIVATE_GO}" = y ]; then
		c="$(cached_go)"
		if [ -n "${c}" ]; then GO_BIN="${c}"; info "重用已下載的 Go：${GO_BIN}"
		else fetch_go; fi
	else
		GO_BIN="${GO_LOCAL}"
	fi
	"${GO_BIN}" version >/dev/null 2>&1 || die "Go 無法執行：${GO_BIN}"
	# 強制使用上面選定的工具鏈，不讓 go 依 go.mod 自行下載其他版本
	export GOTOOLCHAIN=local
	export PATH="$(dirname "${GO_BIN}"):${PATH}"
	if [ "${FNS_CN}" = y ]; then export GOPROXY="https://goproxy.cn,direct"; fi
	info "使用 $("${GO_BIN}" version)"
}

build_binary() {
	local out="${SRC_DIR}/build/fns/${BIN_NAME}" log="${TMP_DIR}/build.log" sha dirty label bt bpid
	mkdir -p "${SRC_DIR}/build/fns"
	sha="$(git -C "${SRC_DIR}" rev-parse --short HEAD 2>/dev/null || echo nogit)"
	dirty=""
	if [ -n "$(git -C "${SRC_DIR}" status --porcelain 2>/dev/null)" ]; then dirty="-dirty"; fi
	# 合法的 semver 預發行標籤（服務會用 semver 與 GitHub 最新版比較）
	label="0.0.0-fork-${sha}${dirty}"
	bt="$(date +%FT%T%z)"

	info "編譯中（label=${label}）。首次需下載依賴並編譯，通常 1–5 分鐘..."
	(
		cd "${SRC_DIR}"
		CGO_ENABLED=0 "${GO_BIN}" build -buildvcs=false \
			-ldflags "-s -w -X ${MODULE_PATH}/internal/app.Version=${label} -X ${MODULE_PATH}/internal/app.GitTag=${sha} -X ${MODULE_PATH}/internal/app.BuildTime=${bt}" \
			-o "${out}" .
	) >"${log}" 2>&1 &
	bpid=$!
	printf '  '
	while kill -0 "${bpid}" 2>/dev/null; do sleep 5; printf '.'; done
	printf '\n'
	if ! wait "${bpid}"; then
		tail -n 25 "${log}" >&2
		if grep -q 'signal: killed' "${log}"; then
			warn "編譯行程被系統終止，多半是記憶體不足（OOM）。可加 swap，或換較大記憶體的主機再試"
		fi
		die "編譯失敗（輸出見上；未動到任何現有安裝）"
	fi
	BINARY="${out}"
}

# 產生設定檔：以範本為底，只替換指定鍵；任何指定鍵在範本中找不到就失敗（避免靜默漏設）
render_config() {
	local tab=$'\t' nl=$'\n' rules sec token hn old_umask
	token="$(random_hex)"
	rules="server.http-port${tab}$(yaml_dq ":${FNS_PORT}")${nl}"
	rules="${rules}security.auth-token-key${tab}$(yaml_dq "${token}")${nl}"
	if [ "${FNS_DB_TYPE}" = postgres ]; then
		for sec in database user-database; do
			rules="${rules}${sec}.type${tab}postgres${nl}"
			rules="${rules}${sec}.host${tab}$(yaml_dq "${FNS_PG_HOST}")${nl}"
			rules="${rules}${sec}.port${tab}${FNS_PG_PORT}${nl}"
			rules="${rules}${sec}.username${tab}$(yaml_dq "${FNS_PG_USER}")${nl}"
			rules="${rules}${sec}.password${tab}$(yaml_dq "${FNS_PG_PASSWORD}")${nl}"
			rules="${rules}${sec}.name${tab}$(yaml_dq "${FNS_PG_DB}")${nl}"
			rules="${rules}${sec}.ssl-mode${tab}$(yaml_dq "${FNS_PG_SSLMODE}")${nl}"
		done
	fi
	case "${FNS_HISTORY_MODE}" in
		2) hn=0 ;;
		3) hn="${FNS_HISTORY_N}" ;;
		*) hn="" ;;
	esac
	[ -z "${hn}" ] || rules="${rules}app.#note-history-keep-versions${tab}${hn}${nl}"

	old_umask="$(umask)"
	umask 077
	TMP_RULES="$(mktemp)"
	TMP_CONF="$(mktemp)"
	umask "${old_umask}"
	printf '%s' "${rules}" >"${TMP_RULES}"

	awk '
		NR == FNR {
			i = index($0, "\t")
			if (i > 0) { val[substr($0, 1, i - 1)] = substr($0, i + 1) }
			next
		}
		/^[A-Za-z0-9_-]+:/ { sec = $0; sub(/:.*/, "", sec) }
		{
			out = $0
			if (match($0, /^  [A-Za-z0-9_-]+:/)) {
				key = substr($0, 3, RLENGTH - 3)
				id = sec "." key
				if ((id in val) && !(id in done)) { out = "  " key ": " val[id]; done[id] = 1 }
			} else if (match($0, /^  # note-history-keep-versions:/)) {
				id = sec ".#note-history-keep-versions"
				if ((id in val) && !(id in done)) { out = "  note-history-keep-versions: " val[id]; done[id] = 1 }
			}
			print out
		}
		END {
			for (id in val) if (!(id in done)) { print "範本中找不到設定鍵：" id > "/dev/stderr"; bad = 1 }
			if (bad) exit 3
		}
	' "${TMP_RULES}" "${TEMPLATE}" >"${TMP_CONF}" || die "產生設定檔失敗：config/config.yaml 範本與本腳本版本不一致"

	if grep -q 'fast-note-sync-Auth-Token' "${TMP_CONF}"; then die "auth-token-key 沒有被替換，已中止"; fi
	chmod 600 "${TMP_CONF}"
	mv "${TMP_CONF}" "${FNS_DIR}/config/config.yaml"
	TMP_CONF=""
}

check_pg() {
	step "檢查 PostgreSQL"
	local ok=0 errf res
	errf="$(mktemp)"
	if command -v psql >/dev/null 2>&1; then
		if res="$(PGPASSWORD="${FNS_PG_PASSWORD}" PGCONNECT_TIMEOUT=8 PGSSLMODE="${FNS_PG_SSLMODE}" \
			psql -X -w -h "${FNS_PG_HOST}" -p "${FNS_PG_PORT}" -U "${FNS_PG_USER}" -d "${FNS_PG_DB}" -tA \
			-c "select has_database_privilege(current_user, current_database(), 'CREATE') and has_schema_privilege(current_user, 'public', 'CREATE')" 2>"${errf}")"; then
			if [ "${res}" = t ]; then
				info "連線成功，帳號具備建立 schema 與資料表的權限"
				ok=1
			else
				warn "連線成功，但帳號缺少資料庫或 public schema 的 CREATE 權限（服務需要自動建立 user_<uid> schema 與資料表）"
			fi
		else
			warn "psql 連線失敗：$(head -n 3 "${errf}")"
		fi
	else
		warn "找不到 psql，只能做 TCP 檢查；帳號、密碼與權限要到服務啟動時才會驗證"
		if port_open "${FNS_PG_HOST}" "${FNS_PG_PORT}"; then info "TCP ${FNS_PG_HOST}:${FNS_PG_PORT} 可連線"; ok=1
		else warn "TCP ${FNS_PG_HOST}:${FNS_PG_PORT} 無法連線"; fi
	fi
	rm -f "${errf}"

	if [ "${ok}" -ne 1 ]; then
		info "若尚未建立帳號與資料庫，可由管理者執行："
		info "  CREATE ROLE \"${FNS_PG_USER}\" LOGIN PASSWORD '<你的密碼>';"
		info "  CREATE DATABASE \"${FNS_PG_DB}\" OWNER \"${FNS_PG_USER}\";"
		ask_yn FNS_FORCE "仍要繼續安裝嗎？" n
		[ "${FNS_FORCE}" = y ] || die "已中止"
	fi

	# binary 未內嵌 tzdata：缺少 zoneinfo 時 TZ=Asia/Shanghai 會被忽略並退回 UTC
	if [ ! -e /usr/share/zoneinfo/Asia/Shanghai ] && [ ! -e /usr/share/lib/zoneinfo/Asia/Shanghai ]; then
		warn "找不到 /usr/share/zoneinfo/Asia/Shanghai（請安裝 tzdata）。缺少時行程時區會退回 UTC，與服務固定的 PostgreSQL 時區不一致，時間欄位會位移"
		ask_yn FNS_FORCE "仍要繼續安裝嗎？" n
		[ "${FNS_FORCE}" = y ] || die "已中止"
	fi
}

# ================================================================ 主流程

TMP_DIR="$(mktemp -d)"

case "$(uname -s)" in Linux) HOST_OS=linux ;; Darwin) HOST_OS=darwin ;; *) die "不支援的作業系統：$(uname -s)" ;; esac
case "$(uname -m)" in x86_64|amd64) HOST_ARCH=amd64 ;; aarch64|arm64) HOST_ARCH=arm64 ;; *) die "不支援的 CPU 架構：$(uname -m)" ;; esac

# ---- 1/7 原始碼
step "1/7 原始碼"
if [ -n "${SRC_DIR}" ]; then
	SRC_DIR="$(cd "${SRC_DIR}" 2>/dev/null && pwd)" || die "--src 指定的目錄不存在"
	is_src_root "${SRC_DIR}" || die "--src 指定的目錄不是 ${MODULE_PATH} 的原始碼：${SRC_DIR}"
elif is_src_root "${SCRIPT_DIR}/../.."; then
	SRC_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"
	info "使用本腳本所在的 repo：${SRC_DIR}"
else
	info "本腳本不在原始碼 repo 內，改為從 git 取得原始碼"
	command -v git >/dev/null 2>&1 || die "需要 git（例如 apt install git）"
	ask FNS_REPO_URL "原始碼 git 位址" "" v_url
	ask FNS_REPO_REF "分支或 tag（留空 = 預設分支）" "" v_ref
	ask FNS_SRC_DIR  "原始碼存放目錄" "${HOME}/fast-note-sync-src" v_dir
	norm_path FNS_SRC_DIR
	sync_source
	SRC_DIR="${FNS_SRC_DIR}"
fi
SRC_SHA="$(git -C "${SRC_DIR}" rev-parse --short HEAD 2>/dev/null || echo nogit)"
SRC_DIRTY=""
if [ -n "$(git -C "${SRC_DIR}" status --porcelain 2>/dev/null)" ]; then SRC_DIRTY=y; fi
info "原始碼：${SRC_DIR} @ ${SRC_SHA}"
[ -z "${SRC_DIRTY}" ] || warn "工作樹有未提交的變更；會編譯目前的工作樹內容（版本標籤帶 -dirty）"

TEMPLATE="${SRC_DIR}/config/config.yaml"
CTL_SRC="${SRC_DIR}/scripts/deploy/fns.sh"
[ -f "${CTL_SRC}" ] || CTL_SRC="${SCRIPT_DIR}/fns.sh"
[ -f "${TEMPLATE}" ] || die "找不到設定檔範本：${TEMPLATE}"
[ -f "${CTL_SRC}" ]  || die "找不到 fns.sh：原始碼的 scripts/deploy/ 與本腳本旁都沒有（scripts/deploy 尚未 commit／push？）"

# ---- 2/7 編譯環境
USE_PRIVATE_GO=n
GO_BIN=""
if [ -n "${PREBUILT}" ]; then
	[ -f "${PREBUILT}" ] || die "找不到執行檔：${PREBUILT}"
	BINARY="${PREBUILT}"
	[ -x "${BINARY}" ] || chmod u+x "${BINARY}" 2>/dev/null || true
else
	step "2/7 編譯環境"
	have_http || die "需要 curl 或 wget（例如 apt install curl）"
	NEED_GO="$(awk '$1 == "go" {print $2; exit}' "${SRC_DIR}/go.mod")"
	[ -n "${NEED_GO}" ] || die "讀不到 go.mod 的 go 版本"
	NEED_MM="$(printf '%s' "${NEED_GO}" | awk -F. '{print $1 "." $2}')"
	NEED_NUM="$(mm_num "${NEED_GO}")"
	info "go.mod 要求 Go ≥ ${NEED_GO}"

	detect_local_go
	if [ -n "${GO_LOCAL}" ] && [ "${FNS_GO_FETCH:-}" != y ]; then
		info "使用本機 Go ${GO_LOCAL_VER}（${GO_LOCAL}）"
		if [ "$(mm_num "${GO_LOCAL_VER}")" -gt "${NEED_NUM}" ]; then
			info "注意：Go ${GO_LOCAL_VER} 比 go.mod 的 ${NEED_MM} 新；實測較新的 Go 編出的 binary 啟動時會印出 sonic 警告並退回 encoding/json（只影響效能）。要避免請設 FNS_GO_FETCH=y 改用私有的 Go ${NEED_MM}.x"
		fi
	else
		[ "${FNS_GO_FETCH:-}" != n ] || die "沒有可用的 Go ≥ ${NEED_GO}，而 FNS_GO_FETCH=n 禁止下載"
		[ -z "${GO_LOCAL}" ] && info "本機沒有可用的 Go ≥ ${NEED_GO}"
		ask_yn FNS_GO_FETCH "下載官方 Go ${NEED_MM}.x 到 ${TOOLCHAIN_ROOT}（不需 root、不影響系統的 Go、驗證 sha256）？" y
		[ "${FNS_GO_FETCH}" = y ] || die "請先自行安裝 Go ≥ ${NEED_GO} 再重跑"
		USE_PRIVATE_GO=y
	fi

	CN_DEF=n
	if [ -z "${FNS_CN:-}" ]; then
		if http_reachable https://proxy.golang.org/; then
			info "proxy.golang.org 可連線，鏡像預設為 n"
		else
			CN_DEF=y
			info "proxy.golang.org 無法連線，鏡像預設為 y"
		fi
	fi
	ask_yn FNS_CN "使用中國大陸鏡像（Go 模組 goproxy.cn、Go 下載 golang.google.cn）？" "${CN_DEF}"
	if [ "${FNS_CN}" = y ]; then GO_DL_BASE="https://golang.google.cn/dl"; else GO_DL_BASE="https://go.dev/dl"; fi
fi

# ---- 3/7 安裝位置
step "3/7 安裝位置"
ask FNS_DIR "安裝目錄" "${HOME}/fast-note-sync" v_dir
norm_path FNS_DIR

MODE=fresh
if [ -f "${FNS_DIR}/config/config.yaml" ]; then
	info "偵測到既有安裝：${FNS_DIR}/config/config.yaml"
	info "  u = 只更新 binary，保留現有設定與資料"
	info "  r = 重新設定（舊設定檔會備份）"
	info "  a = 取消"
	ask FNS_EXISTING "選擇" u v_existing
	case "${FNS_EXISTING}" in
		u) MODE=upgrade ;;
		r) MODE=reconfigure ;;
		a) info "已取消"; exit 0 ;;
	esac
fi

# ---- 4/7 服務設定
if [ "${MODE}" = upgrade ]; then
	if grep -qE '^  type: *"?postgres' "${FNS_DIR}/config/config.yaml"; then FNS_DB_TYPE=postgres; else FNS_DB_TYPE=sqlite; fi
else
	step "4/7 服務設定"
	ask FNS_PORT "HTTP 監聽埠" 9000 v_port_avail
	info "資料庫：postgres（正式環境建議）或 sqlite（單機試用，資料存在安裝目錄）"
	ask FNS_DB_TYPE "資料庫類型" postgres v_dbtype

	if [ "${FNS_DB_TYPE}" = postgres ]; then
		ask        FNS_PG_HOST     "PostgreSQL 主機" "" v_pgtext
		ask        FNS_PG_PORT     "PostgreSQL 埠"   5432 v_port
		ask        FNS_PG_DB       "資料庫名稱"      fns v_pgtext
		ask        FNS_PG_USER     "資料庫使用者"    fns v_pgtext
		ask_secret FNS_PG_PASSWORD "資料庫密碼"      v_pgtext
		info "SSL：伺服器不支援 SSL 時必須用 disable"
		ask        FNS_PG_SSLMODE  "SSL 模式"        disable v_sslmode
		check_pg
	fi

	info "筆記歷史保留策略："
	info "  1 = 沿用預設，每篇最多 100 個版本（與升級前相同）"
	info "  2 = 無限保留（note-history-keep-versions: 0；回收桶內的筆記與附件不會被自動清理）"
	info "  3 = 自訂上限（≥ 100）"
	ask FNS_HISTORY_MODE "選擇" 1 v_123
	if [ "${FNS_HISTORY_MODE}" = 3 ]; then ask FNS_HISTORY_N "版本上限" 100 v_hist_n; fi
fi

# ---- 5/7 開機自動啟動
CRON_OK=n
if command -v crontab >/dev/null 2>&1; then
	step "5/7 開機自動啟動"
	info "以 crontab @reboot 啟動；這不會在程式當掉時重啟。"
	ask_yn FNS_CRON "加入 @reboot？" n
	CRON_OK="${FNS_CRON}"
fi

# ---- 6/7 確認
step "6/7 確認"
info "原始碼　：${SRC_DIR} @ ${SRC_SHA}${SRC_DIRTY:+（含未提交變更）}"
if [ -n "${PREBUILT}" ]; then
	info "執行檔　：使用現成的 ${PREBUILT}（跳過編譯）"
elif [ "${USE_PRIVATE_GO}" = y ]; then
	info "Go　　　：官方 ${NEED_MM}.x → ${TOOLCHAIN_ROOT}（已有快取則重用）"
else
	info "Go　　　：本機 ${GO_LOCAL_VER}"
fi
[ -n "${PREBUILT}" ] || info "鏡像　　：$([ "${FNS_CN}" = y ] && echo '中國大陸（goproxy.cn / golang.google.cn）' || echo '官方')"
info "模式　　：${MODE}"
info "安裝目錄：${FNS_DIR}"
if [ "${MODE}" = upgrade ]; then
	info "設定　　：沿用現有（${FNS_DIR}/config/config.yaml）"
else
	info "HTTP 埠 ：${FNS_PORT}"
	info "資料庫　：${FNS_DB_TYPE}"
	if [ "${FNS_DB_TYPE}" = postgres ]; then
		info "          ${FNS_PG_USER}@${FNS_PG_HOST}:${FNS_PG_PORT}/${FNS_PG_DB}（sslmode=${FNS_PG_SSLMODE}）"
	fi
	case "${FNS_HISTORY_MODE}" in
		1) info "歷史保留：預設（100 版）" ;;
		2) info "歷史保留：無限" ;;
		3) info "歷史保留：最多 ${FNS_HISTORY_N} 版" ;;
	esac
	[ "${MODE}" != reconfigure ] || info "舊設定檔將備份為 config.yaml.bak-<時間>"
fi
info "開機啟動：${CRON_OK}"
info "流程　　：先編譯（現有服務不受影響）→ 編譯成功後才停舊服務、換 binary、啟動"
ask_yn FNS_CONFIRM "開始？" y
[ "${FNS_CONFIRM}" = y ] || { info "已取消"; exit 0; }

# ---- 7/7 編譯、安裝、啟動
step "7/7 編譯、安裝並啟動"
if [ -z "${PREBUILT}" ]; then
	prepare_go
	build_binary
fi
if ! NEW_VERSION="$("${BINARY}" version 2>&1)"; then
	die "執行檔無法在此機器執行：${NEW_VERSION}
本機：$(uname -sm)"
fi
info "執行檔：$(printf '%s\n' "${NEW_VERSION}" | tail -n 1)"
case "${NEW_VERSION}" in *sonic*) warn "此 binary 啟動時會印出 sonic 警告並退回 encoding/json（只影響效能）；FNS_GO_FETCH=y 可改用 Go ${NEED_MM:-1.26}.x 重編" ;; esac

STAMP="$(date +%Y%m%d%H%M%S)"
mkdir -p "${FNS_DIR}/config" "${FNS_DIR}/storage/logs"
chmod 700 "${FNS_DIR}/config"

stop_existing

if [ -f "${FNS_DIR}/${BIN_NAME}" ]; then
	mv -f "${FNS_DIR}/${BIN_NAME}" "${FNS_DIR}/${BIN_NAME}.prev"
	info "舊執行檔已保留為 ${BIN_NAME}.prev（回滾用）"
fi
cp "${BINARY}" "${FNS_DIR}/${BIN_NAME}"
chmod 755 "${FNS_DIR}/${BIN_NAME}"
cp "${CTL_SRC}" "${FNS_DIR}/fns.sh"
chmod 755 "${FNS_DIR}/fns.sh"
info "已安裝執行檔與 fns.sh"

if [ "${MODE}" != upgrade ]; then
	if [ -f "${FNS_DIR}/config/config.yaml" ]; then
		mv "${FNS_DIR}/config/config.yaml" "${FNS_DIR}/config/config.yaml.bak-${STAMP}"
		chmod 600 "${FNS_DIR}/config/config.yaml.bak-${STAMP}"
		info "舊設定已備份為 config/config.yaml.bak-${STAMP}"
	fi
	render_config
	info "已產生 config/config.yaml（權限 600；auth-token-key 為隨機值）"
fi

if [ "${CRON_OK}" = y ]; then
	( crontab -l 2>/dev/null | grep -vF "${FNS_DIR}/fns.sh start" || true
	  echo "@reboot sleep 15 && ${FNS_DIR}/fns.sh start >/dev/null 2>&1" ) | crontab -
	info "已加入 crontab @reboot"
fi

unset FNS_PG_PASSWORD   # 非互動模式密碼來自環境變數；避免服務行程繼承它
"${FNS_DIR}/fns.sh" start || die "服務未能啟動；詳情見上方輸出，或執行 ${FNS_DIR}/fns.sh logs"

# ---------------------------------------------------------------- 完成

PORT_NOW="$(grep -E '^  http-port:' "${FNS_DIR}/config/config.yaml" | head -n 1 | sed -e 's/^[^:]*:[[:space:]]*//' -e "s/[\"']//g" -e 's/[[:space:]]*$//')"
PORT_NOW="${PORT_NOW##*:}"
IP_HINT="$( (hostname -I 2>/dev/null || true) | awk '{print $1}')"
[ -n "${IP_HINT}" ] || IP_HINT="<伺服器 IP>"

printf '\n完成。\n'
info "網址　　：http://${IP_HINT}:${PORT_NOW}"
info "管理指令：${FNS_DIR}/fns.sh {start|stop|restart|status|logs}"
info "設定檔　：${FNS_DIR}/config/config.yaml（權限 600）"
info "資料　　：${FNS_DIR}/storage/（筆記與歷史的內容檔在此，備份時要一併帶走）"
info "更新版本：git pull（或再執行本腳本，clone 模式會自動更新）後重跑 install.sh，選 u 即可只換 binary"
info "回滾　　：fns.sh stop → mv ${BIN_NAME}.prev ${BIN_NAME} → fns.sh start（已被清掉的歷史無法復原）"
info "注意　　：服務會監看 config.yaml，存檔即觸發內部重載；note-history-keep-versions 需 fns.sh restart 才生效"
