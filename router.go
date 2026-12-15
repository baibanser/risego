package risego

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/baibanser/risego/errs"
)

// Router 是路由注册器（D02）：自研适配层，底层复用 Go 1.22+ ServeMux。
type Router struct {
	app         *App
	mux         *http.ServeMux
	named       map[string]map[string]*routeEntry // pattern → method → entry（route:list 用）
	namedRoutes map[string]namedRoute             // name → method+pattern（URL 反向生成）
	methodIndex map[int]map[string][]string       // 段数 → 首段字面量（""通配）→ patterns（405 判定索引）
}

// namedRoute 已命名路由信息。
type namedRoute struct {
	Method  string
	Pattern string
}

// 未匹配/方法不允许的固定 RoutePattern 标签（v1.7.4 P-03：避免原始路径进入
// Metrics/Trace 标签造成高基数）。
const (
	unmatchedRoutePattern        = "unmatched"
	methodNotAllowedRoutePattern = "method_not_allowed"
)

type routeEntry struct {
	pattern  string
	handler  Handler
	mws      []Middleware
	group    string  // 分组名（v1.4.0：GroupOption.Name → route:list 展示）
	compiled Handler // Routes 构建期预编译的 全局+路由 中间件链（P-02）
}

// Group 路由分组（文档 03 §7.1）。
type Group struct {
	prefix string
	name   string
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
	return &Router{app: app, mux: http.NewServeMux(), named: map[string]map[string]*routeEntry{}}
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
func (r *Router) register(method, pattern string, h Handler, mws []Middleware, group string) {
	if h == nil {
		panic(fmt.Sprintf("router: 路由 %s %s 注册了 nil handler", method, pattern))
	}
	p := normalizePattern(pattern)
	key := method + " " + p
	entry := &routeEntry{pattern: p, handler: h, mws: mws, group: group}
	if r.named[p] == nil {
		r.named[p] = map[string]*routeEntry{}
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
	r.register(method, p, h, mws, "")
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
	r.register(method, pattern, h, nil, "")
}

func (g *Group) handle(method, pattern string, h Handler) {
	g.router.register(method, g.prefix+pattern, h, g.mws, g.name)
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
// Name 选项（v1.4.0 落地）：分组名经 RouteInfo.Name 在 route:list 展示。
func (r *Router) Group(prefix string, fn func(g *Group), opts ...GroupOption) *Group {
	o := groupOpts{}
	for _, f := range opts {
		f(&o)
	}
	g := &Group{prefix: prefix + o.prefix, name: o.name, router: r}
	fn(g)
	return g
}

// RouteInfo route:list 输出行。
type RouteInfo struct {
	Method  string
	Pattern string
	Name    string // 分组名（GroupOption.Name；未分组为空）
}

// RouteList 返回全部已注册路由（app route:list 用，D14）。
func (r *Router) RouteList() []RouteInfo {
	out := make([]RouteInfo, 0, len(r.named))
	for pattern, methods := range r.named {
		for method, entry := range methods {
			out = append(out, RouteInfo{Method: method, Pattern: pattern, Name: entry.group})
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
// 实现全部五方法生成完整 CRUD；Resource 按实现的方法集注册（v1.4.0
// 子集注册：未实现的方法不注册，请求命中 405 包络）。
type ResourceHandler interface {
	Index(ctx *Context) error
	Store(ctx *Context) error
	Show(ctx *Context) error
	Update(ctx *Context) error
	Destroy(ctx *Context) error
}

// Resource 子集检测的小接口（Resource 按 T 的方法集逐一断言）。
type (
	resourceIndexer   interface{ Index(*Context) error }
	resourceStorer    interface{ Store(*Context) error }
	resourceShower    interface{ Show(*Context) error }
	resourceUpdater   interface{ Update(*Context) error }
	resourceDestroyer interface{ Destroy(*Context) error }
)

// Resource 注册 RESTful 资源路由（文档 03 §7.2.6，v1.4.0 子集注册）：
// GET prefix（Index）、POST prefix（Store）、GET prefix/{id}（Show）、
// PUT/PATCH prefix/{id}（Update）、DELETE prefix/{id}（Destroy）。
//
// ctrl 传具体实现（建议指针，指针接收者方法需传指针）；**仅注册实现了
// 的方法**——未实现的方法不注册，请求将命中 405 包络（Allow 头列出
// 可用方法）。全部五方法均未实现 → 注册期 panic（快速失败）。
// 注意：参数为 any（接口参数下具体类型必然实现全部五方法，无法区分
// 占位与真实实现）；零方法集或签名不符 → 注册期报错。
func (r *Router) Resource(prefix string, ctrl any) {
	p := strings.TrimSuffix(prefix, "/")
	registered := 0
	reg := func(method, pattern string, h Handler) {
		registered++
		r.handle(method, pattern, h)
	}
	if h, ok := ctrl.(resourceIndexer); ok {
		reg(http.MethodGet, p, h.Index)
	}
	if h, ok := ctrl.(resourceStorer); ok {
		reg(http.MethodPost, p, h.Store)
	}
	if h, ok := ctrl.(resourceShower); ok {
		reg(http.MethodGet, p+"/{id}", h.Show)
	}
	if h, ok := ctrl.(resourceUpdater); ok {
		reg(http.MethodPut, p+"/{id}", h.Update)
		reg(http.MethodPatch, p+"/{id}", h.Update)
	}
	if h, ok := ctrl.(resourceDestroyer); ok {
		reg(http.MethodDelete, p+"/{id}", h.Destroy)
	}
	if registered == 0 {
		panic(fmt.Sprintf("router: Resource %s 的控制器未实现任何 ResourceHandler 方法（Index/Store/Show/Update/Destroy）", p))
	}
}

// matchMethods 返回与 path 按段匹配的 pattern 的方法集合（405 判定，A2）。
// 字面段相等、{param} 通配非空单段；段数不等即不匹配；根路径仅匹配 "/"。
// v1.7.4 P-03：通过段数 + 首段字面量索引缩小候选集，不再每请求遍历全部路由。
func (r *Router) matchMethods(path string) ([]string, bool) {
	trimmed := strings.TrimRight(path, "/")
	if trimmed == "" {
		trimmed = "/"
	}
	allowed := map[string]bool{}
	if trimmed == "/" {
		for m := range r.named["/"] {
			allowed[m] = true
		}
	} else {
		if r.methodIndex == nil {
			r.buildMethodIndex()
		}
		reqSegs := strings.Split(strings.TrimPrefix(trimmed, "/"), "/")
		byFirst := r.methodIndex[len(reqSegs)]
		if byFirst == nil {
			return nil, false
		}
		first := reqSegs[0]
		candidates := make([]string, 0, len(byFirst[first])+len(byFirst[""]))
		candidates = append(candidates, byFirst[first]...)
		if first != "" {
			candidates = append(candidates, byFirst[""]...)
		}
		for _, pattern := range candidates {
			pSegs := strings.Split(strings.TrimPrefix(pattern, "/"), "/")
			if len(pSegs) != len(reqSegs) {
				continue
			}
			matched := true
			for i := range pSegs {
				if pSegs[i] == reqSegs[i] {
					continue
				}
				if strings.HasPrefix(pSegs[i], "{") && strings.HasSuffix(pSegs[i], "}") && reqSegs[i] != "" {
					continue
				}
				matched = false
				break
			}
			if !matched {
				continue
			}
			for m := range r.named[pattern] {
				allowed[m] = true
			}
		}
	}
	if len(allowed) == 0 {
		return nil, false
	}
	ms := make([]string, 0, len(allowed))
	for m := range allowed {
		ms = append(ms, m)
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i] < ms[j] })
	return ms, true
}

// buildMethodIndex 构建 405 判定索引：段数 → 首段字面量（参数化首段归入 ""）。
func (r *Router) buildMethodIndex() {
	idx := make(map[int]map[string][]string)
	for pattern := range r.named {
		if pattern == "/" {
			continue
		}
		segs := strings.Split(strings.TrimPrefix(pattern, "/"), "/")
		first := ""
		if !strings.HasPrefix(segs[0], "{") {
			first = segs[0]
		}
		byFirst := idx[len(segs)]
		if byFirst == nil {
			byFirst = map[string][]string{}
			idx[len(segs)] = byFirst
		}
		byFirst[first] = append(byFirst[first], pattern)
	}
	r.methodIndex = idx
}

// compile 构建期预编译全部路由的中间件链并建立 405 索引（v1.7.4 P-02/P-03）。
func (r *Router) compile(global []Middleware) {
	r.buildMethodIndex()
	for _, methods := range r.named {
		for _, entry := range methods {
			entry.compiled = chain(global, r.app.wrapMapped(chain(entry.mws, entry.handler)))
		}
	}
}

// Use 分组中间件。
func (g *Group) Use(mw ...Middleware) { g.mws = append(g.mws, mw...) }

// ---- Group 公开方法 ----

func (g *Group) Get(p string, h Handler)    { g.handle(http.MethodGet, p, h) }
func (g *Group) Post(p string, h Handler)   { g.handle(http.MethodPost, p, h) }
func (g *Group) Put(p string, h Handler)    { g.handle(http.MethodPut, p, h) }
func (g *Group) Patch(p string, h Handler)  { g.handle(http.MethodPatch, p, h) }
func (g *Group) Delete(p string, h Handler) { g.handle(http.MethodDelete, p, h) }
