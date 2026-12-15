package risego

import (
	"errors"
	"html"
	"strings"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/view"
)

// DevErrorHandler 是开发环境的错误页写出器：
// 仅对 view.* 模板错误渲染带定位信息的 HTML 错误页，其余错误回退 DefaultErrorHandler。
// 生产环境 MUST NOT 装配（会暴露服务器路径与源码片段）；用法：
//
//	app := risego.New(..., risego.WithErrorHandler(risego.DevErrorHandler{}))
type DevErrorHandler struct{}

var _ ErrorHandler = DevErrorHandler{}

// Handle 实现 ErrorHandler。
func (DevErrorHandler) Handle(c *Context, err error) {
	var ee *errs.Error
	if !errors.As(err, &ee) || !strings.HasPrefix(ee.Code, "view.") {
		DefaultErrorHandler{}.Handle(c, err)
		return
	}
	loc, hasLoc := view.Location(err)
	cause := ""
	if u := errors.Unwrap(err); u != nil {
		cause = u.Error()
	}
	status := ee.Status
	if status <= 0 {
		status = 500
	}
	page := buildDevErrorPage(ee.Code, ee.Message, cause, loc, hasLoc)
	c.resp.header.Set("Content-Type", "text/html; charset=utf-8")
	c.resp.status = status
	c.resp.body = []byte(page)
}

func buildDevErrorPage(code, message, cause string, loc view.ErrorLocation, hasLoc bool) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><meta charset=\"utf-8\"><title>Template Error</title>")
	b.WriteString("<style>body{font-family:monospace;margin:2rem;background:#1e1e1e;color:#eee}")
	b.WriteString("pre{background:#2d2d2d;padding:1rem;overflow:auto;white-space:pre-wrap}")
	b.WriteString(".code{color:#f48771}.meta{color:#9cdcfe}</style></head><body>")
	b.WriteString("<h1 class=\"code\">Template Error: ")
	b.WriteString(html.EscapeString(code))
	b.WriteString("</h1><p>")
	b.WriteString(html.EscapeString(message))
	b.WriteString("</p>")
	if hasLoc {
		b.WriteString("<p class=\"meta\">File: ")
		b.WriteString(html.EscapeString(loc.File))
		b.WriteString("</p><p class=\"meta\">Line: ")
		b.WriteString(html.EscapeString(itoa(loc.Line)))
		b.WriteString(" · Column: ")
		b.WriteString(html.EscapeString(itoa(loc.Col)))
		b.WriteString("</p>")
		if loc.Snippet != "" {
			b.WriteString("<pre>")
			b.WriteString(html.EscapeString(loc.Snippet))
			b.WriteString("</pre>")
		}
		if len(loc.IncludedFrom) > 0 {
			b.WriteString("<p class=\"meta\">Included from:</p><ul>")
			for _, p := range loc.IncludedFrom {
				b.WriteString("<li>")
				b.WriteString(html.EscapeString(p))
				b.WriteString("</li>")
			}
			b.WriteString("</ul>")
		}
	}
	if cause != "" {
		b.WriteString("<p class=\"meta\">Cause:</p><pre>")
		b.WriteString(html.EscapeString(cause))
		b.WriteString("</pre>")
	}
	b.WriteString("</body></html>")
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
