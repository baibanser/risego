# blog-api 官方完整示例

展示 RiseGo 全栈能力端到端：**Migration → Seed → route → controller →
bind/validate → service → orm → 响应/错误包络**，外加 **Web MVC 页面
（列表/搜索/分页/详情/新建/删除 + 声明式评论 `Preload` + 缓存总数）**、**RBAC（ADR-013）**、
**用户完整 CRUD（PUT/PATCH/DELETE + PATCH 三态校验）与详情缓存（`cache.Remember` + 写路径失效）**、
**文章列表声明式关联（`?include=author,comments` 按需 `Preload`，避免 N+1）**
与 **Transactional Outbox（创建文章与 `post.summarize` 任务 `DispatchTx`
同事务原子提交，`queue:work` 消费后摘要落库；可直接作为「订单创建 + Outbox」参考模式）**。

> 示例矩阵与对应 AI 开发任务见 [examples/README.md](../README.md) 与 [docs/ai-tasks.md](../../docs/ai-tasks.md)。

## 目录

```text
main.go                     极薄入口 → bootstrap.Execute()
bootstrap/app.go            唯一装配点（config.Load + DB + 视图模板 + 中间件 + RBAC + Worker + Routes）
config/*.yaml               配置模板（每个字段注释作用/默认值/环境变量覆盖；app/auth/database/view 由 bootstrap 读取，cache/queue 说明当前固定装配）
routes/api.go               /api/v1 接口路由（JWT + RBAC 逐路由权限声明）
routes/web.go               Web MVC 页面路由（/、/post/new、/post/{id}、POST /post、删除）
app/api/controller/         接口控制器（解析输入/调用 service/组织 JSON 响应 DTO）
app/api/service/            业务逻辑（orm.Repository + 缓存；事务显式传参，D10）
app/api/model/              ORM 模型（User/Post/Comment；表名 snake_case 单数，D20）
app/api/validate/           请求验证目标（API JSON 与 Web 表单）
app/api/job/                异步任务（post.summarize）
app/web/controller/         Web MVC 页面控制器（ctx.View 渲染模板）
database/migrations/        迁移清单（0001_create_user、0002_create_post、
                            0003_add_post_status、0004_create_comment）
database/seeders/           幂等种子数据（示例文章 + 评论）
view/             页面模板（layout/base.html、post/index|show|new.html）
public/assets/style.css     页面样式（同源静态文件，经 /assets 提供，符合默认 CSP）
```

> 默认 `middleware.SecurityHeaders()` 的 CSP 为 `default-src 'self'`，会拦截内联 `<style>`；
> 因此示例样式放在 `public/assets/style.css`，由 `routes.RegisterWeb` 的 `r.Static("/assets", "public/assets")` 提供。

## 运行（两个终端）

本地 PostgreSQL（用户名/密码 `root`，库名 `blog`）已在 `config/database.yaml` 预配置：

```yaml
dsn: "postgres://root:root@localhost:5432/blog?sslmode=disable"
```

```bash
# config/auth.yaml 内置低熵本地演示占位密钥；生产请用 ≥32 字节随机密钥覆盖（勿提交真实密钥）
export RISEGO_AUTH_SECRET=""

go run ./examples/blog-api migrate      # 迁移：user + post + comment 表
go run ./examples/blog-api db:seed      # 幂等种子：RBAC 角色 + demo 用户 + 示例文章/评论
```

如需改用其他 PostgreSQL 实例，用环境变量 `RISEGO_DATABASE_DSN` 覆盖即可，例如 Docker：

```bash
docker run -d --name risego-blog-pg -p 5432:5432 \
  -e POSTGRES_DB=blog -e POSTGRES_PASSWORD=risego postgres:18
export RISEGO_DATABASE_DSN="postgres://postgres:risego@localhost:5432/blog?sslmode=disable"
```

终端 A——HTTP 服务（Web 页面 + API）：

```bash
go run ./examples/blog-api serve
```

终端 B——队列 Worker（消费 post.summarize）：

```bash
go run ./examples/blog-api queue:work
```

## Web MVC 演示

浏览器访问 `http://127.0.0.1:8080/`：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/` | 文章列表：`kw` 标题搜索、分页（5 条/页）、站点总数（缓存 60 秒） |
| GET | `/post/new` | 新建文章表单 |
| POST | `/post` | 表单绑定 + 校验（标题 ≤100、正文 ≥10）→ 事务写入 + Outbox 派发摘要任务 → 跳转详情 |
| GET | `/post/{id}` | 文章详情 + 评论列表（声明式 `Comments` + 显式 `Preload("Comments")` 一次批量查询） |
| POST | `/post/{id}/delete` | 软删除（写 `deleted_at`）并失效总数缓存 |

- 示例数据含 12 篇文章（每页 5 篇 → 3 页，可测试翻页）与数量不等的评论，可直接看到评论列表与空评论分支。
- 分页 HTML 由框架 V2.0.1 的 `paginate.Links` 受控输出（`bootstrap/app.go` 经 `WithViewFuncs` 注册 `pagination`）：
  默认当前页 ±2 页码窗口、首尾页与省略号折叠，保留 `kw` 搜索词并对全部动态值转义（ADR-076/093）。
- 模板遵循框架安全默认：`html/template` 自动转义、无 `raw` 过滤器；正文以 `pre-wrap` 展示。
- Web 表单依赖 Session + CSRF。本示例按 README 经 `http://127.0.0.1:8080` 访问（本地 HTTP），
  在 `routes/web.go` 显式使用非 `__Host-` Cookie 名、`Secure=false`、`AllowInsecure=true` 的本地逃生口
  （ADR-028/082）。**生产部署必须改回 `session.Config{}` 的安全默认（`__Host-session` + `Secure=true`）并启用 HTTPS**，
  否则不要暴露到公网；同时把内存 Session 换成 `session/redis` 或 `session/database`。
- Web 页面无需 Token（演示公开站点）；API 的博客首页列表 `GET /api/v1/posts` 与详情 `GET /api/v1/posts/{id}` 同样公开只读、不校验 Bearer JWT。其余 `/api/v1/*`（`/api/v1` 索引、users 接口、文章写接口与 DELETE）要求 Bearer JWT，写接口再叠加 `post.create` / `post.update` 权限；未知路径（如 `/api/v1/unknown`）返回 404 JSON 包络，不再回落到 Web 首页。
- 模板目录经 `config/view.yaml`（或 `RISEGO_VIEW_DIRECTORY` / `BLOG_VIEW_DIR`）配置；从仓库根运行时自动定位到 `examples/blog-api/view`。
- 模板门禁：`go run ./examples/blog-api view:check`；模板列表：`go run ./examples/blog-api view:list --tree`。

## API 能力要点

| 能力 | 接口 | 说明 |
| --- | --- | --- |
| 用户完整 CRUD | `GET/POST /api/v1/users`、`GET/PUT/PATCH/DELETE /api/v1/users/{id}` | PUT 完整替换；PATCH 用 `orm.Optional` 三态 + 投影校验（缺键不改、显式 null 拒绝、空补丁 422）；删除为软删除；唯一冲突 409、校验失败 422、不存在 404 |
| 用户详情缓存 | `GET /api/v1/users/{id}` | `cache.Remember`（key `blog:user:detail:<id>`，TTL 60s）防击穿；错误不缓存；Update/Patch/Delete 成功后失效；生产多实例需改用共享缓存（Redis） |
| 文章关联列表 | `GET /api/v1/posts?include=author,comments` | `Post.Author/Comments` 为 `db:"-"` 声明式关系；仅对白名单 include 显式 `Preload`（每个关联一次批量查询）；非法 include 返回 422；未传 include 时响应与默认列表一致（不含关联字段） |
| 订单 + Outbox 参考 | `POST /api/v1/posts` / `POST /post` | 业务写入与 `queue.DispatchTx` 同事务提交；任务表写入失败时业务写入整体回滚；Worker 消费保持幂等（`summary` 回填）。业务含义可平移为「订单 + 订单事件」 |

> 不缓存文章详情：`post.summarize` 任务直写数据库，且 `serve` 与 `queue:work` 各自持有独立内存缓存，跨进程失效不可靠；文章列表/详情保持直读数据库。

## API 全流程演示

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
| `db:seed` | 幂等种子（RBAC + demo 用户 + 示例文章/评论） |
| `queue:work` | 队列 Worker（post.summarize） |
| `route:list` | 路由清单 |
| `view:check` / `view:list` | 模板校验 / 模板清单（`--dump`、`--tree`） |
| `config:check` | 配置/密钥校验（S20） |

## 测试

无需数据库的单元/路由测试可用 `-short` 跳过需要 PostgreSQL 的用例：

```bash
go test -short ./examples/blog-api/... -count=1
```

完整集成测试（含用户 CRUD/缓存失效/关联列表查询数/Outbox 回滚）需要本地 PostgreSQL：

```bash
export RISEGO_TEST_PG_DSN='postgres://root:root@localhost:5432/postgres?sslmode=disable'
go test -tags integration ./examples/blog-api/... -count=1
```

## 对应 AI 任务

- 用户完整 CRUD 与投影校验：[T01-user-crud](../../docs/ai-tasks/T01-user-crud.md)
- 订单 + Outbox 原子写入：[T02-order-outbox](../../docs/ai-tasks/T02-order-outbox.md)
- 关联列表与查询数控制：[T03-relation-list](../../docs/ai-tasks/T03-relation-list.md)
- 详情缓存与失效：[T04-cache-detail](../../docs/ai-tasks/T04-cache-detail.md)
- 并发缺陷修复夹具（独立任务）：[T05-race-fix](../../docs/ai-tasks/T05-race-fix.md)
