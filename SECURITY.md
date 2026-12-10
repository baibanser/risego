# Security Policy（总纲 §15.5）

## 报告渠道

安全漏洞请**私密**报告，不要公开 Issue：

- 邮箱：security@baibanser.dev（占位域名，v1.0.0 发布前替换为实际邮箱）
- GitHub：Security → Advisories → Report a vulnerability

请包含：影响版本、复现步骤/最小 PoC、影响评估、修复建议（如有）。

## 响应承诺

1. **48 小时内**确认收到并给出负责人。
2. **7 天内**给出初步评估（严重级/影响面/时间表）。
3. 修复发布窗口：
   - Critical（可远程利用、无交互）：**7 天内**补丁版本
   - High：30 天内
   - Medium/Low：随下一个 minor
4. **90 天**协调披露窗口：到期或修复发布（以先到者为准）后公开披露，
   并在 CHANGELOG 标注与 CVE（如申请）。

## 支持版本

| 版本 | 支持 |
| --- | --- |
| v1.0.x | ✅ 完整支持（安全补丁） |
| < v1.0.0 | ❌ 请升级 |

## 安全设计基线

S01–S20（总纲 §10）为验收门禁，映射见 `docs/security-checklist.md`；
依赖漏洞扫描（govulncheck）在 CI 每次构建执行。
