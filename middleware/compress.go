package middleware

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/baibanser/risego/v2"
	"github.com/klauspost/compress/zstd"
)

// Compress 压缩中间件（总纲 §6.3）：zstd 优先，回退 gzip（v1.1.2 交付）。
// 仅对 application/json 与 text/* 且未 commit 的缓冲响应生效；
// SSE 与已 commit 的流式响应 MUST NOT 压缩。
// Vary: Accept-Encoding 对所有可压缩响应设置（缓存一致性；压缩与否均设置）。
// Accept-Encoding 解析为简化语义：按编码出现优先 zstd > gzip，跳过 q=0 项（不做完整 q 排序）。
func Compress() risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			err := next(c)
			resp := c.Response()
			if resp.Committed() {
				return err
			}
			// 内层 wrapMapped 已把 handler 返回的 error 映射为缓冲响应（JSON 错误包络）；
			// Compress 按最终缓冲响应属性决定是否压缩，而非因 err != nil 跳过（ADR-102）。
			status := resp.Status()
			if status == http.StatusNoContent || status == http.StatusNotModified ||
				status == http.StatusPartialContent ||
				(status >= 100 && status < 200) {
				return err
			}
			ct := resp.Header().Get("Content-Type")
			if !compressible(ct) {
				return err
			}
			// Vary 对可压缩响应始终设置（无论最终是否压缩）；已有同名令牌时不重复追加。
			addVaryAcceptEncoding(resp.Header())
			// 已由 handler/其他中间件设置编码的响应不得二次压缩
			if resp.Header().Get("Content-Encoding") != "" {
				return err
			}
			enc := parseAcceptEncoding(c.Request().Header.Get("Accept-Encoding"))
			if enc == "" || len(resp.Body()) < 256 {
				return err
			}
			compressed, ok := compressBody(enc, resp.Body())
			if !ok {
				return err // 压缩失败降级为原文
			}
			resp.SetBody(compressed)
			resp.Header().Set("Content-Encoding", enc)
			resp.Header().Del("Content-Length") // 长度变化，交由底层重算
			return err
		}
	}
}

// compressBody 按编码压缩（sync.Pool 复用 writer）。
func compressBody(enc string, data []byte) ([]byte, bool) {
	var buf bytes.Buffer
	switch enc {
	case "zstd":
		encObj, _ := zstdWriterPool.Get().(*zstd.Encoder)
		defer zstdWriterPool.Put(encObj)
		encObj.Reset(&buf)
		if _, err := encObj.Write(data); err != nil {
			return nil, false
		}
		// Close 写出帧尾标记（完整独立帧）；Reset 复用时开启新帧
		if err := encObj.Close(); err != nil {
			return nil, false
		}
	case "gzip":
		encObj, _ := gzipWriterPool.Get().(*gzip.Writer)
		defer gzipWriterPool.Put(encObj)
		encObj.Reset(&buf)
		if _, err := encObj.Write(data); err != nil {
			return nil, false
		}
		if err := encObj.Close(); err != nil {
			return nil, false
		}
	default:
		return nil, false
	}
	return buf.Bytes(), true
}

var (
	gzipWriterPool = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}
	zstdWriterPool = sync.Pool{New: func() any {
		e, _ := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
		return e
	}}
)

// parseAcceptEncoding 解析 Accept-Encoding：优先 zstd > gzip，跳过 q<=0 或 q 值非法的项。
// 简化语义：不做完整 q 值排序（文档注明）；编码名/参数名大小写不敏感，参数顺序无关。
func parseAcceptEncoding(header string) string {
	zstdOK, gzipOK := false, false
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, params := part, ""
		if i := strings.Index(part, ";"); i >= 0 {
			name, params = strings.TrimSpace(part[:i]), part[i+1:]
		}
		name = strings.ToLower(name)
		if !acceptedEncoding(params) {
			continue
		}
		switch name {
		case "zstd":
			zstdOK = true
		case "gzip":
			gzipOK = true
		}
	}
	switch {
	case zstdOK:
		return "zstd"
	case gzipOK:
		return "gzip"
	}
	return ""
}

// acceptedEncoding 解析单个编码项的参数：仅 q 参数可拒绝该项（q=0 或非法 q），
// 未声明 q 默认接受；参数按分号分隔、键名大小写不敏感且顺序无关。
func acceptedEncoding(params string) bool {
	if strings.TrimSpace(params) == "" {
		return true
	}
	for _, kv := range strings.Split(params, ";") {
		kv = strings.TrimSpace(kv)
		if kv == "" {
			continue
		}
		key, val, ok := strings.Cut(kv, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
			continue
		}
		q, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		if err != nil || !(q > 0) { // NaN 或 <=0 均视为拒绝
			return false
		}
	}
	return true
}

func compressible(ct string) bool {
	return strings.HasPrefix(ct, "application/json") || strings.HasPrefix(ct, "text/")
}

// addVaryAcceptEncoding 仅在 Vary 中尚无 Accept-Encoding 令牌时追加，避免重复头值。
func addVaryAcceptEncoding(h http.Header) {
	for _, v := range h.Values("Vary") {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "*" || strings.EqualFold(part, "Accept-Encoding") {
				return
			}
		}
	}
	h.Add("Vary", "Accept-Encoding")
}
