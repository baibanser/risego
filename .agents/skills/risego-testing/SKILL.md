# 测试

适用版本：v1.8.1+（risego）

## 模块用途
覆盖率目标 docs/05；失败场景矩阵 §13.2 全自动化。

## 正确 API
```bash
go test ./... -race -count=1
go test -tags integration ./...   # PG 集成（需 RISEGO_TEST_PG_DSN 等）
```

## 常见反例
跳过 -race；非 `-short` 模式下无 PostgreSQL 仍继续运行（`testpg` 会 `t.Fatalf`，不会自动跳过；`-short` 才会跳过 PG 测试）。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API：`ctx.Input`/`ctx.All`/`ctx.Only`/`ctx.Except` 仅用于旧 TP 迁移；新代码使用 `Bind`/DTO 与强类型读取器（`QueryInt`、`ParamInt64E`、`ParamUUID` 等）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## 交付检查
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./... -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
