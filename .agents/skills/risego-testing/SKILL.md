# 测试

适用版本：v1.5.0+（ risego）

## 模块用途
覆盖率目标 docs/05；失败场景矩阵 §13.2 全自动化。

## 正确 API（可编译）
```go
go test ./... -race -count=1
go test -tags integration ./...   # PG 集成
```

## 常见反例
跳过 -race；集成测试无 Docker 环境未显式 Skip。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API（Input/All 除外，仅迁移用）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。
