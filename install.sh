#!/usr/bin/env bash
# xbnode 一键安装（引导脚本）
#
# 用法：
#   bash <(curl -sL https://raw.githubusercontent.com/jack740751/kokoko888/main/install.sh)
#
# 本脚本会：下载 xbnode 程序 + 中文管理菜单 + systemd 模板服务，
# 然后自动打开管理菜单。以后在服务器上输入 xbnode 即可打开菜单，
# 支持一台服务器跑多个节点实例。
set -euo pipefail

RAW_BASE="${XBNODE_RAW_BASE:-https://raw.githubusercontent.com/jack740751/kokoko888/main}"
DOWNLOAD_URL="${XBNODE_DOWNLOAD_URL:-https://muse.ai/files/1366681363196231/1477149830458755/88a61fcy4rpq5qfnf2ud5gp0/xbnode.gz}"
BIN_DIR="/usr/local/xbnode"
BIN="$BIN_DIR/xbnode"

if [[ "$(id -u)" -ne 0 ]]; then
  echo "请用 root 运行本脚本" >&2
  exit 1
fi

echo "正在安装 xbnode…"
mkdir -p "$BIN_DIR" /etc/xbnode

# 1. 下载程序
echo "下载 xbnode 程序…"
TMP_BIN="$(mktemp)"
curl -fsSL -o "$TMP_BIN" "$DOWNLOAD_URL"
if [[ "$DOWNLOAD_URL" == *.gz ]]; then
  gzip -dc "$TMP_BIN" > "$BIN"
  rm -f "$TMP_BIN"
else
  mv "$TMP_BIN" "$BIN"
fi
chmod 0755 "$BIN"

# 2. 下载管理菜单脚本
echo "下载管理菜单…"
curl -fsSL -o /usr/local/bin/xbnode "$RAW_BASE/xbnode.sh"
chmod 0755 /usr/local/bin/xbnode

# 3. systemd 模板服务（多实例：xbnode@实例名）
cat > /etc/systemd/system/xbnode@.service <<'UNIT'
[Unit]
Description=xbnode instance %i - Xboard AnyTLS node backend
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/xbnode/xbnode -config /etc/xbnode/%i/config.json
Restart=always
RestartSec=3
LimitNOFILE=1048576
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload

echo
echo "✅ 安装完成，正在打开管理菜单…（以后输入 xbnode 打开）"
echo
exec /usr/local/bin/xbnode
