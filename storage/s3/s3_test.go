package s3_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	s3drv "github.com/baibanser/risego/storage/s3"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/storage"
)

// capture 记录测试服务器收到的请求（S3 兼容端点）。
type capture struct {
	putPath string
	putCT   string
	putBody string
	object  bool
}

func (c *capture) handle(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		c.putPath, c.putCT, c.putBody = r.URL.Path, r.Header.Get("Content-Type"), string(b)
		c.object = true
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		if c.object && r.URL.Path == "/bucket/media/a.txt" {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("hello"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>missing</Message><RequestId>r1</RequestId></Error>`))
	case http.MethodHead:
		if c.object && r.URL.Path == "/bucket/media/a.txt" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	case http.MethodDelete:
		c.object = false
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusInternalServerError)
	}
}

func newTestStore(t *testing.T, cfg s3drv.Config) (*s3drv.Store, *capture) {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", "/dev/null")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/dev/null")

	c := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(c.handle))
	t.Cleanup(srv.Close)

	if cfg.Bucket == "" {
		cfg.Bucket = "bucket"
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	cfg.Endpoint = srv.URL
	cfg.PathStyle = true
	store, err := s3drv.New(context.Background(), cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return store, c
}

func codeOf(err error) string {
	var e *errs.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// TestStoreRoundTrip Put/Get/Exists/Delete 全流程（Prefix + Content-Type）。
func TestStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	store, c := newTestStore(t, s3drv.Config{Prefix: "media"})

	if err := store.Put(ctx, "a.txt", strings.NewReader("hello"),
		storage.WithContentType("text/plain")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if c.putPath != "/bucket/media/a.txt" {
		t.Fatalf("对象路径=%q，want /bucket/media/a.txt", c.putPath)
	}
	if c.putCT != "text/plain" {
		t.Fatalf("Content-Type=%q，want text/plain", c.putCT)
	}
	if !strings.Contains(c.putBody, "hello") {
		t.Fatalf("请求体未包含内容: %q", c.putBody)
	}

	rc, err := store.Get(ctx, "a.txt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	raw, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(raw) != "hello" {
		t.Fatalf("Get=%q，want hello", raw)
	}

	ok, err := store.Exists(ctx, "a.txt")
	if err != nil || !ok {
		t.Fatalf("Exists=%v,%v want true", ok, err)
	}

	if err := store.Delete(ctx, "a.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if ok, err := store.Exists(ctx, "a.txt"); err != nil || ok {
		t.Fatalf("删除后 Exists=%v,%v want false", ok, err)
	}
}

// TestGetMissing 未命中统一 storage.not_found（与 local 驱动一致）。
func TestGetMissing(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t, s3drv.Config{})
	_, err := store.Get(ctx, "missing.txt")
	if codeOf(err) != "storage.not_found" {
		t.Fatalf("未命中错误码=%q err=%v，want storage.not_found", codeOf(err), err)
	}
}

// TestPutRejectsInvalidKey 非法键在本地拒绝，不发起请求（storage.ValidateKey）。
func TestPutRejectsInvalidKey(t *testing.T) {
	ctx := context.Background()
	store, c := newTestStore(t, s3drv.Config{})
	if err := store.Put(ctx, "../escape", strings.NewReader("x")); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("路径穿越应 ErrInvalid: %v", err)
	}
	if c.putPath != "" {
		t.Fatalf("非法键不应发起请求，实际请求 %q", c.putPath)
	}
}

// TestURLPublicBaseURL PublicBaseURL 优先于预签名，不做网络请求。
func TestURLPublicBaseURL(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t, s3drv.Config{Prefix: "media", PublicBaseURL: "https://cdn.example.com/"})
	u, err := store.URL(ctx, "a.txt")
	if err != nil {
		t.Fatalf("URL: %v", err)
	}
	if u != "https://cdn.example.com/a.txt" {
		t.Fatalf("URL=%q", u)
	}
	// 显式 WithBaseURL 覆盖（与 local 驱动语义一致）
	u, err = store.URL(ctx, "a.txt", storage.WithBaseURL("https://other.example.com"))
	if err != nil || u != "https://other.example.com/a.txt" {
		t.Fatalf("WithBaseURL URL=%q,%v", u, err)
	}
}

// TestURLPresign 无公共地址时生成预签名 URL。
func TestURLPresign(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t, s3drv.Config{Prefix: "media"})
	u, err := store.URL(ctx, "a.txt")
	if err != nil {
		t.Fatalf("URL: %v", err)
	}
	if !strings.Contains(u, "X-Amz-Signature=") || !strings.Contains(u, "/bucket/media/a.txt") {
		t.Fatalf("预签名 URL 异常: %q", u)
	}
}

// v1.7.15：WithMaxBytes 超限拒绝（不发起 PutObject 请求）。
func TestS3MaxBytesRejected(t *testing.T) {
	ctx := context.Background()
	store, c := newTestStore(t, s3drv.Config{})
	err := store.Put(ctx, "big.bin", strings.NewReader(strings.Repeat("x", 11)), storage.WithMaxBytes(10))
	if codeOf(err) != "invalid_argument" {
		t.Fatalf("超限应 invalid_argument: %v", err)
	}
	if c.object {
		t.Fatal("超限不应写入对象")
	}
	if err := store.Put(ctx, "ok.bin", strings.NewReader("1234567890"), storage.WithMaxBytes(10)); err != nil {
		t.Fatalf("上限内应成功: %v", err)
	}
	if !c.object {
		t.Fatal("上限内应发起写入")
	}
}
