package risego

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

// Static 注册静态资源服务（总纲 §6.2，S11）：
// 使用 os.Root 将文件访问限制在 root 目录内（防符号链接逃逸与路径穿越），
// 每请求不再执行 EvalSymlinks/Stat 的 TOCTOU 路径检查；Range/ETag 由 ServeContent 提供。
// prefix 如 "/assets"，root 为磁盘目录。
func (r *Router) Static(prefix, root string) {
	r.ensureMutable()
	r.registerStatic("", nil, "", prefix, root)
}

// registerStatic 注册静态资源（Router/Group 共用；挂父分组前缀与中间件）。
func (r *Router) registerStatic(basePrefix string, mws []Middleware, group, prefix, root string) {
	r.ensureMutable()
	if prefix == "" || prefix == "/" {
		panic(fmt.Sprintf("router: Static prefix 不能为空或根路径: %q", prefix))
	}
	full := prefix
	if basePrefix != "" {
		full = joinGroupPath(basePrefix, prefix)
	} else {
		if !strings.HasPrefix(prefix, "/") {
			panic(fmt.Sprintf("router: Static prefix 必须以 / 开头: %q", prefix))
		}
		if strings.Contains(prefix, "//") {
			panic(fmt.Sprintf("router: Static prefix 不得包含 //: %q", prefix))
		}
	}
	full = strings.TrimRight(full, "/")
	if full == "" {
		panic(fmt.Sprintf("router: Static prefix 不能为空或根路径: %q", prefix))
	}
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
	// 目录句柄在 StageClose（HTTP 排空之后）确定性关闭，避免仅依赖 GC finalizer（ADR-102）。
	r.app.OnShutdown(StageClose, "static:"+full, func(context.Context) error {
		return rootFS.Close()
	})
	pattern := full + "/{path...}"
	r.register(http.MethodGet, pattern, func(c *Context) error {
		rel := c.Param("path")
		if rel == "" {
			rel = "index.html" // /assets/ 与 /assets 一致尝试默认索引
		}
		return serveStatic(c, rootFS, rel)
	}, mws, group)
	// prefix 本身 → 默认索引（存在时）
	r.register(http.MethodGet, full, func(c *Context) error {
		return serveStatic(c, rootFS, "index.html")
	}, mws, group)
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
	// 经 directResponseWriter 同步 206/304/416 等直写状态到 Response.Status（供观测中间件读取）。
	http.ServeContent(&directResponseWriter{c: c, head: c.req.Method == http.MethodHead}, c.Request(), fi.Name(), fi.ModTime(), f)
	return nil
}
