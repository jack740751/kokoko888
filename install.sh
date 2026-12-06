#!/usr/bin/env bash
# xbnode one-click installer.
#
# Usage:
#   ./install.sh --panel https://soga.448877.xyz --token <server_token> --node-id 15721 [--port 443]
#
# The xbnode binary is taken from the same directory as this script when
# present; otherwise it is downloaded from $XBNODE_DOWNLOAD_URL (set this
# variable to your release URL before running).
set -euo pipefail

PANEL=""
TOKEN=""
NODE_ID=""
PORT="0"
DOWNLOAD_URL="${XBNODE_DOWNLOAD_URL:-}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --panel)   PANEL="$2"; shift 2 ;;
    --token)   TOKEN="$2"; shift 2 ;;
    --node-id) NODE_ID="$2"; shift 2 ;;
    --port)    PORT="$2"; shift 2 ;;
    *) echo "unknown argument: $1" >&2; exit 1 ;;
  esac
done

if [[ -z "$PANEL" || -z "$TOKEN" || -z "$NODE_ID" ]]; then
  echo "usage: $0 --panel <url> --token <server_token> --node-id <code> [--port <port>]" >&2
  exit 1
fi

if [[ "$(id -u)" -ne 0 ]]; then
  echo "please run as root" >&2
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN_SRC="$SCRIPT_DIR/xbnode"
BIN_DST="/usr/local/bin/xbnode"

if [[ -f "$BIN_SRC" ]]; then
  install -m 0755 "$BIN_SRC" "$BIN_DST"
elif [[ -n "$DOWNLOAD_URL" ]]; then
  curl -fsSL -o "$BIN_DST" "$DOWNLOAD_URL"
  chmod 0755 "$BIN_DST"
else
  echo "xbnode binary not found next to install.sh and XBNODE_DOWNLOAD_URL is not set" >&2
  exit 1
fi

mkdir -p /etc/xbnode/data
chmod 700 /etc/xbnode /etc/xbnode/data

# Write config. The token is written only to the config file (0600) and is
# never echoed to the terminal.
umask 077
cat > /etc/xbnode/config.json <<EOF
{
  "panel_url": "$PANEL",
  "token": "$TOKEN",
  "node_id": "$NODE_ID",
  "node_type": "anytls",
  "data_dir": "/etc/xbnode/data",
  "listen_port_override": $PORT,
  "log_level": "info",
  "v2ray_api_listen": "127.0.0.1:10085",
  "clash_api_listen": "127.0.0.1:9090",
  "clash_api_secret": ""
}
EOF
chmod 600 /etc/xbnode/config.json
unset TOKEN

# systemd unit (prefer the file shipped next to this script).
if [[ -f "$SCRIPT_DIR/xbnode.service" ]]; then
  install -m 0644 "$SCRIPT_DIR/xbnode.service" /etc/systemd/system/xbnode.service
else
  cat > /etc/systemd/system/xbnode.service <<'UNIT'
[Unit]
Description=xbnode - Xboard AnyTLS node backend
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/xbnode -config /etc/xbnode/config.json
Restart=always
RestartSec=3
LimitNOFILE=1048576
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
UNIT
fi

systemctl daemon-reload
systemctl enable xbnode
systemctl restart xbnode

echo "xbnode installed and started."
echo "check status: systemctl status xbnode"
echo "view logs:    journalctl -u xbnode -f"
