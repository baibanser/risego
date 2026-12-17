# blog-api 官方完整示例

展示 RiseGo 全栈能力端到端：**Migration → Seed → route → controller →
bind/validate → service → orm → 响应/错误包络**，外加 **RBAC（ADR-013）**
与 **Transactional Outbox（创建文章与 `post.summarize` 任务 `DispatchTx`
同事务原子提交，`queue:work` 消费后摘要落库）**。

## 目录

```text
main.go                  极薄入口 → bootstrap.Execute()
bootstrap/app.go         唯一装配点（config.Load + DB + 中间件 + RBAC + Worker + Routes）
config/*.yaml            配置占位（env RISEGO_<NAME>_<FIELD> 覆盖优先，ADR-007）
routes/api.go            路由注册（权限逐路由声明）
app/api/controller/      解析输入/调用 service/组织响应（DTO）
app/api/service/         业务逻辑（orm.Repository；事务显式传参，D10）
app/api/model/           ORM 模型（orm.Model；表名 snake_case 单数，D20）
app/api/validate/        请求验证目标（*validate.Errors → 422）
app/api/job/             异步任务（post.summarize）
database/migrations/     迁移清单（0001_create_user、0002_create_post）
```

## 运行（两个终端）

```bash
docker run -d --name risego-blog-pg -p 5432:5432 \
  -e POSTGRES_DB=blog -e POSTGRES_PASSWORD=risego postgres:18
```

```bash
export RISEGO_DATABASE_DSN="postgres://postgres:risego@localhost:5432/blog?sslmode=disable"
export RISEGO_AUTH_SECRET=""   # 填入 ≥32 字节随机密钥（勿提交真实密钥）

go run ./examples/blog-api migrate      # 迁移：user + post 表
go run ./examples/blog-api db:seed      # 幂等种子：RBAC 角色 + demo 用户
```

终端 A——API 服务：

```bash
go run ./examples/blog-api serve
```

终端 B——队列 Worker（消费 post.summarize）：

```bash
go run ./examples/blog-api queue:work
```

## 全流程演示

1. 签发 JWT（sub = 种子用户 ID：1=admin、2=editor；可用任意 HS256 工具，
   aud=blog-api）。

```bash
curl -s -X POST localhost:8080/api/v1/posts \
  -H "Authorization: Bearer <editor-token>" -H "Content-Type: application/json" \
  -d '{"user_id":2,"title":"RiseGo 入门","body":"从 Migration 到 Queue 的完整链路……"}'
# 201 Created，Location: /api/v1/posts/1
```

2. Worker 消费后查看摘要：

```bash
curl -s localhost:8080/api/v1/posts/1 -H "Authorization: Bearer <editor-token>"
# "summary": "自动摘要：RiseGo 入门（正文 N 字）"
```

3. RBAC：无角色 token → `post.create` 403；editor 有 → 201；收权即时生效
   （实时查 DB）。

```bash
curl -s -X POST localhost:8080/api/v1/posts \
  -H "Authorization: Bearer <no-role-token>" -o /dev/null -w "%{http_code}\n"
# 403
```

## 子命令一览

| 命令 | 说明 |
| --- | --- |
| `serve` | HTTP 服务（:8080，`RISEGO_APP_ADDR` 覆盖） |
| `migrate` / `migrate:status` / `migrate:rollback` / `migrate:fresh --force` | 迁移全流程 |
| `db:seed` | 幂等种子（RBAC + demo 用户） |
| `queue:work` | 队列 Worker（post.summarize） |
| `route:list` | 路由清单 |
| `config:check` | 配置/密钥校验（S20） |
