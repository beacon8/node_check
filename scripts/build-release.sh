#!/usr/bin/env bash
# 构建固定版本的 Linux Agent 发行资产。
#
# 用法：
#   VERSION=0.2.0 REPO=owner/repo ./scripts/build-release.sh
#   VERSION=0.2.0 ./scripts/build-release.sh          # 本地测试；install.sh 不内置仓库
#
# 产物：dist/release/v<version>/
#   install.sh
#   nodecheck-agent-linux-amd64.tar.gz
#   nodecheck-agent-linux-arm64.tar.gz
#   SHA256SUMS
#   version.txt
set -Eeuo pipefail
umask 022

VERSION="${VERSION:-${1:-}}"
REPO="${REPO:-}"
OUT_ROOT="${OUT_ROOT:-dist/release}"
GO_TAGS="${GO_TAGS:-with_utls}"

die() { printf '错误：%s\n' "$*" >&2; exit 1; }

[[ -n "$VERSION" ]] || die "必须设置 VERSION，例如 VERSION=0.2.0"
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([._+-][0-9A-Za-z.-]+)?$ ]] || die "VERSION 不是合法固定版本：$VERSION"
command -v go >/dev/null 2>&1 || die "缺少 go"
[[ -f install.sh ]] || die "必须在仓库根目录执行（找不到 install.sh）"

# macOS 自带 bsdtar 会写入 com.apple.provenance 扩展属性；优先用 GNU tar 生成干净、
# 可复现的发行包。Linux runner 的 tar 通常就是 GNU tar。
if command -v gtar >/dev/null 2>&1; then
	TAR_BIN="gtar"
elif tar --version 2>/dev/null | grep -q 'GNU tar'; then
	TAR_BIN="tar"
else
	die "需要 GNU tar（macOS 可 brew install gnu-tar，命令名 gtar）"
fi

OUT_DIR="${OUT_ROOT}/v${VERSION}"
rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR"

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	else
		shasum -a 256 "$1" | awk '{print $1}'
	fi
}

# 发布版 install.sh 内置固定版本；GitHub Actions 会同时传入 REPO，
# 这样即使管理员只复制脚本、不传 --base-url，也能回到该仓库的固定 Release。
awk -v version="$VERSION" -v repo="$REPO" '
	BEGIN { done_version = 0; done_repo = 0 }
	/^DEFAULT_VERSION=/ && !done_version { print "DEFAULT_VERSION=\"" version "\""; done_version = 1; next }
	/^DEFAULT_REPO=/ && !done_repo { print "DEFAULT_REPO=\"" repo "\""; done_repo = 1; next }
	{ print }
' install.sh > "${OUT_DIR}/install.sh"
chmod 0755 "${OUT_DIR}/install.sh"

for target in linux/amd64 linux/arm64; do
	GOOS="${target%/*}"
	GOARCH="${target#*/}"
	stage="$(mktemp -d)"
	trap 'rm -rf "$stage"' EXIT
	printf '构建 %s/%s（tags=%s）...\n' "$GOOS" "$GOARCH" "$GO_TAGS"
	CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" go build \
		-trimpath -buildvcs=false -tags "$GO_TAGS" \
		-ldflags="-s -w -X main.version=${VERSION}" \
		-o "${stage}/nodecheck-agent" ./cmd/nodecheck-agent
	# 交叉编译的二进制不能在本机执行；同平台时先确认版本注入，
	# 其它架构由 install.sh 在目标机执行 -version 再校验。
	if [[ "$GOOS" == "$(go env GOOS)" && "$GOARCH" == "$(go env GOARCH)" ]]; then
		[[ "$("${stage}/nodecheck-agent" -version 2>/dev/null)" == "$VERSION" ]] || die "${GOARCH} 二进制版本注入失败"
	fi
	chmod 0755 "${stage}/nodecheck-agent"
	# 固定 mtime/owner、排除 xattr，并用 gzip -n 去掉时间戳，保证同源码重复构建哈希一致。
	"$TAR_BIN" --no-xattrs --format=ustar --owner=0 --group=0 --numeric-owner \
		--mtime='@1577836800' -C "$stage" -cf - nodecheck-agent \
		| gzip -n -9 > "${OUT_DIR}/nodecheck-agent-linux-${GOARCH}.tar.gz"
	rm -rf "$stage"
	trap - EXIT
done

printf '%s\n' "$VERSION" > "${OUT_DIR}/version.txt"
(
	cd "$OUT_DIR"
	for file in install.sh nodecheck-agent-linux-amd64.tar.gz nodecheck-agent-linux-arm64.tar.gz version.txt; do
		printf '%s  %s\n' "$(sha256_of "$file")" "$file"
	done > SHA256SUMS
)

echo "发行资产已生成：${OUT_DIR}"
ls -lh "$OUT_DIR"
echo "SHA256SUMS："
cat "${OUT_DIR}/SHA256SUMS"
