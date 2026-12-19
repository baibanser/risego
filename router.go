package risego

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/baibanser/risego/errs"
)

// Router 是路由注册器（D02）：自研适配层，底层复用 Go 1.22+ ServeMux。
type Router struct {
	app         *App
	mux         *http.ServeMux
	named       map[string]map[string]*routeEntry   // pattern → method → entry（route:list 用）
	namedRoutes map[string]namedRoute               // name → method+pattern（URL 反向生成）
	methodIndex map[int]map[string][]indexedPattern // 段数 → 首段字面量（""通配）→ 预编译 pattern（405 判定索引）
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
func (r *Router) register(method, pattern string, h Handler, mws []Middleware, group string) {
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
	entry := &routeEntry{pattern: p, handler: h, mws: mws, group: group}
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
}

// registerNamed 注册带名称的路由（Named builder 调用）。
func (r *Router) registerNamed(name, method, pattern string, h Handler, mws []Middleware) {
	r.ensureMutable()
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

func (r *Router) handle(method, pattern string, h Handler) {
	r.register(method, pattern, h, nil, "")
}

func (g *Group) handle(method, pattern string, h Handler) {
	g.router.ensureMutable()
	g.router.register(method, joinGroupPath(g.prefix, pattern), h, g.mws, g.name)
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

// routeSegment 预编译的 pattern 路径段。
type routeSegment struct {
	literal  string
	param    bool // {name} 单段非空参数
	wildcard bool // {name...} 多段通配
}

// indexedPattern 构建期一次解析的 pattern（P-06）：复用段结构与预排序方法集合，
// 请求期不再重复 strings.Split pattern / 查 r.named map / 构造 map+排序。
type indexedPattern struct {
	pattern string
	segs    []routeSegment
	methods []string // 已排序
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
				seg.literal = ""
			} else {
				seg.param = true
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
// 与 ServeMux 语义一致：保留尾部空段（/a 与 /a/ 严格区分）、{name} 单段非空通配、
// {name...} 多段通配；索引按段数/首段字面量缩小候选，多段通配单独列表。
func (r *Router) matchMethods(path string) ([]string, bool) {
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		return nil, false
	}
	if r.methodIndex == nil {
		r.buildMethodIndex()
	}
	var allowed []string
	add := func(methods []string) {
		for _, m := range methods {
			found := false
			for _, ex := range allowed {
				if ex == m {
					found = true
					break
				}
			}
			if !found {
				allowed = append(allowed, m)
			}
		}
	}
	reqSegs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if byFirst := r.methodIndex[len(reqSegs)]; byFirst != nil {
		first := reqSegs[0]
		for i := range byFirst[first] {
			ip := &byFirst[first][i]
			if ip.matches(reqSegs) {
				add(ip.methods)
			}
		}
		if first != "" {
			for i := range byFirst[""] {
				ip := &byFirst[""][i]
				if ip.matches(reqSegs) {
					add(ip.methods)
				}
			}
		}
	}
	// 含 {name...} 多段通配的 pattern（段数不固定，单列候选）
	if wild := r.methodIndex[-1]; wild != nil {
		for i := range wild["*"] {
			ip := &wild["*"][i]
			if ip.matches(reqSegs) {
				add(ip.methods)
			}
		}
	}
	if len(allowed) == 0 {
		return nil, false
	}
	sort.Strings(allowed)
	return allowed, true
}

// buildMethodIndex 构建 405 判定索引（P-06：构建期一次解析 pattern 段并预排序方法集合）。
func (r *Router) buildMethodIndex() {
	idx := make(map[int]map[string][]indexedPattern)
	for pattern, methods := range r.named {
		ip := compilePattern(pattern)
		for m := range methods {
			ip.methods = append(ip.methods, m)
		}
		sort.Strings(ip.methods)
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

// compile 构建期预编译全部路由的中间件链并建立 405 索引（v1.7.4 P-02/P-03）。
func (r *Router) compile(global []Middleware) {
	r.buildMethodIndex()
	for _, methods := range r.named {
		for _, entry := range methods {
			entry.compiled = r.app.compileChain(global, entry.mws, entry.handler)
		}
	}
}

// Use 分组中间件。
func (g *Group) Use(mw ...Middleware) {
	g.router.ensureMutable()
	g.mws = append(g.mws, mw...)
}

// ---- Group 公开方法 ----

func (g *Group) Get(p string, h Handler)     { g.handle(http.MethodGet, p, h) }
func (g *Group) Post(p string, h Handler)    { g.handle(http.MethodPost, p, h) }
func (g *Group) Put(p string, h Handler)     { g.handle(http.MethodPut, p, h) }
func (g *Group) Patch(p string, h Handler)   { g.handle(http.MethodPatch, p, h) }
func (g *Group) Delete(p string, h Handler)  { g.handle(http.MethodDelete, p, h) }
func (g *Group) Head(p string, h Handler)    { g.handle(http.MethodHead, p, h) }
func (g *Group) Options(p string, h Handler) { g.handle(http.MethodOptions, p, h) }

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
