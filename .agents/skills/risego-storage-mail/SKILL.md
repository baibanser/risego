# 文件存储与邮件

适用版本：v2.1.0+（risego）

## 模块用途
storage.Store 抽象本地与 S3 驱动；WithMaxBytes 限制对象大小；mail/smtp 支持 TLS/STARTTLS、MIME 与瞬时失败重试。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
localStore, err := local.New(rootDir)
if err != nil {
	return err
}
err = localStore.Put(ctx, "uploads/a.txt", reader,
	storage.WithContentType("text/plain"), storage.WithMaxBytes(1<<20))
m, err := smtp.NewWithPolicy(mail.SMTPConfig{
	Host: "smtp.example.com", Port: 587, From: "noreply@example.com",
}, mail.RetryPolicy{MaxRetries: 2, Backoff: 200 * time.Millisecond})
```

## 关键约定
- key 经 storage.ValidateKey 白名单校验；local 以 os.Root 防路径穿越/符号链接逃逸，文件 0600、子目录 0700。
- 超限返回 invalid_argument 并清理半成品；s3 为独立 module，真实端点联调需显式环境变量（RISEGO_TEST_S3_*）。
- 邮件经 `smtp.NewWithPolicy(cfg, mail.RetryPolicy{...})` 启用重试：DATA 命令前网络/4xx 临时错误重试，5xx/永久错误/ctx 取消不重试；DATA 后仅明确 4xx 重试，网络不确定状态不重发；模板/队列组合在应用层完成。

## 常见反例
把用户输入直接作为 S3 Endpoint；未设 RequireTLS 就明文发送；期待 mail 内置模板渲染或队列投递。

## 测试与门禁
```bash
go test ./storage/... ./mail/...
(cd storage/s3 && go test ./...)
```

## 参考
- `docs/01–06` 规范、`docs/adr/`、`CHANGELOG.md`；本 Skill 的公开符号由 skillcheck 对照 `api-surface.json` 校验。
