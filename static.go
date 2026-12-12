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
// http.ServeFile + 路径规范化 + 符号链接包含性检查，拒绝穿越与逃逸。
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
	pattern := strings.TrimSuffix(prefix, "/") + "/{path...}"
	r.register(http.MethodGet, pattern, func(c *Context) error {
		return serveStatic(c, rootEval, c.Param("path"))
	}, nil, "")
	// prefix 本身 → 默认索引（存在时）
	r.register(http.MethodGet, strings.TrimSuffix(prefix, "/"), func(c *Context) error {
		return serveStatic(c, rootEval, "index.html")
	}, nil, "")
}

func serveStatic(c *Context, rootEval, rel string) error {
	if rel == "" {
		return c.writeErr(errs.ErrNotFound)
	}
	// 拒绝路径分隔符逃逸：Join 已清理 ..，EvalSymlinks 再验证真实落点
	full := filepath.Join(rootEval, filepath.FromSlash(rel))
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return c.writeErr(errs.ErrNotFound)
	}
	if real != rootEval && !strings.HasPrefix(real, rootEval+string(os.PathSeparator)) {
		return c.writeErr(errs.ErrNotFound) // 符号链接逃逸（S11）
	}
	fi, err := os.Stat(real)
	if err != nil || fi.IsDir() {
		return c.writeErr(errs.ErrNotFound)
	}
	c.flushHeaders() // 状态码交给 http.ServeFile（含 304/206）
	http.ServeFile(c.w, c.Request(), real)
	return nil
}
