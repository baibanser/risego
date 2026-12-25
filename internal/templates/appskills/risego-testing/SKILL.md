# 测试（应用开发）

适用版本：v2.1.1+（risego）

## 模块用途
应用测试直接对 `app.Handler()`（`http.Handler`）使用标准库 `net/http/httptest` 发起请求，无需监听端口；仓储/服务单测可传 mock `database.Executor` 或连测试 PostgreSQL。涉及框架内部 PG 测试标签约定时，`integration` 构建标签用于框架仓库测试，应用仓库按自身 `go test ./...` 组织。

## 正确 API

```go
package demo

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/baibanser/risego/v2"
)

func TestHealthz(t *testing.T) {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/healthz", func(ctx *risego.Context) error {
			return ctx.JSON(map[string]string{"status": "ok"})
		})
	})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["status"] != "ok" {
		t.Fatalf("unexpected body %q err=%v", rec.Body.String(), err)
	}
}
```

日常验收命令（在应用根目录执行）：
```bash
go vet ./...
go test ./... -count=1
go run . route:list --json
```

## 常见反例
- 单测里连开发库/共享库且不回滚（应使用事务回滚、独立 schema/库或 mock `Executor`）。
- 测试断言只检查 HTTP 200 而不校验响应体/副作用（写库条数、错误码、Cookie）。
- 测试依赖用例执行顺序（`t.Parallel` 下共享可变全局状态导致偶发失败）。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2#App.Handler
