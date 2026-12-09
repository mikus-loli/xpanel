#!/usr/bin/env bash
# xpanel 控制面安装脚本：在面板服务器上以 root 运行。
# 用法: bash install-panel.sh [--port 8080] [--data-dir /var/lib/xpanel]
set -euo pipefail

PORT=8080
DATA=/var/lib/xpanel
BIN_SRC="$(cd "$(dirname "$0")/../bin" && pwd)"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --port) PORT="$2"; shift 2 ;;
    --data-dir) DATA="$2"; shift 2 ;;
    *) echo "未知参数: $1" >&2; exit 1 ;;
  esac
done

[[ $EUID -eq 0 ]] || { echo "需要 root" >&2; exit 1; }
[[ -x "$BIN_SRC/xpanel" ]] || { echo "找不到 $BIN_SRC/xpanel" >&2; exit 1; }

id -u xpanel >/dev/null 2>&1 || useradd -r -s /usr/sbin/nologin xpanel
install -d -m 0750 -o xpanel -g xpanel "$DATA"
install -m 0755 "$BIN_SRC/xpanel" /usr/local/bin/xpanel

cat >/etc/systemd/system/xpanel.service <<EOF
[Unit]
Description=xpanel 代理控制面
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=xpanel
Group=xpanel
WorkingDirectory=$DATA
ExecStart=/usr/local/bin/xpanel --data-dir $DATA --listen 0.0.0.0:$PORT
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=$DATA
PrivateTmp=true

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable xpanel >/dev/null
systemctl restart xpanel

for i in $(seq 1 30); do
  curl -fsS -o /dev/null "http://127.0.0.1:$PORT/" && break
  sleep 0.5
done

echo
echo "== 安装完成 =="
echo "面板地址: http://<本机IP>:$PORT"
echo "数据目录: $DATA"
journalctl -u xpanel --no-pager -o cat | grep -E '初始管理员|已启动' | tail -3 || true
echo
echo "如未看到初始密码，执行: journalctl -u xpanel --no-pager | grep 初始"
