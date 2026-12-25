package paginate_test

import (
	"html/template"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/baibanser/risego/v2/paginate"
	"github.com/baibanser/risego/v2/view"
)

func TestResultPageInfo(t *testing.T) {
	r := &paginate.Result[string]{Items: []string{"a"}, Total: 23, Page: 2, PerPage: 10}
	p := r.PageInfo("/posts")
	if p.Page != 2 || p.PerPage != 10 || p.Total != 23 || p.BaseURL != "/posts" || p.Query == nil {
		t.Fatalf("PageInfo 不符: %+v", p)
	}
	var nilR *paginate.Result[string]
	np := nilR.PageInfo("/x")
	if np.Page != 1 || np.Total != 0 || np.BaseURL != "/x" || np.Query == nil {
		t.Fatalf("nil Result PageInfo 不符: %+v", np)
	}
}

func TestLinksEscapingAndQueryPreservation(t *testing.T) {
	p := paginate.PageInfo{
		Page:    2,
		PerPage: 5,
		Total:   11,
		BaseURL: `/posts?kw=<script>&page=9`,
		Query: url.Values{
			"tag":  {"a&b"},
			"page": {"99"},
		},
	}
	got := string(paginate.Links(p))
	href := `/posts?kw=%3Cscript%3E&amp;page=%d&amp;tag=a%26b`
	wants := []string{
		`<ul class="pagination">`,
		`<li class="prev"><a rel="prev" href="` + strings.Replace(href, "%d", "1", 1) + `">上一页</a></li>`,
		`<li class="page"><a href="` + strings.Replace(href, "%d", "1", 1) + `">1</a></li>`,
		`<li class="page current"><span aria-current="page">2</span></li>`,
		`<li class="page"><a href="` + strings.Replace(href, "%d", "3", 1) + `">3</a></li>`,
		`<li class="next"><a rel="next" href="` + strings.Replace(href, "%d", "3", 1) + `">下一页</a></li>`,
		`</ul>`,
	}
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Fatalf("Links 缺少 %q:\n%s", w, got)
		}
	}
	for _, bad := range []string{"<script>", "page=9", "page=99", "&amp;page=99"} {
		if strings.Contains(got, bad) {
			t.Fatalf("Links 不应包含 %q: %s", bad, got)
		}
	}
	if len(got) == 0 || got[:len(`<ul class="pagination">`)] != `<ul class="pagination">` {
		t.Fatalf("Links 应以受控 ul 开头: %s", got)
	}
}

func TestLinksClampOptionsAndEmpty(t *testing.T) {
	// Page < 1 钳制到 1；首页禁用上一页。
	got := string(paginate.Links(paginate.PageInfo{Page: 0, PerPage: 10, Total: 25, BaseURL: "/list?x=1"},
		paginate.WithPageParam("p"), paginate.WithPrevNextLabels("Prev", "Next")))
	for _, w := range []string{
		`<li class="prev disabled"><span>Prev</span></li>`,
		`<li class="page current"><span aria-current="page">1</span></li>`,
		`href="/list?p=2&amp;x=1">2</a>`,
		`<li class="next"><a rel="next" href="/list?p=2&amp;x=1">Next</a></li>`,
	} {
		if !strings.Contains(got, w) {
			t.Fatalf("钳制/选项输出缺少 %q:\n%s", w, got)
		}
	}
	// Page > LastPage 钳制到末页；末页禁用下一页。
	got = string(paginate.Links(paginate.PageInfo{Page: 99, PerPage: 10, Total: 25, BaseURL: "/list?page=8"}))
	if !strings.Contains(got, `<li class="page current"><span aria-current="page">3</span></li>`) ||
		!strings.Contains(got, `<li class="next disabled"><span>下一页</span></li>`) ||
		!strings.Contains(got, `href="/list?page=2"`) {
		t.Fatalf("越界钳制输出不符:\n%s", got)
	}
	if strings.Contains(got, "page=8") {
		t.Fatalf("旧页码参数应被排除:\n%s", got)
	}
	// 非法 BaseURL 解析失败时回退为仅查询参数（同源当前路径），不 panic 且不丢失分页链接。
	got = string(paginate.Links(paginate.PageInfo{Page: 1, PerPage: 10, Total: 25, BaseURL: "http://[::1"}))
	if !strings.Contains(got, `<li class="page current"><span aria-current="page">1</span></li>`) ||
		!strings.Contains(got, `<a href="?page=2">2</a>`) || strings.Contains(got, "[::1") {
		t.Fatalf("非法 BaseURL 回退输出不符:\n%s", got)
	}
	// 空/非法/单页：受控空 HTML。
	for _, p := range []paginate.PageInfo{
		{Page: 1, PerPage: 10, Total: 0},
		{Page: 1, PerPage: 10, Total: 5},
		{Page: 1, PerPage: 0, Total: 5},
	} {
		if h := paginate.Links(p); h != "" {
			t.Fatalf("单页/非法分页应返回空 HTML，得到 %q", h)
		}
	}
}

func TestLinksAllowedAsTrustedTemplateFuncOnly(t *testing.T) {
	files := map[string]string{
		"a.html": `<div>{{ pagination .Pagination }}</div><p>{$raw}</p>`,
	}
	p := paginate.PageInfo{Page: 1, PerPage: 2, Total: 4, BaseURL: "/posts"}
	cfg := view.Default()
	cfg.FS = fstest.MapFS{"a.html": &fstest.MapFile{Data: []byte(files["a.html"])}}
	cfg.Funcs = template.FuncMap{
		"pagination": func(p paginate.PageInfo) template.HTML { return paginate.Links(p) },
	}
	m, err := view.New(cfg)
	if err != nil {
		t.Fatalf("view.New: %v", err)
	}
	var sb strings.Builder
	if err := m.Render(&sb, "a", map[string]any{"Pagination": p, "raw": `<script>alert(1)</script>`}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	out := sb.String()
	if !strings.Contains(out, `<ul class="pagination">`) || !strings.Contains(out, `href="/posts?page=2"`) {
		t.Fatalf("受信 pagination 函数输出未按 template.HTML 渲染: %s", out)
	}
	if strings.Contains(out, "<script>") || !strings.Contains(out, "&lt;script&gt;") {
		t.Fatalf("普通变量应保持自动转义: %s", out)
	}
}

func TestLinksWindowBoundsAndEllipsis(t *testing.T) {
	got := string(paginate.Links(paginate.PageInfo{Page: 50000, PerPage: 10, Total: 1_000_000, BaseURL: "/posts"}))
	if len(got) > 4096 {
		t.Fatalf("Links 输出未做页码窗口: %d bytes", len(got))
	}
	for _, want := range []string{
		`<li class="ellipsis disabled"><span aria-hidden="true">…</span></li>`,
		`<li class="page current"><span aria-current="page">50000</span></li>`,
		`href="/posts?page=1"`,
		`href="/posts?page=49998"`,
		`href="/posts?page=50002"`,
		`href="/posts?page=100000"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("Links 窗口输出缺少 %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `href="/posts?page=50003"`) {
		t.Fatalf("窗口外页码不应渲染:\n%s", got)
	}
	if strings.Count(got, `class="ellipsis`) != 2 {
		t.Fatalf("中间页应有两个省略号: %s", got)
	}
}

func TestLinksWindowEdgesAndOptions(t *testing.T) {
	first := string(paginate.Links(paginate.PageInfo{Page: 1, PerPage: 10, Total: 1000, BaseURL: "/posts"}))
	for _, want := range []string{`<li class="page current"><span aria-current="page">1</span></li>`, `href="/posts?page=2"`, `href="/posts?page=3"`, `href="/posts?page=100"`, `…`} {
		if !strings.Contains(first, want) {
			t.Fatalf("首页窗口缺少 %q:\n%s", want, first)
		}
	}
	if strings.Contains(first, `href="/posts?page=4"`) || strings.Count(first, `class="ellipsis`) != 1 {
		t.Fatalf("首页窗口不应展开全量页码:\n%s", first)
	}

	last := string(paginate.Links(paginate.PageInfo{Page: 100, PerPage: 10, Total: 1000, BaseURL: "/posts"}))
	for _, want := range []string{`href="/posts?page=1"`, `href="/posts?page=98"`, `href="/posts?page=99"`, `<li class="page current"><span aria-current="page">100</span></li>`, `…`} {
		if !strings.Contains(last, want) {
			t.Fatalf("末页窗口缺少 %q:\n%s", want, last)
		}
	}
	if strings.Contains(last, `href="/posts?page=97"`) || strings.Count(last, `class="ellipsis`) != 1 {
		t.Fatalf("末页窗口不应展开全量页码:\n%s", last)
	}

	// right == last-1: adjacent tail page renders directly without ellipsis.
	adj := string(paginate.Links(paginate.PageInfo{Page: 97, PerPage: 10, Total: 1000, BaseURL: "/posts"}))
	if !strings.Contains(adj, `href="/posts?page=99"`) || !strings.Contains(adj, `href="/posts?page=100"`) ||
		!strings.Contains(adj, `href="/posts?page=1"`) || strings.Count(adj, `class="ellipsis`) != 1 {
		t.Fatalf("相邻边界输出不符:\n%s", adj)
	}

	base := paginate.PageInfo{Page: 50, PerPage: 10, Total: 1000, BaseURL: "/posts"}
	def := string(paginate.Links(base))
	for _, opt := range []paginate.LinkOption{paginate.WithWindow(1), paginate.WithWindow(5), paginate.WithWindow(0), paginate.WithWindow(-3)} {
		got := string(paginate.Links(base, opt))
		if len(got) < 200 {
			t.Fatalf("WithWindow 输出异常: %s", got)
		}
	}
	small := string(paginate.Links(base, paginate.WithWindow(1)))
	if !strings.Contains(small, `href="/posts?page=49"`) || strings.Contains(small, `href="/posts?page=48"`) {
		t.Fatalf("WithWindow(1) 窗口不符:\n%s", small)
	}
	wide := string(paginate.Links(base, paginate.WithWindow(5)))
	if !strings.Contains(wide, `href="/posts?page=45"`) || !strings.Contains(wide, `href="/posts?page=55"`) {
		t.Fatalf("WithWindow(5) 窗口不符:\n%s", wide)
	}
	if got := string(paginate.Links(base, paginate.WithWindow(0))); got != def {
		t.Fatalf("WithWindow(0) 应保持默认窗口")
	}
	if got := string(paginate.Links(base, paginate.WithWindow(-3))); got != def {
		t.Fatalf("WithWindow(-3) 应保持默认窗口")
	}
}

// 回归 P2-01：受信 template.HTML 输出的分页链接不得接受外部 scheme/host 或路径混淆值。
func TestLinksRejectsUntrustedBaseURL(t *testing.T) {
	bad := []string{
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"https://evil.example/phish",
		"//evil.example/phish",
		"/%2fevil.example/phish",
		"/%2f%2fevil.example/phish",
		"/\\evil.example/phish",
		"/%5cevil.example/phish",
		"/posts\r\nSet-Cookie: x=1",
		"/posts\\evil.example",
		"http://[::1",
	}
	for _, raw := range bad {
		p := paginate.PageInfo{
			Page: 1, PerPage: 5, Total: 12, BaseURL: raw,
			Query: url.Values{"kw": {"a&b"}},
		}
		got := string(paginate.Links(p))
		if !strings.Contains(got, `<ul class="pagination">`) {
			t.Fatalf("BaseURL=%q 应保留分页结构: %s", raw, got)
		}
		for _, leaked := range []string{"javascript:", "data:", "evil.example", "http://", "%2f", "%5c", "Set-Cookie"} {
			if strings.Contains(strings.ToLower(got), leaked) {
				t.Fatalf("BaseURL=%q 不应在输出中保留 %q: %s", raw, leaked, got)
			}
		}
		if !strings.Contains(got, `href="?kw=a%26b&amp;page=2"`) {
			t.Fatalf("BaseURL=%q 应回退为同源查询参数链接: %s", raw, got)
		}
	}

	// 合法本地路径与查询保持不变。
	got := string(paginate.Links(paginate.PageInfo{Page: 1, PerPage: 5, Total: 12, BaseURL: "/posts?tag=a"}))
	if !strings.Contains(got, `href="/posts?page=2&amp;tag=a"`) {
		t.Fatalf("合法本地 BaseURL 输出不符: %s", got)
	}
}
