# RiseGo Support & Version Policy

## 支持版本

| 版本 | 状态 | 安全补丁 | 说明 |
| --- | --- | --- | --- |
| v1.7.x | ✅ 当前稳定线 | 是 | 推荐生产使用 |
| v1.6.x | ⚠️ 维护期 | 仅 Critical/High | 下一 minor 发布后停止普通修复 |
| < v1.6.0 | ❌ 不再支持 | 否 | 请升级至 v1.7.x |

## 支持窗口与 LTS 策略

- **普通 minor**：至少维护至下一个 minor 发布后 90 天（安全缺陷按 SECURITY.md 响应窗口处理）。
- **LTS 分支**：仅由维护者在发布清单中显式声明的 minor 成为 LTS（分支命名 `release/v1.x`），
  获得至少 12 个月安全补丁；LTS 声明与终止日期记录在 `docs/release-checklist.md`。
- **破坏性变更**：仅在 major 版本（如 2.0）允许，需 ADR 与迁移说明；1.x 内保持 API 兼容。

## 获取帮助

- 文档：`README.md`、`docs/`（中文权威）、`docs/en/`（英文核心章节）
- Bug/功能请求：GitHub Issues（附最小复现/版本/环境）
- 安全漏洞：**不要公开 Issue**，按 `SECURITY.md` 通过 GitHub Security Advisories 私密报告
- 商业/生产问题：请在 Issue 中标注 `production` 并提供部署拓扑（PG/MySQL/SQLite、Redis、Go 版本）

## 响应目标

- Issue 首次响应：3 个工作日内（尽力而为）
- 普通 bug 修复：随下一个 patch/minor（视严重度）
- 安全漏洞响应与修复窗口：见 `SECURITY.md`
