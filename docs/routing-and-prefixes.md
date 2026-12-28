# 统一访问路径前缀（`/xxx`）与端口规范

> 目标：支持通过**单域名反向代理（Nginx / Traefik / K8s Ingress）**统一分发 3 个 Go 后端服务与各前端平台，消除路径与本地端口冲突，方便后续扩展新服务（如 `/billing/`、`/audit/`、`/market/`）。

---

## 1. 标准路径前缀与本地端口总表

| 平台 / 服务 | 前端路径 (`base`) | 后端 API 前缀 | 兼容旧前缀（StripPrefix） | 本地后端端口 | 本地前端端口 |
| --- | --- | --- | --- | --- | --- |
| **FDE 中台 · FDE Hub**（原 Enterprise Hub / Admin Console） | `/hub/` (`admin-console/`) | `/hub/api/` | `/control/v1/`、`/api/v1/auth/`、`/mcp` | **`:8090`** | **`:5175`** |
| **FDE 总控台 · FDE Ops**（原 Platform Ops） | `/ops/` (`platform-ops/web/`) | `/ops/api/` | `/platform/v1/`、`/catalog/v1/` | **`:8091`** | **`:5176`** |
| **FDE 助理 · FDE Agent**（原 Agent Web） | `/agent/` (`agent-web/web/`) | `/agent/api/` | `/api/v1/` | **`:8092`** | **`:5177`** |
| **FDE 研发台 · FDE Studio**（原 FDE Studio） | `/studio/`（Web 版；Tauri 保持 `/`） | 调用 `/hub/api/` | — | — | **`:1420`** |
| **FDE 视图 · FDE View**（原 Hosted A2UI / `ui`） | `/h5/` (`ui/`) | 调用 `/hub/api/` | — | — | 静态托管 / `:5178` |

> **命名规则**：
> - 每个平台拥有唯一顶级路径前缀：`/<service>/`
> - 前端静态资源：`/<service>/`（Vite `base: '/<service>/'`）
> - 后端 API：`/<service>/api/...`（后端通过 StripPrefix 中间件统一剥离 `/<service>/api` 或 `/<service>`，兼容原有 `/api/v1`、`/control/v1`、`/platform/v1`）
> - 健康检查：`/<service>/healthz`

---

## 2. 生产 Nginx 反向代理参考

```nginx
server {
    listen 443 ssl http2;
    server_name fde.example.com;

    # 1. Enterprise Hub (Admin Console + Control API + Auth + MCP)
    location /hub/api/ {
        proxy_pass http://127.0.0.1:8090/;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Prefix /hub/api;
    }
    location /hub/ {
        alias /var/www/admin-console/dist/;
        try_files $uri $uri/ /hub/index.html;
    }

    # 2. Platform Ops (Vendor Console)
    location /ops/api/ {
        proxy_pass http://127.0.0.1:8091/;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Prefix /ops/api;
    }
    location /ops/ {
        alias /var/www/platform-ops-web/dist/;
        try_files $uri $uri/ /ops/index.html;
    }

    # 3. Agent Web (Employee Workbench + SSE + IM Callbacks)
    location /agent/api/ {
        proxy_pass http://127.0.0.1:8092/;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Prefix /agent/api;
        proxy_buffering off; # SSE 实时流
    }
    location /agent/ {
        alias /var/www/agent-web/dist/;
        try_files $uri $uri/ /agent/index.html;
    }

    # 4. Hosted A2UI / H5 Renderer
    location /h5/ {
        alias /var/www/ui/dist/;
        try_files $uri $uri/ /h5/index.html;
    }
}
```

---

## 3. 环境变量约定

- 后端可选环境变量：
  - `SERVICE_PREFIX`（例如 `hub`、`ops`、`agent`）：用于日志、监控标签或动态生成带前缀的外部回调 URL。
- 前端 Vite `base` 环境变量：
  - `VITE_BASE_PATH`：默认即为各自标准前缀（`/hub/`、`/ops/`、`/agent/`、`/h5/`），构建或独立子域名部署时可覆盖为 `/`。
