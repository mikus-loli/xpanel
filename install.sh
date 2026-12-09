#!/bin/sh
# xpanel 安装入口：从 GitHub Release 拉取构建好的程序，可选同时安装 Xray-core。
#
#   # 节点（agent）
#   curl -fsSL https://raw.githubusercontent.com/mikus-loli/xpanel/main/install.sh | sh -s -- \
#     --role agent --panel http://1.2.3.4:8080 --token '<节点密钥>'
#
#   # 控制面（panel）
#   curl -fsSL https://raw.githubusercontent.com/mikus-loli/xpanel/main/install.sh | sh -s -- \
#     --role panel --port 8080
#
# 可选：--xray-version v26.11.9（默认），--version latest
set -eu

REPO="${XPANEL_REPO:-mikus-loli/xpanel}"
ROLE="agent"
PANEL=""
TOKEN=""
PORT="8080"
DATA=""
XRAY_VERSION="26.11.9"

usage() {
  cat <<'EOF'
用法: install.sh [options]
  --role panel|agent   安装控制面或节点 agent（默认 agent）
  --panel URL          控制面地址（agent 必填）
  --token TOKEN        节点密钥（agent 必填）
  --port PORT          控制面监听端口（默认 8080）
  --data-dir DIR       数据目录
  --xray-version VER   节点侧 Xray-core 版本（默认 26.11.9）
  --version latest|vX  安装哪个 xpanel 版本（默认 latest）
  -h, --help
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --role) ROLE="$2"; shift 2 ;;
    --panel) PANEL="$2"; shift 2 ;;
    --token) TOKEN="$2"; shift 2 ;;
    --port) PORT="$2"; shift 2 ;;
    --data-dir) DATA="$2"; shift 2 ;;
    --xray-version) XRAY_VERSION="$2"; shift 2 ;;
    --version) RELEASE="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage; exit 1 ;;
  esac
done

die() { echo "错误: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "缺少命令: $1"; }

[ "$(id -u)" = 0 ] || die "需要 root 运行"
need curl
need tar
need uname
need bash

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) GOARCH="amd64"; XRAY_ZIP="Xray-linux-64.zip" ;;
  aarch64|arm64) GOARCH="arm64"; XRAY_ZIP="Xray-linux-arm64-v8a.zip" ;;
  armv7l|armv7*) GOARCH="arm"; XRAY_ZIP="Xray-linux-arm32-v7a.zip" ;;
  *) die "不支持的架构: $ARCH" ;;
esac
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
[ "$OS" = "linux" ] || die "目前仅支持 Linux"

if [ -n "${RELEASE:-}" ] && [ "$RELEASE" != "latest" ]; then
  BASE="https://github.com/$REPO/releases/download/$RELEASE"
else
  BASE="https://github.com/$REPO/releases/latest/download"
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "==> 下载 xpanel ($OS/$GOARCH)"
curl -fsSL --retry 3 -o "$TMP/xpanel.tar.gz" "$BASE/xpanel-$OS-$GOARCH.tar.gz" \
  || die "下载失败: $BASE/xpanel-$OS-$GOARCH.tar.gz"
tar -xzf "$TMP/xpanel.tar.gz" -C "$TMP"
PKG="$(find "$TMP" -maxdepth 1 -type d -name 'xpanel-*' | head -n1)"
[ -n "$PKG" ] || die "发布包内容异常"

if [ "$ROLE" = "agent" ]; then
  echo "==> 下载 Xray-core v$XRAY_VERSION"
  curl -fsSL --retry 3 -o "$TMP/xray.zip" \
    "https://github.com/XTLS/Xray-core/releases/download/v$XRAY_VERSION/$XRAY_ZIP" \
    || die "Xray 下载失败"
  mkdir -p "$PKG/bin"
  if command -v unzip >/dev/null 2>&1; then
    unzip -qo "$TMP/xray.zip" -d "$PKG/bin"
  elif command -v python3 >/dev/null 2>&1; then
    python3 -m zipfile -e "$TMP/xray.zip" "$PKG/bin"
  else
    die "需要 unzip 或 python3 解压 Xray"
  fi
  [ -f "$PKG/bin/xray" ] || die "Xray 解压失败"
  chmod 0755 "$PKG/bin/xray"
  ARGS="--panel $PANEL --token $TOKEN"
  [ -n "$DATA" ] && ARGS="$ARGS --data-dir $DATA"
  bash "$PKG/deploy/install-agent.sh" $ARGS
else
  [ "$ROLE" = "panel" ] || die "未知 role: $ROLE"
  ARGS="--port $PORT"
  [ -n "$DATA" ] && ARGS="$ARGS --data-dir $DATA"
  bash "$PKG/deploy/install-panel.sh" $ARGS
fi
