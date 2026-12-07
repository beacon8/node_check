# 第三方节点检测 API（v1）

本文档面向**第三方服务端**：调用方自己的后端持有 Bearer Key，代表其用户提交节点检测任务。浏览器/前端不应直接持有 Key，也不应直接调用本 API。

- 版本：`/api/v1`。v1 内新增字段保持向后兼容；破坏性变更会升到 `/api/v2`。
- 默认地址：`http://127.0.0.1:8790`（`nodecheck-bizdemo`）。
- 鉴权：`Authorization: Bearer <api_key>`。
- 所有时间均为 RFC3339 UTC。
- 节点只接受**完整分享链接**；裸 `IP:端口` 返回逐条 `invalid_link`。

## 1. 安全模型

| 项目 | 做法 |
| --- | --- |
| 应用 Key | 每个应用独立 Key，格式 `ncp_<key_id>_<secret>`；服务端只保存 `SHA-256` 哈希和前缀，明文只在创建/轮换响应中出现一次；`/capabilities` 也需要 Key |
| Agent 资格 | 只调度 `capabilities.dial_guard=true` 且有能力快照的 Agent；没有能力快照、JSON 无效或 `dial_guard=false` 的 Agent 一律不进入第三方池（fail closed） |
| Key 操作 | 管理员新增应用时签发；轮换会撤销旧 Key；撤销后立即 401 |
| 任务归属 | `GET /node-checks/{id}` 只允许创建该检查的应用读取；其他应用返回 404 |
| 限流 | 每应用每分钟请求上限，超出返回 `429 rate_limited` + `Retry-After` |
| 在途限制 | 每应用 queued/running 父任务上限，超出返回 `429 too_many_in_flight` |
| 幂等 | `Idempotency-Key` 在同一应用内唯一；相同 Key + 相同请求返回同一 `check_id`，不同请求返回 `409 idempotency_conflict` |
| 节点凭据 | 网关不把原始分享链接写入 SQLite；只在执行期间保存在内存。结果仅保存脱敏 `input`、入口和错误分类 |
| SSRF | Agent 在拨号前拒绝私网、回环、链路本地、云元数据、组播、保留/文档地址；DNS 解析后再次校验，并直接拨解析出的 IP，防止 DNS rebinding。`/info` 的 `capabilities.dial_guard` 反映实际运行配置：`-allow-private-targets` 会使其变为 false |
| 直连回退 | 代理检测的 sing-box 配置只有该节点 outbound，`route.final` 固定为它；代理失败不会回退直连 |
| 生产建议 | 网关放在内网或 TLS 反代后；Key 放调用方服务端 Secret 管理器；不要把 Key 写入前端、日志、截图或 Git |

> 演示环境的管理员接口仍用 `X-User-Id: admin` 模拟登录，只用于本仓库验收。接入现有业务系统时必须替换为真实管理员会话/权限中间件。

## 2. 能力矩阵

`GET /api/v1/capabilities` 需要应用 Bearer Key（按已确认设计，不公开），返回当前锁定的 sing-box 版本、默认并发、格式清单和验证状态。

状态说明：

- `verified`：已用受控服务或真实节点做端到端验证。
- `unverified`：解析/sing-box 配置已实现，但未端到端验证；不应对外宣称已完全支持。
- `tcp_not_applicable`：UDP 型协议，`mode=tcp` 无意义；请用 `proxy` 或 `both`。

当前锁定 sing-box `1.14.4` 的格式清单（实际响应以 `/capabilities` 为准）：

| 协议 | 变体 | 状态 | TCP 适用 | 说明 |
| --- | --- | --- | --- | --- |
| VLESS | `vless-tcp` / `vless-ws` / `vless-ws-tls` | verified | 是 | 本地受控 sing-box 服务端验证 |
| VLESS | `vless-reality` | verified | 是 | 真实 Reality 节点验证；构建需 `with_utls` |
| VLESS | `vless-grpc-httpupgrade` | unverified | 是 | 配置级支持，未端到端 |
| VMess | 旧 Base64 JSON / 新 URI（TCP/WS/WS+TLS） | verified | 是 | 本地受控服务端验证 |
| VMess | Reality / gRPC / HTTPUpgrade | unverified | 是 | 配置级支持，未端到端 |
| SOCKS5 | 无认证 / 用户名密码 | verified | 是 | `socks://` 同义 |
| Shadowsocks | SIP002 / 旧 Base64 / AEAD | verified | 是 | 插件写法返回 `invalid_link` |
| HTTP | HTTP CONNECT（可选 Basic 认证） | verified | 是 | 本地受控代理验证 |
| HTTPS | TLS 包裹的 HTTP CONNECT | verified | 是 | 本地受控自签 TLS 验证 |
| Trojan | TLS 直连 | verified | 是 | WS/gRPC/HTTPUpgrade 未端到端 |
| AnyTLS | `anytls://` | verified | 是 | 本地受控 sing-box 服务验证 |
| Hysteria2 | `hysteria2://` / `hy2://` | unverified | 否 | UDP/QUIC；代理链路待真实节点验证 |
| TUIC | `tuic://` | unverified | 否 | UDP/QUIC；代理链路待真实节点验证 |

未列出的协议返回 `unsupported_protocol`。未端到端验证的写法不要当作已验证能力对外宣传。

## 3. 创建检查

`POST /api/v1/node-checks`

请求头：

```http
Authorization: Bearer ncp_xxx_yyy
Content-Type: application/json
Idempotency-Key: optional-up-to-128-chars
```

请求体：

```json
{
  "nodes": [
    "socks5://user:pass@203.0.113.10:1080#HK-1",
    "vless://00000000-0000-0000-0000-000000000000@203.0.113.11:443?encryption=none&security=tls&type=ws&path=%2Fws#JP-1"
  ],
  "mode": "both",
  "concurrency": 10
}
```

- `nodes` 必填，字符串数组，最多 500 条。
- `mode` 可选：`tcp` / `proxy` / `both`，默认 `both`。
- `concurrency` 可选：**父任务总节点并发**，默认 `10`，允许 1-64；`both` 下每个节点仍只占一个名额。
- 单条和多条走同一接口；混合输入逐条解析，单条失败不影响其他节点。
- `202 Accepted` 返回：

```json
{
  "check_id": "chk_...",
  "status": "queued",
  "total": 2,
  "completed": 0,
  "created_at": "2026-12-08T06:00:00Z",
  "self": "/api/v1/node-checks/chk_..."
}
```

- 若解析失败、协议不支持、UDP 型协议在 `tcp` 模式、或没有任何健康 Agent 支持该协议，这些条目会直接作为逐条失败结果，`status` 仍可为 `completed`；整个请求不会因此失败。
- **无健康 Agent**：返回 `503 no_healthy_agent`。若已有健康 Agent 但没有一个支持某条节点的协议，则该条返回 `no_capable_agent`，其他节点继续。

幂等示例：

```bash
curl -sS -X POST "http://127.0.0.1:8790/api/v1/node-checks" \
  -H "Authorization: Bearer $PARTNER_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: partner-a-20261208-0001" \
  -d '{"nodes":["socks5://user:pass@203.0.113.10:1080#HK"],"mode":"both"}'
```

- 同 Key + 完全相同请求：返回同一 `check_id`（202）。
- 同 Key + 不同请求：`409 idempotency_conflict`。
- Key 只在同一应用内生效；不同应用可以使用相同字符串。

## 4. 查询详情

`GET /api/v1/node-checks/{check_id}`

```json
{
  "check_id": "chk_...",
  "app_id": "app_...",
  "app_name": "合作方 A",
  "status": "running",
  "mode": "both",
  "concurrency": 10,
  "total": 3,
  "completed": 2,
  "ok_items": 1,
  "failed_items": 1,
  "created_at": "2026-12-08T06:00:00Z",
  "started_at": "2026-12-08T06:00:00Z",
  "agents": [
    {"agent_id": "hk-1", "agent_name": "香港1", "region": "香港", "job_id": "job_..."}
  ],
  "results": [
    {
      "index": 1,
      "status": "completed",
      "protocol": "socks5",
      "server": "203.0.113.10",
      "port": 1080,
      "input": "socks5://***@203.0.113.10:1080",
      "ok": true,
      "tcp": {"ok": true, "latency_ms": 12},
      "proxy": {"ok": true, "latency_ms": 340, "cold_latency_ms": 1280, "reused_connection": true},
      "agent_id": "hk-1",
      "agent_name": "香港1",
      "region": "香港",
      "finished_at": "2026-12-08T06:00:01Z"
    },
    {
      "index": 2,
      "status": "completed",
      "protocol": "hysteria2",
      "ok": false,
      "error_code": "not_applicable",
      "error": "UDP 型协议不支持 TCP 检测；请使用 proxy 或 both",
      "finished_at": "2026-12-08T06:00:01Z"
    },
    {
      "index": 3,
      "status": "pending"
    }
  ]
}
```

关键点：

- `index` 始终是父任务原始输入序号（全局 1-based），与子任务局部序号解耦。
- `results` 包含全部输入条目：待执行为 `status=pending`，完成后为 `completed`。
- `completed` 是已完成条目数；`ok_items`/`failed_items` 是已完成条目中的成功/失败数。
- 结果中的 `input` 已脱敏；不返回 UUID、密码、密码参数、完整路径和查询参数。
- `agents` 返回本次检查使用过的 Agent 和地区；逐条结果也带 `agent_id/agent_name/region`。
- 任务归属只允许创建它的应用读取；跨应用统一返回 404。

## 5. 错误码

### 5.1 HTTP / 应用级

| HTTP | `code` | 含义 |
| --- | --- | --- |
| 401 | `unauthorized` | 缺少/错误/已撤销的 Bearer Key |
| 403 | `app_disabled` | 应用被管理员停用 |
| 404 | `check_not_found` | 检查不存在，或不属于当前应用 |
| 409 | `idempotency_conflict` | 同一 `Idempotency-Key` 对应不同请求 |
| 429 | `rate_limited` | 超过每分钟请求上限；看 `Retry-After` |
| 429 | `too_many_in_flight` | 应用 queued/running 父任务达到上限 |
| 503 | `no_healthy_agent` | 当前没有健康且启用的 Agent |
| 400 | `empty_nodes` / `too_many_nodes` / `invalid_mode` / `invalid_concurrency` / `invalid_idempotency_key` | 请求参数错误 |

### 5.2 逐条结果

| `error_code` | 含义 |
| --- | --- |
| `invalid_link` | 链接格式错误、缺字段、裸 IP:端口、传输方式不支持 |
| `unsupported_protocol` | 协议不在当前支持清单 |
| `tcp_failed` | TCP 连接失败 |
| `proxy_failed` | 代理握手/TLS/HTTP 失败 |
| `timeout` | TCP 或代理超时 |
| `blocked_target` | 入口是私网/回环/链路本地/元数据/保留地址，或 DNS 解析到这些地址 |
| `not_applicable` | UDP 型协议不支持 TCP 检测 |
| `no_capable_agent` | 没有健康 Agent 支持该协议/传输/安全组合 |
| `agent_unavailable` | 执行期间 Agent 池不可用 |
| `agent_unreachable` | Agent 接收任务后失联/查询失败（区别于节点自身失败） |
| `dispatch_uncertain` | 建单请求结果未知；为防重复检测，不向其他 Agent 重新派发 |
| `partner_interrupted` | 网关重启/停止导致未完成；不会自动重复派发 |
| `interrupted` | Agent 重启/停止导致未完成 |

## 6. 调度、并发与恢复

1. 网关只从“手动启用 + 最近一次 `/info`/`AGENT_ID`/能力校验成功”的 Agent 中选。
2. 请求默认父任务总节点并发 10；一批节点在一个波次内按随机起点轮转分配给有能力且未超过单机在途上限的 Agent。
3. 每个子任务以 `Idempotency-Key` 调用 Agent，网关在超时等不确定场景复用同一个键重试，避免重复检测。
4. 同一波次内并行观察各子任务；快组结果先落库可见，慢组不会阻塞查询。子任务轮询有界超时；超时/失联的子任务标记 `lost`，对应条目 `agent_unreachable`，**不会向其他 Agent 重新派发**。
5. Agent 健康巡检周期调用 `/info` 并核对 `AGENT_ID` 与能力；失败自动摘除，恢复后自动回池；管理员手动停用优先。`dial_guard=false` 或没有有效能力快照的 Agent 不会进入第三方池。
6. 网关启动时把上次未完成父任务标记 `interrupted`，未完成条目补 `partner_interrupted`，在途子任务标记 `lost`；不重放节点链接。
7. Agent 自身重启会把未完成子任务标记 `interrupted`，并补齐缺失序号。

## 7. 管理员 Key 操作

以下接口使用现有管理员会话。演示环境用 `X-User-Id: admin`；生产替换为真实管理员权限。

| Method | Path | 说明 |
| --- | --- | --- |
| GET | `/api/v1/admin/partner-apps` | 应用列表、Key 前缀、检查数、限流配置 |
| POST | `/api/v1/admin/partner-apps` | 新增应用并签发 Key；响应含一次性 `api_key` |
| PATCH | `/api/v1/admin/partner-apps/{id}` | 改名称/说明/启用/限流/在途上限 |
| POST | `/api/v1/admin/partner-apps/{id}/keys` | 轮换 Key：撤销旧 Key 并签发新 Key，`api_key` 只返回一次 |
| POST | `/api/v1/admin/partner-apps/{id}/revoke` | 撤销该应用全部有效 Key |
| GET | `/api/v1/admin/partner-checks` | 管理员查看全部第三方检查，可按 `app_id`/`status` 筛选 |
| GET | `/api/v1/admin/partner-checks/{id}` | 管理员查看任意检查详情 |

新增应用示例：

```bash
curl -sS -X POST "http://127.0.0.1:8790/api/v1/admin/partner-apps" \
  -H "X-User-Id: admin" -H "Content-Type: application/json" \
  -d '{"name":"合作方 A","rate_limit_per_minute":60,"max_in_flight":3}'
```

响应中的 `api_key` 只出现一次。前端“第三方应用”页提供新增、轮换、撤销、启停和一次性复制入口。

## 8. 公网暴露与网关隔离

第三方 API 应与演示管理接口**分开暴露**。推荐：

1. `nodecheck-bizdemo` 只监听 `127.0.0.1:8790`（或内网地址），不要直接绑定公网。
2. 公网只放行三个路由：
   - `GET /api/v1/capabilities`
   - `POST /api/v1/node-checks`
   - `GET /api/v1/node-checks/chk_<hex>`
3. `/api/v1/admin/*`、`/api/v1/jobs`、`/downloads/`、前端页面、`/health` 等全部返回 404。
4. 管理员通过 SSH 隧道/VPN 访问 8790，或使用独立内网入口。

仓库提供可直接改用的 nginx 示例：

- [`deploy/nginx-partner-api.conf`](../deploy/nginx-partner-api.conf)
- [`deploy/nginx-partner-proxy.conf`](../deploy/nginx-partner-proxy.conf)
- [`deploy/README.md`](../deploy/README.md)

示例用 `location =`/正则只匹配三个第三方路由，`location / { return 404; }` 兜底，不转发 `X-User-Id`。生产必须使用 TLS。

## 9. 与现有 `/api/v1/jobs` 的关系

- `/api/v1/jobs` 是现有业务/演示前端使用的接口，行为保持兼容。
- `/api/v1/node-checks` 是给第三方服务端的新版本化入口，带应用 Key、限流、在途限制、幂等、任务归属和跨 Agent 调度。
- 两者共享底层 Agent、SQLite 任务/结果和 sing-box 检测实现；第三方 API 不改变现有接口语义。
