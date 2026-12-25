# 文件存储与邮件（应用开发）

适用版本：v2.1.0+（risego）

## 模块用途
文件读写面向 `storage.Store` 接口编程：本地磁盘用 `storage/local.New(dir)`，S3/MinIO/R2 用独立模块 `github.com/baibanser/risego/storage/s3`（不在核心依赖内引入 AWS SDK）。邮件实现 `mail.Mailer` 接口，SMTP 驱动在 `mail/smtp`（支持 TLS/STARTTLS 与 `NewWithPolicy` 重试策略）。

## 正确 API

```go
package demo

import (
	"context"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/mail"
	"github.com/baibanser/risego/v2/mail/smtp"
	"github.com/baibanser/risego/v2/storage"
	"github.com/baibanser/risego/v2/storage/local"
)

func UploadAndSend(ctx context.Context) error {
	store, err := local.New("./storage/app")
	if err != nil {
		return err
	}
	var st storage.Store = store // 面向接口：后续换 S3 不改业务代码
	if err := st.Put(ctx, "avatars/1.txt", strings.NewReader("hello"),
		storage.WithContentType("text/plain; charset=utf-8"),
		storage.WithMaxBytes(1<<20), // 限制最大 1MiB，超限返回错误
	); err != nil {
		return err
	}
	rc, err := st.Get(ctx, "avatars/1.txt")
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	mailer, err := smtp.NewWithPolicy(mail.SMTPConfig{
		Host: "localhost", Port: 1025, From: "noreply@example.com", Timeout: 10 * time.Second,
	}, mail.RetryPolicy{MaxRetries: 2, Backoff: 200 * time.Millisecond})
	if err != nil {
		return err
	}
	return mailer.Send(ctx, mail.Message{
		To: []string{"user@example.com"}, Subject: "欢迎", Text: "您的文件已上传。",
	})
}
```

## 常见反例
- 上传不限制 `WithMaxBytes`（用户上传超大文件耗尽磁盘/带宽）。
- 把用户输入的文件名直接拼路径而不清洗（路径穿越风险，须用安全 key/UUID 命名）。
- 用 `fmt.Sprint` 拼邮件 HTML 而不转义用户输入（XSS/邮件头注入）。
- 在 Web 请求热路径同步发送大批量邮件（改为 `queue` 异步投递）。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2/storage
- https://pkg.go.dev/github.com/baibanser/risego/v2/mail
