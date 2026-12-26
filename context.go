package risego

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/session"
	"github.com/baibanser/risego/v2/tenant"
	"github.com/baibanser/risego/v2/validate"
)

// Context 是请求级上下文（文档 03 §4）：
// 内嵌 context.Context 可直接传给 Service；生命周期仅限单请求，handler 返回后不得持有（SEC-004 起不再池化）。
type Context struct {
	context.Context

	app          *App
	req          *http.Request
	w            http.ResponseWriter
	resp         *Response
	requestID    string
	pattern      string
	traceID      string
	locale       string
	tenantID     tenant.ID
	logger       atomic.Pointer[slog.Logger] // P-05：惰性装配缓存（并发安全）
	bodyLimit    int64                       // 已声明的最严请求体上限（BodyLimit；0 = 仅全局 WithMaxUpload 上限）
	bodyConsumed int64                       // 请求体已读取字节数（含表单预解析；供后置 BodyLimit 校验）
	formParsed   bool
	formErr      error
	jsonBody     map[string]any
	jsonErr      error
	jsonParsed   bool
	bodyRead     bool
	bodyBytes    []byte
	bodyErr      error
	queryVals    url.Values
	queryLoad    bool
	errHandled   bool
	sess         *session.Session
	user         any
	// userClearer 缓存最近一次主体的“清除上下文”能力（*auth.Principal 实现），
	// 用于 SetUser(nil)/切换到无 WithContext 的自定义主体时清除旧 Principal（SEC-02）。
	userClearer interface {
		ClearContext(context.Context) context.Context
	}
	// identityGen 每次 SetUser/SetTenantID 变化递增，供 SetContext.restore 判断内层是否
	// 改写身份并保留身份上下文（COR-01），无身份变化时恢复零分配（PERF-01）。
	identityGen uint64
	// ctxGen/reqCtxGen 惰性物化 Request().Context()（PERF-01）：replaceContext 只递增
	// ctxGen，Request() 在二者不一致时才执行一次 req.WithContext，从而合并同请求内
	// Trace/RequestTimeout/SetUser/SetTenantID 的多层 context 写入为至多一次堆拷贝。
	ctxGen    uint64
	reqCtxGen uint64
	// uploadClosers 请求内 Context.File 打开的文件句柄，请求结束统一关闭。
	uploadClosers  []io.Closer
	allowedMethods []string // 405 包络可用方法（P-06：预编译 handler 从 Context 读取）
}

// SEC-004：Context 不再池化。原 sync.Pool 方案基准实测无收益
// （Response.reset 每次 make(http.Header)，复用比新建多一次分配），
// 且池化对象的 release → reset 间隙会残留请求级引用，生命周期复杂度高。
// 每请求新建 Context，彻底消除跨请求数据串用的可能。
func (c *Context) reset(app *App, w http.ResponseWriter, r *http.Request, requestID string) {
	c.app = app
	c.req = r
	c.w = w
	c.Context = r.Context()
	c.resp.reset()
	c.requestID = requestID
	c.bodyLimit = 0
	c.bodyConsumed = 0
	c.formParsed = false
	c.formErr = nil
	c.jsonBody = nil
	c.jsonErr = nil
	c.jsonParsed = false
	c.bodyRead = false
	c.bodyBytes = nil
	c.bodyErr = nil
	c.queryVals = nil
	c.queryLoad = false
	c.errHandled = false
	c.sess = nil
	c.user = nil
	c.userClearer = nil
	c.identityGen = 0
	c.ctxGen = 1
	c.reqCtxGen = 1
	c.uploadClosers = nil
	c.allowedMethods = nil
	c.pattern = ""
	c.traceID = ""
	c.locale = ""
	c.tenantID = ""
	c.logger.Store(nil) // P-05：日志惰性装配，首次 Logger() 时按 request_id/trace_id 构造
}

// ---- 基础访问 ----

// query 缓存解析后的 URL 查询参数（v1.7.4 P-07：Query/Input/All/Bind 复用）。
func (c *Context) query() url.Values {
	if !c.queryLoad {
		c.queryVals = c.req.URL.Query()
		c.queryLoad = true
	}
	return c.queryVals
}

// Request 返回当前请求；若内嵌 context.Context 已变化且尚未物化，则先同步到
// Request().Context()（PERF-01 惰性物化，通常每请求至多一次 http.Request 浅拷贝）。
func (c *Context) Request() *http.Request {
	if c.req != nil && c.reqCtxGen != c.ctxGen {
		c.req = c.req.WithContext(c.Context)
		c.reqCtxGen = c.ctxGen
	}
	return c.req
}

// SetContext 同时替换内嵌 context.Context 与 Request().Context()，并返回恢复函数。
// 请求级 context 中间件（RequestTimeout/Trace 等）应 defer restore()。
// 恢复时只撤销本次临时 context（deadline/span 等），保留内层通过 SetUser/SetTenantID
// 写入的身份与租户，使外层观测读取 c.Context / Request().Context() / c.User() 一致
// （COR-01/PERF-01）；任何对 context 的改写都应经本方法（或 SetUser/SetTenantID），
// 不要直接赋值 c.Context 字段（否则 Request().Context() 不会同步）。
func (c *Context) SetContext(ctx context.Context) (restore func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	prev := c.Context
	prevReq := c.req
	prevGen := c.ctxGen
	prevReqGen := c.reqCtxGen
	prevIdentity := c.identityGen
	c.replaceContext(ctx)
	return func() {
		restored := prev
		identityChanged := c.identityGen != prevIdentity
		if identityChanged {
			restored = c.contextWithIdentity(prev)
		}
		c.Context = restored
		cur := c.req
		if prevReq != nil && cur != nil && prevReq != cur {
			// 内层物化过 Request()：回写 Body/Form 等可变字段并复用进入前指针。
			prevReq.Body = cur.Body
			prevReq.GetBody = cur.GetBody
			prevReq.Form = cur.Form
			prevReq.PostForm = cur.PostForm
			prevReq.MultipartForm = cur.MultipartForm
			c.req = prevReq
		}
		if !identityChanged {
			// 精确恢复进入前的物化状态：prevReq 已携带 prev 时不标脏（零拷贝）；
			// 若进入前本就有未物化写入则保持 dirty，稍后 Request() 再同步。
			c.ctxGen = prevGen
			c.reqCtxGen = prevReqGen
			return
		}
		// 身份有变化：restored 为重建后的 context，标脏以便 Request() 惰性物化。
		c.ctxGen++
		c.reqCtxGen = 0
	}
}

// replaceContext 内部唯一 context 写入入口：更新内嵌 Context 并标脏请求上下文；
// Request().Context() 在下次 Request() 时按需物化（PERF-01 惰性物化）。
func (c *Context) replaceContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.Context = ctx
	c.ctxGen++
}

// contextWithIdentity 在 base 上重建当前请求身份（主体/租户），供 SetContext 恢复外层
// 观测时保留内层写入的身份（COR-01）。
func (c *Context) contextWithIdentity(base context.Context) context.Context {
	ctx := base
	if c.user != nil {
		if binder, ok := c.user.(interface {
			WithContext(context.Context) context.Context
		}); ok {
			ctx = binder.WithContext(ctx)
		}
	} else if c.userClearer != nil {
		ctx = c.userClearer.ClearContext(ctx)
	}
	if c.tenantID != "" {
		ctx = tenant.WithID(ctx, c.tenantID)
	}
	return ctx
}

// Writer 返回底层原始 http.ResponseWriter，仅供 http.MaxBytesReader 包装请求体或 WrapHTTP
// 桥接外部 handler 等适配场景作参数传入；切勿直接向它写响应体/Header（会绕过 D09 缓冲模型，
// 导致后续 ctx.JSON/ctx.View 输出重复或状态码冲突）。业务响应一律用 ctx.JSON/Success/View 等。
func (c *Context) Writer() http.ResponseWriter { return c.w }
func (c *Context) Response() *Response         { return c.resp }
func (c *Context) App() *App                   { return c.app } // 禁止经 App 获取 DB（文档 03 §4.2）
func (c *Context) RequestID() string           { return c.requestID }

// Logger 返回请求日志（惰性构造并缓存，附带 request_id/trace_id；无日志输出时不产生 With 分配）。
func (c *Context) Logger() *slog.Logger {
	if l := c.logger.Load(); l != nil {
		return l
	}
	base := slog.Default()
	if c.app != nil && c.app.logger != nil {
		base = c.app.logger
	}
	l := base
	if c.requestID != "" {
		l = l.With("request_id", c.requestID)
	}
	if c.traceID != "" {
		l = l.With("trace_id", c.traceID)
	}
	c.logger.Store(l)
	return l
}
func (c *Context) User() any               { return c.user } // auth 中间件装配；未认证为 nil
func (c *Context) ResponseCommitted() bool { return c.resp.committed }

// RemoteIP 直连对端 IP（去掉端口的 RemoteAddr，Q2a）：框架 IP 语义的
// 单一来源。SplitHostPort 失败（如无端口）时原样返回。
func (c *Context) RemoteIP() string {
	host, _, err := net.SplitHostPort(c.req.RemoteAddr)
	if err != nil {
		return c.req.RemoteAddr
	}
	return host
}

// ClientIP 客户端 IP（Q2a，单一来源策略）：
//   - 无受信代理配置（WithTrustedProxies），或直连地址不在受信网段
//     → 返回 RemoteIP()，X-Forwarded-For 一律忽略（S15 默认拒绝）；
//   - 直连地址受信 → 读 X-Forwarded-For，从右向左跳过受信跳，第一个
//     非受信地址即客户端 IP；全部为受信跳时取最左一项；XFF 缺失或含
//     非法项 → 回退 RemoteIP()。
//
// 仅认 X-Forwarded-For，不读 X-Real-IP 等其他头（避免多套信任逻辑）。
func (c *Context) ClientIP() string {
	peer := c.RemoteIP()
	if len(c.app.trusted) == 0 {
		return peer
	}
	peerAddr, err := netip.ParseAddr(peer)
	if err != nil || !trustedContains(c.app.trusted, peerAddr) {
		return peer
	}
	xff := c.req.Header.Get("X-Forwarded-For")
	if xff == "" {
		return peer
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			return peer // XFF 含非法项 → 不信任整条链，回退直连地址
		}
		if trustedContains(c.app.trusted, ip) && i > 0 {
			continue // 右侧受信跳，继续向左
		}
		return ip.String() // 第一个非受信跳；或最左一项（全受信链）
	}
	return peer
}

func trustedContains(prefixes []netip.Prefix, ip netip.Addr) bool {
	for _, p := range prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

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
// 当 u 实现 WithContext(context.Context) context.Context（如 *auth.Principal）时
// 同步内嵌 context.Context 与 Request().Context()，保证 c.User() 与 auth.CurrentUser
// 单一数据源一致；SetUser(nil) 或切换到自定义主体时会显式清除旧 Principal，避免
// 残留旧权限（ADR-102/SEC-02/COR-01）。
func (c *Context) SetUser(u any) {
	old := c.user
	ctx := c.Context
	clearOld := func() {
		if old != nil {
			if clearer, ok := old.(interface {
				ClearContext(context.Context) context.Context
			}); ok {
				ctx = clearer.ClearContext(ctx)
				c.userClearer = clearer
				return
			}
		}
		if c.userClearer != nil {
			ctx = c.userClearer.ClearContext(ctx)
		}
	}
	if u != nil {
		if binder, ok := u.(interface {
			WithContext(context.Context) context.Context
		}); ok {
			clearOld()
			ctx = binder.WithContext(ctx)
		} else {
			clearOld()
		}
		c.user = u
	} else {
		clearOld()
		c.user = nil
	}
	c.identityGen++
	c.replaceContext(ctx)
}

// TenantID 当前请求租户（middleware.TenantFromClaim/RequireTenant 装配；未设置为空）。
// 跨层授权/数据隔离必须以标准 context.Context 的 tenant.FromContext/Require 为准。
func (c *Context) TenantID() tenant.ID { return c.tenantID }

// SetTenantID 由框架中间件装配租户；同步 tenant.WithID(c.Context, id) 与
// Request().Context()，保证 c.TenantID() 与 tenant.FromContext(c)/tenant.Require(c)
// 单一数据源一致（ADR-102/COR-01）。
func (c *Context) SetTenantID(id tenant.ID) {
	c.tenantID = id
	c.identityGen++
	c.replaceContext(tenant.WithID(c.Context, id))
}

// SetBodyLimit 收紧当前请求体的最严上限（由 middleware.BodyLimit 调用；业务层优先直接
// 使用该中间件）。无论调用顺序在表单预解析之前或之后均生效：上限只收紧不放松；
// 若请求体已被提前读取且超过 n，返回 *http.MaxBytesError（映射 413 payload_too_large）。
func (c *Context) SetBodyLimit(n int64) error {
	if n <= 0 {
		return errInvalid("请求体上限必须 > 0")
	}
	if c.bodyLimit > 0 && n >= c.bodyLimit {
		return nil
	}
	c.bodyLimit = n
	if c.bodyConsumed > n {
		return &http.MaxBytesError{Limit: n}
	}
	if c.req != nil && c.req.Body != nil && c.req.Body != http.NoBody && !c.bodyRead && !c.formParsed {
		remaining := n - c.bodyConsumed
		// remaining == 0 表示已恰好读满上限：不立即报错，继续包一层 limit=0 的
		// MaxBytesReader，仅在后续再次读出字节时才返回 MaxBytesError（COR-05）。
		c.req.Body = http.MaxBytesReader(c.w, c.req.Body, remaining)
	}
	return nil
}

// bodyCountingReadCloser 统计请求体已读取字节（含 CSRF 等提前表单解析）。
type bodyCountingReadCloser struct {
	r io.ReadCloser
	n *int64
}

func (b *bodyCountingReadCloser) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	*b.n += int64(n)
	return n, err
}

func (b *bodyCountingReadCloser) Close() error { return b.r.Close() }

// RoutePattern 命中的路由模板（如 /users/{id}）；未命中为 ""。
// 指标标签使用模板防高基数（总纲 §11.2）。
func (c *Context) RoutePattern() string { return c.pattern }

// SetRoutePattern 由路由层装配。
func (c *Context) SetRoutePattern(p string) { c.pattern = p }

// TraceID 当前请求 trace（middleware.Trace 装配；未启用为空）。
func (c *Context) TraceID() string { return c.traceID }

// SetTraceID 由框架中间件装配（v1.4.0 E1）：此后 c.Logger() 携带 trace_id
// （兑现总纲 §11.1/docs/03 §4.2「Logger 已附带 request_id/trace_id」承诺）；
// 会话日志采用惰性装配，更新 traceID 后使缓存 logger 失效以下次重建。
func (c *Context) SetTraceID(id string) {
	c.traceID = id
	c.logger.Store(nil)
}

// SetSession 由框架中间件装配会话。
func (c *Context) SetSession(s *session.Session) { c.sess = s }

// ---- 输入读取器（文档 03 §8.2） ----

func (c *Context) Query(key string) string { return c.query().Get(key) }

func (c *Context) QueryInt(key string, def int) int {
	return int(c.queryInt64(key, int64(def)))
}

func (c *Context) QueryInt64(key string, def int64) int64 {
	return c.queryInt64(key, def)
}

func (c *Context) queryInt64(key string, def int64) int64 {
	v := c.query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

func (c *Context) Param(key string) string { return c.req.PathValue(key) }

// ParamInt64 读取整型路径参数；缺失或非十进制整数返回 0（与合法值 0 不可区分）。
// 需要严格校验时使用 ParamInt64E，或先 Param + strconv.ParseInt / ParamUUID。
func (c *Context) ParamInt64(key string) int64 {
	n, err := strconv.ParseInt(c.Param(key), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// ParamInt64E 严格读取整型路径参数；缺失、非十进制或越界返回 invalid_argument（422）。
func (c *Context) ParamInt64E(key string) (int64, error) {
	raw := c.Param(key)
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, errs.ErrInvalid.
			WithMessage(fmt.Sprintf("路径参数 %q 缺失或非 int64 整数：得到 %q", key, raw)).
			WithCause(err)
	}
	return n, nil
}

// uuidRe UUID 格式（8-4-4-4-12 十六进制；不引第三方依赖）。
var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ParamUUID 路径参数并校验 UUID 格式（v1.4.0 A2，审计 F-10）。
// 缺失或非法 → errs.ErrInvalid（422 包络）。
func (c *Context) ParamUUID(key string) (string, error) {
	v := c.Param(key)
	if !uuidRe.MatchString(v) {
		return "", errs.ErrInvalid.WithMessage(fmt.Sprintf("路径参数 %q 缺失或非 UUID：得到 %q", key, v))
	}
	return v, nil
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
	n, _ := c.PostInt64E(key)
	return n
}

// PostInt64E 严格读取 body 整型字段：JSON 数字须为范围内的整数（拒绝小数/NaN/Inf），
// 字符串按十进制解析；缺失或非法返回 invalid_argument（422）。
func (c *Context) PostInt64E(key string) (int64, error) {
	v, ok := c.bodyMap()[key]
	if !ok {
		return 0, errs.ErrInvalid.WithMessage(fmt.Sprintf("请求字段 %q 缺失", key))
	}
	n, ok := toInt64(v)
	if !ok {
		return 0, errs.ErrInvalid.WithMessage(fmt.Sprintf("请求字段 %q 必须为 int64 整数", key))
	}
	return n, nil
}

// readBody 读取并缓存请求体字节（受 runRoute 的 MaxBytesReader 上限约束）；
// 之后 Post/Bind/CSRF/LoginRateLimit 复用同一份字节，避免 body 被提前消费或重复读取。
func (c *Context) readBody() ([]byte, error) {
	if c.bodyRead {
		return c.bodyBytes, c.bodyErr
	}
	c.bodyRead = true
	if c.req == nil || c.req.Body == nil || c.req.Body == http.NoBody {
		return nil, nil
	}
	b, err := io.ReadAll(c.req.Body)
	_ = c.req.Body.Close()
	if err != nil {
		c.bodyErr = err
		return nil, err
	}
	c.bodyBytes = b
	// 回填可重读 body，保持第三方/直接读取 Request().Body 的兼容语义。
	c.req.Body = io.NopCloser(bytes.NewReader(b))
	return b, nil
}

// BodyError 返回请求体解码/表单解析错误（v1.7.3：Post 等读取器不再静默吞错）。
func (c *Context) BodyError() error {
	if c.jsonErr != nil {
		return c.jsonErr
	}
	if c.formErr != nil {
		return c.formErr
	}
	return c.bodyErr
}

func (c *Context) bodyMap() map[string]any {
	if c.jsonParsed {
		return c.jsonBody
	}
	c.jsonParsed = true
	switch contentTypeOf(c.req) {
	case "application/json":
		b, err := c.readBody()
		if err != nil {
			c.jsonErr = err
			return nil
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			c.jsonErr = err
		} else {
			c.jsonBody = m
		}
	case "application/x-www-form-urlencoded", "multipart/form-data":
		_ = c.parseForm()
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

func (c *Context) parseForm() error {
	if !c.formParsed {
		c.formParsed = true
		if strings.HasPrefix(contentTypeOf(c.req), "multipart/form-data") {
			// multipart 表单：有界解析（请求体已由 MaxBytesReader 限制；临时文件由
			// runRoute defer MultipartForm.RemoveAll 清理），使 Context.Post/Bind 与
			// CSRF 的 _csrf 表单字段一致工作（v1.7.7 P3-3）。
			c.formErr = c.req.ParseMultipartForm(32 << 20)
		} else {
			c.formErr = c.req.ParseForm()
		}
	}
	return c.formErr
}

// bodyReadError 统一把读取/解码阶段错误映射为 API 错误：
// *http.MaxBytesError → 413 payload_too_large（v1.7.2 F-05）；其余 → 422 invalid_argument。
func bodyReadError(err error, msg string) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return errs.ErrPayloadTooLarge.WithMessage("请求体超过大小上限").WithCause(err)
	}
	return errs.ErrInvalid.WithCause(err).WithMessage(msg)
}

// ---- Bind（文档 03 §8.1：单一来源，无多来源合并） ----

// Bind 按 Content-Type 决定单一来源解码进 dst，随后执行结构体验证。
// 验证失败返回 *validate.Errors（映射为 422，文档 06 §5）；
// 解析/绑定失败返回 invalid_argument（v1.4.0 A1：422，此前误为 500）；
// 请求体超限返回 payload_too_large（413，v1.7.2 F-05）。
func (c *Context) Bind(dst any) error {
	switch contentTypeOf(c.req) {
	case "application/json":
		b, err := c.readBody()
		if err != nil {
			return bodyReadError(err, "请求体 JSON 解析失败")
		}
		if err := json.Unmarshal(b, dst); err != nil {
			c.jsonErr = err
			return bodyReadError(err, "请求体 JSON 解析失败")
		}
	case "application/x-www-form-urlencoded", "multipart/form-data":
		if err := c.parseForm(); err != nil {
			return bodyReadError(err, "表单解析失败")
		}
		if err := decodeForm(c.req.PostForm, dst); err != nil {
			return errs.ErrInvalid.WithCause(err).WithMessage("表单解析失败")
		}
	default: // GET/DELETE 及未声明类型 → query
		if err := decodeForm(c.query(), dst); err != nil {
			return errs.ErrInvalid.WithCause(err).WithMessage("查询参数解析失败")
		}
	}
	if c.app != nil && c.app.validator != nil {
		return c.app.validator.Struct(dst)
	}
	return validate.Struct(dst)
}

// decodeForm 反射填充（form/query 标签优先；类型矩阵见 form.go）。
func decodeForm(src url.Values, dst any) error { return fillForm(src, dst) }

// ---- 兼容层（文档 03 §8.4，P1，不推荐新代码使用） ----

// Input 按固定顺序 body > form > query > path 查找（ADR-006）。
func (c *Context) Input(key string, def ...any) any {
	if v, ok := c.bodyMap()[key]; ok && v != nil {
		return v
	}
	_ = c.parseForm()
	if vs, ok := c.req.PostForm[key]; ok && len(vs) > 0 {
		return vs[0]
	}
	if vs, ok := c.query()[key]; ok && len(vs) > 0 {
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
	_ = c.parseForm()
	for k, vs := range c.query() {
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
