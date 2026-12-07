# 代码索引（Understand Index）

> 人工维护的代码导航，目标是让后续 Agent/开发者在不读完全部代码的情况下快速定位改动点。
> 不依赖外部索引工具。最后核对：2026-12-08 05:40 CST。

## 1. 架构总览

```text
浏览器
  │  React 18 + Ant Design 5（web/，演示身份 X-User-Id）
  ▼
业务对接示例 / 第三方网关 bizdemo :8790 ── SQLite: data/biz.db
  │  Bearer Token（只存在业务后端）
  │  POST /api/v1/jobs、GET /api/v1/jobs/{id}、Agent 管理
  │  POST /api/v1/node-checks、GET /api/v1/node-checks/{id}（第三方应用 Key）
  ▼
Agent（每台服务器一个）:8787 / :8788 ── SQLite: data/agent-*.db
  │  进程内嵌 sing-box v1.14.4（不走外部 sing-box 进程）
  ▼
VLESS / VMess / SOCKS5 节点
  │
  ▼
测试网址 http://cp.cloudflare.com/generate_204
```

- 一个节点检测 = `link.Parse` → `probe.TCP` +/或 `probe.Proxy` → 结果落 SQLite。
- 每台 Agent 独立，业务后端保存“任务 → 用户 → Agent”映射；查询始终回到创建任务的 Agent。
- 第三方网关按父任务/子任务/全局序号落库，跨 Agent 调度；原始节点链接只在内存，不落库。
- DNS 默认 `223.5.5.5`，进程内缓存 5 分钟；入口解析为 IP 后仍保留原域名的 TLS/Reality SNI。
- 延迟口径：TCP 多次握手取最低；代理预热后同连接多次采样取最低热延迟，冷启动单独返回。

## 2. 文件索引

| 路径 | 职责 | 关键符号 |
| --- | --- | --- |
| `cmd/nodecheck-agent/main.go` | Agent 启动、flag/env、日志、信号处理 | `run`, `envOr`, `envInt` |
| `cmd/nodecheck-bizdemo/main.go` | 示例业务后端启动、种子用户、静态页托管 | `run` |
| `internal/link/link.go` | 协议识别、公共校验、脱敏入口 | `Parse`, `parseServerPort`, `buildRedacted`, `Node` |
| `internal/link/extra.go` | Shadowsocks/HTTP(S)/Trojan/AnyTLS/Hysteria2/TUIC 解析 | `parseShadowsocks`, `parseHTTP`, `parseTrojan`, `parseAnyTLS`, `parseHysteria2`, `parseTUIC` |
| `internal/capability/capability.go` | 协议能力矩阵、格式清单、`Supports` | `Snapshot`, `Formats`, `Supports`, `SingBoxVersion` |
| `internal/netguard/netguard.go` | SSRF 目标拒绝 | `CheckHost`, `CheckIPString`, `IsDisallowed` |
| `internal/link/vless.go` | VLESS 解析 | `parseVLESS` |
| `internal/link/vmess.go` | VMess 旧 Base64 JSON + 新 URI 解析 | `parseVMess`, `parseVMessURI`, `buildVMessNode` |
| `internal/link/socks.go` | SOCKS5 解析 | `parseSOCKS5` |
| `internal/link/outbound.go` | sing-box TLS / WS / gRPC / HTTPUpgrade 配置 | `buildTLS`, `buildWebsocket`, `normalizeTransportType` |
| `internal/link/sanitize.go` | 错误信息脱敏 | `Sanitize`, `SanitizeText` |
| `internal/probe/dns.go` | 自定义 DNS 解析与缓存 | `entryResolver`, `newEntryResolver`, `resolve` |
| `internal/probe/probe.go` | 检测结果模型、Checker 配置、TCP 检测、目标校验 | `CheckResult`, `Checker`, `NewWithOptions`, `TCP`, `resolveEntry` |
| `internal/probe/proxy.go` | sing-box 代理真连接、预热/采样/冷启动、outbound IP 改写 | `Proxy`, `rewriteOutboundServer` |
| `internal/probe/singbox.go` | 最小 sing-box registry 与按节点创建 box | `singboxBaseContext`, `newProxyBox` |
| `internal/agent/model.go` | Agent 任务/结果 JSON 模型 | `Job`, `Result`, `CheckDetail` |
| `internal/agent/manager.go` | 建单、任务队列、节点并发、结果收集 | `Manager`, `Submit`, `run`, `checkOne` |
| `internal/agent/store.go` | Agent SQLite 持久化/中断恢复 | `OpenStore`, `AppendResult`, `MarkInterrupted`, `ReconcileInterrupted` |
| `internal/agent/server.go` | Agent HTTP API、Bearer 鉴权、`/info` 能力、可选幂等键 | `Handler`, `handleCreateJob`, `handleGetJob`, `Serve` |
| `internal/bizdemo/model.go` | 业务/远端 DTO | `JobView`, `AgentView`, `RemoteJob` |
| `internal/bizdemo/store.go` | 业务 SQLite：用户、Agent、任务筛选 | `OpenStore`, `CreateJob`, `ListJobs`, `JobView` |
| `internal/bizdemo/client.go` | 调用 Agent API、/info+AGENT_ID 校验、失败分类 | `CreateJob`, `GetJob`, `Info`, `do`, `transportError`, `verifyHint` |
| `internal/bizdemo/partner_model.go` | 第三方应用/Key/父任务/子任务/结果模型 | `PartnerApp`, `PartnerCheckView`, `PartnerResult` |
| `internal/bizdemo/partner_auth.go` | 应用 Key 生成/校验、限流中间件 | `requirePartnerApp`, `generatePartnerToken`, `partnerRateLimiter` |
| `internal/bizdemo/partner_store.go` | 第三方表、健康 Agent 查询、启动收尾 | `CreatePartnerCheck`, `ListHealthyPartnerAgents`, `ReconcilePartnerChecks` |
| `internal/bizdemo/partner_engine.go` | 父/子任务调度、幂等派发、有界失联收尾 | `PartnerEngine`, `Submit`, `runCheck`, `assign`, `waitChild` |
| `internal/bizdemo/partner_server.go` | 第三方 v1 API、管理员 Key 接口、健康巡检 | `handlePartnerCreateCheck`, `handleAdminCreatePartnerApp`, `StartHealthMonitor` |
| `internal/bizdemo/server.go` | 业务 API、归属校验、管理员探测、安装命令、发行文件托管、路由挂载 | `handleCreateJob`, `handleGetJob`, `probeAgent`, `verifyAgent`, `handleAdminInstallAgent`, `handleDownloads`, `handleSPA` |
| `internal/testutil/socks.go` | 测试用 SOCKS5/黑洞/静默服务 | `StartSocks5`, `StartBlackhole`, `StartSilent` |
| `internal/testutil/singbox_proxy.go` | 测试用本地 sing-box VLESS/VMess 服务 | `StartLocalVLESS`, `StartLocalVMess` |
| `web/src/App.jsx` | 布局、演示身份、Tab、任务详情入口 | `AppContent`, `tabItems` |
| `web/src/components/CreateJobForm.jsx` | 用户检测表单 | `CreateJobForm` |
| `web/src/components/JobTable.jsx` | 用户/管理员任务列表、筛选、分页、轮询 | `JobTable` |
| `web/src/components/JobDetail.jsx` | 进度与逐条结果抽屉 | `JobDetail`, `CheckCell` |
| `web/src/components/AgentManagement.jsx` | Agent 管理、安装命令弹窗、测试连接、启停、编辑 | `AgentManagement`, `VerificationAlert`, `copyText` |
| `web/src/components/PartnerApps.jsx` | 第三方应用、Key 签发/轮换/撤销、限流配置 | `PartnerApps`, `ActiveKeyCell`, `copyText` |
| `web/src/api.js` | 同源 API 封装、`X-User-Id` 演示头 | `apiRequest`, `fetchHealth` |
| `web/src/constants.js` | 状态/错误码/模式/时间格式/Agent 校验失败文案 | `JOB_STATUS`, `ERROR_LABELS`, `VERIFY_FAILURES`, `verifyFailureMeta`, `formatTime` |
| `install.sh` | Linux systemd 安装/升级、校验、回滚 | `read_secret`, `validate_candidate`, `rollback` |
| `scripts/build-release.sh` | 固定版本双架构构建、SHA256SUMS | `sha256_of` |
| `.github/workflows/release.yml` | tag 触发测试/构建/发布 | `linux-agent` |
| `deploy/nginx-partner-api.conf` | 公网只放行三个第三方路由的 nginx 示例 | `location = /api/v1/capabilities` 等 |
| `deploy/nginx-partner-proxy.conf` | 第三方路由 proxy 头示例 | `Authorization` 转发 |
| `deploy/README.md` | 公网隔离、管理接口内网访问、验证命令 | — |

## 3. 端到端数据流

### 3.1 创建任务

1. 前端 `CreateJobForm` → `POST /api/v1/jobs`（`X-User-Id`）。
2. `bizdemo.handleCreateJob`：校验 Agent 存在且 `enabled=true`；读取 Token；15s 超时调用 Agent。
3. Agent `POST /api/v1/jobs` → `Manager.Submit`：
   - 校验模式、节点数、并发数；
   - 写 `jobs`（`queued`）；
   - 启动 goroutine，返回 `202 + job_id`。
4. `bizdemo` 保存 `jobs` 映射（业务 job id、user、agent_row_id、agent_job_id）。
5. 前端自动打开 `JobDetail`，开始轮询。

### 3.2 查询进度

1. 前端 `GET /api/v1/jobs/{id}`（业务 ID）。
2. `bizdemo.handleGetJob`：校验归属（非本人且非管理员 → 404）；取 `agent_job_id`；调用原 Agent。
3. Agent `Store.GetJob`：读 `jobs` + `results ORDER BY seq`，`completed=len(results)`。
4. 业务后端更新缓存摘要；Agent 不可达时返回 `stale=true` + `agent_error`。
5. 前端以 `index` 作为 rowKey，覆盖式渲染，不重复追加。

### 3.3 管理端 Agent 状态

`GET /api/v1/admin/agents` 对每个 Agent 并发调用 `/api/v1/info`（4s 超时）：

- 成功：更新 `last_check_at/last_check_ok/last_ok_at`，返回 `running_jobs/queued_jobs`；
- 失败：`reachable=false`、`jobs_known=false`、计数为 `null`（表示未知，不是 0）。

### 3.4 管理员新增/安装/验证/首次建单

```text
POST /api/v1/admin/agents
  ├─ 保存 agents（含 token，绝不回传）
  ├─ GET {api_url}/api/v1/info （Bearer token）
  │    ├─ 成功但 agent_id 不一致 → agent_id_mismatch
  │    ├─ 401/403 → unauthorized；404 → endpoint_not_found
  │    ├─ 网络/DNS/TLS/超时 → 对应 code
  │    └─ 失败：强制 enabled=false，仍返回 201 + verification
  └─ 前端自动弹出安装命令（GET /admin/agents/{id}/install）

GET /api/v1/admin/agents/{id}/install
  ├─ releaseDir/v<version>/install.sh 存在 → 本机 /downloads/v<version>
  └─ 或 -install-base-url（固定版本 Release URL）
       → command 不含 Token；目标终端 read -s 输入

安装成功后：POST /admin/agents/{id}/test
  → verification.ok=true，但 enabled 仍为 false
  → 管理员手动 POST /enabled {enabled:true}
  → 普通用户 GET /agents 才可选，POST /jobs 首次建单
```

### 3.5 第三方应用检查

```text
POST /api/v1/node-checks（Bearer ncp_...）
  ├─ requirePartnerApp：Key ID 查表 → SHA-256 常量时间比较 → 应用启用 → 每分钟限流
  ├─ PartnerEngine.Submit
  │    ├─ Idempotency-Key + request_hash：命中返回同一 check，冲突 409
  │    ├─ 在途父任务计数 ≤ app.max_in_flight，否则 429
  │    ├─ 健康 Agent 池为空 → 503 no_healthy_agent
  │    ├─ link.Parse 逐条：格式/协议/UDP-TCP/能力缺失 → 直接 completed 结果
  │    └─ 写 partner_checks + partner_items（pending），202 check_id
  └─ 后台 runCheck
       ├─ 波次内最多 concurrency（默认 10）个节点
       ├─ 打乱健康 Agent 顺序，按协议能力 + 单机在途上限轮转分配
       ├─ 每个 Agent 生成 partner_children + dispatch_key
       ├─ POST Agent /api/v1/jobs（Idempotency-Key=dispatch_key）
       └─ 并行轮询同一波次子任务 → 按局部 index 映射回全局 index → partner_items

GET /api/v1/node-checks/{id}
  ├─ 校验 check.app_id == 当前应用，否则 404
  └─ 读父任务 + 子任务 Agent/地区 + 全部序号结果
```

健康巡检：`StartHealthMonitor` 周期调用每个 Agent `/info`，核对 `AGENT_ID`，成功后写 `agent_capabilities`；失败 `MarkAgentContact(false)` 摘除。选择池只包含 `enabled=1 AND last_check_ok=1`，且能力快照有效、`dial_guard=true` 的 Agent；无快照/JSON 无效/`dial_guard=false`（旧 v0.2.0 或开了 `-allow-private-targets`）一律 fail closed。`dial_guard` 在 Agent `/info` 中由 `Checker.DialGuard()` 反映实际运行配置。

启动收尾：`ReconcilePartnerChecks` 把 queued/running 父任务标记 `interrupted`，未完成条目补 `partner_interrupted`，在途子任务标 `lost`；不重放原始链接，避免重复派发。

## 4. Agent 内部

### 4.1 任务队列与并发

- `Manager.sem`：全局同时执行任务数（`MAX_ACTIVE_JOBS`，默认 4），其余任务保持 `queued`。
- 单任务内：`workerCount = min(concurrency, total)`；`both` 在同一个 worker 内先 TCP 后代理，只占一个节点名额。
- 结果收集 goroutine 按完成顺序写 `seq`；查询按 `seq` 返回，所以先完成先可见。
- `Close` 取消上下文，等待运行中任务；未完成结果标记 `interrupted`。

关键位置：[manager.go:110](internal/agent/manager.go#L110)、[manager.go:157](internal/agent/manager.go#L157)、[manager.go:240](internal/agent/manager.go#L240)。

### 4.2 单节点检测

```text
checkOne
  ├─ link.Parse(index, raw)
  │    ├─ 格式/协议错误 → Result{error_code}
  │    └─ Node{Outbound, Server, Port, Redacted, ...}
  ├─ mode tcp      → Checker.TCP
  ├─ mode proxy    → Checker.Proxy
  └─ mode both     → Checker.TCP + Checker.Proxy
```

- TCP、代理检测都使用同一个 `Checker`，DNS 解析器带缓存。
- `toDetail` 把 `probe.CheckResult` 转成 API 的 `tcp/proxy` 子对象。

### 4.3 DNS 与延迟口径

- `entryResolver`：
  - 默认 DNS `223.5.5.5`（`-dns` / `AGENT_DNS` 可改；支持 `IP` 或 `IP:port`）；
  - 5 分钟进程内缓存，优先 IPv4；
  - 解析失败不缓存；TCP/代理最终失败时会 invalidate 该域名。
- TCP：[probe.go:150](internal/probe/probe.go#L150)
  - 先解析入口 → IP:port；
  - 连续握手 `samples` 次（默认 3），取最低；
  - DNS 时间不计入延迟。
- Proxy：[proxy.go:27](internal/probe/proxy.go#L27)
  - 入口解析后 `rewriteOutboundServer` 把 outbound server 改成 IP，TLS/Reality `ServerName` 保留原域名；
  - 第 1 次请求为预热（记录 `cold_latency_ms`）；
  - 随后同连接采样 `samples` 次，取最低 `latency_ms`；
  - `reused_connection` 表示最快样本是否复用连接。
- 代理成功要求：预热和至少一次采样都是 HTTP 200-399。
- 默认测试网址 `http://cp.cloudflare.com/generate_204`。

### 4.4 Agent SQLite

```sql
jobs(
  id TEXT PK, agent_id TEXT, mode TEXT, concurrency INT, total INT,
  status TEXT, created_at TEXT, started_at TEXT, finished_at TEXT
)
results(
  job_id TEXT, idx INT, seq INT, payload TEXT, finished_at TEXT,
  PRIMARY KEY(job_id, idx)
)
```

- `payload` 是整条 `Result` JSON（含脱敏 input、tcp/proxy）。
- `completed` 不存列，查询时 `COUNT(results)`。
- 启动时 `ReconcileInterrupted`：queued/running 任务标记 `interrupted`，缺失序号补 `interrupted` 结果。

## 5. 链接解析索引

| 协议 | 入口 | 说明 |
| --- | --- | --- |
| VLESS | `internal/link/vless.go:parseVLESS` | `uuid@host:port`；tls/reality、ws/grpc/httpupgrade、vision |
| VMess 旧 | `internal/link/vmess.go:parseVMess` | `vmess://<Base64(JSON)>` |
| VMess 新 | `internal/link/vmess.go:parseVMessURI` | `vmess://uuid@host:port?...`，与 VLESS 同风格 TLS/Reality |
| SOCKS5 | `internal/link/socks.go:parseSOCKS5` | `socks5://` / `socks://`，可选用户名密码 |

- 公共校验：`parseServerPort`、`parseURL`、`parseNodeUUID`。
- 所有解析结果生成 `option.Outbound`，Tag 固定 `proxy`。
- `Node.Raw` 只留在内存；结果只返回 `Redacted`（`scheme://***@host:port`）。

## 6. API 索引

### Agent（Bearer Token）

| Method | Path | Handler | 说明 |
| --- | --- | --- | --- |
| GET | `/api/v1/health` | `handleHealth` | 无鉴权存活检查 |
| GET | `/api/v1/info` | `handleInfo` | 版本、运行/排队、DNS、采样、限制 |
| POST | `/api/v1/jobs` | `handleCreateJob` | 202 + job_id，后台执行；可选 `Idempotency-Key` |
| GET | `/api/v1/jobs/{jobID}` | `handleGetJob` | 状态/进度/已完成结果 |

### 业务示例（`X-User-Id` 演示身份）

| Method | Path | 说明 |
| --- | --- | --- |
| GET | `/api/v1/agents` | 已启用 Agent（普通用户） |
| POST | `/api/v1/jobs` | 选 Agent、转发建单、保存映射 |
| GET | `/api/v1/jobs` | 当前用户任务（管理员可用 `user_id`） |
| GET | `/api/v1/jobs/{id}` | 归属校验 + 实时查询原 Agent |
| GET | `/api/v1/admin/jobs` | 管理员筛选 `user_id`/`agent_id` |
| GET/POST | `/api/v1/admin/agents` | 列表（实时探测）/新增 |
| PUT | `/api/v1/admin/agents/{id}` | 编辑显示名/地区/API/Token/启用 |
| POST | `/api/v1/admin/agents/{id}/test` | 测试并返回 `ok`、`code`、`message`、`hint`、`verification` |
| GET | `/api/v1/admin/agents/{id}/install` | 固定版本安装命令（不含 Token） |
| POST | `/api/v1/admin/agents/{id}/enabled` | 启用/停用 |
| GET | `/downloads/v<version>/*` | 公开只读发行文件；无目录列表/路径穿越 |
| GET | `/api/v1/admin/users` | 筛选用户选项 |
| GET | `/api/v1/capabilities` | 第三方能力矩阵（应用 Bearer Key） |
| POST | `/api/v1/node-checks` | 第三方创建检查（应用 Bearer Key） |
| GET | `/api/v1/node-checks/{checkID}` | 第三方查询详情（归属校验） |
| GET/POST | `/api/v1/admin/partner-apps` | 管理员列表/新增应用 + 一次性 Key |
| PATCH | `/api/v1/admin/partner-apps/{id}` | 管理员改应用/限流/在途/启用 |
| POST | `/api/v1/admin/partner-apps/{id}/keys` | 管理员轮换 Key |
| POST | `/api/v1/admin/partner-apps/{id}/revoke` | 管理员撤销全部 Key |
| GET | `/api/v1/admin/partner-checks` | 管理员查看全部第三方检查 |
| GET | `/api/v1/admin/partner-checks/{id}` | 管理员查看任意详情 |
| GET | `/` | React 构建产物 + SPA fallback |

## 7. 配置

Agent：

| Flag | Env | 默认 | 说明 |
| --- | --- | --- | --- |
| `-listen` | `AGENT_LISTEN` | `127.0.0.1:8787` | 监听 |
| `-agent-id` | `AGENT_ID` | 必填 | 稳定标识 |
| `-token` | `AGENT_TOKEN` | 必填 | Bearer |
| `-db` | `AGENT_DB` | `data/agent.db` | SQLite |
| `-test-url` | `AGENT_TEST_URL` | `http://cp.cloudflare.com/generate_204` | 目标 |
| `-tcp-timeout` | `AGENT_TCP_TIMEOUT` | `5s` | TCP 总超时 |
| `-proxy-timeout` | `AGENT_PROXY_TIMEOUT` | `15s` | 代理总超时 |
| `-dns` | `AGENT_DNS` | `223.5.5.5` | 入口 DNS |
| `-samples` | `AGENT_SAMPLES` | `3` | 采样次数（1-10） |
| `-default-concurrency` | `AGENT_DEFAULT_CONCURRENCY` | `5` | 默认并发 |
| `-max-concurrency` | `AGENT_MAX_CONCURRENCY` | `64` | 并发上限 |
| `-max-active-jobs` | `AGENT_MAX_ACTIVE_JOBS` | `4` | 同时执行任务数 |
| `-max-nodes` | `AGENT_MAX_NODES` | `500` | 单任务节点上限 |
| `-allow-private-targets` | `AGENT_ALLOW_PRIVATE_TARGETS` | `false` | 仅受控测试允许私网/回环目标 |

Bizdemo：`-listen`/`BIZ_LISTEN`（默认 8790）、`-db`/`BIZ_DB`、`-web`/`BIZ_WEB`（默认 `web/dist`）、`-release-dir`/`BIZ_RELEASE_DIR`（默认 `dist/release`）、`-install-base-url`/`BIZ_INSTALL_BASE_URL`（空则用本机 `/downloads/v<version>`）、`-install-listen`/`BIZ_INSTALL_LISTEN`（默认 `127.0.0.1:8787`）；第三方：`-partner-default-concurrency`（10）、`-partner-max-concurrency`（64）、`-partner-max-nodes`（500）、`-partner-per-agent-nodes`（10）、`-partner-health-interval`（30s）、`-partner-poll-interval`（500ms）、`-partner-child-timeout`（10m）、`-partner-allow-private-targets`（false，仅测试）、`-partner-allow-unsafe-test-agents`（false，仅测试）。

构建：`make build` 默认带 `-tags with_utls`（Reality 必需）；前端 `make build-web`；发行 `make release VERSION=0.2.0`，校验 `make release-verify VERSION=0.2.0`。

## 8. 前端索引

```text
App (ConfigProvider + AntApp)
 └─ AppContent
    ├─ Header：健康状态、演示身份 Select
    ├─ Tabs
    │   ├─ tasks：CreateJobForm + JobTable
    │   ├─ admin-jobs：JobTable(isAdmin)
    │   ├─ admin-agents：AgentManagement
    │   └─ admin-partner：PartnerApps（第三方应用/Key）
    └─ JobDetail Drawer（open/jobId/user）
```

- 状态：`user`（localStorage）、`activeKey`（hash）、`selectedJobId`、`refreshToken`。
- 轮询：任务列表 5s；详情在 `queued/running` 时 1.2s。
- AntD 组件：`Form/Select/Input/InputNumber/Segmented/Table/Progress/Tag/Drawer/Descriptions/Modal/Switch`。
- 结果 `Table` 的 `rowKey=index`；代理列显示 `latency_ms` + “冷 cold_latency_ms”。
- Agent 管理：新增后自动 `openInstall`；安装弹窗展示 `verification` 失败原因、命令复制、Token 隐藏输入说明、测试连接、手动启用；已有 Agent 行内「安装」。
- `apiRequest` 统一带 `X-User-Id`；生产需替换为真实会话。

## 9. 状态与错误码

- 任务：`queued` → `running` → `completed`，异常收尾 `interrupted`。
- Agent 结果顶层：`invalid_link`、`unsupported_protocol`、`tcp_failed`、`proxy_failed`、`timeout`、`interrupted`、`internal_error`。
- 业务错误：`agent_disabled`(409)、`agent_unreachable`(502)、`job_not_found`(404)、`unauthorized`(401)、`forbidden`(403)。
- 第三方：`rate_limited`(429)、`too_many_in_flight`(429)、`idempotency_conflict`(409)、`no_healthy_agent`(503)、`check_not_found`(404)、`app_disabled`(403)。
- 第三方逐条：`no_capable_agent`、`agent_unavailable`、`agent_unreachable`、`dispatch_uncertain`、`partner_interrupted`、`not_applicable`、`blocked_target`。

## 10. 测试索引

| 文件 | 覆盖 |
| --- | --- |
| `internal/link/link_test.go` | 三协议、VMess 两种格式、拒绝用例、脱敏 |
| `internal/probe/probe_test.go` | TCP/SOCKS/VLESS/VMess 真实连接、WS+TLS、黑洞、超时、无直连回退 |
| `internal/probe/dns_test.go` | 自定义 DNS、缓存、非法配置、SNI 保留 |
| `internal/probe/reality_utls_test.go` | `with_utls` 下 Reality box 可创建/启动 |
| `internal/agent/manager_test.go` | 并发 5、串行、增量、both 单名额、队列 |
| `internal/agent/api_test.go` | 鉴权、建单、校验、脱敏、重启恢复 |
| `internal/bizdemo/integration_test.go` | 选香港2、跨用户、筛选、停用、未知 vs 零 |
| `internal/bizdemo/partner_test.go` | Key 哈希/轮换/撤销、归属、限流/在途、幂等、混合逐条、并发10、摘除恢复、真实代理、失联收尾 |
| `internal/capability/capability_test.go` | 能力矩阵与格式清单 |
| `internal/netguard/netguard_test.go` | 私网/回环/元数据/保留地址拒绝 |
| `internal/bizdemo/install_test.go` | /info+AGENT_ID 失败分类、验证失败停用→手动启用→首单、安装命令不含 Token、下载/路径穿越 |
| `internal/bizdemo/static_test.go` | 前端静态托管/SPA fallback/鉴权、发行文件托管 |

## 11. 常见改动入口

- **加协议**：`internal/link` 新解析器 + `Parse` 分发 + `probe/singbox.go` 注册 outbound + 前端支持矩阵/README。
- **加结果字段**：`probe.CheckResult` → `agent.CheckDetail` + `toDetail` → `JobDetail` 展示。
- **改延迟口径**：`internal/probe/probe.go`（TCP）、`proxy.go`（代理）；同步 README “计时口径”。
- **改 DNS**：`-dns` 即可；解析器在 `internal/probe/dns.go`。
- **改并发/队列**：`ManagerOptions`、`Manager.run`、Agent flags。
- **改业务权限**：`internal/bizdemo/server.go` 的 `requireUser`、`handleGetJob`、`listJobs`。
- **迁前端**：`web/src` 可直接搬到现有 React+antd 工程；替换 `web/src/api.js` 的演示头。

## 12. 不变量与安全约束

1. 节点序号由 Agent 生成（1-based），前端不能自定义；结果按 `index` 对齐。
2. `results` 主键 `(job_id, idx)`，重复查询/重复写入不会产生重复结果。
3. `both` 下两项检测共用一个并发名额；任务失败释放名额。
4. 代理检测无 direct 兜底：box 中只有该节点 outbound，`route.final=proxy`。
5. 原始链接、UUID、密码不进入结果、日志或错误信息；只保留脱敏 input。
6. 停用 Agent 只拒绝新任务，不停止进程，也不影响已接收任务查询。
7. Agent 不可达时任务数必须是 `null + jobs_known=false`，不能当 0。
8. Agent Token 只由业务后端持有；前端只能看到业务 API。
9. Demo 的 `X-User-Id` 不是生产认证，迁入现有系统时必须替换。
10. 第三方 Key 只存 SHA-256 哈希；明文只在创建/轮换响应出现一次。
11. 第三方原始节点链接不入库；只保存脱敏结果和全局序号映射。
12. 健康池 = `enabled=1 AND last_check_ok=1`；手动停用优先，故障自动摘除，巡检恢复回池。
13. 子任务失败不向其他 Agent 重复派发；不确定接单复用同一幂等键，超时有界收尾。
14. 只调度 `dial_guard=true` 的 Agent；无能力快照或 JSON 无效也 fail closed。`dial_guard` 反映 `-allow-private-targets` 的实际运行配置。
15. 同一波次并行观察子任务，快组结果不被慢组阻塞。
16. 公网只暴露三个第三方路由；管理员/演示接口不经过公网反代。

## 13. 错误提示与 Understand 图谱

- 前端失败提示在 `web/src/constants.js`：`CHECK_FAILURES` 按 `tcp` / `proxy` 分组，`checkFailureMeta` 供单元格使用，`resultFailureMeta` 供结果行使用。
  - TCP：`timeout` → “入口超时”；`tcp_failed` → “TCP 连接失败”。
  - Proxy：`timeout` → “代理超时”；`proxy_failed` → “代理故障”。
  - 详细原因在 Tooltip；原始技术错误单独加“技术信息”。
- Understand Anything 输出：
  - `.ua/knowledge-graph.json`：288 节点、542 边、7 层、8 步导览。
  - `.ua/config.json`：输出语言 `zh`，`autoUpdate=false`。
  - `.ua/.understandignore`：排除 `bin/`、`data/`、`.ua/`、`web/node_modules/`、`web/dist/` 和 DB/pid。
  - 生成流程：`scan-project.mjs` → `extract-import-map.mjs` → `compute-batches.mjs` → `extract-structure.mjs` → 图组装 → `validateGraph`。
- 本地 dashboard：`http://127.0.0.1:5200/`（静态产物 + `.ua/knowledge-graph.json`）。外部 Google Fonts 在部分网络会阻塞页面，构建产物已移除该依赖。


## 14. 安装与发行索引

- `install.sh`
  - `read_secret`：优先 `/dev/tty`，无 TTY 回退 stdin；`read -s` 不回显。
  - `validate_candidate`：临时端口 + 临时 DB 启动候选二进制，校验 `/health`、`/info`、`AGENT_ID`、版本。
  - `rollback`：恢复 `/var/backups/nodecheck-agent/<时间戳>/` 下的 binary/env/unit，重启旧服务；数据目录不动。
  - 固定路径：`/opt/nodecheck-agent`、`/etc/nodecheck-agent/agent.env`、`/var/lib/nodecheck-agent/agent.db`、`/etc/systemd/system/nodecheck-agent.service`。
- `scripts/build-release.sh`
  - `VERSION` 必填，`GO_TAGS=with_utls`，`CGO_ENABLED=0`，`-trimpath -buildvcs=false`，`-X main.version`。
  - 产物：`dist/release/v<version>/`，含双架构 tar.gz、`install.sh`、`SHA256SUMS`、`version.txt`。
  - 发布版 `install.sh` 会注入 `DEFAULT_VERSION` 和 `DEFAULT_REPO`。
- `.github/workflows/release.yml`：`v*` tag → `go test -tags with_utls ./...` → build → `sha256sum -c` → `gh release create`。
- 已发布版本：`v0.2.0`，仓库 `beacon8/node_check`，Release `https://github.com/beacon8/node_check/releases/tag/v0.2.0`。
- 回滚手册见 README 的“回滚”小节；发行未完成时不得把本地 SHA 当作线上 Release 校验值。
