# storage/s3 —— S3 兼容对象存储驱动（独立 module）

v1.5.0 的首个插件模块（ADR-021）：实现 `storage.Store`，AWS SDK 等重依赖
只出现在本 module，核心 `require` 不引入。

- 模块路径：`github.com/baibanser/risego/storage/s3`
- 版本：独立 tag（`storage/s3/v0.1.0`），依赖 `risego v1.4.0+`
- 支持：AWS S3、MinIO、Cloudflare R2 等 S3 兼容端点

## 用法

```go
import (
    s3driver "github.com/baibanser/risego/storage/s3"
)

store, err := s3driver.New(ctx, s3driver.Config{
    Bucket:    "uploads",
    Region:    "us-east-1",
    Prefix:    "media",       // 可选
    PathStyle: false,         // MinIO 通常为 true
})
```

凭证走 AWS 默认链（环境变量 / IRSA / 实例角色），驱动不接收用户可控 URL。

## 配置项

| 字段 | 说明 |
| --- | --- |
| `Bucket` | 必填 |
| `Region` | 可选，空则按 SDK 默认链 |
| `Endpoint` | 可选，兼容服务地址（仅启动配置；S12） |
| `PathStyle` | MinIO 等通常需要 `true` |
| `Prefix` | 对象键前缀 |
| `PublicBaseURL` | 非空时 `URL()` 直接拼接，不做预签名 |
| `URLExpiry` | 预签名有效期，默认 15 分钟 |

## MinIO 本地联调

```text
Endpoint:  http://127.0.0.1:9000
PathStyle: true
环境变量:  AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY
```

## 错误语义

与 `storage/local` 一致：未命中统一 `storage.not_found`；其余故障报错，
不静默降级。

## 测试

```bash
cd storage/s3 && go test ./...
```

单测用 `httptest` 模拟 S3 兼容端点（无需真实云服务或容器）。

## 真实环境联调测试（v1.7.15）

默认单测仅使用 `httptest` 模拟端点；真实 MinIO/AWS S3 联调由环境变量显式启用并自动跳过：

```bash
cd storage/s3
RISEGO_TEST_S3_ENDPOINT=http://127.0.0.1:9000 \
RISEGO_TEST_S3_BUCKET=your-bucket \
RISEGO_TEST_S3_REGION=us-east-1 \
AWS_ACCESS_KEY_ID=minioadmin AWS_SECRET_ACCESS_KEY=minioadmin \
go test -tags integration -run TestS3RealEndpoint ./...
```

覆盖 Put/Get/Exists/预签名 URL/Delete/未命中错误语义与 `storage.WithMaxBytes` 上限。
