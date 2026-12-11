# blog-api 示例（M1 垂直切片 + RBAC）

route → controller → bind/validate → QueryBuilder → response/error 端到端；
v1.3.0 起 RBAC 用法（ADR-013）。

## 运行

```bash
docker run -d --name risego-pg -p 5432:5432 -e POSTGRES_PASSWORD=risego postgres:16
psql "postgres://postgres:risego@localhost:5432/postgres" -f schema.sql

export RISEGO_DSN="postgres://postgres:risego@localhost:5432/postgres"
export RISEGO_JWT_SECRET="0123456789abcdef0123456789abcdef"   # ≥32 字节

go run ./examples/blog-api db:seed   # 幂等种子：admin:{*}、editor:{post.create,post.update}
go run ./examples/blog-api serve
```

## RBAC 演示

1. 给 user_roles 手工关联（示例用户 ID=1 赋 editor 角色）：

```bash
psql "$RISEGO_DSN" -c 'INSERT INTO user_roles (user_id, role_id) VALUES (1, (SELECT id FROM roles WHERE name='"'"'editor'"'"'))'
```

2. 签发测试 token（sub = 用户 ID）——用框架 auth 包或任意 JWT HS256 工具：

```bash
go run ./examples/jwt-issue 1   # 若无该示例，用任一 HS256 工具签 {"sub":"1","aud":"blog-api","exp":...}
```

3. 验证：editor 有 `post.create` → 201；无角色 → 403；收权即时生效（实时查 DB）。

```bash
curl -s -X POST localhost:8080/api/v1/posts -H "Authorization: Bearer <token>" -o /dev/null -w "%{http_code}\n"
# editor → 201；无角色 → 403
```
