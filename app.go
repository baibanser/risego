package risego

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/baibanser/risego/errs"
)

// App 应用实例（总纲 §4.3）：持有配置、路由表与生命周期。
// App.db 仅供框架内部使用（migrate/healthz/WithTxGuard），业务依赖经 bootstrap 注入。
type App struct {
	logger       *slog.Logger
	addr         string
	db           any // *database.DB，用 any 避免 App→database 依赖反转（分层规则 2）
	global       []Middleware
	router       *Router
	notFound     Handler
	encoder      Encoder
	errorHandler ErrorHandler
	templates    *template.Template // ctx.View 使用
	maxUpload    int64              // 上传大小上限，默认 8MB
	mux          http.Handler
	built        bool
}

// Option 应用选项。
type Option func(*App)

// WithDB 注册框架内部使用的数据库句柄（迁移/健康检查）。
func WithDB(db any) Option { return func(a *App) { a.db = db } }

// WithEncoder 自定义包络编码（文档 03 §5.2）。
func WithEncoder(e Encoder) Option { return func(a *App) { a.encoder = e } }

// WithErrorHandler 自定义错误映射。
func WithErrorHandler(h ErrorHandler) Option { return func(a *App) { a.errorHandler = h } }

// WithAddr 监听地址，默认 :8080。
func WithAddr(addr string) Option { return func(a *App) { a.addr = addr } }

// WithLogger 自定义 slog。
func WithLogger(l *slog.Logger) Option { return func(a *App) { a.logger = l } }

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
	return a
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
	fn(a.router)
	// 未匹配路由 → 404 包络（文档 03 §7.2 尾部斜杠严格匹配由 ServeMux 保证）
	a.router.mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		a.runRoute(w, req, routeEntry{handler: a.notFoundHandler(), mws: nil})
	})
	a.built = true
}

func (a *App) notFoundHandler() Handler {
	return func(c *Context) error {
		return c.writeErr(errs.NewError("not_found", "路由不存在", errs.WithStatus(404)))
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

// runRoute 单请求流程：构造池化 Context → 全局+路由中间件链 → 缓冲写出。
func (a *App) runRoute(w http.ResponseWriter, req *http.Request, entry routeEntry) {
	c := acquire()
	rid := a.requestID()
	c.reset(a, w, req, rid)
	defer release(c)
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

// Run 启动 HTTP 服务，阻塞直至 SIGTERM/SIGINT（优雅停机顺序 M8 完整实现）。
func (a *App) Run() error {
	srv := &http.Server{
		Addr:              a.addr,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		return err
	case <-sig:
		a.logger.Info("shutting down")
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
}

// recoverHandler 兜底 panic 恢复（内置 middleware.Recover 是推荐入口）。
func recoverHandler() Middleware {
	return func(next Handler) Handler {
		return func(c *Context) error {
			defer func() {
				if r := recover(); r != nil {
					buf := make([]byte, 4096)
					n := runtime.Stack(buf, false)
					c.Logger().Error("panic recovered", "panic", r, "stack", string(buf[:n]))
					c.resp.Abandon() // 丢弃已缓冲的成功响应，保留 Header
					c.writeErrorEnvelope(errs.ErrInternal)
				}
			}()
			return next(c)
		}
	}
}
