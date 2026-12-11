package risego

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"sync"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/session"
	"github.com/baibanser/risego/validate"
)

// Context 是请求级上下文（文档 03 §4）：
// 内嵌 context.Context 可直接传给 Service；由框架池化管理，handler 返回后不得持有。
type Context struct {
	context.Context

	app        *App
	req        *http.Request
	w          http.ResponseWriter
	resp       *Response
	requestID  string
	pattern    string
	traceID    string
	locale     string
	logger     *slog.Logger
	formParsed bool
	jsonBody   map[string]any
	jsonErr    error
	sess       *session.Session
	user       any
}

var ctxPool = sync.Pool{New: func() any { return &Context{resp: &Response{}} }}

func acquire() *Context { return ctxPool.Get().(*Context) }
func release(c *Context) {
	if c.resp != nil && c.resp.committed {
		return // 不回收已 commit 的上下文，避免误用
	}
	c.app = nil
	c.req = nil
	c.Context = nil
	c.logger = nil
	ctxPool.Put(c)
}

func (c *Context) reset(app *App, w http.ResponseWriter, r *http.Request, requestID string) {
	c.app = app
	c.req = r
	c.w = w
	c.Context = r.Context()
	c.resp.reset()
	c.requestID = requestID
	c.formParsed = false
	c.jsonBody = nil
	c.jsonErr = nil
	c.sess = nil
	c.user = nil
	c.pattern = ""
	c.traceID = ""
	c.locale = ""
	if requestID != "" {
		c.logger = app.logger.With("request_id", requestID)
	} else {
		c.logger = app.logger
	}
}

// ---- 基础访问 ----

func (c *Context) Request() *http.Request      { return c.req }
func (c *Context) Writer() http.ResponseWriter { return c.w } // WrapHTTP 场景；缓冲期内直接写入会绕过 D09
func (c *Context) Response() *Response         { return c.resp }
func (c *Context) App() *App                   { return c.app } // 禁止经 App 获取 DB（文档 03 §4.2）
func (c *Context) RequestID() string           { return c.requestID }
func (c *Context) Logger() *slog.Logger        { return c.logger }
func (c *Context) User() any                   { return c.user } // auth 中间件装配；未认证为 nil
func (c *Context) ResponseCommitted() bool     { return c.resp.committed }

// Locale 当前请求 locale（middleware.Locale 装配或 Accept-Language 解析；
// 未设置时返回 "zh-CN"）。
func (c *Context) Locale() string {
	if c.locale != "" {
		return c.locale
	}
	return "zh-CN"
}

// SetLocale 由框架中间件装配 locale（lang.ParseAcceptLanguage / 自定义逻辑）。
func (c *Context) SetLocale(l string) { c.locale = l }

// Session 返回当前会话（middleware.Session 装配；未启用时为 nil）。
func (c *Context) Session() *session.Session { return c.sess }

// SetUser 由框架中间件装配认证用户（文档 03 §4.2）。
func (c *Context) SetUser(u any) { c.user = u }

// RoutePattern 命中的路由模板（如 /users/{id}）；未命中为 ""。
// 指标标签使用模板防高基数（总纲 §11.2）。
func (c *Context) RoutePattern() string { return c.pattern }

// SetRoutePattern 由路由层装配。
func (c *Context) SetRoutePattern(p string) { c.pattern = p }

// TraceID 当前请求 trace（middleware.Trace 装配；未启用为空）。
func (c *Context) TraceID() string { return c.traceID }

// SetTraceID 由框架中间件装配。
func (c *Context) SetTraceID(id string) { c.traceID = id }

// SetSession 由框架中间件装配会话。
func (c *Context) SetSession(s *session.Session) { c.sess = s }

// ---- 输入读取器（文档 03 §8.2） ----

func (c *Context) Query(key string) string { return c.req.URL.Query().Get(key) }

func (c *Context) QueryInt(key string, def int) int {
	return int(c.queryInt64(key, int64(def)))
}

func (c *Context) QueryInt64(key string, def int64) int64 {
	return c.queryInt64(key, def)
}

func (c *Context) queryInt64(key string, def int64) int64 {
	v := c.req.URL.Query().Get(key)
	if v == "" {
		return def
	}
	var n int64
	_, err := fmtSscan(v, &n)
	if err != nil {
		return def
	}
	return n
}

func (c *Context) Param(key string) string { return c.req.PathValue(key) }

func (c *Context) ParamInt64(key string) int64 {
	var n int64
	_, _ = fmtSscan(c.Param(key), &n)
	return n
}

func (c *Context) Header(key string) string { return c.req.Header.Get(key) }

func (c *Context) Cookie(key string) string {
	ck, err := c.req.Cookie(key)
	if err != nil {
		return ""
	}
	return ck.Value
}

// Post 读取表单/JSON body 字段（表单/JSON body 来源，文档 03 §8.2）。
func (c *Context) Post(key string) string {
	if v, ok := c.bodyMap()[key]; ok {
		return toString(v)
	}
	return ""
}

func (c *Context) PostInt64(key string) int64 {
	if v, ok := c.bodyMap()[key]; ok {
		return toInt64(v)
	}
	return 0
}

func (c *Context) bodyMap() map[string]any {
	if c.jsonBody != nil || c.jsonErr != nil {
		return c.jsonBody
	}
	switch contentTypeOf(c.req) {
	case "application/json":
		var m map[string]any
		if err := json.NewDecoder(c.req.Body).Decode(&m); err != nil {
			c.jsonErr = err
		} else {
			c.jsonBody = m
		}
	case "application/x-www-form-urlencoded", "multipart/form-data":
		c.parseForm()
		c.jsonBody = map[string]any{}
		for k, vs := range c.req.PostForm {
			if len(vs) > 0 {
				c.jsonBody[k] = vs[0]
			}
		}
	default:
		c.jsonBody = map[string]any{}
	}
	return c.jsonBody
}

func (c *Context) parseForm() {
	if !c.formParsed {
		_ = c.req.ParseForm()
		c.formParsed = true
	}
}

// ---- Bind（文档 03 §8.1：单一来源，无多来源合并） ----

// Bind 按 Content-Type 决定单一来源解码进 dst，随后执行结构体验证。
// 验证失败返回 *validate.Errors（映射为 422，文档 06 §5）。
func (c *Context) Bind(dst any) error {
	switch contentTypeOf(c.req) {
	case "application/json":
		if err := json.NewDecoder(c.req.Body).Decode(dst); err != nil {
			return errs.Wrap(err, "invalid_argument", "请求体 JSON 解析失败")
		}
	case "application/x-www-form-urlencoded", "multipart/form-data":
		c.parseForm()
		if err := decodeForm(c.req.PostForm, dst); err != nil {
			return errs.Wrap(err, "invalid_argument", "表单解析失败")
		}
	default: // GET/DELETE 及未声明类型 → query
		if err := decodeForm(c.req.URL.Query(), dst); err != nil {
			return errs.Wrap(err, "invalid_argument", "查询参数解析失败")
		}
	}
	return validate.Struct(dst)
}

// decodeForm 最小实现：反射填充 string/int/bool 字段（form/query 标签优先）。
func decodeForm(src url.Values, dst any) error { return fillForm(src, dst) }

// ---- 兼容层（文档 03 §8.4，P1，不推荐新代码使用） ----

// Input 按固定顺序 body > form > query > path 查找（ADR-006）。
func (c *Context) Input(key string, def ...any) any {
	if v, ok := c.bodyMap()[key]; ok && v != nil {
		return v
	}
	c.parseForm()
	if vs, ok := c.req.PostForm[key]; ok && len(vs) > 0 {
		return vs[0]
	}
	if vs, ok := c.req.URL.Query()[key]; ok && len(vs) > 0 {
		return vs[0]
	}
	if pv := c.Param(key); pv != "" {
		return pv
	}
	if len(def) > 0 {
		return def[0]
	}
	return nil
}

// All 合并输入集合；仅用于日志/审计，不用于业务。
func (c *Context) All() map[string]any {
	m := map[string]any{}
	c.parseForm()
	for k, vs := range c.req.URL.Query() {
		if len(vs) > 0 {
			m[k] = vs[0]
		}
	}
	for k, vs := range c.req.PostForm {
		if len(vs) > 0 {
			m[k] = vs[0]
		}
	}
	for k, v := range c.bodyMap() {
		m[k] = v
	}
	return m
}

// Only 白名单裁剪（防批量赋值，S09）。
func (c *Context) Only(keys ...string) map[string]any {
	return pick(c.All(), keys)
}

// Except 黑名单裁剪。
func (c *Context) Except(keys ...string) map[string]any {
	all := c.All()
	for _, k := range keys {
		delete(all, k)
	}
	return all
}

func pick(all map[string]any, keys []string) map[string]any {
	m := make(map[string]any, len(keys))
	for _, k := range keys {
		if v, ok := all[k]; ok {
			m[k] = v
		}
	}
	return m
}
