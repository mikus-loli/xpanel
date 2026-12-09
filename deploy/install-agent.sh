#!/usr/bin/env bash
# xpanel 节点 agent 安装脚本：在节点服务器上以 root 运行。
# 用法: bash install-agent.sh --panel http://1.2.3.4:8080 --token <节点密钥>
set -euo pipefail

PANEL=""
TOKEN=""
DATA=/var/lib/xpanel-agent
BIN_SRC="$(cd "$(dirname "$0")/../bin" && pwd)"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --panel) PANEL="$2"; shift 2 ;;
    --token) TOKEN="$2"; shift 2 ;;
    --data-dir) DATA="$2"; shift 2 ;;
    *) echo "未知参数: $1" >&2; exit 1 ;;
  esac
done

[[ $EUID -eq 0 ]] || { echo "需要 root" >&2; exit 1; }
[[ -n "$PANEL" && -n "$TOKEN" ]] || { echo "必须提供 --panel 与 --token" >&2; exit 1; }
[[ -x "$BIN_SRC/xpanel-agent" && -x "$BIN_SRC/xray" ]] || { echo "bin/ 下缺少 xpanel-agent 或 xray" >&2; exit 1; }

id -u xpanel-agent >/dev/null 2>&1 || useradd -r -s /usr/sbin/nologin xpanel-agent
install -d -m 0750 -o xpanel-agent -g xpanel-agent "$DATA"
install -m 0755 "$BIN_SRC/xpanel-agent" /usr/local/bin/xpanel-agent
install -m 0755 "$BIN_SRC/xray" "$DATA/xray"
[[ -f "$BIN_SRC/geoip.dat" ]] && install -m 0644 "$BIN_SRC/geoip.dat" "$DATA/geoip.dat"
[[ -f "$BIN_SRC/geosite.dat" ]] && install -m 0644 "$BIN_SRC/geosite.dat" "$DATA/geosite.dat"

# 预置 token 与面板地址，systemd 只带最少的参数
cat >/etc/default/xpanel-agent <<EOF
XPANEL_PANEL=$PANEL
XPANEL_TOKEN=$TOKEN
EOF
chmod 0600 /etc/default/xpanel-agent

cat >/etc/systemd/system/xpanel-agent.service <<EOF
[Unit]
Description=xpanel 节点 agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=xpanel-agent
Group=xpanel-agent
EnvironmentFile=/etc/default/xpanel-agent
ExecStart=/usr/local/bin/xpanel-agent --panel \${XPANEL_PANEL} --token \${XPANEL_TOKEN} --data-dir $DATA --xray $DATA/xray
Restart=always
RestartSec=3
LimitNOFILE=65535
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable xpanel-agent >/dev/null
systemctl restart xpanel-agent

for i in $(seq 1 20); do
  if journalctl -u xpanel-agent --no-pager -o cat | grep -q "Xray 已启动"; then break; fi
  sleep 1
done

echo
echo "== 安装完成 =="
journalctl -u xpanel-agent --no-pager -o cat | tail -8 || true
