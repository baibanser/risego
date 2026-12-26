package risego

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/lang"
	"github.com/baibanser/risego/v2/validate"
	"github.com/baibanser/risego/v2/view"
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

// ShutdownConfig 优雅停机时间预算（v1.7.0，ADR-025）。
// 零值：TotalTimeout 默认 60s；StageTimeout 缺失阶段使用原默认（15s / Queue 30s）；
// HookTimeout 为 0 表示单 hook 预算取阶段剩余预算。
type ShutdownConfig struct {
	TotalTimeout time.Duration
	StageTimeout map[ShutdownStage]time.Duration
	HookTimeout  time.Duration
}

func (c ShutdownConfig) totalTimeout() time.Duration {
	if c.TotalTimeout > 0 {
		return c.TotalTimeout
	}
	return 60 * time.Second
}

func (c ShutdownConfig) stageTimeout(s ShutdownStage) time.Duration {
	if d, ok := c.StageTimeout[s]; ok && d > 0 {
		return d
	}
	return s.timeout()
}

func (c ShutdownConfig) hookTimeout(stage time.Duration) time.Duration {
	if c.HookTimeout > 0 && c.HookTimeout < stage {
		return c.HookTimeout
	}
	return stage
}

// WithShutdownConfig 配置停机总/阶段/hook 时间预算（v1.7.0，ADR-025）。
func WithShutdownConfig(cfg ShutdownConfig) Option {
	if len(cfg.StageTimeout) > 0 {
		cp := make(map[ShutdownStage]time.Duration, len(cfg.StageTimeout))
		for k, v := range cfg.StageTimeout {
			cp[k] = v
		}
		cfg.StageTimeout = cp
	}
	return func(a *App) { a.shutdownCfg = cfg }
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

// DatabasePinger 根包所需的最小数据库健康能力（v1.6.1，ADR-024）；
// *database.DB 实现了 Ping，业务依赖仍应经 bootstrap 显式注入。
type DatabasePinger interface {
	Ping(ctx context.Context) error
}

type shutdownHook struct {
	name string
	fn   func(ctx context.Context) error
}

// appState 应用生命周期状态（未导出）。合法转换：
// created → configured（Routes）→ running（Run）→ stopping → stopped；Shutdown 可从任意状态进入 stopping。
type appState int

const (
	stateCreated appState = iota
	stateConfigured
	stateRunning
	stateStopping
	stateStopped
)

func (s appState) name() string {
	switch s {
	case stateCreated:
		return "created"
	case stateConfigured:
		return "configured"
	case stateRunning:
		return "running"
	case stateStopping:
		return "stopping"
	default:
		return "stopped"
	}
}

// App 应用实例（总纲 §4.3）：持有配置、路由表与生命周期。
// App.db 仅用于框架内部健康检查（/readyz），业务依赖经 bootstrap 注入。
type App struct {
	logger                *slog.Logger
	addr                  string
	db                    DatabasePinger // WithDB：/readyz 数据库 Ping 检查（ADR-024）
	infra                 []Middleware   // 基础设施全局中间件（含内置健康检查与 /metrics；UseInfrastructure）
	global                []Middleware   // 业务全局中间件（Use；默认业务路由，隔离端点不应用）
	router                *Router
	encoder               Encoder
	errorHandler          ErrorHandler
	validator             *validate.Validator // WithValidator：Context.Bind 使用的实例验证器（nil = 包级默认）
	templates             *template.Template  // ctx.View 使用（WithTemplates 逃生口）
	viewCfg               *view.Config        // WithViewConfig：view 模板系统配置
	viewFuncs             template.FuncMap    // WithViewFuncs：与 viewCfg.Funcs 合并
	views                 *view.Manager       // 构建后的 view 管理器（nil = 未启用）
	maxUpload             int64               // 请求体/上传大小上限，默认 8MB（v1.7.2 F-05）
	translator            lang.Translator
	healthChecks          map[string]HealthCheck
	trusted               []netip.Prefix // 受信代理网段；空 = 不信任任何代理（S15 默认拒绝）
	trailingSlashRedirect bool           // 尾部斜杠 301 重定向（默认关闭，文档 03 §7.2.4）
	serverCfg             ServerConfig   // HTTP Server 超时/头大小配置（v1.7.3 S-01）
	listener              net.Listener   // 可选注入监听器（v1.7.5 WithListener）
	srv                   *http.Server
	hooks                 map[ShutdownStage][]shutdownHook
	shutdownCfg           ShutdownConfig
	built                 bool
	routing               bool // Routes 构建中，防止并发重复调用

	mu            sync.Mutex // 保护 state、built、routing、srv、hooks 等生命周期字段
	state         appState
	shutdownDone  chan struct{}
	shutdownErr   error
	notifySignals func(chan<- os.Signal, ...os.Signal) // 测试可注入，默认 signal.Notify
	stopSignals   func(chan<- os.Signal)               // 测试可注入，默认 signal.Stop

	pluginRegistrationClaimed atomic.Bool // plugin.Register 单次占位（ADR-047）
}

// ClaimPluginRegistration 由 plugin.Register 在入参校验后抢占单次注册名额
// （ADR-047）：首次调用返回 true，后续调用或 nil 接收者返回 false。
// 这是框架内部桥接，应用代码不应直接调用。
func (a *App) ClaimPluginRegistration() bool {
	if a == nil {
		return false
	}
	return a.pluginRegistrationClaimed.CompareAndSwap(false, true)
}

// Option 应用选项。
type Option func(*App)

// WithDB 注册框架内部健康检查使用的数据库句柄（/readyz Ping）。
// 参数收紧为最小接口 DatabasePinger（*database.DB 可直接传入；v1.6.1，ADR-024）。
func WithDB(db DatabasePinger) Option { return func(a *App) { a.db = db } }

// WithEncoder 自定义包络编码（文档 03 §5.2）。
func WithEncoder(e Encoder) Option { return func(a *App) { a.encoder = e } }

// WithValidator 注入实例级验证器（RG20-028，ADR-075）：Context.Bind 校验优先使用该实例
// （实例规则/消息生效）；未配置或传入 nil 时回退 validate.Struct 的包级默认实例。
func WithValidator(v *validate.Validator) Option { return func(a *App) { a.validator = v } }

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

// ServerConfig HTTP Server 超时与请求头大小配置（v1.7.3 S-01，ADR-028）。
// 零值采用安全默认；显式负数表示关闭对应超时（如禁用 WriteTimeout 兼容长连接/流式）。
type ServerConfig struct {
	ReadHeaderTimeout time.Duration // 默认 10s
	ReadTimeout       time.Duration // 默认 30s
	WriteTimeout      time.Duration // 默认 0（不限制，兼容 SSE/流式；按需设置）
	IdleTimeout       time.Duration // 默认 60s
	MaxHeaderBytes    int           // 默认 1MB
}

func (c ServerConfig) withDefaults() ServerConfig {
	def := func(d time.Duration, fallback time.Duration) time.Duration {
		if d < 0 {
			return 0
		}
		if d == 0 {
			return fallback
		}
		return d
	}
	c.ReadHeaderTimeout = def(c.ReadHeaderTimeout, 10*time.Second)
	c.ReadTimeout = def(c.ReadTimeout, 30*time.Second)
	c.WriteTimeout = def(c.WriteTimeout, 0)
	c.IdleTimeout = def(c.IdleTimeout, 60*time.Second)
	if c.MaxHeaderBytes < 0 {
		c.MaxHeaderBytes = 0
	} else if c.MaxHeaderBytes == 0 {
		c.MaxHeaderBytes = 1 << 20
	}
	return c
}

// WithServerConfig 自定义 HTTP Server 超时与请求头上限（v1.7.3 S-01）。
func WithServerConfig(cfg ServerConfig) Option { return func(a *App) { a.serverCfg = cfg } }

// WithListener 注入已创建的 net.Listener（v1.7.5，ADR-030）：便于使用随机端口( :0 )、
// 预绑定监听器与测试；nil 表示沿用 Addr + ListenAndServe。RunContext/Shutdown 会关闭该监听器。
func WithListener(ln net.Listener) Option { return func(a *App) { a.listener = ln } }

// New 构造应用。路由经 Routes 在启动期一次性注册。
func New(opts ...Option) *App {
	a := &App{
		logger:        slog.Default(),
		addr:          ":8080",
		notifySignals: signal.Notify,
		stopSignals:   signal.Stop,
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

// Use 注册业务全局中间件（执行顺序 = 基础设施全局 → 业务全局 → 分组 → 路由）。
// 鉴权/限流/Session/CSRF 等业务中间件放这里；内置健康检查（/healthz、/readyz）
// 与自鉴权的 /metrics 属于基础设施端点，MUST NOT 受业务全局链影响。
// 已构建路由后调用按既有契约 panic。
func (a *App) Use(mw ...Middleware) {
	a.mu.Lock()
	if a.built {
		a.mu.Unlock()
		panic("app: 路由已构建后不得再注册全局中间件")
	}
	a.global = append(a.global, mw...)
	a.mu.Unlock()
}

// UseInfrastructure 注册基础设施全局中间件（ADR-102）：作用于全部请求，
// 包括内置健康检查（/healthz、/readyz）与自鉴权的 /metrics。
// 用于 RequestID/AccessLog/Metrics/Trace/Recover/SecurityHeaders/CORS/BodyLimit
// 等与业务鉴权无关的设施；执行顺序 = 基础设施全局 → 业务全局 → 分组 → 路由。
// 已构建路由后调用 panic（与 Use 一致）。
func (a *App) UseInfrastructure(mw ...Middleware) {
	a.mu.Lock()
	if a.built {
		a.mu.Unlock()
		panic("app: 路由已构建后不得再注册基础设施中间件")
	}
	a.infra = append(a.infra, mw...)
	a.mu.Unlock()
}

// Routes 启动期一次性注册路由。
// 重复或并发调用按既有契约 panic。
func (a *App) Routes(fn func(r *Router)) {
	a.mu.Lock()
	if a.built || a.routing || a.state != stateCreated {
		a.mu.Unlock()
		panic("app: Routes 只能调用一次")
	}
	a.routing = true
	a.mu.Unlock()

	a.router = newRouter(a)
	// 健康检查先于业务路由注册（独立于业务路由与鉴权，总纲 §11.4）
	if len(a.healthChecks) > 0 || a.db != nil {
		a.router.register(http.MethodGet, "/healthz", a.healthzHandler(), nil, "")
		a.router.register(http.MethodGet, "/readyz", a.readyzHandler(), nil, "")
	}
	fn(a.router)
	// P-02：构建期预编译全局+路由中间件链与 405 匹配索引（请求期不再重建链）。
	a.mu.Lock()
	globalSnapshot := append([]Middleware(nil), a.global...)
	infraSnapshot := append([]Middleware(nil), a.infra...)
	a.mu.Unlock()
	a.router.compile(infraSnapshot, globalSnapshot)
	allGlobal := concatMiddleware(infraSnapshot, globalSnapshot)
	notFoundEntry := &routeEntry{pattern: unmatchedRoutePattern, handler: a.notFoundHandler()}
	fallbackHandler := notFoundEntry.handler
	var fallbackMws []Middleware
	if a.router.fallbackSet {
		fallbackHandler = a.router.fallback
		fallbackMws = a.router.fallbackMws
	}
	notFoundEntry.compiled = a.compileChain(allGlobal, fallbackMws, fallbackHandler)
	// P-06：405 中间件链构建期预编译一次，请求期只设置本次 Allow 方法集合。
	methodNotAllowedEntry := &routeEntry{pattern: methodNotAllowedRoutePattern, handler: a.methodNotAllowedHandler()}
	methodNotAllowedEntry.compiled = a.compileChain(allGlobal, nil, methodNotAllowedEntry.handler)
	// 基础设施端点的 405 兜底只应用 infra 链，与端点本身一致（MAIN-03，ADR-103）。
	methodNotAllowedInfraEntry := &routeEntry{pattern: methodNotAllowedRoutePattern, handler: a.methodNotAllowedHandler()}
	methodNotAllowedInfraEntry.compiled = a.compileChain(infraSnapshot, nil, methodNotAllowedInfraEntry.handler)
	// 未匹配路由兜底（v1.4.0 A2）：可选尾斜杠 301 → 405 包络（路径命中
	// pattern 但方法不符，Allow 头）→ 404 包络。ServeMux 原生 405 被
	// "/" 兜底屏蔽，故在兜底内自研段匹配。
	a.router.mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		if a.trailingSlashRedirect && req.URL.Path != "/" && strings.HasSuffix(req.URL.Path, "/") {
			loc := strings.TrimRight(req.URL.Path, "/")
			if loc == "" {
				loc = "/"
			}
			// 仅允许站内绝对路径（拒绝 //host、反斜杠绕过与控制字符），且目标必须存在已注册路由。
			if safeLocalRedirectPath(loc) {
				if _, exists := a.router.matchMethods(loc); exists {
					if req.URL.RawQuery != "" {
						loc += "?" + req.URL.RawQuery
					}
					status := http.StatusMovedPermanently
					if req.Method != http.MethodGet && req.Method != http.MethodHead {
						status = http.StatusPermanentRedirect // 308 保留方法语义
					}
					w.Header().Set("Location", loc)
					w.WriteHeader(status)
					return
				}
			}
		}
		if methods, infraOnly, ok := a.router.matchMethodsInfo(req.URL.Path); ok && !slices.Contains(methods, req.Method) {
			entry := methodNotAllowedEntry
			if infraOnly {
				entry = methodNotAllowedInfraEntry
			}
			a.runRouteWith(w, req, entry, func(c *Context) { c.allowedMethods = methods })
			return
		}
		a.runRoute(w, req, notFoundEntry)
	})

	a.mu.Lock()
	a.built = true
	a.routing = false
	a.state = stateConfigured
	a.mu.Unlock()
}

func (a *App) healthzHandler() Handler {
	return func(c *Context) error {
		return c.Success("ok", map[string]any{"status": "up"})
	}
}

// readyzHandler 逐项就绪检查（并行；单项超时 500ms、整体 1s，总纲 §11.4）。
// 失败响应只返回 status=unavailable 与失败项名称，底层错误仅写日志（S-03 脱敏）。
func (a *App) readyzHandler() Handler {
	type readyCheck struct {
		name string
		fn   HealthCheck
	}
	return func(c *Context) error {
		checks := make([]readyCheck, 0, len(a.healthChecks)+1)
		for name, check := range a.healthChecks {
			checks = append(checks, readyCheck{name: name, fn: check})
		}
		if a.db != nil {
			if _, has := a.healthChecks["database"]; !has {
				checks = append(checks, readyCheck{name: "database", fn: a.db.Ping})
			}
		}
		if len(checks) == 0 {
			return c.Success("ok", map[string]any{"status": "ready"})
		}
		sort.Slice(checks, func(i, j int) bool { return checks[i].name < checks[j].name })
		overall, cancel := context.WithTimeout(c.Context, time.Second)
		defer cancel()
		type checkResult struct {
			idx int
			err error
		}
		results := make(chan checkResult, len(checks))
		for i, chk := range checks {
			go func(i int, fn HealthCheck) {
				cctx, c2 := context.WithTimeout(overall, 500*time.Millisecond)
				defer c2()
				results <- checkResult{idx: i, err: runHealthCheckSafe(cctx, fn)}
			}(i, chk.fn)
		}
		errsRes := make([]error, len(checks))
		done := make([]bool, len(checks))
		remaining := len(checks)
		for remaining > 0 {
			select {
			case r := <-results:
				if !done[r.idx] {
					done[r.idx] = true
					errsRes[r.idx] = r.err
					remaining--
				}
			case <-overall.Done():
				// 整体预算耗尽：忽略 ctx 的检查不再阻塞就绪响应。
				for i := range checks {
					if !done[i] {
						done[i] = true
						errsRes[i] = fmt.Errorf("readyz check %s: %w", checks[i].name, overall.Err())
						remaining--
					}
				}
			}
		}
		failedNames := make([]string, 0, len(checks))
		for i, err := range errsRes {
			if err != nil {
				c.Logger().Error("readyz check failed", "name", checks[i].name, "error", err.Error())
				failedNames = append(failedNames, checks[i].name)
			}
		}
		if len(failedNames) > 0 {
			return errs.NewError("internal_error", "服务未就绪",
				errs.WithStatus(http.StatusServiceUnavailable)).
				WithMeta("status", "unavailable").WithMeta("failed", failedNames)
		}
		return c.Success("ok", map[string]any{"status": "ready"})
	}
}

// runHealthCheckSafe 隔离健康检查 panic，转为错误交给 readyz 失败聚合。
func runHealthCheckSafe(ctx context.Context, fn HealthCheck) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errs.NewError("internal_error", fmt.Sprintf("readyz check panic: %v", r))
		}
	}()
	return fn(ctx)
}

// OnShutdown 注册停机钩子（总纲 §11.5 固定顺序）：
// Server.Shutdown → StageAfterRequests → StageScheduler → StageQueue → StageFlush → StageClose。
// 队列/调度进程内组件在对应阶段停止；DB/Redis 关闭在 StageClose。
// 关闭流程开始（stopping/stopped）后注册的钩子不会被执行，仅记录 warn。
func (a *App) OnShutdown(stage ShutdownStage, name string, fn func(ctx context.Context) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == stateStopping || a.state == stateStopped {
		if a.logger != nil {
			a.logger.Warn("shutdown_hook_ignored", "stage", stage.String(), "hook", name, "msg", "关闭流程已开始/完成，忽略后注册钩子")
		}
		return
	}
	if a.hooks == nil {
		a.hooks = map[ShutdownStage][]shutdownHook{}
	}
	a.hooks[stage] = append(a.hooks[stage], shutdownHook{name: name, fn: fn})
}

// waitOnCommit 在 StageFlush 前自动等待 WithDB 句柄的 OnCommit 回调排空（v1.7.1，ADR-026）。
// 使用剩余总预算；超时/取消记录错误并继续后续阶段（不阻断 DB Close）。
func (a *App) waitOnCommit(ctx context.Context, errsList *[]error) {
	if a.db == nil {
		return
	}
	waiter, ok := a.db.(interface{ WaitOnCommit(context.Context) error })
	if !ok {
		return
	}
	if err := waiter.WaitOnCommit(ctx); err != nil {
		*errsList = append(*errsList, err)
		if a.logger != nil {
			a.logger.Warn("shutdown_timeout", "stage", "on-commit", "msg", err.Error())
		}
	}
}

// Shutdown 执行优雅停机（Run 的信号路径与测试共用）。
// 单飞：并发/重复调用只执行一次关闭流程，后续调用返回同一结果；
// 其他并发调用等待完成，除非其 ctx 先行结束。
// 调用方 ctx 用于 HTTP Server 排空在途请求与等待关闭完成；
// 各阶段 hook 使用独立于调用方取消的 stage.timeout() 宽限期（总纲 §11.5）。
// 允许在 Run 前调用（作为清理出口）；调用后不能再 Run。
func (a *App) Shutdown(ctx context.Context) error {
	a.mu.Lock()
	switch a.state {
	case stateStopped:
		err := a.shutdownErr
		a.mu.Unlock()
		return err
	case stateStopping:
		done := a.shutdownDone
		a.mu.Unlock()
		select {
		case <-done:
			a.mu.Lock()
			err := a.shutdownErr
			a.mu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	default:
		a.state = stateStopping
		done := make(chan struct{})
		a.shutdownDone = done
		srv := a.srv
		ln := a.listener
		hooks := a.snapshotHooksLocked()
		a.hooks = nil
		a.mu.Unlock()

		var errsList []error
		// v1.7.5：总预算从停机开始统一计时（覆盖 HTTP Server 排空 + 各阶段/hook），
		// 调用方 ctx 仍可提前中止排空（保留既有语义）。
		totalCtx, totalCancel := context.WithTimeout(context.Background(), a.shutdownCfg.totalTimeout())
		defer totalCancel()
		if srv != nil {
			drainCtx, drainCancel := context.WithCancel(totalCtx)
			stop := context.AfterFunc(ctx, drainCancel)
			err := srv.Shutdown(drainCtx)
			stop()
			drainCancel()
			if err != nil {
				errsList = append(errsList, err)
				if a.logger != nil {
					a.logger.Warn("shutdown_timeout", "stage", "server", "msg", err.Error())
				}
			}
		}
		// v1.7.7 P3-9：注入的监听器在 Serve 尚未接管或 Shutdown 先于 Run 调用时
		// 也必须关闭（幂等；Serve 已关闭时忽略 net.ErrClosed）。
		if ln != nil {
			if cerr := ln.Close(); cerr != nil && !errors.Is(cerr, net.ErrClosed) {
				if a.logger != nil {
					a.logger.Warn("shutdown_listener_close", "msg", cerr.Error())
				}
			}
		}
		for _, stage := range stageOrder {
			if stage == StageFlush {
				// v1.7.1（ADR-026）：关闭 DB 前自动排空 OnCommit 回调（若 WithDB 句柄实现 WaitOnCommit）
				a.waitOnCommit(totalCtx, &errsList)
			}
			if len(hooks[stage]) == 0 {
				continue
			}
			stageBudget := a.shutdownCfg.stageTimeout(stage)
			stageCtx, stageCancel := context.WithTimeout(totalCtx, stageBudget)
			for _, h := range hooks[stage] {
				hctx, cancel := context.WithTimeout(stageCtx, a.shutdownCfg.hookTimeout(stageBudget))
				ch := make(chan error, 1)
				go func(h shutdownHook) {
					var herr error
					defer func() {
						if r := recover(); r != nil {
							herr = errs.NewError("internal_error", fmt.Sprintf("shutdown hook panic: %v", r))
						}
						ch <- herr
					}()
					herr = h.fn(hctx)
				}(h)
				var herr error
				select {
				case herr = <-ch:
				case <-hctx.Done():
					herr = fmt.Errorf("shutdown hook %s/%s: %w", stage.String(), h.name, hctx.Err())
				}
				cancel()
				if herr != nil {
					errsList = append(errsList, herr)
					if a.logger != nil {
						a.logger.Warn("shutdown_timeout", "stage", stage.String(), "hook", h.name, "msg", herr.Error())
					}
				}
			}
			stageCancel()
		}
		err := errorsJoin(errsList...)

		a.mu.Lock()
		a.shutdownErr = err
		a.state = stateStopped
		close(done)
		a.mu.Unlock()
		return err
	}
}

// snapshotHooksLocked 复制当前 hooks（调用方持有 a.mu）。
func (a *App) snapshotHooksLocked() map[ShutdownStage][]shutdownHook {
	if len(a.hooks) == 0 {
		return nil
	}
	out := make(map[ShutdownStage][]shutdownHook, len(a.hooks))
	for stage, hs := range a.hooks {
		out[stage] = append([]shutdownHook(nil), hs...)
	}
	return out
}

func errorsJoin(errsList ...error) error {
	return errors.Join(errsList...)
}

// notFoundHandler 404 包络。
func (a *App) notFoundHandler() Handler {
	return func(c *Context) error {
		return c.writeErr(errs.NewError("not_found", "路由不存在", errs.WithStatus(404)))
	}
}

// methodNotAllowedHandler 405 包络（v1.4.0 A2；P-06 预编译共享 handler）：路径命中 pattern
// 但方法不符；可用方法由 fallback 写入 Context.allowedMethods，Allow 头与包络 meta 同步携带。
func (a *App) methodNotAllowedHandler() Handler {
	return func(c *Context) error {
		allowHdr := strings.Join(c.allowedMethods, ", ")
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

// wrapMapped 在最内层把 handler 返回错误映射到缓冲响应（v1.7.4）：
// 这样外层 AccessLog/Metrics/Trace 的 next 返回时 Response.Status() 已是最终状态；
// 错误仍原样返回供观测中间件记录 error_code / span 错误。
func (a *App) wrapMapped(h Handler) Handler {
	return func(c *Context) error {
		err := h(c)
		if err == nil {
			return nil
		}
		if c.resp.committed {
			return err // 流式已 commit：不覆盖响应，runRoute 仅记日志
		}
		if c.errHandled {
			return err // 内层已映射：外层观测仍收到错误，不重复写出
		}
		c.resp.Abandon()
		a.errorHandler.Handle(c, err)
		c.errHandled = true
		return err
	}
}

// compileChain 编译「全局 → 路由中间件 → handler」链，并在每一层映射错误（v1.7.7）：
// 任一中间件提前返回错误（RateLimit/CSRF/Session 等）时，在返回给其外层观测
// 中间件之前已完成缓冲响应映射，AccessLog/Metrics/Trace 读取到最终状态码；
// 已映射的错误经 wrapMapped 透传，不重复写出。
func concatMiddleware(a, b []Middleware) []Middleware {
	if len(a) == 0 {
		return append([]Middleware(nil), b...)
	}
	if len(b) == 0 {
		return append([]Middleware(nil), a...)
	}
	out := make([]Middleware, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)
	return out
}

func (a *App) compileChain(global, route []Middleware, h Handler) Handler {
	h = a.wrapMapped(h)
	for i := len(route) - 1; i >= 0; i-- {
		h = a.wrapMapped(route[i](h))
	}
	for i := len(global) - 1; i >= 0; i-- {
		h = a.wrapMapped(global[i](h))
	}
	return h
}

func (a *App) maxUploadLimit() int64 {
	if a.maxUpload > 0 {
		return a.maxUpload
	}
	return 8 << 20 // 默认 8MB（总纲 §6.2，v1.7.2 F-05：请求体/上传统一上限）
}

// runRoute 单请求流程：构造请求级 Context（SEC-004：取消池化）→ 全局+路由中间件链 → 缓冲写出。
// 基准实测（BenchmarkContextPerRequest vs 池化复用）池化无收益且增加生命周期复杂度：
// Response.reset 每次 make(http.Header)，复用反而多一次分配，且完整清场成本高于新建。
func (a *App) runRoute(w http.ResponseWriter, req *http.Request, entry *routeEntry) {
	a.runRouteWith(w, req, entry, nil)
}

// runRouteWith runRoute 内部扩展：可选 init 在 Context 就绪后、中间件链执行前初始化
// （如 405 注入本次可用方法集合），不改变公开 API。
func (a *App) runRouteWith(w http.ResponseWriter, req *http.Request, entry *routeEntry, init func(*Context)) {
	c := &Context{resp: &Response{}}
	if req.Body != nil && req.Body != http.NoBody {
		// 统一限制请求体总量（JSON/表单/multipart 共享 WithMaxUpload 上限，默认 8MB），
		// 并统计已读取字节数供后置 BodyLimit 校验（ADR-102）。
		req.Body = &bodyCountingReadCloser{
			r: http.MaxBytesReader(w, req.Body, a.maxUploadLimit()),
			n: &c.bodyConsumed,
		}
	}
	rid := a.requestID()
	c.reset(a, w, req, rid)
	c.SetRoutePattern(entry.pattern)
	if init != nil {
		init(c)
	}
	// 上传临时文件与已打开文件句柄在请求结束时清理（S10/B-04）
	defer func() {
		c.closeUploadFiles()
		if req.MultipartForm != nil {
			_ = req.MultipartForm.RemoveAll()
		}
	}()

	h := entry.compiled
	if h == nil { // 兜底：理论上 Routes 已预编译，保留兼容路径
		h = a.compileChain(a.global, entry.mws, entry.handler)
	}
	err := h(c)

	// 流式接口已 commit：不再写出缓冲响应；错误仅记录日志（文档 03 §5.3）
	if c.resp.committed {
		if err != nil {
			c.Logger().Error("error after stream commit", "msg", err.Error())
		}
		return
	}
	// handler 返回错误：丢弃缓冲体（保留中间件 Header），交 ErrorHandler 映射（文档 03 §5.2.3）。
	// 正常路径已由内层 wrapMapped 提前映射（v1.7.4：观测中间件能看到最终状态码）；
	// 仅在未映射时兜底执行一次。
	if err != nil && !c.errHandled {
		c.resp.Abandon()
		a.errorHandler.Handle(c, err)
		c.errHandled = true
	}
	writeBuffered(w, c.resp, req.Method == http.MethodHead, true)
}

// Handler 返回完整 http.Handler（测试与 net/http 生态互操作）。
// 未调用 Routes 时按既有契约 panic。
func (a *App) Handler() http.Handler {
	a.mu.Lock()
	built := a.built
	a.mu.Unlock()
	if !built {
		panic("app: 必须先调用 Routes 再获取 Handler")
	}
	return a.router.mux
}

// RouteList 全部已注册路由（route:list，D14）。
func (a *App) RouteList() []RouteInfo {
	a.mu.Lock()
	built := a.built
	a.mu.Unlock()
	if !built {
		return nil
	}
	return a.router.RouteList()
}

// RouteURL 路由反向生成（文档 03 §7.2.5 P1）。
func (a *App) RouteURL(name string, params map[string]string) (string, error) {
	a.mu.Lock()
	built := a.built
	a.mu.Unlock()
	if !built {
		return "", errs.NewError("invalid_argument", "app: Routes 未调用")
	}
	return a.router.URL(name, params)
}

// Run 启动 HTTP 服务，阻塞直至 SIGTERM/SIGINT 或外部 Shutdown（优雅停机顺序见 Shutdown）。
// 未调用 Routes 或重复 Run 返回明确错误（不再由 Handler 内部 panic）。
// 启动失败也走统一 Shutdown/cleanup 执行已注册 hooks；signal.Notify 与 signal.Stop 严格配对。
func (a *App) Run() error { return a.run(context.Background(), true) }

// RunContext 启动 HTTP 服务并由 ctx 控制生命周期（v1.7.5，ADR-030）：
// ctx 取消触发的优雅停机使用 ShutdownConfig 总预算，不监听进程信号。
func (a *App) RunContext(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	return a.run(ctx, false)
}

func (a *App) run(runCtx context.Context, withSignals bool) error {
	a.mu.Lock()
	if !a.built {
		a.mu.Unlock()
		return errs.NewError("invalid_argument", "app: 必须先调用 Routes 再 Run")
	}
	if a.state != stateConfigured {
		state := a.state
		a.mu.Unlock()
		return errs.NewError("invalid_argument", fmt.Sprintf("app: 当前状态 %s 不允许 Run", state.name()))
	}
	srvCfg := a.serverCfg.withDefaults()
	logger := a.logger
	if logger == nil {
		logger = slog.Default()
	}
	srv := &http.Server{
		Addr:              a.addr,
		Handler:           a.router.mux,
		ReadHeaderTimeout: srvCfg.ReadHeaderTimeout,
		ReadTimeout:       srvCfg.ReadTimeout,
		WriteTimeout:      srvCfg.WriteTimeout,
		IdleTimeout:       srvCfg.IdleTimeout,
		MaxHeaderBytes:    srvCfg.MaxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	ln := a.listener
	a.srv = srv
	a.state = stateRunning
	a.mu.Unlock()

	if withSignals { // Run()：信号路径（signal.Notify 与 Stop 严格配对）
		sig := make(chan os.Signal, 1)
		a.signalNotify(sig, syscall.SIGINT, syscall.SIGTERM)
		defer a.signalStop(sig)
		sigCtx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-sig:
				if logger != nil {
					logger.Info("shutting down")
				}
				cancel()
			case <-sigCtx.Done():
			}
		}()
		runCtx = sigCtx
	}

	errCh := make(chan error, 1)
	go func() {
		if ln != nil {
			errCh <- srv.Serve(ln)
			return
		}
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			// 外部已调用 Shutdown：等待同一关闭流程完成并返回共享结果。
			return a.Shutdown(context.Background())
		}
		// 启动失败或服务异常退出：走统一 cleanup（执行已注册 hooks），合并错误。
		shErr := a.Shutdown(context.Background())
		return errorsJoin(err, shErr)
	case <-runCtx.Done():
		return a.Shutdown(context.Background())
	}
}

func (a *App) signalNotify(ch chan<- os.Signal, sig ...os.Signal) {
	if a.notifySignals != nil {
		a.notifySignals(ch, sig...)
		return
	}
	signal.Notify(ch, sig...)
}

func (a *App) signalStop(ch chan<- os.Signal) {
	if a.stopSignals != nil {
		a.stopSignals(ch)
		return
	}
	signal.Stop(ch)
}
