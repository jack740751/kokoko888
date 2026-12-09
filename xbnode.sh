#!/usr/bin/env bash
# xbnode 管理脚本（中文菜单版，支持多实例）
# 用法：直接运行 xbnode 打开管理菜单
set -uo pipefail

SCRIPT_VERSION="v1.3.0"
BIN_DIR="/usr/local/xbnode"
BIN="$BIN_DIR/xbnode"
CONF_ROOT="/etc/xbnode"
UNIT_TEMPLATE="/etc/systemd/system/xbnode@.service"
DOWNLOAD_URL="${XBNODE_DOWNLOAD_URL:-https://tcping.905678.xyz/dl/xbnode.gz}"
RAW_BASE="${XBNODE_RAW_BASE:-https://raw.githubusercontent.com/jack740751/kokoko888/main}"

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }
yellow(){ printf '\033[33m%s\033[0m\n' "$*"; }

need_root() {
  if [[ "$(id -u)" -ne 0 ]]; then
    red "请用 root 运行"
    exit 1
  fi
}

pause() { read -rp "按回车继续…" _; }

# ---------- 实例工具 ----------
list_instances() {
  local d
  for d in "$CONF_ROOT"/*/; do
    [[ -f "${d}config.json" ]] || continue
    basename "$d"
  done
}

inst_status() { systemctl is-active "xbnode@$1" 2>/dev/null || true; }
inst_enabled() { systemctl is-enabled "xbnode@$1" 2>/dev/null || true; }

inst_node_id() {
  grep -o '"node_id"[[:space:]]*:[[:space:]]*"[^"]*"' "$CONF_ROOT/$1/config.json" 2>/dev/null | grep -o '"[^"]*"$' | tr -d '"'
}

next_api_ports() {
  # 输出 "v2ray_port clash_port"，按已有实例数递增，避免冲突
  local n
  n=$(list_instances | wc -l)
  echo "$((10085 + n)) $((9090 + n))"
}

# ---------- 安装/更新 ----------
install_binary() {
  mkdir -p "$BIN_DIR"
  local script_dir
  script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  # 同目录有真正的二进制程序（ELF）才用本地的，避免把菜单脚本自己当程序装
  if [[ -f "$script_dir/xbnode" && "$script_dir/xbnode" != "$BIN" && "$(head -c 4 "$script_dir/xbnode" 2>/dev/null)" == $'\x7fELF' ]]; then
    echo "使用同目录下的 xbnode 程序…"
    install -m 0755 "$script_dir/xbnode" "$BIN"
  elif [[ -f "$BIN" && -z "${FORCE_DOWNLOAD:-}" ]]; then
    echo "已存在 xbnode 程序，跳过下载（更新请用菜单「安装/更新」）"
  else
    echo "正在下载 xbnode 程序…"
    local tmp
    tmp="$(mktemp)"
    curl -fsSL -o "$tmp" "$DOWNLOAD_URL" || { red "下载失败"; rm -f "$tmp"; return 1; }
    if [[ "$DOWNLOAD_URL" == *.gz ]]; then
      gzip -dc "$tmp" > "$BIN.tmp"
      rm -f "$tmp"
    else
      mv "$tmp" "$BIN.tmp"
    fi
    chmod 0755 "$BIN.tmp"
    mv -f "$BIN.tmp" "$BIN"
  fi
  green "程序已就绪：$BIN"
}

install_unit_template() {
  cat > "$UNIT_TEMPLATE" <<'UNIT'
[Unit]
Description=xbnode instance %i - Xboard node backend
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/xbnode/xbnode -config /etc/xbnode/%i/config.json
Restart=always
RestartSec=3
LimitNOFILE=1048576
Environment=GOGC=200
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
UNIT
  systemctl daemon-reload
}

install_menu() {
  local self
  self="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/$(basename "${BASH_SOURCE[0]}")"
  if [[ "$self" != "/usr/local/bin/xbnode" ]]; then
    install -m 0755 "$self" /usr/local/bin/xbnode
  fi
}

do_install_update() {
  FORCE_DOWNLOAD=1 install_binary || return
  install_unit_template
  install_menu
  # 重启所有运行中的实例以应用新程序
  local inst
  for inst in $(list_instances); do
    if [[ "$(inst_status "$inst")" == "active" ]]; then
      systemctl restart "xbnode@$inst"
      echo "已重启实例：$inst"
    fi
  done
  green "安装/更新完成。以后输入 xbnode 即可打开管理菜单。"
}

do_update() {
  echo "正在检查更新…"
  # 1. 更新管理脚本本身（从 GitHub 拉最新版）
  local tmp_menu
  tmp_menu="$(mktemp)"
  if curl -fsSL -o "$tmp_menu" "$RAW_BASE/xbnode.sh"; then
    chmod 0755 "$tmp_menu"
    mv -f "$tmp_menu" /usr/local/bin/xbnode
    green "管理脚本已更新"
  else
    red "管理脚本下载失败，跳过"
    rm -f "$tmp_menu"
  fi
  # 2. 更新程序并重启运行中的实例
  FORCE_DOWNLOAD=1 install_binary || return
  install_unit_template
  local inst
  for inst in $(list_instances); do
    if [[ "$(inst_status "$inst")" == "active" ]]; then
      systemctl restart "xbnode@$inst"
      echo "已重启实例：$inst"
    fi
  done
  green "更新完成，正在重新打开菜单…"
  exec /usr/local/bin/xbnode
}

do_uninstall() {
  read -rp "确定完全卸载 xbnode（删除所有实例和配置）？[y/N]：" c
  [[ "${c:-N}" =~ ^[Yy]$ ]] || { echo "已取消"; return; }
  local inst
  for inst in $(list_instances); do
    systemctl disable --now "xbnode@$inst" 2>/dev/null || true
  done
  rm -f "$UNIT_TEMPLATE" /usr/local/bin/xbnode
  systemctl daemon-reload
  rm -rf "$BIN_DIR" "$CONF_ROOT"
  green "已完全卸载"
}

# ---------- 实例配置 ----------
quick_config() {
  local inst="$1"
  local dir="$CONF_ROOT/$inst"
  mkdir -p "$dir/data"
  chmod 700 "$dir" "$dir/data"
  local panel token node_id port
  read -rp "面板地址（例如 https://example.com）：" panel
  [[ -n "$panel" ]] || { red "面板地址不能为空"; return 1; }
  panel="${panel%/}"
  read -rsp "对接密钥 server_token（输入时不显示）：" token
  echo
  [[ -n "$token" ]] || { red "对接密钥不能为空"; return 1; }
  read -rp "节点ID（Xboard 面板里的节点 code）：" node_id
  [[ -n "$node_id" ]] || { red "节点ID不能为空"; return 1; }
  local node_type proto_choice
  echo "节点协议：1. AnyTLS（默认）  2. VMess"
  read -rp "请选择协议 [1-2]：" proto_choice
  case "${proto_choice:-1}" in
    1) node_type="anytls" ;;
    2) node_type="vmess" ;;
    *) red "协议选择错误"; return 1 ;;
  esac
  local cert_mode="" cert_email="" cert_domain=""
  if [[ "$node_type" == "vmess" ]]; then
    echo "证书模式（VMess 开 TLS 时生效）：1. 自签证书（默认）  2. 自动申请真证书（ACME，需域名解析到本机且 80/443 可达）"
    local cert_choice
    read -rp "请选择证书模式 [1-2]：" cert_choice
    case "${cert_choice:-1}" in
      1) cert_mode="self" ;;
      2)
        cert_mode="acme"
        read -rp "证书域名（回车 = 用面板配置的域名/SNI）：" cert_domain
        read -rp "ACME 邮箱（可留空）：" cert_email
        ;;
      *) red "证书模式选择错误"; return 1 ;;
    esac
  fi
  read -rp "监听端口（直接回车 = 用面板配置的端口）：" port
  port="${port:-0}"
  local vport cport
  if [[ -f "$dir/config.json" ]]; then
    vport=$(grep -o '"v2ray_api_listen"[[:space:]]*:[[:space:]]*"127.0.0.1:[0-9]*"' "$dir/config.json" | grep -o '[0-9]*"$' | tr -d '"')
    cport=$(grep -o '"clash_api_listen"[[:space:]]*:[[:space:]]*"127.0.0.1:[0-9]*"' "$dir/config.json" | grep -o '[0-9]*"$' | tr -d '"')
  fi
  if [[ -z "${vport:-}" || -z "${cport:-}" ]]; then
    read -r vport cport <<< "$(next_api_ports)"
  fi
  umask 077
  cat > "$dir/config.json" <<EOF
{
  "panel_url": "$panel",
  "token": "$token",
  "node_id": "$node_id",
  "node_type": "$node_type",
  "data_dir": "$dir/data",
  "listen_port_override": $port,
  "log_level": "warn",
  "alive_tracking": false,
  "v2ray_api_listen": "127.0.0.1:$vport",
  "clash_api_listen": "127.0.0.1:$cport",
  "clash_api_secret": "",
  "cert_mode": "$cert_mode",
  "cert_email": "$cert_email",
  "cert_domain": "$cert_domain"
}
EOF
  chmod 600 "$dir/config.json"
  unset token
  green "实例 $inst 配置已写入"
}

add_instance() {
  [[ -f "$BIN" ]] || { yellow "还没安装程序，先执行安装…"; do_install_update || return; }
  local name
  read -rp "实例名（回车 = default，建议用节点ID命名）：" name
  name="${name:-default}"
  if [[ -f "$CONF_ROOT/$name/config.json" ]]; then
    red "实例 $name 已存在"
    return
  fi
  quick_config "$name" || return
  systemctl enable --now "xbnode@$name"
  green "实例 $name 已创建并启动"
  systemctl status "xbnode@$name" --no-pager -n 3 || true
}

delete_instance() {
  local inst="$1"
  read -rp "确定删除实例 $inst（配置和数据一并删除）？[y/N]：" c
  [[ "${c:-N}" =~ ^[Yy]$ ]] || { echo "已取消"; return 1; }
  systemctl disable --now "xbnode@$inst" 2>/dev/null || true
  rm -rf "$CONF_ROOT/$inst"
  green "实例 $inst 已删除"
}

# ---------- 实例管理菜单 ----------
instance_menu() {
  local inst="$1"
  while true; do
    local st en
    st=$(inst_status "$inst")
    en=$(inst_enabled "$inst")
    echo
    echo "  xbnode [$inst] 管理"
    echo
    echo "  状态: $([[ "$st" == "active" ]] && echo 运行中 || echo 未运行)    自启: $([[ "$en" == "enabled" ]] && echo 是 || echo 否)    节点ID: $(inst_node_id "$inst")"
    echo "  配置: $CONF_ROOT/$inst/config.json"
    echo
    echo "  0. 返回上级"
    echo "————————————————"
    echo "  1. 启动"
    echo "  2. 停止"
    echo "  3. 重启"
    echo "————————————————"
    echo "  4. 查看服务状态详情"
    echo "  5. 查看最近日志 (100行)"
    echo "  6. 持续输出日志"
    echo "————————————————"
    echo "  7. 设置开机自启"
    echo "  8. 取消开机自启"
    echo "————————————————"
    echo "  9. 快速配置（面板/密钥/节点ID/协议/端口）"
    echo " 10. 编辑配置文件"
    echo " 11. 删除实例"
    echo
    read -rp "请输入选择 [0-11]：" choice
    case "$choice" in
      0) return ;;
      1) systemctl start "xbnode@$inst"; green "已启动" ;;
      2) systemctl stop "xbnode@$inst"; green "已停止" ;;
      3) systemctl restart "xbnode@$inst"; green "已重启" ;;
      4) systemctl status "xbnode@$inst" --no-pager || true ;;
      5) journalctl -u "xbnode@$inst" --no-pager -n 100 || true ;;
      6) echo "按 Ctrl+C 退出日志"; journalctl -u "xbnode@$inst" -f || true ;;
      7) systemctl enable "xbnode@$inst"; green "已设置开机自启" ;;
      8) systemctl disable "xbnode@$inst"; green "已取消开机自启" ;;
      9) quick_config "$inst" && systemctl restart "xbnode@$inst" && green "配置已更新并重启" ;;
      10) "${EDITOR:-vi}" "$CONF_ROOT/$inst/config.json"; read -rp "重启实例使配置生效？[Y/n]：" c; [[ "${c:-Y}" =~ ^[Yy]$ ]] && systemctl restart "xbnode@$inst" ;;
      11) delete_instance "$inst" && return ;;
      *) red "输入错误" ;;
    esac
    pause
  done
}

# ---------- 主菜单 ----------
main_menu() {
  while true; do
    echo
    local binver=""
    [[ -x "$BIN" ]] && binver=$("$BIN" -version 2>/dev/null | grep -o 'v[0-9.]*' | head -1)
    echo "  xbnode 管理脚本 $SCRIPT_VERSION  [xbnode: ${binver:-未安装}]"
    echo
    echo "  0. 退出"
    echo "————————————————"
    echo "  1. 安装 xbnode"
    echo "  2. 更新 xbnode"
    echo "  3. 完全卸载 xbnode"
    echo "————————————————"
    echo "  4. 新增实例"
    echo "————————————————"
    echo "  实例列表:"
    local insts inst
    insts=$(list_instances)
    if [[ -z "$insts" ]]; then
      echo "    （暂无实例，先选 4 新增）"
    else
      local i=5
      for inst in $insts; do
        local st en
        st=$(inst_status "$inst"); en=$(inst_enabled "$inst")
        printf "  %d. 管理实例 %-12s [%s] [自启: %s] 节点ID:%s\n" "$i" "$inst" "$([[ "$st" == "active" ]] && echo 运行中 || echo 未运行)" "$([[ "$en" == "enabled" ]] && echo 是 || echo 否)" "$(inst_node_id "$inst")"
        i=$((i+1))
      done
    fi
    echo
    read -rp "请输入选择：" choice
    case "$choice" in
      0) exit 0 ;;
      1) do_install_update ;;
      2) do_update ;;
      3) do_uninstall ;;
      4) add_instance ;;
      *)
        # 数字 >=5 对应实例列表顺序
        if [[ "$choice" =~ ^[0-9]+$ && "$choice" -ge 5 ]]; then
          local idx=$((choice - 4))
          local target
          target=$(list_instances | sed -n "${idx}p")
          if [[ -n "$target" ]]; then
            instance_menu "$target"
            continue
          fi
        fi
        red "输入错误"
        ;;
    esac
    pause
  done
}

need_root
main_menu
