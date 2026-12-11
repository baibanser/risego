package risego

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/baibanser/risego/errs"
)

// Router 是路由注册器（D02）：自研适配层，底层复用 Go 1.22+ ServeMux。
type Router struct {
	app         *App
	mux         *http.ServeMux
	named       map[string]map[string]routeEntry // pattern → method → entry（route:list 用）
	namedRoutes map[string]namedRoute            // name → method+pattern（URL 反向生成）
}

// namedRoute 已命名路由信息。
type namedRoute struct {
	Method  string
	Pattern string
}

type routeEntry struct {
	pattern string
	handler Handler
	mws     []Middleware
}

// Group 路由分组（文档 03 §7.1）。
type Group struct {
	prefix string
	mws    []Middleware
	router *Router
}

// GroupOption 分组选项。
type GroupOption func(*groupOpts)

type groupOpts struct {
	prefix string
	name   string
}

// Prefix 子分组前缀。
func Prefix(s string) GroupOption { return func(o *groupOpts) { o.prefix = s } }

// Name 分组名（v1 用于 route:list 展示）。
func Name(s string) GroupOption { return func(o *groupOpts) { o.name = s } }

func newRouter(app *App) *Router {
	return &Router{app: app, mux: http.NewServeMux(), named: map[string]map[string]routeEntry{}}
}

// normalizePattern 统一 {id} 参数语法：解析器同时接受 :id 并归一化（文档 03 §7.2.1）。
func normalizePattern(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		if strings.HasPrefix(seg, ":") && len(seg) > 1 {
			parts[i] = "{" + seg[1:] + "}"
		}
	}
	return strings.Join(parts, "/")
}

// register 注册路由；冲突由 ServeMux 在注册期 panic（文档 03 §7.2.2）。
func (r *Router) register(method, pattern string, h Handler, mws []Middleware) {
	if h == nil {
		panic(fmt.Sprintf("router: 路由 %s %s 注册了 nil handler", method, pattern))
	}
	p := normalizePattern(pattern)
	key := method + " " + p
	entry := routeEntry{pattern: p, handler: h, mws: mws}
	if r.named[p] == nil {
		r.named[p] = map[string]routeEntry{}
	}
	if _, dup := r.named[p][method]; dup {
		panic(fmt.Sprintf("router: 路由冲突（重复注册）: %s", key))
	}
	r.named[p][method] = entry
	r.mux.HandleFunc(key, func(w http.ResponseWriter, req *http.Request) {
		r.app.runRoute(w, req, entry)
	})
}

// registerNamed 注册带名称的路由（Named builder 调用）。
func (r *Router) registerNamed(name, method, pattern string, h Handler, mws []Middleware) {
	if r.namedRoutes == nil {
		r.namedRoutes = map[string]namedRoute{}
	}
	if _, dup := r.namedRoutes[name]; dup {
		panic(fmt.Sprintf("router: 命名路由重复: %q", name))
	}
	p := normalizePattern(pattern)
	r.namedRoutes[name] = namedRoute{Method: method, Pattern: p}
	r.register(method, p, h, mws)
}

// NamedRouteBuilder 命名路由链式注册器。
type NamedRouteBuilder struct {
	router *Router
	name   string
}

func (nb *NamedRouteBuilder) Get(p string, h Handler) {
	nb.router.registerNamed(nb.name, http.MethodGet, p, h, nil)
}
func (nb *NamedRouteBuilder) Post(p string, h Handler) {
	nb.router.registerNamed(nb.name, http.MethodPost, p, h, nil)
}
func (nb *NamedRouteBuilder) Put(p string, h Handler) {
	nb.router.registerNamed(nb.name, http.MethodPut, p, h, nil)
}
func (nb *NamedRouteBuilder) Patch(p string, h Handler) {
	nb.router.registerNamed(nb.name, http.MethodPatch, p, h, nil)
}
func (nb *NamedRouteBuilder) Delete(p string, h Handler) {
	nb.router.registerNamed(nb.name, http.MethodDelete, p, h, nil)
}

// Named 创建命名路由注册器（URL 反向生成用，文档 03 §7.2.5 P1）。
func (r *Router) Named(name string) *NamedRouteBuilder {
	return &NamedRouteBuilder{router: r, name: name}
}

// urlParamRe 路由占位符（normalizePattern 生成的 {name} 形式，CORE-001）。
var urlParamRe = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// URL 路由反向生成（文档 03 §7.2.5 P1）：按名称替换 {param} 占位符。
// params key 为路由参数名；未知名 → errs.ErrInvalid。
// v1.3.3（CORE-001）：
//   - 参数值按路径段转义（url.PathEscape）：/ ? # 空格等不再破坏 URL 结构；
//     中文等非 ASCII 按 URL 标准百分号编码（路由侧解码后还原）；
//   - 缺失参数在替换前检查（占位符形态的参数值无法绕过检查）；
//   - 空参数值允许，生成空段；
//   - 查询参数由调用方以 url.Values 自行拼接（本方法只生成路径部分）。
func (r *Router) URL(name string, params map[string]string) (string, error) {
	nr, ok := r.namedRoutes[name]
	if !ok {
		return "", errs.NewError("invalid_argument", fmt.Sprintf("router: 未知名路由 %q", name))
	}
	var missing, extra []string
	used := map[string]bool{}
	u := urlParamRe.ReplaceAllStringFunc(nr.Pattern, func(m string) string {
		k := m[1 : len(m)-1]
		v, ok := params[k]
		if !ok {
			missing = append(missing, k)
			return m
		}
		used[k] = true
		return url.PathEscape(v)
	})
	if len(missing) > 0 {
		return "", errs.NewError("invalid_argument",
			fmt.Sprintf("router: URL %q 缺少参数 %v（路由 %q）", nr.Pattern, missing, name))
	}
	for k := range params {
		if !used[k] {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		return "", errs.NewError("invalid_argument",
			fmt.Sprintf("router: URL %q 存在路由未声明的多余参数 %v（路由 %q）", u, extra, name))
	}
	return u, nil
}

func (r *Router) handle(method, pattern string, h Handler) {
	r.register(method, pattern, h, nil)
}

func (g *Group) handle(method, pattern string, h Handler) {
	g.router.register(method, g.prefix+pattern, h, g.mws)
}

// ---- Router 公开方法 ----

func (r *Router) Get(p string, h Handler)     { r.handle(http.MethodGet, p, h) }
func (r *Router) Post(p string, h Handler)    { r.handle(http.MethodPost, p, h) }
func (r *Router) Put(p string, h Handler)     { r.handle(http.MethodPut, p, h) }
func (r *Router) Patch(p string, h Handler)   { r.handle(http.MethodPatch, p, h) }
func (r *Router) Delete(p string, h Handler)  { r.handle(http.MethodDelete, p, h) }
func (r *Router) Head(p string, h Handler)    { r.handle(http.MethodHead, p, h) }
func (r *Router) Options(p string, h Handler) { r.handle(http.MethodOptions, p, h) }

// Group 创建分组；执行顺序 = 全局 → 分组（父到子）→ 路由。
func (r *Router) Group(prefix string, fn func(g *Group), opts ...GroupOption) *Group {
	o := groupOpts{}
	for _, f := range opts {
		f(&o)
	}
	g := &Group{prefix: prefix + o.prefix, router: r}
	fn(g)
	return g
}

// RouteInfo route:list 输出行。
type RouteInfo struct {
	Method  string
	Pattern string
}

// RouteList 返回全部已注册路由（app route:list 用，D14）。
func (r *Router) RouteList() []RouteInfo {
	out := make([]RouteInfo, 0, len(r.named))
	for pattern, methods := range r.named {
		for method := range methods {
			out = append(out, RouteInfo{Method: method, Pattern: pattern})
		}
	}
	sortSlice(out, func(i, j int) bool {
		if out[i].Pattern != out[j].Pattern {
			return out[i].Pattern < out[j].Pattern
		}
		return out[i].Method < out[j].Method
	})
	return out
}

func sortSlice(s []RouteInfo, less func(i, j int) bool) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && less(j, j-1); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// ResourceHandler RESTful 资源控制器接口（文档 03 §7.2.6，P1）。
// 实现全部五方法生成完整 CRUD；子集接口只注册存在的方法。
type ResourceHandler interface {
	Index(ctx *Context) error
	Store(ctx *Context) error
	Show(ctx *Context) error
	Update(ctx *Context) error
	Destroy(ctx *Context) error
}

// Resource 注册 RESTful 资源路由（文档 03 §7.2.6，P1）：
// GET prefix（Index）、POST prefix（Store）、GET prefix/{id}（Show）、
// PUT/PATCH prefix/{id}（Update）、DELETE prefix/{id}（Destroy）。
func (r *Router) Resource(prefix string, ctrl ResourceHandler) {
	p := strings.TrimSuffix(prefix, "/")
	r.Get(p, ctrl.Index)
	r.Post(p, ctrl.Store)
	r.Get(p+"/{id}", ctrl.Show)
	r.Put(p+"/{id}", ctrl.Update)
	r.Patch(p+"/{id}", ctrl.Update)
	r.Delete(p+"/{id}", ctrl.Destroy)
}

// Use 分组中间件。
func (g *Group) Use(mw ...Middleware) { g.mws = append(g.mws, mw...) }

// ---- Group 公开方法 ----

func (g *Group) Get(p string, h Handler)    { g.handle(http.MethodGet, p, h) }
func (g *Group) Post(p string, h Handler)   { g.handle(http.MethodPost, p, h) }
func (g *Group) Put(p string, h Handler)    { g.handle(http.MethodPut, p, h) }
func (g *Group) Patch(p string, h Handler)  { g.handle(http.MethodPatch, p, h) }
func (g *Group) Delete(p string, h Handler) { g.handle(http.MethodDelete, p, h) }
