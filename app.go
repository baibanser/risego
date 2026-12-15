package risego

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/lang"
	"github.com/baibanser/risego/view"
)

// ShutdownStage 停机阶段（总纲 §11.5 顺序固定）：
// Server.Shutdown → 等待 in-flight → Scheduler → Queue → Flush（日志/trace）→ Close（DB/Redis）。
type ShutdownStage int

const (
	StageAfterRequests ShutdownStage = iota
	StageScheduler
	StageQueue
	StageFlush
	StageClose
)

var stageOrder = []ShutdownStage{StageAfterRequests, StageScheduler, StageQueue, StageFlush, StageClose}

func (s ShutdownStage) timeout() time.Duration {
	if s == StageQueue {
		return 30 * time.Second // queue 等待当前任务默认 30s（总纲 §11.5）
	}
	return 15 * time.Second
}

func (s ShutdownStage) String() string {
	switch s {
	case StageAfterRequests:
		return "after-requests"
	case StageScheduler:
		return "scheduler"
	case StageQueue:
		return "queue"
	case StageFlush:
		return "flush"
	default:
		return "close"
	}
}

// HealthCheck 就绪检查（/readyz 用；DB/Redis Ping 等）。
type HealthCheck func(ctx context.Context) error

type shutdownHook struct {
	name string
	fn   func(ctx context.Context) error
}

// App 应用实例（总纲 §4.3）：持有配置、路由表与生命周期。
// App.db 仅供框架内部使用（migrate/healthz/WithTxGuard），业务依赖经 bootstrap 注入。
type App struct {
	logger                *slog.Logger
	addr                  string
	db                    any // *database.DB，用 any 避免 App→database 依赖反转（分层规则 2）
	global                []Middleware
	router                *Router
	encoder               Encoder
	errorHandler          ErrorHandler
	templates             *template.Template // ctx.View 使用（WithTemplates 逃生口）
	viewCfg               *view.Config       // WithViewConfig：view 模板系统配置
	viewFuncs             template.FuncMap   // WithViewFuncs：与 viewCfg.Funcs 合并
	views                 *view.Manager      // 构建后的 view 管理器（nil = 未启用）
	maxUpload             int64              // 上传大小上限，默认 8MB
	translator            lang.Translator
	healthChecks          map[string]HealthCheck
	trusted               []netip.Prefix // 受信代理网段；空 = 不信任任何代理（S15 默认拒绝）
	trailingSlashRedirect bool           // 尾部斜杠 301 重定向（默认关闭，文档 03 §7.2.4）
	srv                   *http.Server
	hooks                 map[ShutdownStage][]shutdownHook
	built                 bool
}

// Option 应用选项。
type Option func(*App)

// WithDB 注册框架内部使用的数据库句柄（迁移/健康检查）。
func WithDB(db any) Option { return func(a *App) { a.db = db } }

// WithEncoder 自定义包络编码（文档 03 §5.2）。
func WithEncoder(e Encoder) Option { return func(a *App) { a.encoder = e } }

// WithErrorHandler 自定义错误映射。
func WithErrorHandler(h ErrorHandler) Option { return func(a *App) { a.errorHandler = h } }

// ViewManager 返回模板系统管理器（未启用 WithViewConfig/WithViewFuncs 时为 nil）。
// 供内置子命令 view:check/view:list 等只读诊断使用。
func (a *App) ViewManager() *view.Manager { return a.views }

// WithAddr 监听地址，默认 :8080。
func WithAddr(addr string) Option { return func(a *App) { a.addr = addr } }

// WithLogger 自定义 slog。
func WithLogger(l *slog.Logger) Option { return func(a *App) { a.logger = l } }

// WithTrustedProxies 受信代理网段（CIDR，Q2a/Q2b）：配置后 Context.ClientIP()
// 才会读取 X-Forwarded-For（取最右非可信跳）。默认空 = 不信任任何代理，
// XFF 一律忽略（S15 语义）。非法 CIDR 构造期 panic 快速失败（SEC-002 风格）。
func WithTrustedProxies(cidrs []string) Option {
	return func(a *App) {
		prefixes := make([]netip.Prefix, 0, len(cidrs))
		for _, cidr := range cidrs {
			p, err := netip.ParsePrefix(cidr)
			if err != nil {
				panic(fmt.Sprintf("risego: WithTrustedProxies 非法 CIDR %q: %v", cidr, err))
			}
			prefixes = append(prefixes, p)
		}
		a.trusted = prefixes
	}
}

// WithTrailingSlashRedirect 尾部斜杠 301 重定向（文档 03 §7.2.4，审计 F-12，
// v1.4.0 落地）：默认关闭（严格匹配）。开启后 `/a/` → 301 `/a`（保留
// query string；根路径除外）。注意 301 浏览器可能将 POST 变更为 GET，
// 需保留方法的场景请自行评估（文档保持承诺的 301 语义）。
func WithTrailingSlashRedirect() Option { return func(a *App) { a.trailingSlashRedirect = true } }

// New 构造应用。路由经 Routes 在启动期一次性注册。
func New(opts ...Option) *App {
	a := &App{
		logger: slog.Default(),
		addr:   ":8080",
	}
	for _, f := range opts {
		f(a)
	}
	if a.encoder == nil {
		a.encoder = DefaultEncoder{}
	}
	if a.errorHandler == nil {
		a.errorHandler = DefaultErrorHandler{}
	}
	if a.translator == nil {
		a.translator = lang.NullTranslator{}
	}
	a.initViews()
	return a
}

// initViews 在启动期构建 view 模板系统（ADR-022）。
// 配置或编译失败属程序员/部署错误：与 WithTrustedProxies 一致，构造期 panic 快速失败。
func (a *App) initViews() {
	if a.viewCfg == nil && len(a.viewFuncs) == 0 {
		return
	}
	if a.templates != nil {
		panic("risego: WithTemplates 与 WithViewConfig/WithViewFuncs 不能同时使用")
	}
	cfg := view.Default()
	if a.viewCfg != nil {
		cfg = *a.viewCfg
	}
	funcs, err := mergeViewFuncs(cfg.Funcs, a.viewFuncs)
	if err != nil {
		panic(err.Error())
	}
	cfg.Funcs = funcs
	m, err := view.New(cfg)
	if err != nil {
		panicViewInit(err)
	}
	a.views = m
}

// mergeViewFuncs 合并 Config.Funcs 与 WithViewFuncs；重名为配置错误。
func mergeViewFuncs(base, extra template.FuncMap) (template.FuncMap, error) {
	if len(extra) == 0 {
		return base, nil
	}
	out := make(template.FuncMap, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("risego: 模板函数重复注册: %q", k)
		}
		out[k] = v
	}
	return out, nil
}

// panicViewInit 把模板初始化错误（含 cause 的文件定位）转成便于排查的 panic。
func panicViewInit(err error) {
	var e *errs.Error
	if errors.As(err, &e) {
		if cause := errors.Unwrap(e); cause != nil {
			panic(fmt.Sprintf("risego: 模板初始化失败: %v（%v）", e, cause))
		}
		panic("risego: 模板初始化失败: " + e.Error())
	}
	panic("risego: 模板初始化失败: " + err.Error())
}

// Use 注册全局中间件（执行顺序 = 全局 → 分组 → 路由）。
func (a *App) Use(mw ...Middleware) {
	if a.built {
		panic("app: 路由已构建后不得再注册全局中间件")
	}
	a.global = append(a.global, mw...)
}

// Routes 启动期一次性注册路由。
func (a *App) Routes(fn func(r *Router)) {
	if a.built {
		panic("app: Routes 只能调用一次")
	}
	a.router = newRouter(a)
	// 健康检查先于业务路由注册（独立于业务路由与鉴权，总纲 §11.4）
	if len(a.healthChecks) > 0 {
		a.router.register(http.MethodGet, "/healthz", a.healthzHandler(), nil, "")
		a.router.register(http.MethodGet, "/readyz", a.readyzHandler(), nil, "")
	}
	fn(a.router)
	// 未匹配路由兜底（v1.4.0 A2）：可选尾斜杠 301 → 405 包络（路径命中
	// pattern 但方法不符，Allow 头）→ 404 包络。ServeMux 原生 405 被
	// "/" 兜底屏蔽，故在兜底内自研段匹配。
	a.router.mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		if a.trailingSlashRedirect && req.URL.Path != "/" && strings.HasSuffix(req.URL.Path, "/") {
			loc := strings.TrimRight(req.URL.Path, "/")
			if loc == "" {
				loc = "/"
			}
			if req.URL.RawQuery != "" {
				loc += "?" + req.URL.RawQuery
			}
			http.Redirect(w, req, loc, http.StatusMovedPermanently)
			return
		}
		if methods, ok := a.router.matchMethods(req.URL.Path); ok && !slices.Contains(methods, req.Method) {
			a.runRoute(w, req, routeEntry{pattern: req.URL.Path, handler: a.methodNotAllowedHandler(methods), mws: nil})
			return
		}
		a.runRoute(w, req, routeEntry{pattern: "/", handler: a.notFoundHandler(), mws: nil})
	})
	a.built = true
}

func (a *App) healthzHandler() Handler {
	return func(c *Context) error {
		return c.Success("ok", map[string]any{"status": "up"})
	}
}

// readyzHandler 逐项就绪检查（单项超时 500ms，总纲 §11.4）。
func (a *App) readyzHandler() Handler {
	return func(c *Context) error {
		var failed []string
		for name, check := range a.healthChecks {
			cctx, cancel := context.WithTimeout(c.Context, 500*time.Millisecond)
			if err := check(cctx); err != nil {
				failed = append(failed, name+": "+err.Error())
			}
			cancel()
		}
		if len(failed) > 0 {
			return errs.NewError("internal_error", "readyz: "+strings.Join(failed, "; "),
				errs.WithStatus(http.StatusServiceUnavailable))
		}
		return c.Success("ok", map[string]any{"status": "ready"})
	}
}

// OnShutdown 注册停机钩子（总纲 §11.5 固定顺序）：
// Server.Shutdown → StageAfterRequests → StageScheduler → StageQueue → StageFlush → StageClose。
// 队列/调度进程内组件在对应阶段停止；DB/Redis 关闭在 StageClose。
func (a *App) OnShutdown(stage ShutdownStage, name string, fn func(ctx context.Context) error) {
	if a.hooks == nil {
		a.hooks = map[ShutdownStage][]shutdownHook{}
	}
	a.hooks[stage] = append(a.hooks[stage], shutdownHook{name: name, fn: fn})
}

// Shutdown 执行优雅停机（Run 的信号路径与测试共用）。
// 顺序固定；超时记录 shutdown_timeout 并继续下一阶段（总纲 §11.5）。
func (a *App) Shutdown(ctx context.Context) error {
	var errsList []error
	if a.srv != nil {
		if err := a.srv.Shutdown(ctx); err != nil {
			errsList = append(errsList, err)
			a.logger.Warn("shutdown_timeout", "stage", "server", "msg", err.Error())
		}
	}
	for _, stage := range stageOrder {
		hooks := a.hooks[stage]
		for _, h := range hooks {
			hctx, cancel := context.WithTimeout(context.Background(), stage.timeout())
			if err := h.fn(hctx); err != nil {
				errsList = append(errsList, err)
				a.logger.Warn("shutdown_timeout", "stage", stage.String(), "hook", h.name, "msg", err.Error())
			}
			cancel()
		}
	}
	return errorsJoin(errsList...)
}

func errorsJoin(errsList ...error) error {
	var out error
	for _, e := range errsList {
		if e != nil {
			if out == nil {
				out = e
				continue
			}
			out = fmt.Errorf("%v; %w", out, e)
		}
	}
	return out
}

// notFoundHandler 404 包络。
func (a *App) notFoundHandler() Handler {
	return func(c *Context) error {
		return c.writeErr(errs.NewError("not_found", "路由不存在", errs.WithStatus(404)))
	}
}

// methodNotAllowedHandler 405 包络（v1.4.0 A2）：路径命中 pattern 但方法
// 不符；Allow 头列出可用方法，包络 meta 同步携带。
func (a *App) methodNotAllowedHandler(allow []string) Handler {
	allowHdr := strings.Join(allow, ", ")
	return func(c *Context) error {
		c.Response().Header().Set("Allow", allowHdr)
		return errs.NewError("method_not_allowed", "方法不被允许", errs.WithStatus(405)).WithMeta("allow", allowHdr)
	}
}

func (c *Context) writeErr(e *errs.Error) error {
	c.writeErrorEnvelope(e)
	return nil
}

func (a *App) requestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// runRoute 单请求流程：构造请求级 Context（SEC-004：取消池化）→ 全局+路由中间件链 → 缓冲写出。
// 基准实测（BenchmarkContextPerRequest vs 池化复用）池化无收益且增加生命周期复杂度：
// Response.reset 每次 make(http.Header)，复用反而多一次分配，且完整清场成本高于新建。
func (a *App) runRoute(w http.ResponseWriter, req *http.Request, entry routeEntry) {
	c := &Context{resp: &Response{}}
	rid := a.requestID()
	c.reset(a, w, req, rid)
	c.SetRoutePattern(entry.pattern)
	// 上传临时文件在请求结束时清理（S10）
	defer func() {
		if req.MultipartForm != nil {
			_ = req.MultipartForm.RemoveAll()
		}
	}()

	err := chain(a.global, func(c *Context) error {
		return chain(entry.mws, entry.handler)(c)
	})(c)

	// 流式接口已 commit：不再写出缓冲响应；错误仅记录日志（文档 03 §5.3）
	if c.resp.committed {
		if err != nil {
			c.Logger().Error("error after stream commit", "msg", err.Error())
		}
		return
	}
	// handler 返回错误：丢弃缓冲体（保留中间件 Header），交 ErrorHandler 映射（文档 03 §5.2.3）
	if err != nil {
		c.resp.Abandon()
		a.errorHandler.Handle(c, err)
	}
	writeBuffered(w, c.resp, req.Method == http.MethodHead)
}

// Handler 返回完整 http.Handler（测试与 net/http 生态互操作）。
func (a *App) Handler() http.Handler {
	if !a.built {
		panic("app: 必须先调用 Routes 再获取 Handler")
	}
	return a.router.mux
}

// RouteList 全部已注册路由（route:list，D14）。
func (a *App) RouteList() []RouteInfo {
	if !a.built {
		return nil
	}
	return a.router.RouteList()
}

// RouteURL 路由反向生成（文档 03 §7.2.5 P1）。
func (a *App) RouteURL(name string, params map[string]string) (string, error) {
	if !a.built {
		return "", errs.NewError("invalid_argument", "app: Routes 未调用")
	}
	return a.router.URL(name, params)
}

// Run 启动 HTTP 服务，阻塞直至 SIGTERM/SIGINT（优雅停机顺序见 Shutdown）。
func (a *App) Run() error {
	a.srv = &http.Server{
		Addr:              a.addr,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- a.srv.ListenAndServe() }()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil // 优雅停机正常退出
		}
		return err
	case <-sig:
		a.logger.Info("shutting down")
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return a.Shutdown(ctx)
	}
}
