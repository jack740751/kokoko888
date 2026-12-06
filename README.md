# xbnode — Xboard AnyTLS 节点后端（自研 Soga 替代品 · 第一阶段 MVP）

xbnode 是一个用 Go 编写的 Xboard 节点后端程序，内嵌 sing-box 内核，只做一件事：
把一台服务器对接为 Xboard 面板的 **AnyTLS** 节点，替代商业后端 Soga。

## 功能（第一阶段）

- 通过 Xboard UniProxy 接口拉取节点配置与用户列表（带 ETag 增量同步，没变化就不传输数据）
- 内嵌 sing-box 内核提供 AnyTLS 服务，用户密码即面板下发的 UUID
- 按用户统计流量（内核级计量），按面板下发的周期批量上报；上报失败自动重试，
  未上报的增量落盘保存，进程重启不丢、不重复计数
- 上报每个用户的在线来源 IP（alive）
- 上报节点负载状态：CPU、内存、Swap、磁盘（status），面板可见每个节点忙不忙
- 面板 `cert_mode=self` 时自动生成自签证书（ECDSA P-256，10 年有效期）
- 配置/用户变化时自动重建内核实例，流量计数跨重启保留
- 单二进制部署，无授权费

## 架构

```
Xboard 面板 (UniProxy API)
   │  GET config / GET user（ETag 增量）
   │  POST push（流量）/ POST alive（在线IP）/ POST status（负载）
   ▼
xbnode (Go 单二进制)
   ├── panel 客户端：UniProxy 对接
   ├── core：内嵌 sing-box（AnyTLS 入站 + direct 出站）
   │     ├── V2Ray Stats gRPC（127.0.0.1:10085）：按用户流量计数
   │     └── 进程内 traffic manager：在线连接 → 用户/IP 映射
   ├── traffic：增量计算 + pending.json 落盘防丢
   ├── sysstat：/proc 采集 CPU/内存/磁盘
   └── cert：自签证书生成与复用
```

说明：sing-box 的 Clash API `/connections` 接口不返回用户字段，因此在线 IP
统计直接读取内嵌内核的 traffic manager（连接元数据带用户名），比走 HTTP 更准。
Clash API 仍保留开启（127.0.0.1:9090），方便调试。

## 配置

配置文件默认路径 `/etc/xbnode/config.json`（可用 `-config` 指定）：

| 字段 | 说明 |
|---|---|
| `panel_url` | 面板地址，如 `https://soga.448877.xyz` |
| `token` | Xboard 的 `server_token`（通讯密钥）。只保存在此文件，程序不会把 token 写进日志 |
| `node_id` | 节点编号（面板 `v2_server.code`，字符串），如 `"15721"` |
| `node_type` | 节点类型，第一阶段固定 `anytls` |
| `data_dir` | 数据目录（证书、流量状态），默认 `/etc/xbnode/data` |
| `listen_port_override` | 监听端口覆盖，`0` 表示使用面板下发的 `server_port` |
| `log_level` | 日志级别：`debug` / `info` / `warn` / `error` |
| `v2ray_api_listen` | 本地流量统计 gRPC 地址，默认 `127.0.0.1:10085` |
| `clash_api_listen` | 本地 Clash API 地址，默认 `127.0.0.1:9090` |
| `clash_api_secret` | Clash API 密钥（可选） |

示例见 `config.example.json`。

## 安装

准备好 `xbnode` 二进制与 `install.sh`（同一目录），在节点服务器上以 root 执行：

```bash
./install.sh --panel https://soga.448877.xyz --token <server_token> --node-id 15721
```

脚本会：安装二进制到 `/usr/local/bin/xbnode`、生成 `/etc/xbnode/config.json`
（权限 600，token 不回显）、安装并启动 systemd 服务 `xbnode`。

查看状态与日志：

```bash
systemctl status xbnode
journalctl -u xbnode -f
```

## 对接接口（UniProxy）

基址：`{panel_url}/api/v1/server/UniProxy/{endpoint}?token=...&node_id=...&node_type=anytls`

| 接口 | 方法 | 用途 |
|---|---|---|
| `config` | GET | 节点配置（端口、SNI、padding_scheme、证书配置、同步周期），支持 ETag |
| `user` | GET | 用户列表（id / uuid / speed_limit / device_limit），支持 ETag |
| `push` | POST | 上报流量增量 `{"<userId>":[上行, 下行]}` |
| `alive` | POST | 上报在线 IP `{"<userId>":["1.2.3.4"]}` |
| `alivelist` | GET | 拉取面板侧在线列表（第一阶段仅记录数量） |
| `status` | POST | 上报负载 `{cpu, mem, swap, disk}` |

同步周期由面板 `base_config` 下发（`pull_interval` / `push_interval`，秒）。

## 从源码构建

```bash
export PATH=$HOME/tools/go/bin:$PATH
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -tags "with_v2ray_api with_clash_api" -o xbnode ./cmd/xbnode
```

## 第一阶段限制

- 只支持 AnyTLS 一种协议、只对接 Xboard UniProxy 接口
- `speed_limit`（限速）只记录不执行；`device_limit`（设备数限制）不执行，
  `alivelist` 仅拉取记录——均留待第二阶段
- 证书只支持面板 `cert_mode=self`（自签）；其他模式会回退自签并打警告日志，
  ACME 自动证书留待后续阶段
- 配置/用户变更时整实例重建（会有秒级断连），热更新留待后续阶段
- 审计规则、自定义路由/出站（面板 `routes` / `custom_outbounds`）暂未实现

## 目录结构

```
cmd/xbnode/          程序入口与调度（同步/上报循环、信号处理）
internal/config/     本地配置文件加载
internal/panel/      UniProxy 客户端与接口类型
internal/core/       sing-box 生命周期、流量计数读取、在线 IP 快照
internal/traffic/    流量增量计算与落盘
internal/sysstat/    系统负载采集
internal/cert/       自签证书
```
