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

# 0. 迁移旧版单实例布局（如有）：停旧服务，配置迁为 default 实例
MIGRATED=0
if [[ -f /etc/systemd/system/xbnode.service || -f /etc/xbnode/config.json ]]; then
  echo "检测到旧版单实例安装，正在迁移…"
  systemctl stop xbnode 2>/dev/null || true
  systemctl disable xbnode 2>/dev/null || true
  rm -f /etc/systemd/system/xbnode.service
  if [[ -f /etc/xbnode/config.json ]]; then
    mkdir -p /etc/xbnode/default
    mv /etc/xbnode/config.json /etc/xbnode/default/config.json
    if [[ -d /etc/xbnode/data ]]; then
      mv /etc/xbnode/data /etc/xbnode/default/data
    else
      mkdir -p /etc/xbnode/default/data
    fi
    sed -i 's#"data_dir":[[:space:]]*"/etc/xbnode/data"#"data_dir": "/etc/xbnode/default/data"#' /etc/xbnode/default/config.json
    chmod 700 /etc/xbnode/default /etc/xbnode/default/data
    chmod 600 /etc/xbnode/default/config.json
    MIGRATED=1
  fi
  rm -f /usr/local/bin/xbnode
  systemctl daemon-reload
fi

# 1. 下载程序（先写临时文件再移动，避免覆盖运行中的程序报错）
echo "下载 xbnode 程序…"
TMP_BIN="$(mktemp)"
curl -fsSL -o "$TMP_BIN" "$DOWNLOAD_URL"
if [[ "$DOWNLOAD_URL" == *.gz ]]; then
  gzip -dc "$TMP_BIN" > "$BIN.tmp"
  rm -f "$TMP_BIN"
else
  mv "$TMP_BIN" "$BIN.tmp"
fi
chmod 0755 "$BIN.tmp"
mv -f "$BIN.tmp" "$BIN"

# 2. 下载管理菜单脚本（同样先临时文件再移动）
echo "下载管理菜单…"
TMP_MENU="$(mktemp)"
curl -fsSL -o "$TMP_MENU" "$RAW_BASE/xbnode.sh"
chmod 0755 "$TMP_MENU"
mv -f "$TMP_MENU" /usr/local/bin/xbnode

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

# 3.5 限制系统日志占用（小硬盘服务器防爆盘：journal 最多 50MB）
mkdir -p /etc/systemd/journald.conf.d
cat > /etc/systemd/journald.conf.d/xbnode-limit.conf <<'JCONF'
[Journal]
SystemMaxUse=50M
RuntimeMaxUse=20M
JCONF
systemctl restart systemd-journald 2>/dev/null || true
journalctl --vacuum-size=50M >/dev/null 2>&1 || true

# 4. 迁移过来的实例直接启动
if [[ "$MIGRATED" == "1" ]]; then
  systemctl enable --now xbnode@default
  echo "旧实例已迁移为 default 并启动"
fi

echo
echo "✅ 安装完成，正在打开管理菜单…（以后输入 xbnode 打开）"
echo
exec /usr/local/bin/xbnode
