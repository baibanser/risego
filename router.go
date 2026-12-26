package risego

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/baibanser/risego/v2/errs"
)

// Router 是路由注册器（D02）：自研适配层，底层复用 Go 1.22+ ServeMux。
type Router struct {
	app         *App
	mux         *http.ServeMux
	named       map[string]map[string]*routeEntry   // pattern → method → entry（route:list 用）
	namedRoutes map[string]namedRoute               // name → method+pattern（URL 反向生成）
	methodIndex map[int]map[string][]indexedPattern // 段数 → 首段字面量（""通配）→ 预编译 pattern（405 判定索引）
	fallback    Handler                             // Fallback 处理器（未匹配路径；ADR-074）
	fallbackMws []Middleware                        // Fallback 自身 Use 选项中间件
	fallbackSet bool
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
	pattern   string
	handler   Handler
	mws       []Middleware
	group     string // 分组名（v1.4.0：GroupOption.Name → route:list 展示）
	routeName string // RouteName/Named 路由名（route:list 展示）
	wheres    []routeWhere
	infraOnly bool    // 基础设施端点（/healthz、/readyz、/metrics）：只应用基础设施全局链（ADR-102）
	compiled  Handler // Routes 构建期预编译的 全局+路由 中间件链（P-02）
}

// isInfrastructureEndpoint 保留的基础设施端点路径（ADR-102）：
// 内置健康检查与自鉴权的 /metrics 独立于业务全局链（鉴权/限流/Session/CSRF）。
// /metrics 的处理器 MUST 自行完成鉴权（Starter 以 METRICS_TOKEN 常量时间校验）。
func isInfrastructureEndpoint(pattern string) bool {
	switch pattern {
	case "/healthz", "/readyz", "/metrics":
		return true
	default:
		return false
	}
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

// ensureMutable 路由只能在 App.Routes 注册阶段（routing=true 且 built=false）变更；
// 构建后注册/修改一律 panic，避免并发写 Router/ServeMux 与 405 索引过期。
func (r *Router) ensureMutable() {
	if r == nil || r.app == nil {
		return
	}
	a := r.app
	a.mu.Lock()
	ok := a.routing && !a.built
	a.mu.Unlock()
	if !ok {
		panic("router: 路由只能在 App.Routes 注册阶段注册/修改")
	}
}

// normalizeGroupPrefix 校验并规范化分组前缀：空串或 / 开头、禁止 //、去掉尾斜杠（"/" 归一为 ""）。
func normalizeGroupPrefix(prefix string) string {
	if prefix == "" {
		return ""
	}
	if !strings.HasPrefix(prefix, "/") {
		panic(fmt.Sprintf("router: 分组前缀必须以 / 开头: %q", prefix))
	}
	if strings.Contains(prefix, "//") {
		panic(fmt.Sprintf("router: 分组前缀不得包含 //: %q", prefix))
	}
	p := strings.TrimRight(prefix, "/")
	if p == "" {
		return ""
	}
	return p
}

// joinGroupPath 拼接分组前缀与子路由路径：禁止子路径非 / 开头与 //，避免 ServeMux unclean path panic。
func joinGroupPath(prefix, pattern string) string {
	if pattern == "" {
		if prefix == "" {
			return "/"
		}
		return prefix
	}
	if !strings.HasPrefix(pattern, "/") {
		panic(fmt.Sprintf("router: 路由路径必须以 / 开头: %q", pattern))
	}
	if strings.Contains(pattern, "//") {
		panic(fmt.Sprintf("router: 路由路径不得包含 //: %q", pattern))
	}
	return prefix + pattern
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
func (r *Router) register(method, pattern string, h Handler, mws []Middleware, group string) *routeEntry {
	r.ensureMutable()
	if h == nil {
		panic(fmt.Sprintf("router: 路由 %s %s 注册了 nil handler", method, pattern))
	}
	if pattern == "" {
		panic("router: 路由路径不能为空")
	}
	if !strings.HasPrefix(pattern, "/") {
		panic(fmt.Sprintf("router: 路由路径必须以 / 开头: %q", pattern))
	}
	if strings.Contains(pattern, "//") {
		panic(fmt.Sprintf("router: 路由路径不得包含 //: %q", pattern))
	}
	p := normalizePattern(pattern)
	key := method + " " + p
	entry := &routeEntry{pattern: p, handler: h, mws: mws, group: group, infraOnly: isInfrastructureEndpoint(p)}
	if r.named[p] == nil {
		r.named[p] = map[string]*routeEntry{}
	}
	if _, dup := r.named[p][method]; dup {
		panic(fmt.Sprintf("router: 路由冲突（重复注册）: %s", key))
	}
	r.named[p][method] = entry
	// Go 1.22+ ServeMux 中尾部 "/" 表示子树通配（如 GET / 会兜底所有未匹配 GET），
	// 与框架“尾部斜杠默认严格匹配 / 根路径仅匹配 /”的契约冲突：注册时对尾部 "/" 追加 {$}
	// 精确匹配（"/" → "/{$}"，"/a/" → "/a/{$}"），保证未知路径落入 404 包络。
	muxPattern := p
	if strings.HasSuffix(muxPattern, "/") {
		muxPattern += "{$}"
	}
	r.mux.HandleFunc(method+" "+muxPattern, func(w http.ResponseWriter, req *http.Request) {
		r.app.runRoute(w, req, entry)
	})
	return entry
}

// registerRoute 统一处理 RouteOption（Use/RouteName/Where）并注册路由。
func (r *Router) registerRoute(method, pattern string, h Handler, baseMws []Middleware, group string, ro routeOptions) *routeEntry {
	r.ensureMutable()
	normalized := normalizePattern(pattern)
	for _, w := range ro.wheres {
		if !patternHasParam(normalized, w.param) {
			panic(fmt.Sprintf("router: %s %s 的 Where(%q, ...) 参数不存在于路由 pattern", method, pattern, w.param))
		}
	}
	if ro.name != "" && r.namedRoutes != nil {
		if _, dup := r.namedRoutes[ro.name]; dup {
			panic(fmt.Sprintf("router: 命名路由重复: %q", ro.name))
		}
	}
	mws := make([]Middleware, 0, len(baseMws)+len(ro.mws))
	mws = append(mws, baseMws...)
	mws = append(mws, ro.mws...)
	if len(mws) == 0 {
		mws = nil
	}
	entry := r.register(method, pattern, h, mws, group)
	if len(ro.wheres) > 0 {
		entry.wheres = append([]routeWhere(nil), ro.wheres...)
	}
	if ro.name != "" {
		if r.namedRoutes == nil {
			r.namedRoutes = map[string]namedRoute{}
		}
		r.namedRoutes[ro.name] = namedRoute{Method: method, Pattern: entry.pattern}
		entry.routeName = ro.name
	}
	return entry
}

// registerNamed 注册带名称的路由（Named builder 与 RouteName 选项共用同一名称表）。
func (r *Router) registerNamed(name, method, pattern string, h Handler, mws []Middleware) {
	r.ensureMutable()
	if r.namedRoutes == nil {
		r.namedRoutes = map[string]namedRoute{}
	}
	if _, dup := r.namedRoutes[name]; dup {
		panic(fmt.Sprintf("router: 命名路由重复: %q", name))
	}
	r.registerRoute(method, pattern, h, mws, "", routeOptions{name: name})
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

// urlParamRe 路由占位符：{name} 单段与 {name...} 多段通配（normalizePattern 生成形式）。
var urlParamRe = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)(\.\.\.)?\}`)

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
	matches := urlParamRe.FindAllStringSubmatch(nr.Pattern, -1)
	seen := make(map[string]bool, len(matches))
	escaped := make(map[string]string, len(matches))
	var missing []string
	for _, m := range matches {
		wildcard := m[2] != ""
		k := m[1]
		seen[k] = true
		v, ok := params[k]
		if !ok {
			missing = append(missing, k)
			continue
		}
		if wildcard {
			ev, err := escapeWildcardPath(v)
			if err != nil {
				return "", err
			}
			escaped[k] = ev
		} else {
			escaped[k] = url.PathEscape(v)
		}
	}
	if len(missing) > 0 {
		return "", errs.NewError("invalid_argument",
			fmt.Sprintf("router: URL %q 缺少参数 %v（路由 %q）", nr.Pattern, missing, name))
	}
	var extra []string
	for k := range params {
		if !seen[k] {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		return "", errs.NewError("invalid_argument",
			fmt.Sprintf("router: URL %q 存在路由未声明的多余参数 %v（路由 %q）", nr.Pattern, extra, name))
	}
	u := urlParamRe.ReplaceAllStringFunc(nr.Pattern, func(m string) string {
		sub := urlParamRe.FindStringSubmatch(m)
		return escaped[sub[1]]
	})
	return u, nil
}

// escapeWildcardPath 校验并编码 {path...} 多段通配参数：保留 / 分段、逐段 PathEscape，
// 拒绝空段/`.`/`..`（空值整体允许生成空路径）。
func escapeWildcardPath(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	if strings.HasPrefix(v, "/") || strings.HasSuffix(v, "/") {
		return "", errs.NewError("invalid_argument", fmt.Sprintf("router: 通配路径参数不得以 / 开头或结尾: %q", v))
	}
	parts := strings.Split(v, "/")
	out := make([]string, len(parts))
	for i, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", errs.NewError("invalid_argument", fmt.Sprintf("router: 通配路径参数含非法段 %q: %q", seg, v))
		}
		out[i] = url.PathEscape(seg)
	}
	return strings.Join(out, "/"), nil
}

// safeLocalRedirectPath 校验尾斜杠重定向目标为安全的站内绝对路径，防 //host、\ 与控制字符绕过。
func safeLocalRedirectPath(loc string) bool {
	if loc == "" || !strings.HasPrefix(loc, "/") || strings.HasPrefix(loc, "//") || strings.Contains(loc, "\\") {
		return false
	}
	for _, r := range loc {
		if unicode.IsControl(r) {
			return false
		}
	}
	u, err := url.Parse(loc)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || strings.Contains(u.Path, "\\") {
		return false
	}
	return true
}

func (r *Router) handle(method, pattern string, h Handler, opts ...RouteOption) {
	r.registerRoute(method, pattern, h, nil, "", parseRouteOptions(opts))
}

func (g *Group) handle(method, pattern string, h Handler, opts ...RouteOption) {
	g.router.ensureMutable()
	ro := parseRouteOptions(opts)
	g.router.registerRoute(method, joinGroupPath(g.prefix, pattern), h, g.mws, g.name, ro)
}

// ---- Router 公开方法 ----

func (r *Router) Get(p string, h Handler, opts ...RouteOption) {
	r.handle(http.MethodGet, p, h, opts...)
}
func (r *Router) Post(p string, h Handler, opts ...RouteOption) {
	r.handle(http.MethodPost, p, h, opts...)
}
func (r *Router) Put(p string, h Handler, opts ...RouteOption) {
	r.handle(http.MethodPut, p, h, opts...)
}
func (r *Router) Patch(p string, h Handler, opts ...RouteOption) {
	r.handle(http.MethodPatch, p, h, opts...)
}
func (r *Router) Delete(p string, h Handler, opts ...RouteOption) {
	r.handle(http.MethodDelete, p, h, opts...)
}
func (r *Router) Head(p string, h Handler, opts ...RouteOption) {
	r.handle(http.MethodHead, p, h, opts...)
}
func (r *Router) Options(p string, h Handler, opts ...RouteOption) {
	r.handle(http.MethodOptions, p, h, opts...)
}

// Fallback 设置未匹配路径处理器（MISS；ADR-074）。全局中间件仍作用于 Fallback；
// Fallback 可选 Use 中间件（RouteName/Where 不适用于 Fallback，显式 panic）；
// 路径命中但方法不符仍返回 405 不走 Fallback。
func (r *Router) Fallback(h Handler, opts ...RouteOption) {
	r.ensureMutable()
	if h == nil {
		panic("router: Fallback handler 不能为 nil")
	}
	if r.fallbackSet {
		panic("router: Fallback 重复注册")
	}
	ro := parseRouteOptions(opts)
	validateFallbackOptions(ro)
	r.fallback = h
	r.fallbackMws = append([]Middleware(nil), ro.mws...)
	if len(r.fallbackMws) == 0 {
		r.fallbackMws = nil
	}
	r.fallbackSet = true
}

// Group 创建分组；执行顺序 = 全局 → 分组（父到子）→ 路由。
// Name 选项（v1.4.0 落地）：分组名经 RouteInfo.Name 在 route:list 展示。
func (r *Router) Group(prefix string, fn func(g *Group), opts ...GroupOption) *Group {
	return r.newGroup("", nil, prefix, fn, opts...)
}

func (r *Router) newGroup(basePrefix string, parentMws []Middleware, prefix string, fn func(g *Group), opts ...GroupOption) *Group {
	r.ensureMutable()
	o := groupOpts{}
	for _, f := range opts {
		f(&o)
	}
	full := normalizeGroupPrefix(prefix)
	if basePrefix != "" {
		if full == "" {
			full = basePrefix
		} else {
			full = basePrefix + full
		}
	}
	if o.prefix != "" {
		op := normalizeGroupPrefix(o.prefix)
		if op != "" {
			if full == "" {
				full = op
			} else {
				full += op
			}
		}
	}
	g := &Group{prefix: full, name: o.name, mws: append([]Middleware(nil), parentMws...), router: r}
	fn(g)
	return g
}

// RouteInfo route:list 输出行。
type RouteInfo struct {
	Method          string
	Pattern         string
	Name            string // 分组名（GroupOption.Name；未分组为空）
	RouteName       string // 命名路由名称（Named 或 RouteName 选项）
	MiddlewareCount int    // 分组 + 路由级中间件数量
}

// RouteList 返回全部已注册路由（app route:list 用，D14）。
func (r *Router) RouteList() []RouteInfo {
	out := make([]RouteInfo, 0, len(r.named))
	for pattern, methods := range r.named {
		for method, entry := range methods {
			out = append(out, RouteInfo{
				Method:          method,
				Pattern:         pattern,
				Name:            entry.group,
				RouteName:       entry.routeName,
				MiddlewareCount: len(entry.mws),
			})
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
	resourcePatcher   interface{ Patch(*Context) error }
	resourceCreator   interface{ Create(*Context) error }
	resourceEditor    interface{ Edit(*Context) error }
)

// Resource 注册 RESTful 资源路由（ADR-074/ADR-079）：
// 核心 5 方法：GET prefix（Index）、POST prefix（Store）、GET prefix/{id}（Show）、
// PUT/PATCH prefix/{id}（Update）、DELETE prefix/{id}（Destroy）；新增可选动作
// Create（GET prefix/create）、Edit（GET prefix/{id}/edit）、Patch（PATCH prefix/{id}：
// 实现 Patch 走 Patch，否则回落 Update）。按实现的方法集注册，未实现动作不注册并落入
// 405 包络；零动作注册期 panic。opts 支持 Use/Where（应用于适用的资源路由；RouteName
// 不适用并显式 panic；Where 仅作用于含该参数的 item 路由）。
func (r *Router) Resource(prefix string, ctrl any, opts ...RouteOption) {
	r.ensureMutable()
	ro := parseRouteOptions(opts)
	if ro.name != "" {
		panic("router: Resource 不支持 RouteName 选项（请用显式路由命名）")
	}
	p := strings.TrimSuffix(prefix, "/")
	if len(ro.wheres) > 0 {
		itemPattern := normalizePattern(p + "/{id}")
		for _, w := range ro.wheres {
			if !patternHasParam(itemPattern, w.param) {
				panic(fmt.Sprintf("router: Resource %q 的 Where(%q, ...) 参数不存在于资源路由 pattern", prefix, w.param))
			}
		}
	}
	registered := 0
	reg := func(method, pattern string, h Handler) {
		route := ro
		if len(ro.wheres) > 0 {
			route.wheres = make([]routeWhere, 0, len(ro.wheres))
			for _, w := range ro.wheres {
				if patternHasParam(normalizePattern(pattern), w.param) {
					route.wheres = append(route.wheres, w)
				}
			}
		}
		registered++
		r.registerRoute(method, pattern, h, nil, "", route)
	}
	if h, ok := ctrl.(resourceIndexer); ok {
		reg(http.MethodGet, p, h.Index)
	}
	if h, ok := ctrl.(resourceCreator); ok {
		reg(http.MethodGet, p+"/create", h.Create)
	}
	if h, ok := ctrl.(resourceStorer); ok {
		reg(http.MethodPost, p, h.Store)
	}
	if h, ok := ctrl.(resourceShower); ok {
		reg(http.MethodGet, p+"/{id}", h.Show)
	}
	if h, ok := ctrl.(resourceEditor); ok {
		reg(http.MethodGet, p+"/{id}/edit", h.Edit)
	}
	if h, ok := ctrl.(resourceUpdater); ok {
		reg(http.MethodPut, p+"/{id}", h.Update)
	}
	if h, ok := ctrl.(resourcePatcher); ok {
		reg(http.MethodPatch, p+"/{id}", h.Patch)
	} else if h, ok := ctrl.(resourceUpdater); ok {
		reg(http.MethodPatch, p+"/{id}", h.Update)
	}
	if h, ok := ctrl.(resourceDestroyer); ok {
		reg(http.MethodDelete, p+"/{id}", h.Destroy)
	}
	if registered == 0 {
		panic(fmt.Sprintf("router: Resource %s 的控制器未实现任何资源动作方法（Index/Store/Show/Update/Destroy/Create/Edit/Patch）", p))
	}
}

// routeSegment 预编译的 pattern 路径段。
type routeSegment struct {
	literal  string
	name     string // 参数名（{name} / {name...}）
	param    bool   // {name} 单段非空参数
	wildcard bool   // {name...} 多段通配
}

// indexedMethod 方法及其 Where 约束（405 判定需按 Where 过滤候选）。
type indexedMethod struct {
	method string
	wheres []routeWhere
}

// indexedPattern 构建期一次解析的 pattern（P-06）：复用段结构与预排序方法集合，
// 请求期不再重复 strings.Split pattern / 查 r.named map / 构造 map+排序。
type indexedPattern struct {
	pattern   string
	segs      []routeSegment
	entries   []indexedMethod // 已按 method 排序
	infraOnly bool            // 基础设施端点（405 兜底沿用基础设施链，MAIN-03/ADR-103）
}

func compilePattern(pattern string) indexedPattern {
	rawSegs := strings.Split(strings.TrimPrefix(pattern, "/"), "/")
	segs := make([]routeSegment, len(rawSegs))
	for i, ps := range rawSegs {
		seg := routeSegment{literal: ps}
		if strings.HasPrefix(ps, "{") && strings.HasSuffix(ps, "}") && len(ps) > 2 {
			name := ps[1 : len(ps)-1]
			if strings.HasSuffix(name, "...") {
				seg.wildcard = true
				seg.name = strings.TrimSuffix(name, "...")
				seg.literal = ""
			} else {
				seg.param = true
				seg.name = name
				seg.literal = ""
			}
		}
		segs[i] = seg
	}
	return indexedPattern{pattern: pattern, segs: segs}
}

// matches 与 patternMatches 语义一致（保留尾部空段，{name} 单段非空，{name...} 多段通配）。
func (ip *indexedPattern) matches(rSegs []string) bool {
	for i, seg := range ip.segs {
		if seg.wildcard {
			// 多段通配匹配剩余 0..N 段，但要求路径存在该斜杠后位置。
			return i < len(rSegs)
		}
		if i >= len(rSegs) {
			return false
		}
		if seg.param {
			if rSegs[i] == "" {
				return false
			}
			continue
		}
		if seg.literal != rSegs[i] {
			return false
		}
	}
	return len(ip.segs) == len(rSegs)
}

// matchMethods 返回与 path 匹配的 pattern 的方法集合（405 判定）。
func (r *Router) matchMethods(path string) ([]string, bool) {
	methods, _, ok := r.matchMethodsInfo(path)
	return methods, ok
}

// matchMethodsInfo 同 matchMethods，并返回命中的 pattern 是否为基础设施端点
// （/healthz、/readyz、/metrics），供 405 兜底选择基础设施链（MAIN-03）。
func (r *Router) matchMethodsInfo(path string) (methods []string, infraOnly bool, ok bool) {
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		return nil, false, false
	}
	if r.methodIndex == nil {
		r.buildMethodIndex()
	}
	reqSegs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	var allowed []string
	addMethod := func(m string) {
		for _, ex := range allowed {
			if ex == m {
				return
			}
		}
		allowed = append(allowed, m)
	}
	addPattern := func(ip *indexedPattern) {
		for _, em := range ip.entries {
			if ip.entryMatches(reqSegs, em) {
				addMethod(em.method)
				if ip.infraOnly {
					infraOnly = true
				}
			}
		}
	}
	if byFirst := r.methodIndex[len(reqSegs)]; byFirst != nil {
		first := reqSegs[0]
		for i := range byFirst[first] {
			ip := &byFirst[first][i]
			if ip.matches(reqSegs) {
				addPattern(ip)
			}
		}
		if first != "" {
			for i := range byFirst[""] {
				ip := &byFirst[""][i]
				if ip.matches(reqSegs) {
					addPattern(ip)
				}
			}
		}
	}
	// 含 {name...} 多段通配的 pattern（段数不固定，单列候选）
	if wild := r.methodIndex[-1]; wild != nil {
		for i := range wild["*"] {
			ip := &wild["*"][i]
			if ip.matches(reqSegs) {
				addPattern(ip)
			}
		}
	}
	if len(allowed) == 0 {
		return nil, false, false
	}
	// GET 自动承接 HEAD：405 Allow 头按 RFC 9110 列出当前支持的方法
	if slicesContains(allowed, http.MethodGet) && !slicesContains(allowed, http.MethodHead) {
		allowed = append(allowed, http.MethodHead)
	}
	sort.Strings(allowed)
	return allowed, infraOnly, true
}

func slicesContains(ss []string, target string) bool {
	for _, s := range ss {
		if s == target {
			return true
		}
	}
	return false
}

// entryMatches 校验命中 pattern 的方法级 Where 参数约束（与 whereGuard 同语义）。
func (ip *indexedPattern) entryMatches(rSegs []string, em indexedMethod) bool {
	for _, w := range em.wheres {
		val, ok := ip.paramValue(rSegs, w.param)
		if !ok || !w.re.MatchString(val) {
			return false
		}
	}
	return true
}

func (ip *indexedPattern) paramValue(rSegs []string, name string) (string, bool) {
	for i, seg := range ip.segs {
		if seg.name != name {
			continue
		}
		if seg.wildcard {
			if i >= len(rSegs) {
				return "", false
			}
			return strings.Join(rSegs[i:], "/"), true
		}
		if i >= len(rSegs) {
			return "", false
		}
		return rSegs[i], true
	}
	return "", false
}

// buildMethodIndex 构建 405 判定索引（P-06：构建期一次解析 pattern 段并预排序方法集合）。
func (r *Router) buildMethodIndex() {
	idx := make(map[int]map[string][]indexedPattern)
	for pattern, methods := range r.named {
		ip := compilePattern(pattern)
		for m, entry := range methods {
			em := indexedMethod{method: m}
			if entry != nil {
				if entry.infraOnly {
					ip.infraOnly = true
				}
				if len(entry.wheres) > 0 {
					em.wheres = entry.wheres
				}
			}
			ip.entries = append(ip.entries, em)
		}
		sort.Slice(ip.entries, func(i, j int) bool { return ip.entries[i].method < ip.entries[j].method })
		hasRest := false
		for _, seg := range ip.segs {
			if seg.wildcard {
				hasRest = true
				break
			}
		}
		if hasRest {
			b := idx[-1]
			if b == nil {
				b = map[string][]indexedPattern{}
				idx[-1] = b
			}
			b["*"] = append(b["*"], ip)
			continue
		}
		first := ""
		if len(ip.segs) > 0 && ip.segs[0].literal != "" && !ip.segs[0].param {
			first = ip.segs[0].literal
		}
		byFirst := idx[len(ip.segs)]
		if byFirst == nil {
			byFirst = map[string][]indexedPattern{}
			idx[len(ip.segs)] = byFirst
		}
		byFirst[first] = append(byFirst[first], ip)
	}
	r.methodIndex = idx
}

// compile 构建期预编译全部路由的中间件链（含 Where 参数约束）并建立 405 索引（ADR-074）。
// 基础设施端点只应用 infra 链；业务路由应用 infra → global 链（ADR-102）。
func (r *Router) compile(infra, global []Middleware) {
	r.buildMethodIndex()
	allGlobal := concatMiddleware(infra, global)
	for _, methods := range r.named {
		for _, entry := range methods {
			h := entry.handler
			if len(entry.wheres) > 0 {
				h = r.app.whereGuard(entry.wheres, h)
			}
			chain := allGlobal
			if entry.infraOnly {
				chain = infra
			}
			entry.compiled = r.app.compileChain(chain, entry.mws, h)
		}
	}
}

// Use 分组中间件。
func (g *Group) Use(mw ...Middleware) {
	g.router.ensureMutable()
	g.mws = append(g.mws, mw...)
}

// ---- Group 公开方法 ----

func (g *Group) Get(p string, h Handler, opts ...RouteOption) {
	g.handle(http.MethodGet, p, h, opts...)
}
func (g *Group) Post(p string, h Handler, opts ...RouteOption) {
	g.handle(http.MethodPost, p, h, opts...)
}
func (g *Group) Put(p string, h Handler, opts ...RouteOption) {
	g.handle(http.MethodPut, p, h, opts...)
}
func (g *Group) Patch(p string, h Handler, opts ...RouteOption) {
	g.handle(http.MethodPatch, p, h, opts...)
}
func (g *Group) Delete(p string, h Handler, opts ...RouteOption) {
	g.handle(http.MethodDelete, p, h, opts...)
}
func (g *Group) Head(p string, h Handler, opts ...RouteOption) {
	g.handle(http.MethodHead, p, h, opts...)
}
func (g *Group) Options(p string, h Handler, opts ...RouteOption) {
	g.handle(http.MethodOptions, p, h, opts...)
}

// Group 创建子分组：继承父分组前缀与当前父分组中间件快照（执行顺序 父→子→路由）。
func (g *Group) Group(prefix string, fn func(sub *Group), opts ...GroupOption) *Group {
	g.router.ensureMutable()
	return g.router.newGroup(g.prefix, append([]Middleware(nil), g.mws...), prefix, fn, opts...)
}

// Static 在分组下注册静态资源（挂载父分组前缀与中间件；root 为磁盘目录）。
func (g *Group) Static(prefix, root string) {
	g.router.ensureMutable()
	g.router.registerStatic(g.prefix, g.mws, g.name, prefix, root)
}
