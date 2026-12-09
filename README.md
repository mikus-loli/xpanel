# xpanel

自研代理控制面：**单二进制控制面 + 轻量节点 agent + 内嵌 Xray-core**。

面向小规模自用（1–20 台节点、几十到几百用户），参考 Remnawave / PasarGuard / Marzban 的面板与节点分离架构，
用 Go 实现，控制面与 agent 各自一个二进制，无 Python/Node/Docker 依赖。

```
┌─────────────┐   HTTPS + Token   ┌──────────────┐   gRPC stats    ┌─────────┐
│  控制面      │ ◄───────────────► │  节点 agent   │ ◄────────────► │ Xray    │
│ xpanel      │   配置下发/状态上报 │ xpanel-agent  │   读流量/系统   │ (内嵌)   │
│ SQLite + UI │                   │              │                │ 子进程   │
└─────────────┘                   └──────────────┘                └─────────┘
        ▲
        │ 订阅 http://panel/sub/<token>
   客户端（v2rayN / Clash / sing-box …）
```

## 特性

- **控制面**：用户/配额/到期管理、节点管理、流量统计（14 天趋势）、订阅链接与二维码、管理员密码。
- **节点**：agent 单二进制，自动拉取 Xray 配置、写盘、重启 Xray、上报每用户流量与系统负载。
- **协议**：VLESS over TCP（REALITY / TLS / 无）与 VLESS over WebSocket（可选 TLS，适合 CDN 回源），每节点独立设置端口、SNI、WSPath、证书。
- **外观**：深色 / 浅色 / 跟随系统三档主题，桌面与手机端自适应。
- **订阅**：`/sub/<token>` 返回 base64 订阅（v2rayN / v2rayNG 兼容），也可直接拿 `vless://` 链接。
- **极简部署**：面板 = 1 个二进制 + SQLite 文件；节点 = 1 个二进制 + xray，systemd 托管。

## 快速开始

安装脚本从 GitHub Release 取构建好的二进制，不在服务端留脚本副本。

### 1. 面板

```bash
curl -fsSL https://raw.githubusercontent.com/mikus-loli/xpanel/main/install.sh | sh -s -- \
  --role panel --port 8080
# 首次启动会在 journalctl 里打印随机管理员密码
journalctl -u xpanel --no-pager | grep 初始
```

打开 `http://<面板IP>:8080`，用 `admin` + 初始密码登录，先改密码（设置页）。

> 生产建议：用 Caddy/Nginx 反代加 HTTPS 域名；面板本身只监听内网也无妨，节点侧只需要能访问面板。

### 2. 节点

面板里「节点 → 添加节点」选好传输方式与端口，拿到 **节点密钥**，然后在节点服务器上：

```bash
curl -fsSL https://raw.githubusercontent.com/mikus-loli/xpanel/main/install.sh | sh -s -- \
  --role agent --panel http://<面板IP>:8080 --token <节点密钥>
```

脚本会自动下载匹配架构的 agent 与 Xray-core，装成 systemd 服务；几十秒内节点变为「在线」。

### 3. 用户与订阅

「用户 → 新建用户」填名字、配额（GB，0=不限）、到期日。创建后进入用户详情可以看到：

- 订阅地址 `http://<面板IP>:8080/sub/<token>`
- 二维码（v2rayN/手机扫）
- 每个节点的 `vless://` 链接

### 4. WebSocket 与 TLS

节点编辑里把传输方式切到 `WebSocket`，填写 WSPath（默认 `/`）；需要 TLS 时把安全类型设为 `TLS` 并粘贴证书/私钥 PEM，
agent 会把 `cert.pem`/`key.pem` 写进数据目录交给 Xray。走 CDN 时通常是：CDN → 节点 Caddy/Nginx → 本机 `ws` 回源，
也可让 agent 直接终结 TLS（安全类型 `TLS`）。

## 目录结构

```
cmd/panel        控制面入口
cmd/agent        节点 agent 入口
internal/xrayconf 配置生成（Xray config.json / vless 链接 / 订阅）
internal/panel   控制面 HTTP API、SQLite 存储、鉴权
internal/agent   agent：同步循环、xray 进程管理、gRPC 流量读取
internal/web     内嵌前端（原生 JS，无构建步骤）
deploy           安装脚本与 systemd unit
```

## API 速览（agent 用）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/agent/sync` | agent 心跳/拉配置/上报流量（`X-Node-Token`） |
| GET | `/sub/<token>` | 订阅内容（base64） |
| GET | `/api/nodes/:id/config` | 节点完整 Xray 配置（登录会话） |

## 设计取舍

- **不内嵌 Xray 源码**：Xray-core 用 splithttp 的公开模块本身仍可内嵌，但会引入 300MB 级依赖与维护成本；
  agent 直接管理官方 `xray` 二进制，升级只需换文件，代价是多一个文件。
- **不做用户级 API**：单管理员，够用；多管理员/审计留给后续版本。
- **流量以 Xray 计数为准**：面板只做汇总与配额判定，超限用户从入站配置中剔除（下次同步生效）。
- **配置版本号**：任何改动 bump `config_version`，agent 比对后自动重启 Xray，天然幂等。

## Roadmap

- [x] 深/浅色主题
- [x] VLESS over WebSocket + TLS
- [x] GitHub Release 构建与一键安装脚本
- [ ] 用户流量重置/到期自动禁用（已有字段，需定时任务）
- [ ] 节点批量重装、一键升级 xray
- [ ] Clash / sing-box 订阅格式
- [ ] 面板 HTTPS 一键（内置 ACME）
- [ ] 多管理员与操作审计
