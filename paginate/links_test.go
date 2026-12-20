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
	// 非法 BaseURL 解析失败时退回受控 Path 转义输出，不 panic 且不丢失分页链接。
	got = string(paginate.Links(paginate.PageInfo{Page: 1, PerPage: 10, Total: 25, BaseURL: "http://[::1"}))
	if !strings.Contains(got, `<li class="page current"><span aria-current="page">1</span></li>`) ||
		!strings.Contains(got, `href="./http://%5B::1?page=2"`) {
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
