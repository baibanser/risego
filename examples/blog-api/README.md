# examples/blog-api — M1 垂直切片

`route → controller → bind/validate → QueryBuilder → response/error` 端到端示例，暴露 `/api/v1/users` 三条路由：

| 方法 | 路径 | 行为 |
| --- | --- | --- |
| GET | `/api/v1/users?page=1&per_page=15` | 分页列表 |
| GET | `/api/v1/users/{id}` | 详情（未命中 → 404 `not_found` 包络） |
| POST | `/api/v1/users` | 创建（`*validate.Errors` → 422 + 字段明细） |

## 运行

```bash
# 1. 启动 PostgreSQL（示例用本地占位密码，生产请使用密钥管理）
docker run -d --name risego-pg -p 5432:5432 -e POSTGRES_PASSWORD=risego postgres:16

# 2. 建表
psql "postgres://postgres:risego@localhost:5432/postgres" -f schema.sql

# 3. 启动（DSN 经环境变量注入，不写入代码）
RISEGO_DSN="postgres://postgres:risego@localhost:5432/postgres" \
APP_ADDR=":8080" \
go run ./examples/blog-api
```

## 验证

```bash
curl -s 'http://localhost:8080/api/v1/users?page=1'         # {"code":"ok",...}
curl -s 'http://localhost:8080/api/v1/users/1'              # 未命中 → {"code":"not_found",...}
curl -s -X POST http://localhost:8080/api/v1/users \
  -H 'Content-Type: application/json' \
  -d '{"username":"tom","email":"tom@example.com"}'          # 201 + Location
curl -s -X POST http://localhost:8080/api/v1/users \
  -H 'Content-Type: application/json' \
  -d '{"username":"a","email":"bad"}'                        # 422 + data.fields
```

## 代码结构

- `main.go`：bootstrap 装配（D03：构造函数注入，无全局容器）、优雅停机
- `user.go`：Controller / Service 分层（Service 首参 `context.Context`，D11/D10）
