package controller

import (
	"net/url"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/paginate"
)

// V2.0.1/ADR-093：分页 HTML 由 paginate.Links 统一生成，默认 ±2 窗口、
// 首尾页与省略号折叠；本测试锁定示例依赖的该能力，替代已移除的手写 buildPageLinks。
func TestPaginationLinksWindow(t *testing.T) {
	pi := paginate.PageInfo{
		Page: 5, PerPage: 5, Total: 100, BaseURL: "/", Query: url.Values{"kw": {"Go 入门"}},
	}
	got := string(paginate.Links(pi))

	// 当前页 ±2 + 首尾页 + 省略号：20 页只渲染少量页码，不线性展开。
	if !strings.Contains(got, `aria-current="page"`) || !strings.Contains(got, ">5<") {
		t.Fatalf("缺少当前页高亮: %s", got)
	}
	for _, want := range []string{">1<", ">3<", ">4<", ">5<", ">6<", ">7<", ">20<"} {
		if !strings.Contains(got, want) {
			t.Fatalf("窗口/首尾页缺少 %q: %s", want, got)
		}
	}
	if !strings.Contains(got, `class="ellipsis disabled"`) {
		t.Fatalf("缺少省略号折叠: %s", got)
	}
	if strings.Contains(got, ">11<") {
		t.Fatalf("窗口外页码不应渲染: %s", got)
	}

	// 非页码查询参数保留并转义；page 参数不重复。
	if !strings.Contains(got, "kw=Go+%E5%85%A5%E9%97%A8") {
		t.Fatalf("搜索词未保留: %s", got)
	}
	if !strings.Contains(got, "page=6") {
		t.Fatalf("缺少下一页链接: %s", got)
	}

	// 单页返回空 HTML。
	if got := string(paginate.Links(paginate.PageInfo{Page: 1, PerPage: 5, Total: 3, BaseURL: "/"})); got != "" {
		t.Fatalf("单页不应输出分页条: %q", got)
	}
}
