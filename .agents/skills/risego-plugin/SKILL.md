# 插件与云存储

适用版本：v2.0.0+（risego）

## 模块用途
插件 = 普通 Go module + 显式注册（编译期链接，无全局注册表）；契约实验性。
`storage/s3` 为独立 module（AWS S3 / MinIO / R2），核心 require 不含 AWS SDK。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
app := risego.New()
hello := plugin.Func("hello", "v0.1.0", func(app *risego.App, deps plugin.Deps) error {
	deps.Logger.Info("plugin registered", "name", "hello")
	// Register 只做中间件/关闭钩子/驱动装配；禁止调用 app.Routes
	return nil
})
if err := plugin.Register(app, plugin.Deps{}, hello); err != nil {
	return err
}
// 插件路由由导出的路由函数在唯一一次 app.Routes 中组合
app.Routes(func(r *risego.Router) {
	// helloRoutes(r)
})
```

## 常见反例
用 init() 或全局注册表自动注册（违反 D03 显式装配）；在 Register 内发起网络请求
（连接探测交给 `rise doctor` 或启动检查）；在 Register 内调用 `app.Routes`
（App.Routes 只能单次调用，路由应由导出函数在 bootstrap 中组合，ADR-102）；插件依赖核心 internal 包。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；插件 API 见 ADR-021（实验性：v2.x 内同样受 SemVer 门禁冻结，仅可能在下一 major 调整）。
- 插件模块独立版本与 go.mod；核心 require 不引入云 SDK。

## 测试要求
- 插件装配至少 1 个单测（重复 Name、注册失败路径）；驱动实现按边界契约补测试。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/adr/ADR-021-插件机制.md、storage/s3/README.md、CHANGELOG.md。

## S3 独立 module
```text
store, err := s3.New(ctx, s3.Config{
	Bucket: "uploads", Region: "us-east-1", Prefix: "media",
})
// 用法：Put/Get/Delete/URL/Exists；未命中统一 storage.not_found
```

## 交付检查
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./plugin/... -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
