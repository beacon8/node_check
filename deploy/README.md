# 部署：只暴露三个第三方路由

目标：第三方 API 可以公网调用，但演示管理接口、前端、下载、旧 `/api/v1/jobs` 不暴露。

## 1. 启动 bizdemo

```bash
./bin/nodecheck-bizdemo \
  -listen 127.0.0.1:8790 \
  -db data/biz.db \
  -web web/dist \
  -partner-allow-private-targets=false \
  -partner-allow-unsafe-test-agents=false
```

- **必须只监听 127.0.0.1 或内网**；不要用 `0.0.0.0` 直接暴露 8790。
- `-partner-allow-private-targets`/`-partner-allow-unsafe-test-agents` 仅用于本地受控测试，生产保持 false。
- 管理员通过 SSH 隧道访问演示管理页：

```bash
ssh -L 8790:127.0.0.1:8790 user@gateway-host
# 本地浏览器打开 http://127.0.0.1:8790
```

## 2. 安装 nginx 示例

```bash
sudo cp deploy/nginx-partner-api.conf /etc/nginx/sites-available/nodecheck-partner-api.conf
sudo cp deploy/nginx-partner-proxy.conf /etc/nginx/snippets/nodecheck-partner-proxy.conf
sudo ln -s /etc/nginx/sites-available/nodecheck-partner-api.conf /etc/nginx/sites-enabled/
# 修改 server_name、证书路径
sudo nginx -t && sudo systemctl reload nginx
```

示例只放行：

- `GET /api/v1/capabilities`
- `POST /api/v1/node-checks`
- `GET /api/v1/node-checks/chk_<hex>`

其余路径（包括 `/api/v1/admin/*`、`/api/v1/jobs`、`/downloads/`、`/`、`/health`）返回 404。

## 3. 验证隔离

```bash
# 应 401（有路由、需应用 Key）
curl -i https://partner-api.example.com/api/v1/capabilities

# 应 404（管理接口未暴露）
curl -i https://partner-api.example.com/api/v1/admin/partner-apps

# 应 404（旧业务接口未暴露）
curl -i https://partner-api.example.com/api/v1/jobs

# 应 404（演示页面未暴露）
curl -i https://partner-api.example.com/
```

## 4. 使用应用 Key

```bash
curl -sS https://partner-api.example.com/api/v1/capabilities \
  -H "Authorization: Bearer $PARTNER_KEY"

curl -sS -X POST https://partner-api.example.com/api/v1/node-checks \
  -H "Authorization: Bearer $PARTNER_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: partner-a-0001" \
  -d '{"nodes":["socks5://user:pass@203.0.113.10:1080#HK"],"mode":"both"}'
```

Key 由管理员在演示管理页「第三方应用」签发，只显示一次；不要写入前端、日志或 Git。

## 5. 生产检查清单

- [ ] bizdemo 只监听 loopback/内网，8790 不对公网开放。
- [ ] nginx 只有上述三个 location，`location /` 返回 404。
- [ ] 启用 TLS，禁用弱协议。
- [ ] `-partner-allow-private-targets=false`、`-partner-allow-unsafe-test-agents=false`。
- [ ] Agent 均为带 `dial_guard=true` 的新版本；旧 v0.2.0 不会进入第三方池。
- [ ] 应用 Key 存在调用方 Secret 管理器，可轮换、可撤销。
