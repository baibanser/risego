// Package view 是页面模板的加载、名称解析与渲染层（ADR-022）。
//
// 边界：
//   - 只负责把模板渲染到 io.Writer；HTTP 状态码、Header 与错误脱敏由根包
//     Context 负责（D09 缓冲响应）。
//   - MUST NOT 依赖根包 github.com/baibanser/risego/v2，保持组件分层
//     （AGENTS.md 规则 1）；错误一律 *errs.Error（ADR-001）。
//   - 模板只能从 Config 指定的 fs.FS 或磁盘目录加载，不对外暴露"喂源码"接口，
//     避免绕过名称与安全检查。
//
// M1 实现范围：loader、名称解析（双模）、启动期编译、DevReload、view.* 错误码。
// ThinkPHP 风格语法（{$x}、{if}、{volist}、layout/extend）随 M2/M3 落地。
package view
