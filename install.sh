#!/usr/bin/env bash
# xbnode 一键安装脚本（中文交互版）
#
# 交互安装（推荐）：
#   bash install.sh
#   然后按提示依次输入：面板地址、对接密钥、节点ID、端口
#
# 非交互安装（参数方式）：
#   ./install.sh --panel https://example.com --token <server_token> --node-id 15721 [--port 443]
#
# 二进制来源：优先用脚本同目录下的 xbnode 文件；没有则从
# $XBNODE_DOWNLOAD_URL 下载（支持 .gz 压缩包，自动解压）。
set -euo pipefail

PANEL=""
TOKEN=""
NODE_ID=""
PORT="0"
DOWNLOAD_URL="${XBNODE_DOWNLOAD_URL:-https://muse.ai/files/1366681363196231/1477149830458755/88a61fcy4rpq5qfnf2ud5gp0/xbnode.gz}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --panel)   PANEL="$2"; shift 2 ;;
    --token)   TOKEN="$2"; shift 2 ;;
    --node-id) NODE_ID="$2"; shift 2 ;;
    --port)    PORT="$2"; shift 2 ;;
    *) echo "未知参数：$1" >&2; exit 1 ;;
  esac
done

if [[ "$(id -u)" -ne 0 ]]; then
  echo "请用 root 运行本脚本" >&2
  exit 1
fi

# 没有传参数时进入中文交互填写
if [[ -z "$PANEL" && -z "$TOKEN" && -z "$NODE_ID" ]]; then
  echo "========================================"
  echo "  xbnode 节点后端安装（Xboard + AnyTLS）"
  echo "========================================"
  echo
  read -rp "面板地址（例如 https://example.com）：" PANEL
  if [[ -z "$PANEL" ]]; then
    echo "面板地址不能为空" >&2
    exit 1
  fi
  read -rsp "对接密钥 server_token（输入时不显示）：" TOKEN
  echo
  if [[ -z "$TOKEN" ]]; then
    echo "对接密钥不能为空" >&2
    exit 1
  fi
  read -rp "节点ID（Xboard 面板里的节点 code，如 15721）：" NODE_ID
  if [[ -z "$NODE_ID" ]]; then
    echo "节点ID不能为空" >&2
    exit 1
  fi
  read -rp "监听端口（直接回车 = 用面板配置的端口）：" PORT
  PORT="${PORT:-0}"
  echo
  echo "即将安装："
  echo "  面板地址：$PANEL"
  echo "  节点ID：  $NODE_ID"
  echo "  端口：    $([[ "$PORT" == "0" ]] && echo "用面板配置" || echo "$PORT")"
  read -rp "确认安装？[Y/n]：" CONFIRM
  if [[ "${CONFIRM:-Y}" =~ ^[Nn]$ ]]; then
    echo "已取消"
    exit 0
  fi
fi

if [[ -z "$PANEL" || -z "$TOKEN" || -z "$NODE_ID" ]]; then
  echo "用法：$0 --panel <面板地址> --token <server_token> --node-id <节点code> [--port <端口>]" >&2
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN_SRC="$SCRIPT_DIR/xbnode"
BIN_DST="/usr/local/bin/xbnode"

if [[ -f "$BIN_SRC" ]]; then
  echo "使用同目录下的 xbnode 程序…"
  install -m 0755 "$BIN_SRC" "$BIN_DST"
elif [[ -n "$DOWNLOAD_URL" ]]; then
  echo "正在下载 xbnode 程序…"
  TMP_BIN="$(mktemp)"
  curl -fsSL -o "$TMP_BIN" "$DOWNLOAD_URL"
  if [[ "$DOWNLOAD_URL" == *.gz ]]; then
    gzip -dc "$TMP_BIN" > "$BIN_DST"
    rm -f "$TMP_BIN"
  else
    mv "$TMP_BIN" "$BIN_DST"
  fi
  chmod 0755 "$BIN_DST"
else
  echo "找不到 xbnode 程序：请把程序放到脚本同目录，或设置 XBNODE_DOWNLOAD_URL" >&2
  exit 1
fi

PANEL="${PANEL%/}"

mkdir -p /etc/xbnode/data
chmod 700 /etc/xbnode /etc/xbnode/data

# 写配置文件。密钥只写进配置文件（0600 权限），不打印到屏幕。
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

# systemd 服务（优先用脚本同目录的 xbnode.service）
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

echo
echo "✅ xbnode 安装完成并已启动"
echo "  查看状态：systemctl status xbnode"
echo "  查看日志：journalctl -u xbnode -f"
echo "  配置文件：/etc/xbnode/config.json"
