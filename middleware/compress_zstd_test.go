package middleware_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/middleware"
	"github.com/klauspost/compress/zstd"
)

// compressApp 构建返回大 JSON 的应用。
func compressApp() *risego.App {
	app := risego.New()
	app.Use(middleware.Compress())
	app.Routes(func(r *risego.Router) {
		r.Get("/big", func(c *risego.Context) error {
			return c.Success("ok", strings.Repeat("hello world ", 100))
		})
	})
	return app
}

const bigBody = `{"code":"ok","data":"` + `hello world ` + `hello world ` + `hello world "}`

func doCompressReq(t *testing.T, app *risego.App, acceptEncoding string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", "/big", nil)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

// zstd 客户端 → Content-Encoding: zstd，body 可 zstd 解压。
func TestCompressZstd(t *testing.T) {
	rec := doCompressReq(t, compressApp(), "zstd, gzip, br")
	if rec.Header().Get("Content-Encoding") != "zstd" {
		t.Fatalf("应选 zstd: %q", rec.Header().Get("Content-Encoding"))
	}
	dec, err := zstd.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	out, err := io.ReadAll(dec)
	if err != nil {
		t.Fatalf("zstd 解压失败: %v", err)
	}
	if !strings.Contains(string(out), "hello world") {
		t.Fatalf("解压内容不符: %q", string(out[:50]))
	}
}

// 仅 gzip → gzip 编码。
func TestCompressGzipFallback(t *testing.T) {
	rec := doCompressReq(t, compressApp(), "gzip")
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("应回退 gzip: %q", rec.Header().Get("Content-Encoding"))
	}
	gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(gr)
	if !strings.Contains(string(out), "hello world") {
		t.Fatal("gzip 解压内容不符")
	}
}

// 无 Accept-Encoding → 不压缩。
func TestCompressNoEncoding(t *testing.T) {
	rec := doCompressReq(t, compressApp(), "")
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("无头不应压缩: %q", rec.Header().Get("Content-Encoding"))
	}
}

// q=0 显式拒绝 → 不压缩该编码。
func TestCompressQ0Rejected(t *testing.T) {
	rec := doCompressReq(t, compressApp(), "zstd;q=0, gzip")
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("zstd;q=0 应拒绝，回退 gzip: %q", rec.Header().Get("Content-Encoding"))
	}
}

// Vary: Accept-Encoding 对可压缩响应始终设置（即使未压缩）。
func TestCompressVaryAlways(t *testing.T) {
	rec := doCompressReq(t, compressApp(), "") // 未压缩
	if rec.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("未压缩响应也应带 Vary: %q", rec.Header().Get("Vary"))
	}
	rec2 := doCompressReq(t, compressApp(), "zstd")
	if rec2.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("压缩响应应带 Vary: %q", rec2.Header().Get("Vary"))
	}
}
