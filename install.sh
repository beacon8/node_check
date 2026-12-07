#!/usr/bin/env bash
# NodeCheck Agent Linux systemd 安装/升级脚本。
#
# 安全约定：
#   - Token 只在目标终端隐藏输入，不出现在命令行参数、日志或本脚本中；
#   - 只从固定版本发行目录下载，校验 SHA256 后再替换服务；
#   - 升级失败自动回滚，重装保留 AGENT_ID、Token 和 SQLite 数据库。
set -Eeuo pipefail
umask 077

DEFAULT_VERSION="0.3.0"
DEFAULT_REPO=""

SERVICE="nodecheck-agent"
BIN_DIR="/opt/nodecheck-agent"
BIN_FILE="${BIN_DIR}/nodecheck-agent"
CONF_DIR="/etc/nodecheck-agent"
ENV_FILE="${CONF_DIR}/agent.env"
UNIT_FILE="/etc/systemd/system/${SERVICE}.service"
DATA_DIR="/var/lib/nodecheck-agent"
BACKUP_ROOT="/var/backups/nodecheck-agent"

VERSION="${NODECHECK_VERSION:-$DEFAULT_VERSION}"
BASE_URL="${NODECHECK_BASE_URL:-}"
AGENT_ID="${NODECHECK_AGENT_ID:-}"
LISTEN="${NODECHECK_LISTEN:-}"
REPO="${NODECHECK_REPO:-$DEFAULT_REPO}"

log() { printf '[nodecheck] %s\n' "$*"; }
warn() { printf '[nodecheck] 警告：%s\n' "$*" >&2; }
die() { printf '[nodecheck] 错误：%s\n' "$*" >&2; exit 1; }

usage() {
	cat <<'USAGE'
用法：
  sudo bash install.sh --version 0.3.0 --base-url <固定版本发行目录> --agent-id <AGENT_ID> [--listen 127.0.0.1:8787]

参数：
  --version   固定版本号（必须与二进制和发行目录一致），默认脚本内置版本
  --base-url  发行目录，需包含 nodecheck-agent-linux-amd64.tar.gz、
              nodecheck-agent-linux-arm64.tar.gz、SHA256SUMS 和 install.sh
  --agent-id  Agent 稳定标识，如 hk-2；重装时可省略，自动沿用已有值
  --listen    Agent 监听地址，默认 127.0.0.1:8787
  -h, --help  显示帮助

Token 不通过参数传入。脚本会在终端隐藏输入；升级时直接回车可保留旧 Token。
USAGE
}

while (($# > 0)); do
	case "$1" in
		--version) VERSION="${2:?--version 缺少值}"; shift 2 ;;
		--base-url) BASE_URL="${2:?--base-url 缺少值}"; shift 2 ;;
		--agent-id) AGENT_ID="${2:?--agent-id 缺少值}"; shift 2 ;;
		--listen) LISTEN="${2:?--listen 缺少值}"; shift 2 ;;
		-h|--help) usage; exit 0 ;;
		*) die "未知参数：$1（使用 --help 查看用法）" ;;
	esac
done

[[ ${EUID:-$(id -u)} -eq 0 ]] || die "需要 root 权限：请用 sudo bash 执行（不要 curl | bash，避免 Token 输入被脚本管道占用）"
[[ "$(uname -s)" == "Linux" ]] || die "此脚本只支持 Linux（当前：$(uname -s)）"
[[ -d /run/systemd/system ]] || die "未检测到运行中的 systemd；请使用 systemd 发行版，或参考 README 手工部署"

case "$(uname -m)" in
	x86_64|amd64) ARCH="amd64" ;;
	aarch64|arm64) ARCH="arm64" ;;
	*) die "不支持的 CPU 架构：$(uname -m)（仅提供 linux/amd64、linux/arm64）" ;;
esac

[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([._+-][0-9A-Za-z.-]+)?$ ]] || die "版本号格式不合法：$VERSION"
if [[ -z "$BASE_URL" ]]; then
	[[ -n "$REPO" ]] || die "缺少 --base-url；发行脚本未内置 GitHub 仓库时无法推导下载地址"
	BASE_URL="https://github.com/${REPO}/releases/download/v${VERSION}"
fi
BASE_URL="${BASE_URL%/}"

for command in curl tar awk sed install systemctl; do
	command -v "$command" >/dev/null 2>&1 || die "缺少命令：$command"
done

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{print $1}'
	else
		die "缺少 sha256sum/shasum，无法校验发行包"
	fi
}

# 优先从 /dev/tty 隐藏读取；CI/无 TTY 时回退 stdin（read -s 同样不回显）。
read_secret() {
	local prompt="$1" name="$2" value=""
	if { exec 3<>/dev/tty; } 2>/dev/null; then
		IFS= read -r -s -p "$prompt" value <&3 || true
		exec 3<&-
	else
		IFS= read -r -s -p "$prompt" value || true
	fi
	echo >&2
	printf -v "$name" '%s' "$value"
}

json_string() {
	# 从扁平 JSON 中取字符串字段；只用于本脚本自己的 /info 响应。
	sed -n "s/.*\"$2\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p" <<<"$1" | head -n 1
}

env_value() {
	local key="$1"
	[[ -r "$ENV_FILE" ]] || return 0
	awk -v key="$key" 'BEGIN{FS="="} $1==key {sub(/^[^=]*=/, ""); gsub(/^"|"$/, ""); print; exit}' "$ENV_FILE"
}

escape_env() {
	local value="$1"
	value="${value//\\/\\\\}"
	value="${value//\"/\\\"}"
	printf '%s' "$value"
}

WORK_DIR="$(mktemp -d /tmp/nodecheck-install.XXXXXX)"
CANDIDATE_PID=""
cleanup() {
	if [[ -n "$CANDIDATE_PID" ]] && kill -0 "$CANDIDATE_PID" 2>/dev/null; then
		kill "$CANDIDATE_PID" 2>/dev/null || true
		wait "$CANDIDATE_PID" 2>/dev/null || true
	fi
	rm -rf "$WORK_DIR"
}
trap cleanup EXIT

EXISTING_AGENT_ID="$(env_value AGENT_ID)"
EXISTING_TOKEN="$(env_value AGENT_TOKEN)"
EXISTING_LISTEN="$(env_value AGENT_LISTEN)"
SERVICE_EXISTED=0
[[ -f "$UNIT_FILE" ]] && SERVICE_EXISTED=1

if [[ -z "$AGENT_ID" ]]; then
	AGENT_ID="${EXISTING_AGENT_ID:-}"
fi
if [[ -z "$AGENT_ID" ]]; then
	if { exec 3<>/dev/tty; } 2>/dev/null; then
		IFS= read -r -p "Agent ID（如 hk-2）: " AGENT_ID <&3 || true
		exec 3<&-
	else
		IFS= read -r -p "Agent ID（如 hk-2）: " AGENT_ID || true
	fi
fi
[[ "$AGENT_ID" =~ ^[A-Za-z0-9._-]{1,64}$ ]] || die "Agent ID 只能包含字母、数字、点、下划线、短横线，长度 1-64"
if [[ -n "$EXISTING_AGENT_ID" && "$AGENT_ID" != "$EXISTING_AGENT_ID" ]]; then
	die "检测到已有 AGENT_ID=${EXISTING_AGENT_ID}，拒绝变更稳定标识；请使用原标识，或先手动迁移数据"
fi

if [[ -z "$LISTEN" ]]; then
	LISTEN="${EXISTING_LISTEN:-127.0.0.1:8787}"
fi

TOKEN=""
if [[ -n "$EXISTING_TOKEN" ]]; then
	read_secret "Agent Token（已有配置，直接回车保留；输入不回显）: " TOKEN
	[[ -n "$TOKEN" ]] || TOKEN="$EXISTING_TOKEN"
else
	read_secret "Agent Token（输入不回显）: " TOKEN
	[[ -n "$TOKEN" ]] || die "Token 不能为空"
fi
[[ "$TOKEN" != *$'\n'* && "$TOKEN" != *$'\r'* ]] || die "Token 不能包含换行"

ASSET="nodecheck-agent-linux-${ARCH}.tar.gz"
log "固定版本：v${VERSION}（linux/${ARCH}）"
log "下载发行包：${BASE_URL}/${ASSET}"
curl -fsSL --retry 3 --connect-timeout 10 --max-time 120 -o "${WORK_DIR}/${ASSET}" "${BASE_URL}/${ASSET}" || die "下载 ${ASSET} 失败"
curl -fsSL --retry 3 --connect-timeout 10 --max-time 30 -o "${WORK_DIR}/SHA256SUMS" "${BASE_URL}/SHA256SUMS" || die "下载 SHA256SUMS 失败"

EXPECTED_SHA="$(awk -v file="$ASSET" '$2==file || $2=="*"file {print $1}' "${WORK_DIR}/SHA256SUMS" | head -n 1)"
[[ -n "$EXPECTED_SHA" ]] || die "SHA256SUMS 中找不到 ${ASSET}"
ACTUAL_SHA="$(sha256_of "${WORK_DIR}/${ASSET}")"
[[ "$ACTUAL_SHA" == "$EXPECTED_SHA" ]] || die "SHA256 校验失败（期望 ${EXPECTED_SHA}，实际 ${ACTUAL_SHA}）；未改动现有服务"
log "SHA256 校验通过：${ACTUAL_SHA}"

if tar -tzf "${WORK_DIR}/${ASSET}" | grep -Eq '(^/|(^|/)\.\.(/|$))'; then
	die "发行包包含不安全路径，拒绝安装"
fi
mkdir -p "${WORK_DIR}/pkg"
tar -xzf "${WORK_DIR}/${ASSET}" -C "${WORK_DIR}/pkg" --no-same-owner
CANDIDATE="${WORK_DIR}/pkg/nodecheck-agent"
[[ -f "$CANDIDATE" ]] || die "发行包缺少 nodecheck-agent"
chmod 0755 "$CANDIDATE"
BINARY_VERSION="$("$CANDIDATE" -version 2>/dev/null || true)"
[[ "$BINARY_VERSION" == "$VERSION" ]] || die "二进制版本与固定版本不一致（期望 ${VERSION}，实际 ${BINARY_VERSION:-未知}）；未改动现有服务"

free_port() {
	local attempt port
	for attempt in $(seq 1 30); do
		port=$((20000 + RANDOM % 20000))
		if ! (exec 3<>"/dev/tcp/127.0.0.1/${port}") 2>/dev/null; then
			printf '%s' "$port"
			return 0
		fi
	done
	return 1
}

validate_candidate() {
	local port="$1" deadline info health
	AGENT_LISTEN="127.0.0.1:${port}" AGENT_ID="$AGENT_ID" AGENT_TOKEN="$TOKEN" \
		AGENT_DB="${WORK_DIR}/validate.db" AGENT_LOG_LEVEL="error" \
		"$CANDIDATE" >/dev/null 2>&1 &
	CANDIDATE_PID=$!
	deadline=$((SECONDS + 15))
	while ((SECONDS < deadline)); do
		health="$(curl -fsS --max-time 1 "http://127.0.0.1:${port}/api/v1/health" 2>/dev/null || true)"
		if [[ "$(json_string "$health" status)" == "ok" ]]; then
			info="$(curl -fsS --max-time 2 -H "Authorization: Bearer ${TOKEN}" "http://127.0.0.1:${port}/api/v1/info" 2>/dev/null || true)"
			if [[ "$(json_string "$info" agent_id)" == "$AGENT_ID" && "$(json_string "$info" version)" == "$VERSION" ]]; then
				kill "$CANDIDATE_PID" 2>/dev/null || true
				wait "$CANDIDATE_PID" 2>/dev/null || true
				CANDIDATE_PID=""
				return 0
			fi
		fi
		if ! kill -0 "$CANDIDATE_PID" 2>/dev/null; then
			CANDIDATE_PID=""
			return 1
		fi
		sleep 0.2
	done
	kill "$CANDIDATE_PID" 2>/dev/null || true
	wait "$CANDIDATE_PID" 2>/dev/null || true
	CANDIDATE_PID=""
	return 1
}

VALIDATED=0
for attempt in $(seq 1 10); do
	PORT="$(free_port)" || die "找不到可用临时端口"
	if validate_candidate "$PORT"; then
		VALIDATED=1
		break
	fi
done
[[ "$VALIDATED" -eq 1 ]] || die "新二进制自检失败（/health、/info、AGENT_ID 或版本校验未通过）；未改动现有服务"

if ! getent group nodecheck >/dev/null 2>&1; then
	groupadd --system nodecheck
fi
if ! id -u nodecheck >/dev/null 2>&1; then
	useradd --system --gid nodecheck --home-dir "$DATA_DIR" --shell /usr/sbin/nologin nodecheck
fi

install -d -m 0755 -o root -g root "$BIN_DIR"
install -d -m 0750 -o root -g root "$CONF_DIR"
install -d -m 0700 -o nodecheck -g nodecheck "$DATA_DIR"
chown -R nodecheck:nodecheck "$DATA_DIR"
install -d -m 0700 -o root -g root "$BACKUP_ROOT"

cat > "${WORK_DIR}/agent.env" <<ENVEOF
AGENT_ID="${AGENT_ID}"
AGENT_TOKEN="$(escape_env "$TOKEN")"
AGENT_LISTEN="${LISTEN}"
AGENT_DB="${DATA_DIR}/agent.db"
AGENT_LOG_LEVEL="info"
ENVEOF

cat > "${WORK_DIR}/${SERVICE}.service" <<'UNITEOF'
[Unit]
Description=NodeCheck Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=nodecheck
Group=nodecheck
EnvironmentFile=/etc/nodecheck-agent/agent.env
ExecStart=/opt/nodecheck-agent/nodecheck-agent
Restart=on-failure
RestartSec=3
TimeoutStopSec=20
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/nodecheck-agent
UMask=0077
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
UNITEOF

STAMP="$(date +%Y%m%d%H%M%S)"
BACKUP_DIR="${BACKUP_ROOT}/${STAMP}"
install -d -m 0700 -o root -g root "$BACKUP_DIR"
[[ -f "$BIN_FILE" ]] && cp -a "$BIN_FILE" "${BACKUP_DIR}/nodecheck-agent"
[[ -f "$ENV_FILE" ]] && cp -a "$ENV_FILE" "${BACKUP_DIR}/agent.env"
[[ -f "$UNIT_FILE" ]] && cp -a "$UNIT_FILE" "${BACKUP_DIR}/${SERVICE}.service"

rollback() {
	warn "新服务校验失败，开始回滚到安装前状态"
	if [[ -f "${BACKUP_DIR}/nodecheck-agent" ]]; then
		install -m 0755 -o root -g root "${BACKUP_DIR}/nodecheck-agent" "$BIN_FILE"
	else
		rm -f "$BIN_FILE"
	fi
	if [[ -f "${BACKUP_DIR}/agent.env" ]]; then
		install -m 0600 -o root -g root "${BACKUP_DIR}/agent.env" "$ENV_FILE"
	fi
	if [[ -f "${BACKUP_DIR}/${SERVICE}.service" ]]; then
		install -m 0644 -o root -g root "${BACKUP_DIR}/${SERVICE}.service" "$UNIT_FILE"
	fi
	systemctl daemon-reload || true
	if ((SERVICE_EXISTED)); then
		systemctl restart "$SERVICE" || true
		warn "已尝试恢复旧服务；请检查 systemctl status ${SERVICE}"
	else
		systemctl stop "$SERVICE" 2>/dev/null || true
		systemctl disable "$SERVICE" 2>/dev/null || true
		warn "安装前没有旧服务；已停止失败的新服务，数据目录保留在 ${DATA_DIR}"
	fi
}

if ((SERVICE_EXISTED)); then
	log "停止旧服务（数据目录与 Token 保留）"
	systemctl stop "$SERVICE" || die "停止旧服务失败；未替换二进制"
fi

install -m 0755 -o root -g root "$CANDIDATE" "${BIN_DIR}/nodecheck-agent.new"
mv -f "${BIN_DIR}/nodecheck-agent.new" "$BIN_FILE"
install -m 0600 -o root -g root "${WORK_DIR}/agent.env" "$ENV_FILE"
install -m 0644 -o root -g root "${WORK_DIR}/${SERVICE}.service" "$UNIT_FILE"

systemctl daemon-reload || { rollback; die "systemctl daemon-reload 失败"; }
systemctl enable "$SERVICE" >/dev/null 2>&1 || { rollback; die "设置开机自启失败"; }
systemctl restart "$SERVICE" || { systemctl status "$SERVICE" --no-pager -l >&2 || true; rollback; die "启动新服务失败"; }

HEALTH_PORT="${LISTEN##*:}"
HEALTH_HOST="${LISTEN%:*}"
HEALTH_HOST="${HEALTH_HOST#[}"
HEALTH_HOST="${HEALTH_HOST%]}"
if [[ -z "$HEALTH_HOST" || "$HEALTH_HOST" == "0.0.0.0" || "$HEALTH_HOST" == "::" ]]; then
	HEALTH_HOST="127.0.0.1"
fi
[[ "$HEALTH_HOST" == *:* ]] && HEALTH_HOST="[${HEALTH_HOST}]"

HEALTH_OK=0
DEADLINE=$((SECONDS + 20))
while ((SECONDS < DEADLINE)); do
	HEALTH="$(curl -fsS --max-time 1 "http://${HEALTH_HOST}:${HEALTH_PORT}/api/v1/health" 2>/dev/null || true)"
	if [[ "$(json_string "$HEALTH" status)" == "ok" && "$(json_string "$HEALTH" agent_id)" == "$AGENT_ID" && "$(json_string "$HEALTH" version)" == "$VERSION" ]]; then
		HEALTH_OK=1
		break
	fi
	sleep 0.3
done
if [[ "$HEALTH_OK" -ne 1 ]]; then
	systemctl status "$SERVICE" --no-pager -l >&2 || true
	journalctl -u "$SERVICE" -n 50 --no-pager >&2 || true
	rollback
	die "新服务启动后健康检查失败，已回滚"
fi

log "安装完成：Agent ${AGENT_ID}，版本 ${VERSION}，监听 ${LISTEN}"
log "配置：${ENV_FILE}（0600，root）"
log "数据：${DATA_DIR}/agent.db（0700，nodecheck；重装不会删除）"
log "安装前备份：${BACKUP_DIR}"
log "Token 未回显；下一步在业务管理页点击「测试连接」，通过后手动启用并首次建单。"
