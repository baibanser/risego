package paginate

import (
	"html"
	"html/template"
	"net/url"
	"strconv"
	"strings"
)

// PageInfo 是分页 HTML 输出所需的数据视图（ADR-076）。
// Result.PageInfo(baseURL) 负责从分页结果构造该视图。
type PageInfo struct {
	Page    int
	PerPage int
	Total   int64
	BaseURL string
	Query   url.Values
}

// PageInfo 从分页结果构造 HTML 链接数据；不修改结果对象，Query 置为空集合，
// 调用方可通过 PageInfo.Query 追加需保留的查询参数。
func (r *Result[T]) PageInfo(baseURL string) PageInfo {
	if r == nil {
		return PageInfo{Page: 1, BaseURL: baseURL, Query: url.Values{}}
	}
	return PageInfo{
		Page:    r.Page,
		PerPage: r.PerPage,
		Total:   r.Total,
		BaseURL: baseURL,
		Query:   url.Values{},
	}
}

// LinkOption 定制 Links 输出的分页参数名、上/下一页文案与页码窗口。
type LinkOption func(*linkOptions)

const defaultLinkWindow = 2

type linkOptions struct {
	pageParam string
	prevLabel string
	nextLabel string
	window    int
}

// WithPageParam 设置页码查询参数名（默认 page）；空名称忽略。
func WithPageParam(name string) LinkOption {
	return func(o *linkOptions) {
		if v := strings.TrimSpace(name); v != "" {
			o.pageParam = v
		}
	}
}

// WithWindow 设置当前页左右各显示的页码数量（默认 2；<=0 保持默认）。
// 窗口外页码折叠为省略号，首尾页始终显示；输出大小不随总页数线性增长。
func WithWindow(radius int) LinkOption {
	return func(o *linkOptions) {
		if radius > 0 {
			o.window = radius
		}
	}
}

// WithPrevNextLabels 设置上一页/下一页文案（空字符串保持默认文案）。
func WithPrevNextLabels(prev, next string) LinkOption {
	return func(o *linkOptions) {
		if prev != "" {
			o.prevLabel = prev
		}
		if next != "" {
			o.nextLabel = next
		}
	}
}

// Links 生成受控的 <ul class="pagination"> HTML；所有 URL、查询参数、页码与文案均转义，
// 保留 BaseURL 与 Query 中的非页码参数并排除页码参数（避免重复/覆盖）。越界 Page 钳制到
// [1, LastPage]；Total <= 0 或 PerPage <= 0 或仅一页时返回空 HTML。
// BaseURL 只允许站内本地路径/查询：带 scheme（javascript:/data:/http: 等）、host
// （含 //host 协议相对地址）、反斜杠、控制字符或编码斜杠混淆为 // 开头的值一律忽略，
// 回退为仅输出查询参数（同源当前路径），防止受信 template.HTML 输出被注入外链或脚本。
// 默认只渲染当前页前后各 2 页，并以首尾页与省略号折叠其余页码（WithWindow 可调窗口）。
func Links(p PageInfo, opts ...LinkOption) template.HTML {
	o := linkOptions{pageParam: "page", prevLabel: "上一页", nextLabel: "下一页", window: defaultLinkWindow}
	for _, f := range opts {
		if f != nil {
			f(&o)
		}
	}
	last := pageInfoLast(p.Total, p.PerPage)
	if last <= 1 {
		return template.HTML("")
	}
	page := p.Page
	if page < 1 {
		page = 1
	}
	if page > last {
		page = last
	}
	base := localBaseURL(p.BaseURL)
	baseQuery := base.Query()
	if p.Query != nil {
		for k, vals := range p.Query {
			cp := append([]string(nil), vals...)
			baseQuery[k] = cp
		}
	}
	baseQuery.Del(o.pageParam)
	linkURL := func(n int) string {
		u := *base
		q := url.Values{}
		for k, vals := range baseQuery {
			q[k] = append([]string(nil), vals...)
		}
		q.Set(o.pageParam, strconv.Itoa(n))
		u.RawQuery = q.Encode()
		return html.EscapeString(u.String())
	}

	var b strings.Builder
	b.WriteString(`<ul class="pagination">`)
	if page > 1 {
		b.WriteString(`<li class="prev"><a rel="prev" href="`)
		b.WriteString(linkURL(page - 1))
		b.WriteString(`">`)
		b.WriteString(html.EscapeString(o.prevLabel))
		b.WriteString(`</a></li>`)
	} else {
		b.WriteString(`<li class="prev disabled"><span>`)
		b.WriteString(html.EscapeString(o.prevLabel))
		b.WriteString(`</span></li>`)
	}
	radius := o.window
	left := page - radius
	if left < 1 {
		left = 1
	}
	right := page + radius
	if right > last {
		right = last
	}
	writePage := func(n int) {
		if n == page {
			b.WriteString(`<li class="page current"><span aria-current="page">`)
			b.WriteString(strconv.Itoa(n))
			b.WriteString(`</span></li>`)
			return
		}
		b.WriteString(`<li class="page"><a href="`)
		b.WriteString(linkURL(n))
		b.WriteString(`">`)
		b.WriteString(strconv.Itoa(n))
		b.WriteString(`</a></li>`)
	}
	writeEllipsis := func() {
		b.WriteString(`<li class="ellipsis disabled"><span aria-hidden="true">…</span></li>`)
	}
	if left > 1 {
		writePage(1)
		if left > 2 {
			writeEllipsis()
		}
	}
	for n := left; n <= right; n++ {
		writePage(n)
	}
	if right < last {
		if right < last-1 {
			writeEllipsis()
		}
		writePage(last)
	}
	if page < last {
		b.WriteString(`<li class="next"><a rel="next" href="`)
		b.WriteString(linkURL(page + 1))
		b.WriteString(`">`)
		b.WriteString(html.EscapeString(o.nextLabel))
		b.WriteString(`</a></li>`)
	} else {
		b.WriteString(`<li class="next disabled"><span>`)
		b.WriteString(html.EscapeString(o.nextLabel))
		b.WriteString(`</span></li>`)
	}
	b.WriteString(`</ul>`)
	return template.HTML(b.String()) //nolint:gosec // 内容由本函数受控拼接并逐项转义
}

// localBaseURL 解析并校验 BaseURL 仅包含站内本地路径/查询；任何可疑输入返回空 URL，
// 使分页链接回退为当前路径的查询参数（?page=N），不把不可信值送入受信 template.HTML。
func localBaseURL(raw string) *url.URL {
	empty := &url.URL{}
	if raw == "" || strings.HasPrefix(raw, "//") {
		return empty
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return empty
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return empty
	}
	if u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
		return empty
	}
	// url.Parse 会解码 %2f/%5c；解码后以 // 开头或含反斜杠的值会在浏览器中变成
	// 协议相对外链或路径混淆，必须拒绝。
	if strings.HasPrefix(u.Path, "//") || strings.Contains(u.Path, "\\") || strings.HasPrefix(u.RawPath, "//") {
		return empty
	}
	return u
}

func pageInfoLast(total int64, perPage int) int {
	if perPage <= 0 || total <= 0 {
		return 1
	}
	p := total / int64(perPage)
	if total%int64(perPage) != 0 {
		p++
	}
	return int(p)
}
