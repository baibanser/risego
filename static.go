package risego

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/baibanser/risego/errs"
)

func randRead(b []byte) (int, error) { return rand.Read(b) }

func hexEncode(b []byte) string { return hex.EncodeToString(b) }

// Static 注册静态资源服务（总纲 §6.2，S11）：
// 使用 os.Root 将文件访问限制在 root 目录内（防符号链接逃逸与路径穿越），
// 每请求不再执行 EvalSymlinks/Stat 的 TOCTOU 路径检查；Range/ETag 由 ServeContent 提供。
// prefix 如 "/assets"，root 为磁盘目录。
func (r *Router) Static(prefix, root string) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		panic(fmt.Sprintf("router: Static root 解析失败 %q: %v", root, err))
	}
	rootEval, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		panic(fmt.Sprintf("router: Static root 不存在 %q: %v", root, err))
	}
	rootFS, err := os.OpenRoot(rootEval)
	if err != nil {
		panic(fmt.Sprintf("router: Static root 打开失败 %q: %v", root, err))
	}
	pattern := strings.TrimSuffix(prefix, "/") + "/{path...}"
	r.register(http.MethodGet, pattern, func(c *Context) error {
		return serveStatic(c, rootFS, c.Param("path"))
	}, nil, "")
	// prefix 本身 → 默认索引（存在时）
	r.register(http.MethodGet, strings.TrimSuffix(prefix, "/"), func(c *Context) error {
		return serveStatic(c, rootFS, "index.html")
	}, nil, "")
}

func serveStatic(c *Context, root *os.Root, rel string) error {
	if rel == "" || strings.Contains(rel, "\\") || strings.HasPrefix(rel, "/") {
		return c.writeErr(errs.ErrNotFound)
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return c.writeErr(errs.ErrNotFound)
		}
	}
	f, err := root.Open(rel)
	if err != nil {
		return c.writeErr(errs.ErrNotFound)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		return c.writeErr(errs.ErrNotFound)
	}
	c.Response().Header().Set("Cache-Control", "public, max-age=3600")
	c.flushHeaders() // 只复制 Header；状态码与 Range/304 由 ServeContent 处理
	http.ServeContent(c.w, c.Request(), fi.Name(), fi.ModTime(), f)
	return nil
}
