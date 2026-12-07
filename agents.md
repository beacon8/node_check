# 节点检测 Agent — 项目工作记录

> 本文件是后续开发 Agent 的唯一进度入口。开始任何工作前先读本文件，核对仓库实际状态，再接着上次进度做；不要凭记忆假定已完成。

- 最后更新：2026-12-08 CST
- 当前阶段：第三方检测 API 已进入 v0.3.0 发布验收，包含 v0.2.0 一键安装功能。
- 工作区：`node_check`（首次检查时为空目录，不是 Git 仓库，也没有已有业务系统代码）

## 一、项目目标

实现一个可部署在多台服务器上的节点检测 Agent，由现有业务系统调用，完成 VLESS / VMess / SOCKS5 分享链接的 TCP 连通性与代理真连接检测。Agent 只提供 API；用户页面、管理员页面、登录与权限全部保留在现有业务系统中，由业务后端持有 Agent 访问凭据。

## 二、已确认功能范围（首版，不做范围外功能）

### 部署与调用
- 同一 Agent 程序可分别部署在香港、日本、美国等服务器；同地区可多台（如香港1、香港2）。
- 每台 Agent 有独立且稳定的标识（配置项 `AGENT_ID`，如 `hk-2`）；显示名、地区由业务后端维护并可编辑。
- 业务后端选择具体服务器并直接请求该 Agent；提交、进度查询、结果读取都发往同一 Agent。
- Agent 访问凭据只由业务后端持有，Agent API 使用 Bearer Token 鉴权。
- 首版不做统一调度中心、Agent 网页、定时巡检、告警、带宽测速、远程重启/升级。

### 节点输入与检测
- 只接受完整分享链接，一次可提交多条。首版支持 VLESS、VMess、SOCKS5，按链接自动识别协议并校验该协议必需字段。
- 裸 `IP:端口` 必须返回格式错误。
- 批量中逐条返回格式错误 / 协议不支持原因，其余有效节点继续检测。
- `mode`：
  - `tcp`：从当前 Agent 向链接入口地址和端口建立 TCP 连接，记录成功与耗时。
  - `proxy`：用链接解析出的完整配置，通过 sing-box 建立代理连接，再经节点访问测试网址；失败禁止回退直连。
  - `both`：默认值，分别返回 TCP 和代理检测结果。
- `concurrency` 按节点数计，默认 `5`，正整数，`1` 为按输入顺序串行；`both` 下两项检测合占一个并发名额。所有检测有超时，单节点失败释放名额。
- 异步任务：建单立即返回 `job_id`，后台执行；按 `job_id` 查询状态、总数、已完成数和已完成逐条结果；结果带原始输入序号；重复查询不产生重复结果。
- 失败分类至少区分：链接格式错误、协议不支持、TCP 连接失败、代理请求失败、超时。日志/错误/查询结果不得回显包含密码或 UUID 的完整原始链接。

### 现有业务系统中的页面与权限（待联调）
- **前端硬性约束：必须使用 Ant Design。** React 项目使用 `antd`，Vue 项目使用 `ant-design-vue`；优先复用项目已有表单、表格和主题配置。所有页面集成在现有业务系统中，Agent 不提供网页。
- 普通用户：选择已启用检测服务器；提交节点列表；指定模式与并发数；查看自己的任务、进度和逐条结果；刷新后可继续查看。业务后端对列表/详情/进度/结果都校验任务归属。
- 管理员：
  - 查看全部任务与结果，按用户、具体 Agent（香港1 / 香港2 可分别筛选）筛选。
  - 新增/编辑 Agent：显示名、地区、API 地址、访问凭据；支持测试连接。
  - 查看启用状态、当前可达性、最近一次连接检查结果、最近成功联系时间、运行中/排队任务数；不可达时区分“任务数未知”与“任务数为零”。
  - 启用/停用 Agent：停用后拒绝新任务，已接收任务继续运行且可查询；停用不中断 Agent 进程。

### 验收场景（须记录实际结果）
1. 混合提交有效、格式错误、不支持协议，有效节点继续，结果对应原始序号。
2. 三种模式按定义工作；用“TCP 可连但代理请求失败”的受控用例区分两项；用受控代理验证请求确实经过节点。
3. 默认最多 5 个节点并发；`concurrency=1` 串行；慢节点不阻塞先完成结果的查询。
4. 选“香港2”后提交与查询都发往香港2；普通用户不能跨用户读取；管理员可按用户/Agent 筛选。
5. 运行中停用 Agent：旧任务继续并可查询，新任务被拒。

## 三、当前仓库范围与缺口

首次检查结果：工作区只有空目录，无现有业务系统、无前端工程、无 `AGENTS.md`。依据需求第 6 节边界：

- 本仓库先交付**可独立验证的 Agent API**（Go + SQLite）。
- 同时提供**精简业务后端对接示例**（Go + SQLite），仅用于验证转发、归属校验、管理员筛选和停用语义，不替代现有业务后台。
- 阶段 5 已按用户明确要求补充 `web/`：React 18 + Ant Design 5 的演示前端，由业务示例同源托管，用于直接验收用户页和管理页。
- 该前端是**参考/演示实现**，不代表已完成现有业务系统集成；真实登录、权限、路由、主题和部署仍需接入现有业务系统仓库（含前端工程与登录权限的仓库）。不得另起第二套业务后台。

## 四、实现决策

| 决策 | 原因 |
| --- | --- |
| Agent 使用 Go + `net/http` 标准库，SQLite 使用纯 Go 驱动 `modernc.org/sqlite` | 部署为单二进制、无 CGO，便于多服务器/跨平台构建 |
| 代理检测直接嵌入 sing-box（v1.14.4）库 | 只保留 vless/vmess/socks/direct 等必需 registry，避免调用外部进程；配置由链接解析结果生成 |
| 每个节点的代理检测创建独立 sing-box box，路由 final 固定为该节点 outbound | 节点间完全隔离；不配置 direct 兜底，结构上杜绝回退直连 |
| 任务与逐条结果落 SQLite，查询以数据库为准 | 支持增量查询、重复查询幂等；进程重启可识别中断任务 |
| Agent 有全局任务执行队列（`MAX_ACTIVE_JOBS`） | 管理员可看到“运行中/排队”；防止一次提交过多任务压垮服务器 |
| 建单接口中 `nodes` 为字符串数组，序号即数组下标+1 | 序号由 Agent 生成，业务前端不会传错；结果用序号对齐 |
| 业务对接示例用 `X-User-Id` 模拟已登录用户 | 仅示例；真实系统必须替换为现有登录/权限中间件，示例不实现登录 |
| 结果只返回脱敏输入、协议、入口 host:port 和错误分类 | 满足不回显密码/UUID，业务前端用序号定位原始输入 |
| 新增 Agent 后立即校验 `/api/v1/info` + `AGENT_ID`；失败强制保持停用 | 未安装/Token 错/标识错的 Agent 不应出现在用户可选列表；验证通过后仍由管理员手动启用，避免自动放开 |
| 安装命令由业务后端按固定版本和发行地址生成，Token 不在命令中 | 目标终端隐藏输入 Token，避免进入 shell history、日志或剪贴板；命令可安全复用 |
| Linux 发行只用固定版本，安装脚本先校验 SHA256/版本/临时自检，再停旧服务 | 任何校验失败都不触碰旧服务；启动/健康检查失败自动回滚二进制、env 和 unit，保留旧服务与数据 |
| 安装目录固定、数据目录独立（`/var/lib/nodecheck-agent`） | 重装/升级只替换二进制和配置，保留 `AGENT_ID`、Token、SQLite；权限收敛到 systemd 服务用户 |

## 五、进度

状态含义：**已实现** = 代码已落地；**已验证** = 有自动化或手工验证记录；**待联调** = 依赖仓库/环境尚未完成。未列出的验收项视为未开始。

| 模块 | 状态 | 说明 |
| --- | --- | --- |
| 项目工作记录 | 已实现 | 本文件 |
| Agent 链接解析（VLESS/VMess/SOCKS5） | 已验证 | 字段校验、脱敏、批量逐条错误；单测覆盖 |
| TCP / 代理检测（sing-box） | 已验证 | 本地受控 SOCKS5/VLESS/VMess，含 WS+TLS；真实 VLESS Reality、VMess URI 节点已成功；区分代理失败与超时；无直连回退 |
| 异步任务、并发、增量结果、SQLite | 已验证 | 默认 5 并发、串行 1、both 单名额、增量查询、排队统计、重启中断恢复 |
| Agent HTTP API + 鉴权 | 已验证 | Bearer 鉴权、202 建单、超时/404/400 语义 |
| 业务后端对接示例 | 已验证 | 转发、归属、管理员筛选、Agent 管理/测试/停用；仅示例 |
| 业务前端页面（Ant Design） | 已验证 | `web/` React 18 + antd 5 演示控制台，同源托管；用户页/管理页已浏览器实测。生产迁入现有前端仓库为待联调 |
| 管理员新增→安装→验证→首次建单 | 已验证 | 新增即校验 /info+AGENT_ID，失败停用并给安装命令；修正后测试成功仍需手动启用；Docker systemd Agent 实测首单 |
| Linux systemd 安装/发行 | 已验证（amd64/arm64 运行时 + v0.2.0 Release 真实下载） | `install.sh` 固定版本、SHA256、with_utls、受限权限、重装保留状态、校验/启动失败回滚；Release 已发布并双架构实测 |
| GitHub Release v0.2.0 | 已验证 | `beacon8/node_check` public；Actions 运行成功；真实下载资产 SHA256 全匹配；amd64/arm64 临时 Linux 从 Release URL 安装成功 |
| 登录与权限联调 | 待联调 | 示例用 `X-User-Id`；需接入现有业务系统 |
| 验收场景 1-5 | 已验证 | 自动化 + 真实二进制手工验证，详见下方记录 |
| README / 部署与调用说明 | 已实现 | `README.md` |
| 代码索引（Understand Index） | 已实现 | `CODE_INDEX.md`：架构、数据流、符号位置、API、测试、改动入口 |
| 代码可视化（Understand Anything） | 已验证 | `.ua/knowledge-graph.json`：288 节点、542 边、7 层、8 步导览；dashboard 已本地加载 |
| 第三方服务端 v1 API | 已验证 | 每应用 Key、限流、在途、幂等、归属、父/子任务/全局序号、跨 Agent 调度、管理员 Key 入口；capabilities 需 Key；fail closed + 并行子任务；自动化 + 前端构建 |
| 第三方公网隔离 | 已实现 | `deploy/` nginx 示例只放行三个路由；管理/演示接口走内网/SSH 隧道 |
| 扩展协议 | 已验证/部分未验证 | SS/HTTP/HTTPS/Trojan/AnyTLS 已受控端到端；Hysteria2/TUIC 仅解析/配置级，能力矩阵标 `unverified` |
| 拨号安全（SSRF/rebinding） | 已验证 | 私网/回环/链路本地/元数据/保留地址默认拒绝；DNS 解析后二次校验；受控测试显式放开 |
| 第三方调用文档 | 已实现 | `docs/partner-api.md`；README/CODE_INDEX 同步 |
| 管理端第三方应用入口 | 已验证 | `web/` 新增「第三方应用」Tab，Key 一次性展示/轮换/撤销/启停；`npm run build` 通过 |

## 六、工作记录

### 2026-12-08 仓库初始化与范围确认

- 完成：检查工作区（空目录、非 Git 仓库、无已有说明/业务代码）；确认按“只有 Agent 仓库”的边界执行；创建本工作记录，写入前端 Ant Design 约束、功能范围、验收项和实现决策。
- 关键文件：`agents.md`。
- 验证：人工确认工作区无既有文件，无需合并 `AGENTS.md`。
- 结果：完成。
- 剩余：Agent 代码、测试、业务对接示例、验收记录。
- 技术决定：sing-box v1.14.4（本机模块缓存已有，Go 1.26 兼容）；SQLite 选纯 Go 驱动；代理检测每节点独立 box，不配置 direct 兜底。

### 2026-12-08 阶段 1：链接解析层完成并验证

- 完成：实现 VLESS、VMess（Base64 JSON，含 URL-safe/无 padding）、SOCKS5（含用户名密码）解析与字段校验；裸 `IP:端口` 返回 `invalid_link`，未知协议返回 `unsupported_protocol`；输出脱敏 `input`，解析错误不回显原始链接/UUID/密码。
- 关键文件：`internal/link/link.go`、`errors.go`、`vless.go`、`vmess.go`、`socks.go`、`outbound.go`、`sanitize.go`。
- 验证：`go test ./internal/link/ -v`。覆盖 VLESS tcp/ws/reality、VMess ws、SOCKS5 认证、15 组拒绝用例、错误脱敏。
- 实际结果：全部通过。VLESS Reality 只验证解析与配置映射，未接公网节点；grpc/httpupgrade 只验证解析，未端到端验证。
- 剩余：代理检测层。
- 技术决定：链接解析结果直接生成 `option.Outbound`，避免业务层重复映射；原始链接只保留在内存结构 `Raw`，不进入 JSON/日志。

### 2026-12-08 阶段 2：TCP / 代理检测层完成并验证

- 完成：实现 TCP 握手检测；代理检测为每个节点创建独立 sing-box box（最小 registry），通过其 outbound 建立真实连接并请求测试网址；不配置 direct 兜底；统一 `tcp_failed` / `proxy_failed` / `timeout` 分类并脱敏错误。
- 关键文件：`internal/probe/probe.go`、`proxy.go`、`singbox.go`、`internal/testutil/socks.go`、`singbox_proxy.go`。
- 验证：`go test ./internal/probe/ -v`。本地受控 SOCKS5（含认证）、VLESS（TCP/WS/WS+TLS）、VMess（TCP/WS/WS+TLS）真实连接；blackhole 用例验证 TCP 成功但代理失败；silent 用例验证代理超时；无直连回退用例断言测试网址未被直接访问。
- 实际结果：全部通过。TLS 使用测试自签证书 + `allowInsecure`，验证了 TLS/SNI 与 WS 链路；Reality 未做端到端。
- 剩余：Agent 任务/API。
- 技术决定：代理成功条件为 HTTP 200-399；代理延迟从发起请求计到响应头；sing-box 配置初始化不计入延迟但受整体超时约束；检查器抽象为 `NodeChecker` 接口便于注入假实现。

### 2026-12-08 阶段 3：Agent 异步任务、SQLite、API 完成并验证

- 完成：实现建单 202 + `job_id`、后台队列（`MAX_ACTIVE_JOBS`）、节点并发（默认 5，`both` 单名额）、增量结果、SQLite 任务/结果持久化、重复查询幂等、重启中断恢复、Bearer 鉴权、`/health`、`/info`、`POST /jobs`、`GET /jobs/{id}`。
- 关键文件：`internal/agent/model.go`、`store.go`、`manager.go`、`server.go`、`cmd/nodecheck-agent/main.go`。
- 验证：`go test ./internal/agent/ -v`。覆盖默认并发上限 5、`concurrency=1` 串行且按输入序、慢节点完成前查询到 2/3 结果、both 单名额、混合错误序号对齐、排队统计、API 鉴权/校验/404、凭据脱敏、重启中断补结果。
- 实际结果：全部通过；`go test -race ./internal/agent/` 通过。
- 剩余：业务对接示例。
- 技术决定：结果按完成顺序写入并返回，前端用 `index` 对齐；SQLite 单连接串行写入；`nodes` 使用字符串数组，序号由 Agent 生成；解析失败也占一条结果，保证 `completed` 最终等于 `total`。

### 2026-12-08 阶段 4：业务后端对接示例完成并验证

- 完成：实现示例业务后端（Go + SQLite）：用户/管理员模拟鉴权、已启用 Agent 列表、建单转发与映射保存、任务归属校验、管理员按用户/Agent 筛选、Agent 新增/编辑/测试连接/启停、可达性与运行/排队统计（未知用 null + `jobs_known=false`）。
- 关键文件：`internal/bizdemo/model.go`、`store.go`、`client.go`、`server.go`、`cmd/nodecheck-bizdemo/main.go`。
- 验证：`go test ./internal/bizdemo/ -v`。用两个真实 Agent API + 本地 SOCKS 节点验证：选香港2只向香港2建单/查询；跨用户读取 404；管理员筛选；运行中停用后新任务 409、旧任务完成；失联 Agent 与空闲 Agent 的“未知 vs 零”；测试连接；显示名/地区编辑；凭据不出现在响应。
- 实际结果：全部通过；`go test -race ./internal/bizdemo/` 通过。
- 剩余：业务页面、登录和权限联调。
- 技术决定：示例只用于对接验收，不替代现有后台；`X-User-Id` 仅为演示登录，生产必须替换；管理端 Agent 列表按请求实时探测 `/info`（非定时巡检），失败时计数为 null。

### 2026-12-08 真实二进制手工验收与文档

- 完成：构建 `bin/nodecheck-agent`、`bin/nodecheck-bizdemo`；用本地受控 HTTP 源站 + SOCKS5 代理 + 两台 Agent（hk-1/hk-2）+ 示例后端跑通建单、增量查询、结果、权限、筛选、停用；编写 README（启动、配置、链接支持、API、错误码、最小调用示例、前端接入清单）。
- 关键文件：`README.md`、`Makefile`、`.gitignore`、`cmd/*/main.go`。
- 验证：
  - `go test ./...`：`agent`、`bizdemo`、`link`、`probe` 全部 ok。
  - `go test -race ./internal/agent/ ./internal/bizdemo/ ./internal/probe/`：全部 ok。
  - `go vet ./...`：无输出。
  - 手工 API：混合任务返回 `index=2 invalid_link`、`index=3 unsupported_protocol`，有效节点继续并成功；`both` 对同一节点返回 TCP 成功 + 代理成功；对“接受 TCP 后立即关闭”的端口返回 TCP 成功 + `proxy_failed`；慢节点任务在 0.5s 时 `completed=2/3`、随后完成 3/3；默认并发响应为 5。
  - 手工业务流：管理员创建香港1/香港2；用户选香港2建单，SQLite 核对任务只落在 hk-2；Bob 读 Alice 任务返回 404；管理员按用户筛选；停用香港2 后新任务 409、旧任务仍可查询；失联 Agent 的 `running_jobs/queued_jobs` 为 null 且 `jobs_known=false`，空闲 Agent 为 0/0。
- 实际结果：通过。手工验证中曾出现一次本地 Python SOCKS mock 半关闭导致的误报 `proxy_failed`；修正 mock 关闭时序后复测成功，Go 受控代理的自动化用例无此问题，确认不是 Agent 缺陷。
- 剩余：业务前端页面、真实登录/权限、生产 Agent 部署与真实公网节点抽验。
- 技术决定/限制：未实现定时巡检、告警、带宽、远程启停；未做任务历史清理；示例 Token 明文存储；VLESS Reality 与 grpc/httpupgrade 仍为解析级支持。

### 2026-12-08 本地演示环境启动

- 完成：为便于查看，使用 `data/` 下全新 SQLite 启动 hk-1（127.0.0.1:8787）、hk-2（127.0.0.1:8788）和业务示例（127.0.0.1:8790）；启动本地受控 SOCKS5 演示节点（127.0.0.1:19080，仅本机），并在示例业务库注册两台 Agent。
- 验证：两台 Agent `/health` 正常；业务管理端测试连接成功、均可达且运行/排队为 0；示例任务在 hk-2 上代理成功，在 hk-1 上混合任务正确返回格式错误/协议不支持并继续检测有效节点。
- 关键文件：无代码变更；运行数据 `data/`，日志 `data/logs/`。
- 结果：演示环境运行中。示例业务任务 ID：`bj_f5ddee0f-43a4-4163-b16a-8c5736aa025b`（hk-1 混合）、`bj_de59373f-9905-43c5-a8db-14568d9b0458`（hk-2 成功）。
- 剩余：该环境仅本机监听，Token 为演示值；正式部署仍需更换 Token、配置 TLS/内网访问，并完成业务前端接入。

### 2026-12-08 阶段 5：React + Ant Design 演示前端

- 背景：用户明确要求补前端。工作区无现有业务前端，无法判断 React/Vue；按前端硬性约束选择 React 18 + Ant Design 5（`antd`），先做可直接运行的参考实现。
- 完成：实现用户检测页（服务器选择、批量链接、模式、并发、提交）、任务列表（进度/状态/刷新恢复）、任务详情抽屉（轮询、增量结果、TCP/代理/超时/格式错误、stale 提示）；管理员全部任务页（按用户/Agent 筛选、分页）、Agent 管理页（可达性、最近检查、最近成功联系、运行/排队未知 vs 零、测试连接、新增/编辑、启用停用二次确认）；演示身份切换 Alice/Bob/管理员。
- 关键文件：`web/package.json`、`web/vite.config.js`、`web/src/App.jsx`、`web/src/api.js`、`web/src/constants.js`、`web/src/components/CreateJobForm.jsx`、`JobTable.jsx`、`JobDetail.jsx`、`AgentManagement.jsx`、`web/src/styles.css`；`internal/bizdemo/server.go`（`-web` 静态托管与 SPA fallback）、`cmd/nodecheck-bizdemo/main.go`、`internal/bizdemo/static_test.go`；`Makefile`、`.gitignore`、`README.md`。
- 验证：
  - `cd web && npm install && npm run build`：构建成功。
  - `go test ./internal/bizdemo/ -run TestFrontend -v`：静态托管、assets 缓存、SPA fallback、缺失资源 404、API 仍需鉴权全部通过。
  - ego-browser 实测：桌面/窄屏首屏正常；表单选择香港2并提交后自动打开详情，代理检测成功显示 `0 ms / 332 ms`；管理员切换后出现“全部任务/Agent 管理”；Agent 列表显示可达、运行 0、排队 0、最近检查/最近成功时间；测试连接提示“连接成功：运行 0，排队 0”；新增 Agent 弹窗字段完整；注入 console 捕获未发现 error/warn。
  - 修复：管理员“检测任务”只显示自己创建的任务（全部任务页才展示所有）；切换标签回到顶部；支持 hash 深链；模式分段标签不再截断；Agent API 地址完整展示。
- 实际结果：前端可用，满足 Ant Design 约束；`http://127.0.0.1:8790` 可直接访问。
- 剩余：迁入现有业务系统前端仓库，替换 `X-User-Id` 演示身份为真实登录/权限；生产由现有系统构建与部署。
- 技术决定：前端为参考/演示实现，放在 `web/`，不代替现有业务系统；由 bizdemo 同源托管以简化演示，生产可改由现有 Web 容器托管；轮询详情按 `index` 作为 `rowKey`，避免重复追加。

### 2026-12-08 修复 Reality uTLS 构建并验证真实节点

- 问题：用户提交 VLESS Reality 链接时，Agent 返回 `uTLS, which is required by reality is not included in this build`。原因是 sing-box 的 Reality 客户端依赖 `with_utls` 构建标签，而初始二进制未带该标签。
- 完成：所有 Makefile 构建/测试/竞态/vet 默认增加 `GO_TAGS=with_utls`；新增 `internal/probe/reality_utls_test.go`（带 `//go:build with_utls`）验证 Reality outbound 可创建并启动；README 明确 Reality 必须用 `make build` 构建。
- 关键文件：`Makefile`、`README.md`、`internal/probe/reality_utls_test.go`。
- 验证：`make build` 成功；`go test -tags with_utls ./internal/probe/ -run TestReality -v` 通过；重启两台 Agent 后，用户提供的 2 条真实 VLESS Reality 节点均 `tcp.ok=true`、`proxy.ok=true`（代理 1.2-1.7s），同时提供的旧格式 VMess 节点也成功（TCP 79ms / 代理 676ms）。
- 实际结果：Reality 回退问题修复；二进制已带 uTLS。
- 剩余：其他 Reality 服务端变体仍需真实节点抽验。
- 技术决定：将 `with_utls` 设为默认构建标签，避免部署时漏带标签导致 Reality 运行期失败。

### 2026-12-08 支持 VMess 新 URI 格式并验证

- 问题：用户提交 `vmess://<uuid>@<host>:<port>?packetEncoding=xudp#备注`，旧解析器只支持 `vmess://<Base64(JSON)>`，将其判为格式错误。
- 完成：`parseVMess` 自动识别两种格式：Base64 JSON 与 `uuid@host:port` URI；两者共用 `buildVMessNode`，避免行为分叉。URI 格式支持 `type/network`、`security=tls/reality`、`sni/fp/alpn/allowInsecure/pbk/sid`、`host/path`、`serviceName`、`encryption`、`aid`、`packetEncoding`（空/xudp/packetaddr）。
- 关键文件：`internal/link/vmess.go`、`internal/link/link_test.go`、`internal/probe/probe_test.go`。
- 验证：`go test -tags with_utls ./internal/link/`、`go test -tags with_utls ./internal/probe/ -run TestVMessURI -v` 全部通过；本地受控 VMess 服务端验证新 URI 的 TCP 与 WS 代理连接；重启 Agent 后用户提供的真实 VMess URI 节点检测成功（TCP 82ms / 代理 671ms）。
- 实际结果：新旧两种 VMess 链接均可用，结果脱敏。
- 剩余：VMess Reality 仅做解析/配置验证，未接真实节点；grpc/httpupgrade 仍未端到端验证。
- 技术决定：新 URI 与旧 Base64 统一到同一构建函数；`@` 作为 URI 格式判别（Base64 字母表不含 `@`）。

### 2026-12-08 延迟测试接口切换为 cp.cloudflare.com

- 背景：用户反馈 VLESS Reality 节点 TCP 87ms、代理延迟 1900ms 左右，要求把延迟测试接口改为 cp.cloudflare.com。
- 完成：`probe.DefaultTestURL` 从 `https://www.gstatic.com/generate_204` 改为 `http://cp.cloudflare.com/generate_204`；前端详情补充“TCP 入口握手 vs 代理冷连接完整请求”的口径说明；README 同步默认值与计时说明。
- 关键文件：`internal/probe/proxy.go`、`web/src/components/JobDetail.jsx`、`README.md`。
- 验证：临时 Agent 对比同一节点 3 次：Cloudflare HTTP 1382/1412/1632ms，Cloudflare HTTPS 1845/1924/1973ms，原 gstatic HTTPS 1910/1666/2026ms；切默认后正式 Agent 实测 1478/1520/1758ms，均成功。TCP 入口仍约 80-100ms。
- 实际结果：默认接口已切换，代理延迟平均下降约 300-500ms；剩余耗时来自 Reality/TLS 握手、节点出口访问目标和冷连接开销，非 Agent 本地问题。
- 剩余：如需进一步拆分“代理连接建立耗时”和“目标 TTFB”，需要扩展结果结构；当前未改 API。
- 技术决定：默认使用 HTTP 204 减少目标 TLS 干扰；测试网址仍可通过 `-test-url` / `AGENT_TEST_URL` 覆盖。

### 2026-12-08 代理延迟改为热连接口径并保留冷启动耗时

- 背景：用户用 V2RayN 测同一 Reality 节点约 200ms，而 Agent 显示 1300-1700ms。诊断发现：V2RayN 是复用已建立连接的热连接延迟；Agent 之前每次检测都统计冷连接首个请求，包含 Reality/TLS 握手（约 400-680ms）和节点出口连接目标（约 900ms）。同节点同连接第 2/3 次请求实测 255-270ms，与用户预期一致。
- 完成：代理检测先发一次预热请求建立连接，再计时同一连接复用的第二次请求；`latency_ms` 改为热连接延迟，新增 `cold_latency_ms`（首次完整请求）和 `reused_connection`；预热失败或计时请求失败仍按原错误分类；前端代理列显示热延迟并附“冷 xxx ms”，详情补充口径说明；README/API 示例同步。
- 关键文件：`internal/probe/proxy.go`、`internal/probe/probe.go`、`internal/agent/model.go`、`internal/agent/manager.go`、`web/src/components/JobDetail.jsx`、`README.md`。
- 验证：`make test` 通过；本地 SOCKS 测试断言计时请求复用连接；真实 Reality 节点实测 TCP 117ms、热连接 326ms、冷启动 1597ms、`reused_connection=true`，与 V2RayN 200+ms 同一量级。
- 实际结果：代理延迟现在与 V2RayN/Clash 热连接口径对齐；冷启动成本仍可查，不再掩盖首次握手/建连耗时。
- 剩余：不同客户端对“延迟”的定义仍可能不同；UI/README 已明确本系统口径。若需要“纯握手延迟”或“目标 TTFB”指标，可再扩展结果字段。

### 2026-12-08 TCP 延迟核查（ping vs Agent）

- 背景：用户反馈 Agent TCP 约 130ms，询问为什么不接近 ping。
- 验证：对 `as.tkzzip.com` 执行 ping，6 包 0 丢包，min/avg/max = 25.6/27.0/33.3ms；系统解析为 47.238.168.9（`dig` 另返回 36.212.31.82，两地址直连均在 26-34ms）。同一节点用 Agent TCP 模式连续测 5 次：27 / 87 / 30 / 34 / 28ms，其中一次 87ms 为线路抖动。
- 结论：Agent TCP 正常值与 ping 基本一致；此前 117-130ms 包含首次 DNS 解析（Go 冷启动查询约 65ms）和偶发网络抖动，不是固定开销。TCP 计时包含入口域名解析，README/前端已注明；未改代码。
- 关键文件：`README.md`、`web/src/components/JobDetail.jsx`。
- 实际结果：当前 TCP 延迟约 27-34ms，与 ICMP 27ms 对齐；偶发单次偏高属正常网络波动。

### 2026-12-08 默认 DNS 改为 223.5.5.5，延迟多次采样取最低

- 背景：用户希望 Agent 检测默认使用 `223.5.5.5`，并让首次检测更稳定、按最低延迟上报。
- 完成：
  - 新增 `-dns` / `AGENT_DNS`，默认 `223.5.5.5`；支持 `IP` 或 `IP:port`。入口域名用该 DNS 解析，进程内缓存 5 分钟；解析不计入延迟。
  - TCP 检查改为先解析入口到 IP，再连续握手多次（默认 3 次）取最低；失败后清除该域名缓存。
  - 代理检查同样先解析入口并改写 sing-box outbound 的 server 为 IP（保留 TLS/Reality SNI 原文），预热后在同一连接上采样 3 次取最低热延迟；同时保留 `cold_latency_ms`。
  - 新增 `-samples` / `AGENT_SAMPLES`（默认 3，最大 10）；`/api/v1/info` 返回 `dns_server` 和 `samples`。
- 关键文件：`internal/probe/dns.go`、`probe.go`、`proxy.go`、`internal/probe/dns_test.go`、`internal/agent/manager.go`、`server.go`、`cmd/nodecheck-agent/main.go`、`README.md`、`web/src/components/JobDetail.jsx`。
- 验证：
  - 本地最小 UDP DNS 服务端测试：自定义 DNS 能解析并命中 5 分钟缓存；非法 DNS 配置被拒绝；入口改写 IP 后 TLS SNI 保持原域名。
  - 重启后 `/api/v1/info`：`dns_server=223.5.5.5`、`samples=3`。
  - 真实 Reality 节点连续两次：TCP 25/29ms，代理热延迟 259/270ms（冷启动 1324/1561ms，`reused_connection=true`）。
- 实际结果：首次检测也稳定在 TCP 约 25-29ms；代理按热连接最低值上报，与 V2RayN 200 多 ms 同一量级；冷启动另列。
- 剩余：DNS 缓存目前固定 5 分钟，不支持按 TTL 动态调整；多 A 记录时选择首个 IPv4，未做失败切换。
- 技术决定：先解析再计时，DNS 成本不计入延迟；解析后改写 outbound server 为 IP，避免 sing-box 回落到系统 DNS；TLS ServerName 保持原域名。

### 2026-12-08 更新工作记录并建立代码索引

- 完成：复核当前实现（默认 DNS 223.5.5.5、5 分钟缓存、3 次采样取最低、热/冷代理延迟口径），把最新状态写回本记录；新增 `CODE_INDEX.md` 作为人工维护的代码索引，覆盖架构图、目录职责、建单/查询/管理端数据流、Agent 任务队列、DNS/延迟管线、SQLite 表、API、配置、前端组件、测试和常见改动入口。
- 关键文件：`CODE_INDEX.md`、`README.md`、`agents.md`。
- 验证：核对文件列表与关键函数行号；删除遗留的临时诊断测试 `internal/probe/diag_temp_test.go`；`make test`、`make race` 仍通过。
- 实际结果：后续开发可按 `CODE_INDEX.md` 定位改动点；工作记录与当前代码/默认值一致（DNS 223.5.5.5、samples=3、测试网址 cp.cloudflare.com、热连接最低延迟）。
- 剩余：代码索引为人工维护，新增/调整模块时需同步更新；未安装外部 Understand/静态索引工具，因此不生成二进制索引文件。

### 2026-12-08 细化检测失败提示 + 运行 Understand Anything 代码图谱

- 背景：用户要求 TCP/代理失败时不要只显示笼统的“失败/超时”，要区分“入口超时、TCP 连接失败、代理超时、代理故障”；同时要求真正运行本机的 Understand Anything Skill，而不是只写 Markdown 索引。
- 完成：
  - 前端新增 `CHECK_FAILURES` / `checkFailureMeta` / `resultFailureMeta`：TCP 超时显示“入口超时”，TCP 失败显示“TCP 连接失败”；代理超时显示“代理超时”，代理失败显示“代理故障”。Tooltip 给出常见原因，技术信息单独展示；结果表“结果/说明”列也改为具体提示，不再只显示原始英文错误。
  - 使用 `~/.understand-anything/repo/understand-anything-plugin/skills/understand` 跑扫描、分批、结构提取和图组装：49 个项目文件、5 个批次，生成 `.ua/knowledge-graph.json`（288 节点、542 边、7 层、8 步导览），并通过 core `validateGraph` 校验。
  - 本地启动 Understand dashboard：`http://127.0.0.1:5200/`；修复了 Google Fonts 阻塞导致页面空白的问题（本地 dashboard 构建产物移除外部字体链接）。
- 关键文件：`web/src/constants.js`、`web/src/components/JobDetail.jsx`、`.ua/knowledge-graph.json`、`.ua/config.json`、`.ua/.understandignore`、`agents.md`。
- 验证：
  - `cd web && npm run build` 成功。
  - 构造真实失败任务：`socks5://192.0.2.1:1080` 返回 TCP `timeout`，页面显示“入口超时”及原因；`socks5://127.0.0.1:19099`（TCP 接受后断开）返回 `proxy_failed`，页面显示“代理故障”及原因；原始技术错误放入 Tooltip。
  - Understand dashboard 成功加载本项目图谱，显示 7 层、项目概览、导览；graph schema 校验 `success=true`。
- 实际结果：失败提示已从“一个笼统标签”变为可区分的入口/代理原因；Understand Anything 代码图谱和 dashboard 可用。
- 剩余：图谱节点摘要是基于结构提取 + 本地归纳生成的，不是逐文件 LLM 深度摘要；`.ua/tmp`、`.ua/intermediate` 为中间产物，可按需清理；dashboard 目前用本地静态服务，dev server 受外部字体阻塞影响。
- 技术决定：失败提示按 `tcp/proxy` 分组，优先展示更靠近入口的错误；Understand 数据目录使用 `.ua/`，不生成旧版 `.understand-anything/`。


### 2026-12-08 阶段 6：管理员安装闭环、Linux systemd 发行与回滚

- 背景：阶段 5 后管理员新增 Agent 仍要手工部署；用户要求补齐“新增成功后或已有 Agent 可复制一键安装命令、目标终端隐藏输入 Token；后端验证 /info 与 AGENT_ID、区分失败原因、引导手动启用；Linux systemd amd64/arm64 固定版本安装与发行”。
- 完成：
  - 业务后端 `internal/bizdemo/client.go`：`Info` 除 `/info` 外核对 `AGENT_ID`；新增结构化 `RemoteError{Code,Hint,...}`，区分 `unreachable/timeout/dns_failure/tls_error/unauthorized/endpoint_not_found/agent_error/http_error/invalid_response/agent_id_mismatch`。
  - `internal/bizdemo/server.go`：新增 `GET /api/v1/admin/agents/{id}/install`（命令、固定版本、发行地址、步骤，响应绝不含 Token）；新增公开只读 `/downloads/` 发行文件托管与路径穿越防护；新增验证失败自动停用、测试连接返回 `code/message/hint/verification`。
  - `web/src/components/AgentManagement.jsx`：新增/已有 Agent 的安装弹窗、命令复制、Token 隐藏输入说明、验证失败分类 Alert、测试连接、验证通过但停用时“手动启用 Agent”按钮；表格增加“安装”入口和失败原因 Tooltip。
  - `install.sh`：Linux systemd 安装/升级；amd64/arm64；固定版本；SHA256SUMS；临时端口/临时 DB 自检 `/health`、`/info`、`AGENT_ID`；受限权限（binary 0755 root、env 0600 root、data 0700 nodecheck、unit hardening）；重装保留 `AGENT_ID`、Token、SQLite；下载/校验/版本/自检/启动/健康检查失败自动回滚；拒绝变更已有 AGENT_ID。
  - `scripts/build-release.sh`、`.github/workflows/release.yml`、`Makefile`：`VERSION=0.2.0` 注入、`with_utls`、linux/amd64+arm64、SHA256SUMS、tag 触发 Release；`make release` / `make release-verify`。
  - `cmd/nodecheck-agent -version`；`cmd/nodecheck-bizdemo` 新增 `-release-dir`、`-install-base-url`、`-install-listen`。
  - 文档：README 增加 systemd 安装、权限、回滚、Release、管理员闭环；本记录与 `CODE_INDEX.md` 同步。
- 验证：
  - `make test`、`make race`、`make vet`（均带 `with_utls`）通过；`cd web && npm run build` 通过。
  - 后端新增测试：验证错误分类（401/404/5xx/超时/无连接/AGENT_ID 不匹配/非法 JSON/空 agent_id）、验证失败停用→修 Token→测试→手动启用→首单、安装命令不含 Token、下载公开且无目录索引/路径穿越、非管理员拒绝、未配置发行地址 409。
  - 临时 Linux（Debian 12 + systemd，Docker privileged）arm64 实测：安装成功；重装后 `AGENT_ID=hk-docker`、Token、DB inode 与权限保留；篡改 tarball 的 SHA256、版本号不符、启动端口冲突三种失败都保持旧服务 active 且健康；变更 AGENT_ID 被拒绝；`systemctl status` 正常，`/health` 与 `/info` 返回 0.2.0。
  - amd64 临时 Linux（Docker qemu）实测：安装、重装保留 `AGENT_ID=hk-amd64`/Token、systemd active、`/health` 版本 0.2.0；业务后台新增并校验通过，TCP 首单成功（1ms）。
  - 业务闭环：用 Docker 中的真实 systemd Agent 在业务管理 API 新增 `hk-docker`，新增时 `/info`+`AGENT_ID` 验证通过、可获取安装命令。浏览器实测：管理员新增 `hk-ui`（验证通过）；新增不可达 `hk-missing`（自动停用、显示 `unreachable` 与安装命令、测试连接仍失败）；停用 `hk-ui` 后测试连接弹出“验证通过但停用”，点击“手动启用”；切回 Alice 选 `香港 UI` 提交 TCP 首单，详情完成 `1/1`、结果“可用”。本机 Python SOCKS mock 的代理链路仍有已知半关闭问题，故首单用 TCP 验证流转。
  - 构建产物：`dist/release/v0.2.0/` 的 amd64/arm64 tar.gz 均为静态 ELF；`shasum -a 256 -c SHA256SUMS` 通过；arm64 与 amd64 均从该发行目录安装成功。SHA 见交付报告；GitHub Release 发布/真实下载验证进行中。
- 实际结果：管理员新增→验证/安装命令→测试→手动启用→首次建单闭环可用；systemd 安装/重装/回滚已在 amd64 与 arm64 临时 Linux 实测。GitHub 远端确认为 `beacon8/node_check`，Release 发布/真实下载验证进行中。
- 剩余：推送 `v0.2.0` 并验证 Release 真实下载；生产仍需替换 `X-User-Id`、加密存储 Token、接入现有前端/登录权限。
- 技术决定：新 Agent 验证失败时强制 `enabled=false`，不自动启用；安装命令的 Token 输入使用 `read -s`（优先 `/dev/tty`，无 TTY 回退 stdin），不使用 `curl | bash`；发行脚本注入固定版本，安装脚本同时校验二进制版本和 `/info` 版本；回滚备份放 `/var/backups/nodecheck-agent/<时间戳>`，数据目录不在回滚范围。


### 2026-12-08 v0.2.0 发布与真实下载验证

- 完成：确认远端为 `beacon8/node_check`（public），创建仓库并推送 `main` 与 `v0.2.0` tag；GitHub Actions 运行 `47925985444` 成功（2m57s），发布 **https://github.com/beacon8/node_check/releases/tag/v0.2.0**。
- 验证：
  - `gh release view` 确认 5 个资产均为 uploaded，非 draft/prerelease。
  - 用 `curl -fL` 从真实 Release URL 下载 `install.sh`、`SHA256SUMS`、amd64/arm64 tar.gz、`version.txt`；`shasum -a 256 -c SHA256SUMS` 全部 OK。
  - Release 版 `install.sh` 内置 `DEFAULT_VERSION="0.2.0"`、`DEFAULT_REPO="beacon8/node_check"`。
  - Debian 12 + systemd arm64（Docker privileged）：仅用 `--agent-id gh-arm64 --listen 0.0.0.0:8787` 从 GitHub 真实下载安装成功，`/health`、`/info` 返回 `agent_id=gh-arm64`、`version=0.2.0`；权限符合预期。重装后 DB inode、`AGENT_ID`、Token 保留，服务 active。
  - Debian 12 + systemd amd64（Docker qemu）：从 GitHub 真实下载安装成功，`/health` 返回 `gh-amd64`、`0.2.0`。首次运行时 qemu 下 `-version` 偶发空输出，安装脚本在停旧服务前安全退出；重试后成功，非真实 amd64 硬件问题，但说明安装失败会保留旧服务/不产生半安装。
- Release SHA256（以 Release 的 `SHA256SUMS` 为准）：
  - `install.sh` `ea094f3e0509ccddab59eb9b4f35f65430cf4930fd12aecbdff6a46787b67726`
  - `nodecheck-agent-linux-amd64.tar.gz` `93c6b95f83b09a7532a1613fac93e5f272081f34183200edf81cc80b46f15c00`
  - `nodecheck-agent-linux-arm64.tar.gz` `2f6b697ee0e2f0beaf7e9a3f483410267f750ca6bc512977504ccf9cbe1a53d1`
  - `SHA256SUMS` `7862848e588b21409440e6f6365c47ec35fcb8b6956b4202cb350aaec1d9dd95`
  - `version.txt` `1f930dd1f133c1f97a94fe3acb8db34372cf4c01ffdb2b3ff4ca72f9494121e9`
- 实际结果：v0.2.0 已公开发布，真实下载校验通过，amd64/arm64 均能按固定版本安装。工作树与远端 `main` 同步；`v0.2.0` tag 指向发布提交。
- 剩余：生产 Agent 部署仍要换 Token、TLS/内网反代、加密保存业务侧 Token；现有业务系统登录/权限和前端迁入仍待联调。
- 技术决定：Release 资产作为唯一可信来源；本地 `dist/` 仅是构建缓存，不提交。Release 版 install.sh 由构建脚本注入仓库名，管理员用 `--agent-id` 即可从固定版本安装，Token 仍只在目标终端隐藏输入。

### 2026-12-08 阶段 7：第三方服务端 v1 API、扩展协议与安全拨号

- 背景：在 `feature/partner-node-check-api` 分支为第三方服务端构建版本化 API；保留 main `d968059` 的安装/发行能力，不破坏现有 `/api/v1/jobs`。
- 完成：
  - 新增第三方 v1：`GET /api/v1/capabilities`（公开能力矩阵）、`POST /api/v1/node-checks`（202 + `check_id`）、`GET /api/v1/node-checks/{id}`（全局原始 index、进度、Agent 地区、脱敏逐条结果、归属校验）。
  - 每应用独立 Bearer Key：`ncp_<key_id>_<secret>`；数据库只存 SHA-256 哈希与前缀，明文仅在创建/轮换响应出现一次；管理员可新增、轮换（撤销旧 Key）、撤销全部、启停、配置每分钟请求上限/在途上限。
  - 限流、在途限制、`Idempotency-Key`（同 Key 同请求返回同一 check，不同请求 409）、任务归属（跨应用 404）、二次幂等落库。
  - 异步持久化父任务（`partner_checks`）、子任务（`partner_children`）、全局序号映射（`partner_items`）；原始节点链接不落库，只在执行期内存保存。
  - 跨 Agent 调度：默认父任务总节点并发 10，`both` 每节点占一个名额；随机起点轮转选择健康且有能力的 Agent，单 Agent 在途节点上限默认 10；按波次派发，结果按局部 index 映射回全局 index。
  - Agent 周期 `/info` + `AGENT_ID` + 能力校验；失败自动摘除、巡检恢复自动回池、手动停用优先；无健康 Agent 503；单协议缺能力逐条 `no_capable_agent`。
  - 子任务建单使用 Agent 可选幂等键；不确定接单复用同一键重试，不向其他 Agent 重复派发；子任务超时/失联有界收尾，标 `agent_unreachable`/`lost`，与节点自身 `tcp_failed`/`proxy_failed` 区分；网关重启把未完成检查标 `interrupted`，不重放凭据。
  - 扩展链接：Shadowsocks（SIP002/旧式）、HTTP/HTTPS、Trojan、AnyTLS、Hysteria2、TUIC；Hysteria2/TUIC 为 UDP 型，`tcp` 模式返回 `not_applicable`，代理链路标 `unverified`。现有 VLESS（含 Reality）/VMess（新旧）/SOCKS5 保持。
  - 安全：新增 `internal/netguard`，Agent 在拨号前拒绝私网、回环、链路本地、云元数据、组播、保留/文档地址；DNS 解析后再次校验并直接拨解析出的 IP，防 DNS rebinding；`-allow-private-targets` 仅用于受控测试。代理检测仍无 direct 兜底。
  - 管理员入口：前端新增「第三方应用」Tab（Ant Design），支持新增、轮换/撤销 Key、启停、限流/在途编辑、创建时一次性复制。
  - 文档：新增 `docs/partner-api.md`；README/CODE_INDEX 同步第三方 API、协议矩阵、配置、测试和安全约束。
- 关键文件：`internal/capability/capability.go`、`internal/netguard/netguard.go`、`internal/link/extra.go`、`internal/probe/{probe,proxy,singbox}.go`、`internal/agent/{model,manager,store,server}.go`、`internal/bizdemo/partner_{model,auth,store,engine,server}.go`、`internal/bizdemo/{server,store,client,model}.go`、`internal/testutil/proxy_extra.go`、`internal/bizdemo/partner_test.go`、`web/src/components/PartnerApps.jsx`、`docs/partner-api.md`。
- 验证：
  - `go test -tags with_utls ./...` 全通过；`make test`、`make race`（含 `internal/capability`、`internal/netguard`）、`make vet` 通过。
  - `cd web && npm install && npm run build` 成功。
  - 新协议本地受控 sing-box 服务端到端：SS、HTTP、HTTPS、Trojan TLS、AnyTLS 代理检测均成功；VLESS/VMess 原有测试继续通过。
  - 第三方自动化：Key 哈希/轮换/撤销、跨应用 404、限流 429、在途 429、幂等 202/409、混合输入逐条失败、无健康 Agent 503、手动停用优先、巡检摘除/恢复、全局序号 1..N、两个受控 Agent 总并发 10、真实 SOCKS 代理路径、Agent 查询故障标 `agent_unreachable`、重启有界收尾不重派。
  - SSRF：默认拒绝 `127.0.0.1` 节点，错误含 `blocked_target`；受控测试显式放开后才允许。
- 实际结果：第三方 v1 功能与自动化验证通过；SS/HTTP/HTTPS/Trojan/AnyTLS 已端到端验证；Hysteria2/TUIC 与 VLESS/VMess gRPC/HTTPUpgrade、VMess Reality 仍为 `unverified`，能力矩阵已如实标注。
- 剩余：真实 Hysteria2/TUIC/VMess Reality/gRPC 节点抽验；生产替换 `X-User-Id` 演示管理员认证、加密 Agent Token、接入现有前端/登录；GitHub Release 仍未发布。功能分支已提交，合并/发布由用户独立验收。

### 2026-12-08 阶段 7 验收修正：fail closed、capabilities 鉴权、并行子任务、公网隔离

- 背景：验收发现三处需要收紧：1) 无/无效 capabilities 时回退 legacy 会把外部请求派给没有拨号防护的 v0.2.0；2) `/capabilities` 应为应用 Key 鉴权；3) 子任务串行 `waitChild` 会让慢组挡住快组结果。另需明确第三方公网只放行三个路由。
- 完成：
  - **fail closed**：删除 `legacyCapabilitySet` 回退。第三方调度池只接受 `enabled=1`、`last_check_ok=1`、能力 JSON 有效且 `dial_guard=true` 的 Agent；无快照/JSON 无效/`dial_guard=false` 一律不进入池。原 `/api/v1/jobs` 完全不受影响。
  - **dial_guard 反映实际配置**：`probe.Checker.DialGuard()` 返回 `!AllowPrivateTargets`；Agent `/info` 的 `capabilities.dial_guard` 由它写入，不再固定 true。开了 `-allow-private-targets` 的 Agent 会如实报 false，并被生产第三方调度排除。
  - **受控测试独立路径**：新增仅测试用 `PartnerEngineOptions.AllowUnsafeTestAgents` / `-partner-allow-unsafe-test-agents` / `BIZ_PARTNER_ALLOW_UNSAFE_TEST_AGENTS`（默认 false）。只有本地受控测试显式打开，才允许 `dial_guard=false` 的 Agent 进入第三方池；生产配置保持 false。
  - **capabilities 鉴权**：`GET /api/v1/capabilities` 改为 `requirePartnerApp`，响应带 `app_id`；无 Key 返回 401。文档/测试同步。
  - **并行子任务**：`dispatchAndWait` 对同一波次的 `waitChild` 用 goroutine + WaitGroup 并行观察；快组结果先落库，慢组不再阻塞查询。
  - **公网隔离**：新增 `deploy/nginx-partner-api.conf`、`deploy/nginx-partner-proxy.conf`、`deploy/README.md`；只放行 `GET /api/v1/capabilities`、`POST /api/v1/node-checks`、`GET /api/v1/node-checks/chk_<hex>`，其余 404；bizdemo 只监听 loopback/内网，管理员走 SSH 隧道/VPN。
- 关键文件：`internal/capability/capability.go`、`internal/agent/{manager,server,probe}.go`、`internal/bizdemo/partner_engine.go`、`internal/bizdemo/partner_server.go`、`cmd/nodecheck-bizdemo/main.go`、`internal/bizdemo/partner_test.go`、`internal/probe/probe_test.go`、`internal/agent/api_test.go`、`deploy/*`、`docs/partner-api.md`、`README.md`、`CODE_INDEX.md`。
- 验证：
  - `TestPartnerFailClosedOnMissingOrUnsafeCapabilities`：无 capabilities 和 `dial_guard=false` 两种 Agent 都返回 503 `no_healthy_agent`，且不会收到第三方建单；同一 Agent 仍可通过原 `/api/v1/jobs` 完成业务任务。
  - `TestInfoDialGuardReflectsRuntimeConfig`、`TestDialGuardReflectsAllowPrivateTargets`：`/info` 与 `Checker.DialGuard()` 正确反映 `-allow-private-targets`。
  - `TestPartnerFastChildResultsVisibleWhileSlowChildRuns`：快组 20ms、慢组 500ms；慢组仍运行时已能查询到 1 条 completed 结果，最终 2/2。
  - `TestPartnerCapabilitiesRequiresAppKeyAndListsFormats`：无 Key 401，有 Key 200。
  - 既有第三方 Key/幂等/限流/并发 10/摘除恢复/真实代理测试继续通过。
- 实际结果：三项验收点已修正并提交到 `feature/partner-node-check-api`；合并/发布由用户独立验收。
- 剩余：Hysteria2/TUIC/VMess Reality/gRPC 真实或受控端到端验证；生产替换 `X-User-Id`、加密 Agent Token；网关示例需按实际域名/证书落地。

## 七、验收场景实际结果

| # | 场景 | 验证方式 | 实际结果 |
| --- | --- | --- | --- |
| 1 | 混合有效/格式错误/不支持协议 | `TestMixedInvalidAndValidNodes`；真实 Agent curl | 4 条输入全部返回：序号 2 `invalid_link`、3 `unsupported_protocol`、1/4 继续检测并成功；`completed=4`，无重复序号 |
| 2 | 三种模式、TCP 可连但代理失败、确经节点 | `TestTCPAndSocksProxyRealConnection`、`TestVLESSProxyRealConnection`、`TestVMessProxyRealConnection`、`TestVLESSWebsocketTLSRealConnection`、`TestVMessWebsocketTLSRealConnection`、`TestTCPReachableButProxyFails`、`TestProxyTimeoutClassification`、`TestProxyDoesNotFallBackToDirect`；手工 blackhole 端口 | TCP 模式按握手计时；proxy 通过本地受控 SOCKS/VLESS/VMess 访问源站成功；对“TCP 可连、SOCKS 立即断开”端口返回 TCP ok + `proxy_failed`；慢握手返回 `timeout`；代理失败时源站命中 0 次，确认无直连回退 |
| 3 | 默认 5 并发、1 串行、增量 | `TestDefaultConcurrencyIsFive`、`TestConcurrencyOneIsSerialInInputOrder`、`TestIncrementalResultsVisibleBeforeCompletion`；手工慢 SOCKS 任务 | 20 节点默认并发实测最大并发 ≤5 且 >1；`concurrency=1` 最大并发 1、完成序 1/2/3；慢节点任务 0.5s 时返回 2 条结果、status=running，最终 3 条；重复查询结果稳定 |
| 4 | 选香港2、跨用户、管理员筛选 | `TestSelectHongKong2RoutesSubmitAndQueryToHongKong2`、`TestOwnershipAndAdminFilters`；手工 SQLite 核对 | 香港1 建单计数 0、香港2 为 1；查询同样只到香港2；Alice/Bob 互读对方任务均 404；管理员按 user_id、agent_id 及组合筛选结果正确；普通用户列表仅自己任务 |
| 5 | 运行中停用 | `TestDisableAgentRejectsNewButOldJobCompletes`；手工停用 + 查询 | 停用后新提交 409 `agent_disabled`；停用前已接收任务仍运行至 completed、结果可查；Agent `/health` 仍 200，进程未中断；用户可选 Agent 列表不再包含已停用项 |
| 6 | 第三方权限/幂等/限流/在途 | `TestPartnerAuthOwnershipAndRevocation`、`TestPartnerIdempotencyKey`、`TestPartnerInFlightAndRateLimits`、`TestPartnerCapabilitiesRequiresAppKeyAndListsFormats` | Key 只存哈希；轮换/撤销 401；跨应用 404；同 Key 同请求同 check、不同请求 409；限流/在途 429；capabilities 无 Key 401 |
| 7 | 多 Agent 并发 10/顺序/快组增量 | `TestPartnerMultiAgentTotalConcurrencyTenAndOrdering`、`TestPartnerFastChildResultsVisibleWhileSlowChildRuns` | 20 节点全局最大并发 10；全局 index 1..20；快组 20ms 在慢组 500ms 运行时已可见 1 条 completed |
| 8 | 摘除恢复/失效关闭/SSRF | `TestPartnerHealthMonitorAutoRemoveAndRecover`、`TestPartnerManualDisableRemovalAndRecovery`、`TestPartnerFailClosedOnMissingOrUnsafeCapabilities`、`TestPrivateTargetsBlockedByDefault` | 巡检失败摘除、恢复回池、手动停用优先；无能力快照/`dial_guard=false` 503 且不派单；私网/回环默认拒绝 |

## 八、已知限制与待联调

- **演示前端已实现，生产仍需迁入**：`web/` 已用 React 18 + antd 5 完成用户检测、任务/进度/结果、管理员筛选和 Agent 管理页，并由示例后端同源托管；生产应迁入现有业务系统前端仓库，复用其路由、主题、构建和部署规范。
- **登录与权限未联调**：演示前端和业务示例通过 `X-User-Id` 模拟身份，必须替换为现有业务系统会话/权限中间件；任务归属校验逻辑可复用 `internal/bizdemo/server.go`。
- **生产化事项**：Agent Token 在示例库中明文保存，生产需按现有规范加密；Agent 应置于内网/TLS 反代后；需补充任务历史清理策略和监控。
- **发行状态**：`beacon8/node_check` 为 public；`v0.2.0` 已发布并完成真实下载/双架构安装验证，Release 见 https://github.com/beacon8/node_check/releases/tag/v0.2.0。
- **架构实测差异**：amd64/arm64 Linux systemd 均已运行时实测首次安装与首单；arm64 还实测了重装、SHA/版本/启动失败回滚；amd64 重装已复测，回滚路径未在 amd64 重复跑。
- **DNS 缓存**：固定 5 分钟、优先 IPv4、取首个地址，未做 TTL 化和多 A 记录失败切换。
- **Understand 图谱**：已生成 `.ua/knowledge-graph.json` 并可本地浏览；节点摘要为结构提取 + 归纳，不是逐文件 LLM 审计；dashboard 依赖本机插件构建产物。
- **未端到端验证的链接写法**：VMess 的 Reality、VLESS/VMess 的 grpc/httpupgrade、VMess 的 TLS 其他传输组合、Hysteria2/TUIC 代理链路目前仅解析/配置级验证；`/api/v1/capabilities` 已标 `unverified`，不应对外宣称已验证。
- **第三方网关的持久化边界**：父任务、子任务、序号映射和脱敏结果持久化；原始节点链接只在内存，网关重启会把未完成检查标 `interrupted`，不重放凭据。若未来需要断点续跑，必须设计加密链接存储与密钥轮换。
- **第三方 Key 与管理员接口**：应用 Key 只存 SHA-256 哈希；演示管理员仍用 `X-User-Id: admin`，生产必须替换为现有管理员会话。Agent Token 仍按示例明文存储，生产需按现有规范加密。
- **SSRF 受控开关**：Agent `-allow-private-targets` 会使 `/info` 的 `dial_guard=false`；网关第三方池默认拒绝此类 Agent。`-partner-allow-private-targets` 与 `-partner-allow-unsafe-test-agents` 仅用于本地受控测试，生产必须保持默认 false。
- **功能分支边界**：本次只提交 `feature/partner-node-check-api`；合并回 main、打 tag、发布 Release 均由用户独立验收。
- 管理员 Agent 列表为“进入页面时实时探测”，不是后台定时巡检（首版明确不做定时巡检/告警）。
- 列表页展示的是最近一次同步摘要；详情页轮询才实时向 Agent 查询并更新进度。

## 九、下一步

上一版“下一步”1-7（链接解析、检测、Agent API、业务示例、验收、README）均已完成；阶段 6 完成管理员安装闭环和 Linux 发行工程。剩余：

1. **GitHub Release（已完成）**：`v0.2.0` 已发布；后续版本继续沿用 tag + Actions 流程，发布后验证 `SHA256SUMS` 与真实下载。
2. **前端页面迁入**：把 `web/` 的演示页面迁入现有业务系统的 React + antd 或 Vue + ant-design-vue 工程：
   - 用户：服务器选择、节点多行输入、模式/并发表单、任务列表、进度轮询、按 `index` 更新的逐条结果表。
   - 管理员：全部任务表格 + 用户/Agent 筛选、Agent 新增/编辑弹窗、测试连接、启停开关、可达性/最近检查/任务数（未知显示“—”而非 0）。
   - 复用现有主题、路由、表单/表格封装与构建部署方式；`web/` 仅作为参考实现。
3. **登录与权限联调**：用现有会话/权限中间件替换示例 `X-User-Id`；保留并复用任务归属校验（非本人且非管理员返回 404）。
4. **生产 Agent 部署**：为香港/日本/美国每台机器配置独立 `AGENT_ID`、Token、DB 路径和监听地址；置于内网或 TLS 反代之后；按现有规范加密保存业务侧 Token。
5. **真实节点抽验**：VLESS Reality、VMess（旧 Base64 + 新 URI）已用真实节点验证；Hysteria2/TUIC、VMess Reality、grpc/httpupgrade 需补真实/受控端到端验证并更新能力矩阵。
6. **第三方生产化**：用现有管理员会话替换 `X-User-Id`，加密 Agent Token，接入现有前端；按调用方规范存放应用 Key；补充任务历史清理/容量/监控。
7. **收尾**：把联调结果按同样格式追加到本文件，并更新“已完成/已验证/待联调”。
8. **分支交接**：功能分支提交后停止；由用户独立验收合并、发布与线上部署。

所需仓库：现有业务系统后端仓库（登录、权限、任务归属、Agent 凭据存储）与前端仓库（antd 或 ant-design-vue）。本仓库不再新增业务后台。

## 十、持续执行规则

- 每次开始工作前，先读本文件，核对仓库实际状态（文件、测试、运行结果），再接着上次进度做；不要重复已完成工作。
- 每完成一个可验证阶段、遇到阻塞或结束一次开发会话，都在“工作记录”追加一条带日期记录，并更新“进度”。
- 每条记录写清：完成了什么、改了哪些关键文件、如何验证、实际结果、剩余事项；影响后续开发的技术决定简要记录原因。
- 严格区分**已实现、已验证、待联调**；不要把“写了代码”写成“已验证”。
- 保留历史记录，不删除旧结论；修正时追加说明。记录中的链接、UUID、密码、Token 一律使用脱敏示例。
- 前端开发必须使用 Ant Design。`web/` 是经用户确认的演示/参考前端，可以继续修复；正式页面必须迁入现有业务系统，不得另起第二套业务后台。
- 不扩大首版范围；新增需求先记录并等待确认。
