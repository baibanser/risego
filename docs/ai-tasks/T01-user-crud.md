# T01 用户完整 CRUD（AI-01）

## 元信息

- 难度：基础–中级；外部依赖：PostgreSQL；建议时限：30 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T01-user-crud`（seed 只有创建/列表/详情）
- 对应示例：[blog-api](https://github.com/baibanser/risego/blob/main/examples/blog-api/README.md) 用户 API、[multi-module](https://github.com/baibanser/risego/blob/main/examples/multi-module/README.md)

## 给 AI 的提示词

> 在给定 seed 中补全用户完整 CRUD：新增 `PUT /api/v1/users/{id}`、`PATCH /api/v1/users/{id}`、`DELETE /api/v1/users/{id}`。
> PUT 为完整替换并校验 username/email；PATCH 使用 `orm.Optional[string]` 三态，缺键不更新、显式 null 与空补丁返回 422、仅对已提交字段做投影校验；
> 写操作必须在 `db.Transaction` 内完成并保持 404/409/422 语义；删除为软删除；所有新路由必须继续经过认证包装 auth。
> 不得引入新公开 API 或绕过分层；补充必要测试。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T01 --workdir /tmp/ai-t01
```

seed 已包含 model/migrations/validate/service/controller/routes 与基础公开测试，`PUT/PATCH/DELETE` 尚未实现。

## 约束（权威来源）

- 默认路径（PUT 用 `UpdateFields`，PATCH 用 `Optional`+`PatchOf`+`UpdatePatch`）：[docs/04 §0.1](../04-数据库与ORM设计规范.md)
- 事务边界在 Service 层且闭包内只用 `tx` 重建仓储：[docs/04 §7](../04-数据库与ORM设计规范.md)
- 唯一冲突/校验错误/未找到的 422/409/404 语义：[docs/06](../06-错误模型与错误码规范.md)
- 控制器只解析输入/调用 Service/组织响应，不写 SQL、不开事务：[docs/03 §11](../03-API设计规范.md)

## 验收

```bash
export RISEGO_TEST_PG_DSN='postgres://root:root@localhost:5432/risego_gov_test?sslmode=disable'
bash scripts/ai-task-run.sh check T01 /tmp/ai-t01 --json /tmp/ai-t01-result.json
```

验收由 `check` 在临时副本注入隐藏测试完成：除 gofmt/vet/build/test/race 外，还检查认证、创建/列表/详情、PUT 替换、PATCH 局部更新与三态校验、唯一冲突 409、软删除后 404 及重复删除语义。隐藏测试与参考解不随 `prepare` 提供。
