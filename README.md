# 节点检测 Agent（nodecheck）

基于 [sing-box](https://github.com/SagerNet/sing-box) 的多服务器节点检测 Agent，以及一个用于验证对接流程的**精简业务后端示例**。

- Agent 只提供 HTTP API，不提供网页；可分别部署在香港、日本、美国等服务器，每台使用独立的 `AGENT_ID` 和 Token。
- 业务后端选择具体 Agent 后，建单、进度查询、结果读取都发往同一台 Agent，并持有 Agent 凭据。
- 包含一个 **React 18 + Ant Design 5** 的演示控制台（`web/`），由业务对接示例同源托管，覆盖用户检测、任务/进度/逐条结果、管理员筛选与 Agent 管理。生产环境仍应把页面迁入现有业务系统；前端硬性要求见 [`agents.md`](agents.md)：必须使用 Ant Design（React 用 `antd`，Vue 用 `ant-design-vue`）。
- 检测结果按原始输入序号返回；支持异步任务、增量查询、并发控制、失败分类和敏感信息脱敏。
- 新增**第三方服务端 v1 API**：每应用独立 Bearer Key、管理员签发/轮换/撤销、限流、在途限制、幂等键、跨 Agent 调度、任务归属与能力矩阵；详见 [`docs/partner-api.md`](docs/partner-api.md)。
- Agent 与示例后端均使用 Go + SQLite，单二进制部署。
- 提供 Linux systemd 固定版本安装脚本（amd64/arm64、`with_utls`、SHA256、受限权限、重装保留状态、失败回滚）与 GitHub Release 构建流程。

> 当前工作区没有现有业务系统代码，因此本仓库交付 Agent + 业务后端对接示例 + 演示前端；真实登录、权限与页面迁入现有业务系统仍需联调，所需仓库见文末。
>
> 阅读代码先看 [CODE_INDEX.md](CODE_INDEX.md)：包含目录职责、端到端数据流、Agent/业务/前端符号位置、API、配置、测试和常见改动入口。
>
> 交互式图谱：Understand Anything 已生成 `.ua/knowledge-graph.json`（288 节点、542 边、7 层、8 步导览）。当前本地 dashboard 运行在 **http://127.0.0.1:5200/**；重新生成后可用同一数据目录启动。

## 1. 目录结构

```
cmd/nodecheck-agent/      Agent 可执行程序
cmd/nodecheck-bizdemo/    业务后端对接示例（非现有业务后台）
internal/link/            VLESS/VMess/SOCKS5/SS/HTTP(S)/Trojan/AnyTLS/Hysteria2/TUIC 链接解析、校验、脱敏
internal/probe/           TCP 检测、sing-box 代理真连接检测、SSRF 目标校验
internal/capability/      协议能力矩阵（/capabilities 与 Agent /info 共用）
internal/netguard/        私网/回环/元数据/保留地址拒绝与 DNS rebinding 防护
internal/agent/           Agent 任务队列、SQLite 持久化、HTTP API、可选幂等键
internal/bizdemo/         示例业务后端 + 第三方 v1 API：Key、调度、归属、Agent 管理
internal/testutil/        测试用本地 SOCKS5 / VLESS / VMess / SS / HTTP(S) / Trojan / AnyTLS 受控服务
web/                      React 18 + Ant Design 5 演示控制台（用户页 + 管理页 + 第三方应用）
docs/partner-api.md       第三方服务端 v1 调用文档
deploy/                   第三方 API 公网 nginx 示例（只放行三个路由）
install.sh                Linux systemd 安装/升级脚本（固定版本、SHA256、回滚）
scripts/build-release.sh  Linux amd64/arm64 发行构建
.github/workflows/        tag 触发的 GitHub Release 流程
CODE_INDEX.md             代码索引：架构、数据流、符号位置、改动入口
agents.md                 开发工作记录、范围、进度、验收结果
```

## 2. 构建与启动

要求 Go 1.26+（`go.mod` 已声明）。sing-box 以库形式嵌入，无需安装 sing-box 命令。

```bash
# 构建前端（首次需要 npm install）
cd web && npm install && npm run build && cd ..

# 构建后端（make 默认带 with_utls，Reality 必需）
make build
# 等价于：
# go build -tags with_utls -o bin/nodecheck-agent  ./cmd/nodecheck-agent
# go build -tags with_utls -o bin/nodecheck-bizdemo ./cmd/nodecheck-bizdemo

# 香港1 Agent
./bin/nodecheck-agent \
  -listen 127.0.0.1:8787 \
  -agent-id hk-1 \
  -token 'replace-with-a-long-random-token' \
  -db data/agent-hk1.db

# 香港2 Agent（同一程序、不同 AGENT_ID / Token / 端口 / DB）
./bin/nodecheck-agent \
  -listen 127.0.0.1:8788 \
  -agent-id hk-2 \
  -token 'another-long-random-token' \
  -db data/agent-hk2.db

# 业务后端对接示例（默认托管 web/dist；浏览器打开 http://127.0.0.1:8790）
./bin/nodecheck-bizdemo -listen 127.0.0.1:8790 -db data/biz.db -web web/dist \
  -release-dir dist/release -install-listen 127.0.0.1:8787
```

也可以使用 `make build-all` 一次构建前端和两个后端二进制。

`make build` 通过 `-ldflags` 注入 `VERSION`（默认 `0.3.0`），`./bin/nodecheck-agent -version` 可确认版本。构建 Linux 固定版本发行资产：

```bash
make release VERSION=0.3.0
make release-verify VERSION=0.3.0
ls dist/release/v0.3.0
# install.sh
# nodecheck-agent-linux-amd64.tar.gz
# nodecheck-agent-linux-arm64.tar.gz
# SHA256SUMS
# version.txt
```

`/api/v1/health` 不需要鉴权，可用于进程存活检查；其余 Agent API 都要求
`Authorization: Bearer <token>`。

### Agent 配置

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `-listen` | `AGENT_LISTEN` | `127.0.0.1:8787` | API 监听地址 |
| `-agent-id` | `AGENT_ID` | 必填 | 稳定标识，创建后不要变，如 `hk-2` |
| `-token` | `AGENT_TOKEN` | 必填 | 仅业务后端持有的访问凭据 |
| `-db` | `AGENT_DB` | `data/agent.db` | SQLite 文件 |
| `-test-url` | `AGENT_TEST_URL` | `http://cp.cloudflare.com/generate_204` | 代理检测访问的网址；默认用 HTTP 204，避免测试目标自身的 TLS 握手干扰 |
| `-tcp-timeout` | `AGENT_TCP_TIMEOUT` | `5s` | 单节点 TCP 超时 |
| `-proxy-timeout` | `AGENT_PROXY_TIMEOUT` | `15s` | 单节点代理检测整体超时 |
| `-dns` | `AGENT_DNS` | `223.5.5.5` | 解析节点入口域名的 DNS，需为 IP 或 IP:port；带 5 分钟进程内缓存 |
| `-samples` | `AGENT_SAMPLES` | `3` | 延迟采样次数，TCP 多次握手 / 代理多次复用请求后取最低值 |
| `-default-concurrency` | `AGENT_DEFAULT_CONCURRENCY` | `5` | 未传并发数时的默认值 |
| `-max-concurrency` | `AGENT_MAX_CONCURRENCY` | `64` | 允许的最大并发数，超出返回 400 |
| `-max-active-jobs` | `AGENT_MAX_ACTIVE_JOBS` | `4` | 同时执行的任务数，超出排队 |
| `-max-nodes` | `AGENT_MAX_NODES` | `500` | 单任务最大节点数 |
| `-allow-private-targets` | `AGENT_ALLOW_PRIVATE_TARGETS` | `false` | **仅受控测试**：允许拨号私网/回环目标；生产必须保持 false |
| `-log-level` | `AGENT_LOG_LEVEL` | `info` | `debug/info/warn/error` |

Bizdemo 新增安装相关配置：

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `-release-dir` | `BIZ_RELEASE_DIR` | `dist/release` | 本地发行目录；存在 `v<version>/install.sh` 时可通过本服务 `/downloads/` 提供下载 |
| `-install-base-url` | `BIZ_INSTALL_BASE_URL` | 空 | 固定版本发行地址；设置后优先使用（如 GitHub Release 下载目录） |
| `-install-listen` | `BIZ_INSTALL_LISTEN` | `127.0.0.1:8787` | 写入安装命令的 Agent 默认监听地址 |
| `-partner-default-concurrency` | `BIZ_PARTNER_DEFAULT_CONCURRENCY` | `10` | 第三方检查默认父任务总节点并发 |
| `-partner-max-concurrency` | `BIZ_PARTNER_MAX_CONCURRENCY` | `64` | 第三方检查允许的最大总并发 |
| `-partner-max-nodes` | `BIZ_PARTNER_MAX_NODES` | `500` | 第三方检查单次最大节点数 |
| `-partner-per-agent-nodes` | `BIZ_PARTNER_PER_AGENT_NODES` | `10` | 单个 Agent 同时在途节点上限 |
| `-partner-health-interval` | `BIZ_PARTNER_HEALTH_INTERVAL` | `30s` | Agent 周期 `/info`/能力校验间隔 |
| `-partner-poll-interval` | `BIZ_PARTNER_POLL_INTERVAL` | `500ms` | 子任务状态轮询间隔 |
| `-partner-child-timeout` | `BIZ_PARTNER_CHILD_TIMEOUT` | `10m` | 子任务有界等待时间 |
| `-partner-allow-private-targets` | `BIZ_PARTNER_ALLOW_PRIVATE_TARGETS` | `false` | **仅受控测试**：允许网关预校验私网/回环目标 |
| `-partner-allow-unsafe-test-agents` | `BIZ_PARTNER_ALLOW_UNSAFE_TEST_AGENTS` | `false` | **仅受控测试**：允许 `dial_guard=false` 的 Agent 进第三方池；生产禁止 |

**管理员新增 → 首次建单**：新增 Agent 时业务后端立即请求 `/api/v1/info` 并核对 `AGENT_ID`。失败原因会区分 `unreachable`、`timeout`、`dns_failure`、`tls_error`、`unauthorized`、`endpoint_not_found`、`agent_id_mismatch`、`invalid_response`、`agent_error` 等；验证失败的新 Agent 自动保持停用并显示安装命令。完成安装后点「测试连接」，通过后再手动启用，普通用户才能在选择列表里看到并首次建单。

部署建议：

- 每个地区/服务器一个 Agent 进程，`AGENT_ID` 全局唯一、稳定，业务后台的显示名和地区可随时编辑。
- Token 使用高熵随机值，每个 Agent 单独设置；Agent 只监听内网或放在 TLS 反向代理之后，不要直接暴露公网。
- SQLite 为单文件；`-db` 目录需可写。任务和逐条结果会持久化，进程重启后未完成任务标记为 `interrupted`，并为缺失序号补可解释结果。
- 二进制嵌入了 GPLv3 的 sing-box 库；对外分发时需遵守 GPLv3（提供对应源代码等）。

### Linux systemd 安装与发行

发行资产按**固定版本**构建，不使用 `latest`。安装脚本会：

1. 按 `uname -m` 选择 `linux/amd64` 或 `linux/arm64` 包；
2. 下载同一固定版本的 `SHA256SUMS` 并校验，失败时**不停止旧服务**；
3. 校验二进制 `-version` 与发行版本一致，并在临时端口/临时 DB 上自检 `/health`、`/info`、`AGENT_ID`；
4. 通过后安装 `/opt/nodecheck-agent/nodecheck-agent`、systemd unit 和 `/etc/nodecheck-agent/agent.env`；
5. 启动新服务后再次回读 `/health`、`/info`；启动失败自动恢复旧二进制、旧配置并重启旧服务；
6. 重装时保留 `AGENT_ID`、Token 和 `/var/lib/nodecheck-agent/agent.db`。`--agent-id` 与已有值不一致会拒绝执行。

管理员在「Agent 管理」新增 Agent 成功后会自动显示一键安装命令；已有 Agent 可在行内点「安装」再次获取。命令示例（Token 不在命令中）：

```bash
curl -fsSL 'https://github.com/beacon8/node_check/releases/download/v0.3.0/install.sh' -o /tmp/nodecheck-install.sh \
  && sudo bash /tmp/nodecheck-install.sh \
       --version '0.3.0' \
       --base-url 'https://github.com/beacon8/node_check/releases/download/v0.3.0' \
       --agent-id 'hk-2' \
       --listen '127.0.0.1:8787'
```

执行后脚本会在终端隐藏输入 Token（`read -s`，不回显；不要用 `curl | sudo bash`，否则 stdin 被脚本占用）。Token 只写入 `/etc/nodecheck-agent/agent.env`，不进入命令、日志或 Git。

安装后的路径与权限：

| 路径 | 权限 | 说明 |
| --- | --- | --- |
| `/opt/nodecheck-agent/nodecheck-agent` | `0755 root:root` | 固定版本二进制 |
| `/etc/nodecheck-agent/agent.env` | `0600 root:root` | `AGENT_ID`/`AGENT_TOKEN`/监听/DB |
| `/var/lib/nodecheck-agent/` | `0700 nodecheck:nodecheck` | SQLite 数据目录 |
| `/var/lib/nodecheck-agent/agent.db` | `0600 nodecheck:nodecheck` | 保留任务/结果 |
| `/etc/systemd/system/nodecheck-agent.service` | `0644 root:root` | `NoNewPrivileges`、`ProtectSystem=strict`、`UMask=0077` 等 |
| `/var/backups/nodecheck-agent/<时间戳>/` | `0700 root:root` | 最近一次安装前的二进制/配置备份 |

**回滚**：

- 安装过程中的下载、SHA256、版本、自检、启动或健康检查失败都会自动回滚；旧服务和数据保持不变。
- 手工回滚到某次安装前状态（把 `<时间戳>` 换成实际目录）：

```bash
sudo systemctl stop nodecheck-agent
sudo install -m 0755 -o root -g root /var/backups/nodecheck-agent/<时间戳>/nodecheck-agent /opt/nodecheck-agent/nodecheck-agent
sudo install -m 0600 -o root -g root /var/backups/nodecheck-agent/<时间戳>/agent.env /etc/nodecheck-agent/agent.env
sudo install -m 0644 -o root -g root /var/backups/nodecheck-agent/<时间戳>/nodecheck-agent.service /etc/systemd/system/nodecheck-agent.service
sudo systemctl daemon-reload
sudo systemctl restart nodecheck-agent
```

- 数据目录不在回滚范围内，也不会被删除；如需彻底卸载，先备份 `agent.db` 再手工删除 unit、`/etc/nodecheck-agent`、`/opt/nodecheck-agent` 和 `/var/lib/nodecheck-agent`。首版不提供自动卸载。

**GitHub Release**：推送 `v0.3.0` 形式的 tag 会触发 `.github/workflows/release.yml`，在 Ubuntu 上跑 `with_utls` 测试、构建双架构资产、校验 SHA256 并创建 Release。也可本地执行 `VERSION=0.3.0 REPO=beacon8/node_check ./scripts/build-release.sh` 后手工上传。远端为 **https://github.com/beacon8/node_check**（public）；`v0.3.0` 已通过 Actions 发布：**https://github.com/beacon8/node_check/releases/tag/v0.3.0**。请以 Release 页面的 `SHA256SUMS` 为准，不要使用本地临时构建的哈希。

公开仓库的 Release 资产可直接被目标机 `curl` 下载；私有仓库的 Release 资产需要认证，安装脚本本身不读取 GitHub 凭据，私有场景应改为内网分发或由管理员先下载再执行本地 `install.sh`。

下载后应验证：

```bash
cd dist/release/v0.3.0
sha256sum -c SHA256SUMS     # macOS 用 shasum -a 256 -c SHA256SUMS
```

本地已用 Debian 12 + systemd 临时环境实测 amd64/arm64 安装与首单；arm64 另外实测重装保留状态、SHA256 失败、版本不符、启动端口冲突三条回滚路径。v0.2.0 Release 发布后，已从真实 GitHub URL 在 amd64/arm64 临时 Linux 下载并安装成功，`SHA256SUMS` 全部匹配；arm64 重装保留 `AGENT_ID`、Token 和 DB inode。发行包使用固定 mtime/owner 与 `gzip -n`，同源码重复构建的 tar.gz 哈希一致。

## 3. 支持范围

### 3.1 分享链接写法

只接受完整分享链接；裸 `IP:端口` 返回 `invalid_link`。一次可提交多条，逐条解析、逐条返回错误，其他节点继续检测。

| 协议 | 已实现并端到端验证的写法 | 说明 |
| --- | --- | --- |
| SOCKS5 | `socks5://host:port`、`socks5://user:pass@host:port#备注` | 也接受 `socks://`；版本固定 5；支持用户名密码 |
| VLESS | `vless://uuid@host:port?encryption=none&security=tls&sni=...&type=ws&path=...&host=...` | 已用本地受控 sing-box 服务验证 TCP、WS、WS+TLS |
| VLESS | `vless://uuid@host:port?security=reality&pbk=...&sid=...&fp=chrome&sni=...` | 已用真实 Reality 节点端到端验证；必须使用 `make build`（带 `with_utls`），否则会报 uTLS 未包含 |
| VMess（旧） | `vmess://<Base64(JSON)>`，JSON 字段 `add/port/id/aid/scy/net/host/path/tls/sni/ps` | 已验证 TCP、WS、WS+TLS；Base64 支持标准/URL-safe、有/无 padding |
| VMess（新 URI） | `vmess://uuid@host:port?type=ws&security=tls&sni=...&packetEncoding=xudp#备注` | 已验证；支持与 VLESS 同风格 tls/reality 参数，`packetEncoding` 支持空/`xudp`/`packetaddr` |
| Shadowsocks | `ss://<base64(method:password)>@host:port`、旧式 `ss://<base64(method:password@host:port)>` | 本地受控 sing-box SS 服务验证 AEAD TCP；插件写法返回 `invalid_link` |
| HTTP | `http://[user:pass@]host:port` | 本地受控 HTTP CONNECT 代理验证，可选 Basic 认证 |
| HTTPS | `https://[user:pass@]host:port?sni=...` | 本地受控 TLS HTTP CONNECT 代理验证 |
| Trojan | `trojan://password@host:port?security=tls&sni=...` | 本地受控 sing-box Trojan TLS 服务验证；WS/gRPC 未端到端 |
| AnyTLS | `anytls://password@host:port?sni=...` | 本地受控 sing-box AnyTLS 服务验证 |
| Hysteria2 | `hysteria2://password@host:port?sni=...` | UDP/QUIC；TCP 返回 `not_applicable`，代理链路未端到端验证 |
| TUIC | `tuic://uuid:password@host:port?congestion_control=bbr&sni=...` | UDP/QUIC；TCP 返回 `not_applicable`，代理链路未端到端验证 |

当前解析器支持：

- **VLESS**：`encryption=none`；`security=none/tls/reality`；`flow=xtls-rprx-vision`；传输 `tcp/ws/grpc/httpupgrade`；`sni`、`fp`、`alpn`、`allowInsecure`、`pbk`、`sid`、WS `host/path`、gRPC `serviceName`。
- **VMess**：同时支持旧 Base64 JSON 和新 `vmess://uuid@host:port?...` URI；UUID、alterId、`auto/none/zero/aes-128-cfb/aes-128-gcm/chacha20-poly1305`；传输 `tcp/ws/grpc/httpupgrade`；`tls`/`reality`、`sni`、`alpn`、`fp`、`allowInsecure`、`packetEncoding`、WS `host/path`、gRPC `serviceName`。
- **SOCKS5**：`socks5://` / `socks://`，可选认证，无 TLS。
- **Shadowsocks**：SIP002 与旧式 Base64；常见 AEAD/stream method；插件不解析。
- **HTTP/HTTPS**：HTTP CONNECT，可选 Basic 认证；HTTPS 为 TLS 包裹的代理入口。
- **Trojan**：密码 + TLS；`type` 支持 `tcp/ws/grpc/httpupgrade`（后三者仅配置级）。
- **AnyTLS**：密码 + TLS。
- **Hysteria2**：密码 + TLS，UDP/QUIC；`obfs`/带宽参数解析。
- **TUIC**：UUID + 密码 + TLS，UDP/QUIC；`congestion_control`/`udp_relay_mode` 解析。

暂不支持：未列出的协议（返回 `unsupported_protocol`）；VLESS/VMess 的 KCP/QUIC 等传输（返回 `invalid_link` 并说明传输方式不支持）；Shadowsocks 插件。未端到端验证的写法不要当作已支持。

`grpc/httpupgrade`、VMess Reality、Hysteria2/TUIC 代理链路已实现解析/配置，但首版没有端到端验证；公开能力矩阵与 `agents.md` 会标为 `unverified`。

### 3.2 检测模式

| mode | 行为 | 计时口径 | 成功条件 |
| --- | --- | --- | --- |
| `tcp` | 从当前 Agent 向链接入口 host:port 建立 TCP 连接 | 用配置的 DNS（默认 223.5.5.5）解析入口并缓存 → 多次三次握手，取最低耗时 | 至少一次三次握手成功 |
| `proxy` | 用完整链接配置通过 sing-box 建立代理连接，再经节点 GET 测试网址；先预热一次连接，再在同一连接上采样多次 | `latency_ms`：多次热连接请求取最低；`cold_latency_ms`：首次完整请求（含 Reality/TLS 握手、节点出口建连） | 预热和至少一次计时请求都收到 HTTP 响应且状态码 200-399 |
| `both` | 分别执行上面两项，一个节点合占一个并发名额 | 各自独立计时 | 两项分别返回 |

代理检测只配置该节点的 outbound，路由 final 固定为它，没有 `direct` 兜底；代理失败不会回退直连。测试中已用“TCP 可连但 SOCKS 握手失败”的受控服务验证两项结果能正确区分。

**延迟口径（与 V2RayN/Clash 对齐）**：

- **DNS**：入口域名统一通过配置的 DNS 解析（默认 `223.5.5.5`），成功后缓存 5 分钟；解析动作不计入 TCP/代理延迟，避免首次查询把结果拉高。入口解析为 IP 后仍保留原域名的 TLS SNI。
- **TCP**：对入口做多次握手（默认 3 次），取最低耗时；正常与 ping 同一量级。
- **代理**：先发一次预热请求建立代理、Reality/TLS 和目标连接，再在**同一连接**上采样多次（默认 3 次）取最低热连接延迟。
  - `proxy.latency_ms`：热连接采样最低值，通常接近 V2RayN/Clash 的“真连接延迟”；
  - `proxy.cold_latency_ms`：首次完整请求耗时，包含 Reality/TLS 握手和节点出口建连，明显更高；
  - `proxy.reused_connection`：计时请求是否成功复用了预热连接。

默认测试网址使用 HTTP 204（`http://cp.cloudflare.com/generate_204`），避免目标自身 TLS 握手额外拉高延迟。每次节点检测仍创建独立 sing-box 实例，不会跨节点或跨任务复用连接。采样次数可通过 `-samples` 调整。

### 3.3 超时与错误码

| `error_code` | 含义 | 出现位置 |
| --- | --- | --- |
| `invalid_link` | 链接格式错误、缺字段、裸 `IP:端口`、传输方式不支持 | 结果顶层 |
| `unsupported_protocol` | 协议不在首版范围（如 `trojan://`） | 结果顶层 |
| `tcp_failed` | TCP 连接被拒绝、重置、DNS 失败等 | `tcp.error_code` / 顶层 |
| `proxy_failed` | 代理握手、TLS、HTTP 请求失败，或测试网址返回 4xx/5xx | `proxy.error_code` / 顶层 |
| `timeout` | TCP 或代理检测超时 | 对应子结果 / 顶层 |
| `interrupted` | 进程停止/重启导致未完成（启动时会补结果） | 结果顶层 |
| `not_applicable` | UDP 型协议不支持 TCP 检测 | 结果顶层 / `tcp` |
| `blocked_target` | 入口为私网/回环/链路本地/元数据/保留地址，或 DNS 解析到这些地址 | 结果顶层 / 子结果 |
| `internal_error` | 检测内部异常 | 结果顶层 |

第三方 API 额外逐条错误码：`no_capable_agent`、`agent_unavailable`、`agent_unreachable`、`dispatch_uncertain`、`partner_interrupted`。

顶层 `error_code` 在 `both` 模式下取第一个失败项；`tcp`/`proxy` 子对象始终保留各自实际结果，前端应优先展示子结果。

## 4. Agent API

所有请求/响应均为 JSON。时间使用 RFC3339（UTC）。错误响应格式：

```json
{"code":"invalid_concurrency","error":"并发数必须是正整数"}
```

### 4.1 建单

`POST /api/v1/jobs`

```bash
curl -sS -X POST "http://127.0.0.1:8787/api/v1/jobs" \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "nodes": [
      "socks5://user:pass@203.0.113.10:1080#HK-1",
      "vless://00000000-0000-0000-0000-000000000000@203.0.113.11:443?encryption=none&security=tls&type=ws&path=%2Fws#JP-1"
    ],
    "mode": "both",
    "concurrency": 5
  }'
```

- `nodes` 必填，字符串数组；序号为数组下标 + 1。
- `mode` 省略时默认 `both`。
- `concurrency` 省略时默认 5；必须是正整数且不超过 Agent 配置上限；传 1 时按输入顺序串行。
- 校验通过后立即返回 `202 Accepted` 和 `job_id`，检测在后台执行：

```json
{
  "job_id": "job_...",
  "agent_id": "hk-2",
  "mode": "both",
  "concurrency": 5,
  "total": 2,
  "completed": 0,
  "status": "queued",
  "created_at": "2026-12-07T19:50:39Z",
  "results": []
}
```

### 4.2 查询进度与逐条结果

`GET /api/v1/jobs/{job_id}`

```bash
curl -sS "http://127.0.0.1:8787/api/v1/jobs/$JOB_ID" \
  -H "Authorization: Bearer $TOKEN"
```

响应：

```json
{
  "job_id": "job_...",
  "agent_id": "hk-2",
  "mode": "both",
  "concurrency": 5,
  "total": 2,
  "completed": 1,
  "status": "running",
  "created_at": "2026-12-07T19:50:39Z",
  "started_at": "2026-12-07T19:50:39Z",
  "results": [
    {
      "index": 1,
      "protocol": "socks5",
      "name": "HK-1",
      "server": "203.0.113.10",
      "port": 1080,
      "input": "socks5://***@203.0.113.10:1080",
      "ok": false,
      "error_code": "proxy_failed",
      "error": "测试网址返回 HTTP 502",
      "tcp": {"ok": true, "latency_ms": 12},
      "proxy": {"ok": false, "latency_ms": 340, "cold_latency_ms": 1280, "error_code": "proxy_failed", "error": "测试网址返回 HTTP 502"},
      "finished_at": "2026-12-07T19:50:40Z"
    }
  ]
}
```

- `status`：`queued` / `running` / `completed` / `interrupted`。
- `completed` 等于 `results` 长度；结果按完成先后排列，可用 `index` 对齐原始输入。
- 代理结果包含 `latency_ms`（热连接）、`cold_latency_ms`（冷启动）和 `reused_connection`；TCP 结果只有 `latency_ms`。
- 重复查询是幂等的；同一条结果不会重复出现。
- `input` 已脱敏（userinfo 替换为 `***`），不含 UUID、密码、路径和查询参数；错误信息也会移除原始链接与凭据。
- Agent 拒绝在日志/响应中回显完整原始链接。

### 4.3 Agent 信息

`GET /api/v1/info`

```json
{
  "agent_id": "hk-2",
  "version": "0.3.0",
  "jobs": {"running": 1, "queued": 2},
  "limits": {"default_concurrency": 5, "max_concurrency": 64, "max_nodes_per_job": 500},
  "check_url": "http://cp.cloudflare.com/generate_204",
  "dns_server": "223.5.5.5",
  "samples": 3,
  "supported_protocols": ["vless", "vmess", "socks5"],
  "supported_modes": ["tcp", "proxy", "both"]
}
```

### 4.4 第三方服务端 API（v1）

`nodecheck-bizdemo` 额外提供面向第三方服务端的版本化入口，完整文档见 [`docs/partner-api.md`](docs/partner-api.md)。与 `/api/v1/jobs` 相比，它增加了应用级 Key、限流、在途限制、幂等键、任务归属和跨 Agent 调度，现有 `/api/v1/jobs` 保持不变。

| Method | Path | 说明 |
| --- | --- | --- |
| GET | `/api/v1/capabilities` | 应用 Key 鉴权；锁定的 sing-box 版本、实测/未验证格式、默认并发 |
| POST | `/api/v1/node-checks` | Bearer 应用 Key；202 + `check_id`；`Idempotency-Key` 可选 |
| GET | `/api/v1/node-checks/{check_id}` | 全局原始 `index`、进度、Agent 地区、脱敏逐条结果；跨应用 404 |
| GET | `/api/v1/admin/partner-apps` | 管理员：应用列表、Key 前缀、限流/在途配置 |
| POST | `/api/v1/admin/partner-apps` | 管理员：新增应用并签发 Key（明文只返回一次） |
| PATCH | `/api/v1/admin/partner-apps/{id}` | 管理员：改名称/说明/启用/限流/在途上限 |
| POST | `/api/v1/admin/partner-apps/{id}/keys` | 管理员：轮换 Key（旧 Key 撤销） |
| POST | `/api/v1/admin/partner-apps/{id}/revoke` | 管理员：撤销全部有效 Key |
| GET | `/api/v1/admin/partner-checks` | 管理员：全部第三方检查，可按应用/状态筛选 |

创建检查示例：

```bash
curl -sS -X POST "http://127.0.0.1:8790/api/v1/node-checks" \
  -H "Authorization: Bearer $PARTNER_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: demo-0001" \
  -d '{"nodes":["socks5://user:pass@203.0.113.10:1080#HK"],"mode":"both"}'
```

调度不变量：

- 每批默认总节点并发 **10**；`both` 每个节点占一个名额。
- 只在“手动启用 + 最近一次 `/info`/`AGENT_ID`/能力校验成功”的 Agent 中随机起点轮转分配；单机在途节点有上限。
- 故障 Agent 自动摘除，巡检恢复后自动回池；管理员手动停用优先。
- 只调度 `capabilities.dial_guard=true` 的 Agent；没有能力快照/JSON 无效/`dial_guard=false`（含旧 v0.2.0、开了 `-allow-private-targets` 的测试机）一律不进入第三方池（fail closed）。`/info` 的 `dial_guard` 反映实际运行配置。
- 无健康且合格 Agent 返回 `503 no_healthy_agent`；单协议缺能力逐条返回 `no_capable_agent`。
- 子任务建单带幂等键；不确定接单时复用同一键重试，不向其他 Agent 重复派发；失联子任务有界收尾并标 `agent_unreachable`，与节点自身失败区分。
- 同一波次并行观察各子任务：快组结果先可见，慢组不阻塞查询。
- 网关不持久化原始节点链接；重启后未完成检查标记 `interrupted`，不会重放凭据。

应用 Key 只存 SHA-256 哈希；管理员界面「第三方应用」可新增、轮换、撤销、启停，并在创建/轮换时一次性复制明文 Key。演示环境管理员接口仍用 `X-User-Id: admin`，生产必须替换为真实管理员会话。

公网部署不要把演示管理接口直接暴露：`nodecheck-bizdemo` 绑定 loopback/内网，反向代理只放行 `/api/v1/capabilities`、`POST /api/v1/node-checks`、`GET /api/v1/node-checks/chk_<hex>` 三个路由，其余返回 404。可直接使用 [`deploy/nginx-partner-api.conf`](deploy/nginx-partner-api.conf) 与 [`deploy/README.md`](deploy/README.md)。

## 5. 业务后端对接要求

现有业务系统后端应负责：

1. 保存用户、所选 Agent、Agent 返回的 `job_id` 的对应关系；查询进度/结果时始终访问**创建任务的那台 Agent**。
2. 对列表、详情、进度和结果校验任务归属；非管理员读取他人任务应返回 404/403。
3. 只由后端持有 Agent Token；用户页面不接触 Token 和 Agent API 地址。
4. 管理员维护 Agent 的显示名、地区、API 地址、Token；提供测试连接、启用/停用。
5. 停用只影响新任务提交；旧任务继续向原 Agent 查询。停用不能停止 Agent 进程。
6. 管理端展示运行中/排队任务数时，必须保留“未知”状态（例如 `jobs_known=false`、计数为 null），不能把不可达当成 0。

`cmd/nodecheck-bizdemo` 是按上述职责写的最小参考实现，**不是**现有业务后台，也不包含登录：

- 通过 `X-User-Id` 请求头模拟已登录用户（种子用户 `u_alice`、`u_bob`、`admin`）。生产环境必须替换为现有登录/权限中间件。
- Agent Token 在示例 SQLite 中明文保存；生产环境应按现有系统规范加密存储。
- 示例 API：
  - `GET /api/v1/agents`：普通用户可选用的已启用 Agent。
  - `POST /api/v1/jobs`：选择 Agent，转发建单并保存映射。
  - `GET /api/v1/jobs`、`GET /api/v1/jobs/{id}`：归属校验 + 向原 Agent 查询；不可达时返回缓存摘要并置 `stale=true`。
  - `GET /api/v1/admin/jobs?user_id=&agent_id=`：管理员筛选。
  - `GET/POST /api/v1/admin/agents`、`PUT /api/v1/admin/agents/{id}`、`POST /api/v1/admin/agents/{id}/test`、`POST /api/v1/admin/agents/{id}/enabled`。
  - Agent 状态字段：`reachable`、`jobs_known`、`running_jobs`、`queued_jobs`，未知时计数为 `null`。
  - 新增/测试返回 `verification`：`ok`、`code`、`message`、`hint`、`expected_agent_id`、`actual_agent_id`、`agent_version`、`running_jobs`、`queued_jobs`。验证失败的 Agent 会保持停用；前端按 `code` 展示原因和“安装 → 测试 → 手动启用”引导。
  - `GET /api/v1/admin/agents/{id}/install` 返回 `script_url`、`base_url`、`command`、`steps`；命令和响应都不含 Token。本地 `dist/release/v<version>/install.sh` 由 `/downloads/` 提供，生产可改配 `-install-base-url` 指向 GitHub Release。
- 示例启动：
  ```bash
  ./bin/nodecheck-bizdemo -listen 127.0.0.1:8790 -db data/biz.db
  # 管理员新增 Agent
  curl -X POST http://127.0.0.1:8790/api/v1/admin/agents \
    -H 'X-User-Id: admin' -H 'Content-Type: application/json' \
    -d '{"agent_id":"hk-2","display_name":"香港2","region":"香港","api_url":"http://127.0.0.1:8788","token":"replace-me"}'
  ```

## 6. 最小调用流程（创建任务 → 查进度 → 读逐条结果）

```bash
export AGENT_URL=http://127.0.0.1:8787
export TOKEN='replace-with-a-long-random-token'

CREATE=$(curl -sS -X POST "$AGENT_URL/api/v1/jobs" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"nodes":["socks5://user:pass@203.0.113.10:1080#HK-1"],"mode":"both"}')
JOB_ID=$(echo "$CREATE" | sed -n 's/.*"job_id":"\([^"]*\)".*/\1/p')
echo "job_id=$JOB_ID"

# 轮询；completed 增长时即可先展示已完成结果
curl -sS "$AGENT_URL/api/v1/jobs/$JOB_ID" -H "Authorization: Bearer $TOKEN"
```

业务后端在 `POST` 成功后保存 `job_id` 与用户/Agent 的映射；后续只向同一 Agent 发 `GET /api/v1/jobs/{job_id}`。前端轮询该业务后端接口，并按 `index` 更新对应行，避免重复追加。

## 7. 测试与已验证内容

```bash
make test                 # 已带 with_utls
make race                 # 已带 with_utls
make vet                  # 已带 with_utls
cd web && npm run build
make release VERSION=0.3.0
make release-verify VERSION=0.3.0
bash -n install.sh
# 手工执行时等价于：
# go test -tags with_utls ./...
# go test -tags with_utls -race ./internal/agent/ ./internal/bizdemo/ ./internal/probe/ ./internal/link/
# go vet -tags with_utls ./...
```

自动化测试覆盖：

- 混合有效 / 裸 `IP:端口` / 不支持协议的批量任务，序号对齐，有效节点继续。
- SOCKS5、VLESS（TCP、WS、WS+TLS）、VMess（TCP、WS、WS+TLS）真实代理连接；本地受控 sing-box 服务验证请求确实经过节点。
- 受控“TCP 可连但代理握手失败”用例；代理超时分类；无直连回退（测试网址命中次数为 0）。
- 默认并发 5、`concurrency=1` 串行且按输入顺序、`both` 每节点占一个名额、慢节点完成前可查询先完成结果、任务排队统计。
- API Bearer 鉴权、建单校验、结果脱敏、SQLite 重启中断恢复。
- 业务示例：选香港2后提交和查询都到香港2、跨用户读取返回 404、管理员按用户/Agent 筛选、运行中停用后旧任务完成、新任务 409、Agent 状态“未知 vs 零”。
- Agent 校验：/info 成功后仍校验 AGENT_ID；区分 401/404/5xx/超时/无法连接/标识不匹配/非法响应；验证失败的新 Agent 强制停用，修正 Token 后测试成功仍需手动启用。
- 安装闭环：安装命令不含 Token、`/downloads/` 公开只读且无目录索引/路径穿越、非管理员不可获取；systemd 临时 Linux 实测安装、重装保留 AGENT_ID/Token/SQLite、SHA256 失败/版本不符/启动失败均保留旧服务。
- 第三方 v1：应用 Key 哈希存储/轮换/撤销、`/capabilities` 需 Key、跨应用 404、限流、在途限制、幂等冲突、混合输入逐条失败、无健康 Agent 503、缺能力逐条报告、手动停用优先、巡检摘除/恢复、全局序号、多 Agent 总并发 10、并行子任务快组先可见、真实代理路径、Agent 查询故障与节点失败区分、重启有界收尾不重派。
- fail closed：无能力快照/JSON 无效/`dial_guard=false` 的 Agent 不会被第三方调度；原 `/api/v1/jobs` 仍按管理员选择正常转发。
- 新协议：SS/HTTP/HTTPS/Trojan/AnyTLS 本地受控 sing-box 服务端到端；Hysteria2/TUIC 解析与能力矩阵标 `unverified`；私网/回环目标默认拒绝。

实际执行结果与验收场景 1-5 的记录见 [`agents.md`](agents.md)。

## 8. 演示前端（React + Ant Design）

`web/` 是用 Vite 构建的 React 18 + antd 5 演示控制台，构建产物由 `nodecheck-bizdemo` 同源托管，因此不需要额外 CORS 配置：

```bash
cd web
npm install
npm run build       # 输出 web/dist
cd ..
./bin/nodecheck-bizdemo -listen 127.0.0.1:8790 -db data/biz.db -web web/dist
# 浏览器打开 http://127.0.0.1:8790
```

页面能力：

- **检测任务**：`Select` 选择已启用 Agent，`Input.TextArea` 批量输入完整链接，`Segmented` 选择 TCP/代理/both，`InputNumber` 设置并发；提交后自动打开任务详情并轮询进度。
- **我的任务**：`Table` 展示任务、检测服务器、模式、`Progress`、状态，刷新页面后从业务后端恢复；点击进入详情。
- **任务详情**：`Drawer` + `Descriptions` 展示任务信息，`Progress` 和成功/失败/待完成统计；结果 `Table` 以原始 `index` 为 `rowKey`，增量出现，区分 TCP、代理、超时、格式错误等结果；Agent 不可达时显示“最近一次同步”告警。
- **全部任务（管理员）**：任务表格，按用户和具体 Agent 筛选，可分页查看；详情与用户端一致。
- **Agent 管理（管理员）**：Agent 表格展示启用状态、当前可达性、最近检查结果、最近成功联系时间、运行/排队数；不可达时任务数显示“未知”（`null`，不是 0）；支持测试连接、新增/编辑、启用/停用。停用有二次确认并说明旧任务会继续运行。
- **安装闭环**：新增 Agent 后自动弹出安装/验证弹窗；已有 Agent 行内「安装」可再次获取命令。命令不含 Token，目标终端隐藏输入；验证失败区分原因并引导先安装再测试，验证通过但停用时提供手动启用按钮。
- **第三方应用**：管理员可新增应用、查看有效 Key 前缀/最近使用、设置每分钟请求与在途上限、轮换或撤销 Key、启停应用；创建/轮换时明文 Key 只显示一次并提供复制。
- 顶部“演示身份”切换 Alice / Bob / 管理员，仅用于模拟现有业务系统登录；正式接入必须替换为真实登录态和权限中间件。

开发模式：

```bash
cd web && npm run dev   # http://127.0.0.1:5173，已配置 /api 与 /health 代理到 8790
```

**迁入现有业务系统时**：复用现有 antd 主题、表单/表格封装和路由，把 `web/src/api.js` 中的 `X-User-Id` 演示头替换为现有会话凭证；任务归属校验仍由业务后端负责。前端构建与部署方式按现有系统规范执行。
