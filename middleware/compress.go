package middleware

import (
	"bytes"
	"compress/gzip"
	"strings"

	"github.com/baibanser/risego"
)

// Compress 压缩中间件（总纲 §6.3）：
// 仅对 application/json 与 text/* 且未 commit 的缓冲响应生效；
// SSE 与已 commit 的流式响应 MUST NOT 压缩。gzip 优先（zstd 随 v0.9 评估）。
func Compress() risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			err := next(c)
			if err != nil {
				return err
			}
			resp := c.Response()
			if resp.Committed() {
				return nil
			}
			if !acceptsGzip(c.Request().Header.Get("Accept-Encoding")) {
				return nil
			}
			ct := resp.Header().Get("Content-Type")
			if !compressible(ct) || len(resp.Body()) < 256 {
				return nil
			}
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			if _, err := zw.Write(resp.Body()); err != nil {
				return nil // 压缩失败降级为原文
			}
			if err := zw.Close(); err != nil {
				return nil
			}
			resp.SetBody(buf.Bytes())
			resp.Header().Set("Content-Encoding", "gzip")
			resp.Header().Add("Vary", "Accept-Encoding")
			return nil
		}
	}
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		if strings.HasPrefix(strings.TrimSpace(part), "gzip") {
			return true
		}
	}
	return false
}

func compressible(ct string) bool {
	return strings.HasPrefix(ct, "application/json") || strings.HasPrefix(ct, "text/")
}
