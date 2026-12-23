# FDE Studio 数据库 Docker 配置

提供开箱即用的 **PostgreSQL 16**（授权、审批单、审计日志）+ **Redis 7**（撤权版本号 `fde:pe:*`、秒级熔断、业务对象锁）Docker 运行环境。

## 目录说明

- `postgres/postgresql.conf`：PostgreSQL 16 配置（`Asia/Shanghai` 时区、连接数与慢查询日志阈值）
- `redis/redis.conf`：Redis 7 配置（AOF 持久化 + `noeviction` 策略，防止内存压力驱逐撤权版本号与对象锁）
- `migrations/`：幂等建表与商城演示种子 SQL（首次初始化自动执行）
- `migrate.sh`：对运行中容器重复执行新增迁移脚本
- `Dockerfile`：可独立构建预装配置与迁移脚本的 PostgreSQL 镜像

## 常用命令

```bash
# 1. 复制环境变量模板（按需调整端口或密码）
cp .env.example .env

# 2. 启动 PostgreSQL 16 + Redis 7
pnpm db:up

# 3. 如需可视化查看表数据和 Redis Key（Adminer :8080 + Redis Commander :8081）
pnpm db:up:tools

# 4. 后续新增 migrations/003_*.sql 后手动应用到已运行容器
pnpm db:migrate

# 5. 进入命令行排查
pnpm db:psql
pnpm db:redis-cli

# 6. 清空数据卷并彻底重置
pnpm db:reset
```

## 独立构建数据库镜像（可选，适合 CI / 测试环境）

```bash
docker build -t fde-studio-db:latest infra/db
```
