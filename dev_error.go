package risego

import (
	"encoding/json"
	"errors"
	"html"
	"strings"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/validate"
	"github.com/baibanser/risego/v2/view"
)

// DevErrorHandler 是开发环境的错误页写出器（ADR-023/ADR-080）：
//
//   - view.* 错误：渲染带定位与调试信息的转义 HTML 错误页（request_id、路由模板/方法/路径、
//     状态码、错误码、验证字段、cause 链、文件/行列/片段/包含链）；
//
//   - 非 view.* 错误：保持 DefaultErrorHandler 的生产安全包络/状态码语义，并在 JSON 响应
//     顶层附加 debug 对象（request_id、route/method/path、status、code、fields、cause 链）；
//
//   - 生产环境 MUST NOT 装配（会暴露内部路径与 cause 链）。零值可直接使用：
//
//     app := risego.New(..., risego.WithErrorHandler(risego.DevErrorHandler{}))
type DevErrorHandler struct{}

var _ ErrorHandler = DevErrorHandler{}

type devField struct {
	Field   string `json:"field"`
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

// Handle 实现 ErrorHandler。
func (DevErrorHandler) Handle(c *Context, err error) {
	if c == nil || c.resp == nil || c.resp.committed {
		return
	}
	var ee *errs.Error
	isView := errors.As(err, &ee) && strings.HasPrefix(ee.Code, "view.")
	if !isView {
		DefaultErrorHandler{}.Handle(c, err)
		injectDevJSONDebug(c, err, ee)
		return
	}
	loc, hasLoc := view.Location(err)
	cause := causeChain(errors.Unwrap(ee))
	status := ee.Status
	if status < 100 || status > 599 {
		status = 500
	}
	page := buildDevErrorPage(c, devErrorInfo{
		code:    ee.Code,
		message: ee.Message,
		status:  status,
		cause:   cause,
		fields:  devFieldsFromError(err, ee),
		loc:     loc,
		hasLoc:  hasLoc,
	})
	c.resp.header.Set("Content-Type", "text/html; charset=utf-8")
	c.resp.status = status
	c.resp.body = []byte(page)
}

type devErrorInfo struct {
	code    string
	message string
	status  int
	cause   string
	fields  []devField
	loc     view.ErrorLocation
	hasLoc  bool
}

func devRequestInfo(c *Context) (method, path, route string) {
	if c == nil || c.Request() == nil {
		return "", "", ""
	}
	req := c.Request()
	return req.Method, req.URL.Path, c.RoutePattern()
}

func buildDevErrorPage(c *Context, info devErrorInfo) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><meta charset=\"utf-8\"><title>Dev Error</title>")
	b.WriteString("<style>body{font-family:monospace;margin:2rem;background:#1e1e1e;color:#eee}")
	b.WriteString("pre{background:#2d2d2d;padding:1rem;overflow:auto;white-space:pre-wrap}")
	b.WriteString(".code{color:#f48771}.meta{color:#9cdcfe}</style></head><body>")
	b.WriteString("<h1 class=\"code\">Dev Error: ")
	b.WriteString(html.EscapeString(info.code))
	b.WriteString("</h1><p>")
	b.WriteString(html.EscapeString(info.message))
	b.WriteString("</p>")

	method, path, route := devRequestInfo(c)
	if c != nil && c.RequestID() != "" {
		b.WriteString("<p class=\"meta\">Request ID (request_id): ")
		b.WriteString(html.EscapeString(c.RequestID()))
		b.WriteString("</p>")
	}
	if method != "" {
		b.WriteString("<p class=\"meta\">Method: ")
		b.WriteString(html.EscapeString(method))
		b.WriteString("</p>")
	}
	if path != "" {
		b.WriteString("<p class=\"meta\">Path: ")
		b.WriteString(html.EscapeString(path))
		b.WriteString("</p>")
	}
	if route != "" {
		b.WriteString("<p class=\"meta\">Route: ")
		b.WriteString(html.EscapeString(route))
		b.WriteString("</p>")
	}
	b.WriteString("<p class=\"meta\">Status: ")
	b.WriteString(html.EscapeString(itoa(info.status)))
	b.WriteString("</p>")

	if len(info.fields) > 0 {
		b.WriteString("<p class=\"meta\">Validation fields:</p><ul>")
		for _, f := range info.fields {
			b.WriteString("<li><code>")
			b.WriteString(html.EscapeString(f.Field))
			b.WriteString("</code>")
			if f.Rule != "" {
				b.WriteString(" (")
				b.WriteString(html.EscapeString(f.Rule))
				b.WriteString(")")
			}
			if f.Message != "" {
				b.WriteString(": ")
				b.WriteString(html.EscapeString(f.Message))
			}
			b.WriteString("</li>")
		}
		b.WriteString("</ul>")
	}
	if info.hasLoc {
		b.WriteString("<p class=\"meta\">File: ")
		b.WriteString(html.EscapeString(info.loc.File))
		b.WriteString("</p><p class=\"meta\">Line: ")
		b.WriteString(html.EscapeString(itoa(info.loc.Line)))
		b.WriteString(" · Column: ")
		b.WriteString(html.EscapeString(itoa(info.loc.Col)))
		b.WriteString("</p>")
		if info.loc.Snippet != "" {
			b.WriteString("<pre>")
			b.WriteString(html.EscapeString(info.loc.Snippet))
			b.WriteString("</pre>")
		}
		if len(info.loc.IncludedFrom) > 0 {
			b.WriteString("<p class=\"meta\">Included from:</p><ul>")
			for _, p := range info.loc.IncludedFrom {
				b.WriteString("<li>")
				b.WriteString(html.EscapeString(p))
				b.WriteString("</li>")
			}
			b.WriteString("</ul>")
		}
	}
	if info.cause != "" {
		b.WriteString("<p class=\"meta\">Cause:</p><pre>")
		b.WriteString(html.EscapeString(info.cause))
		b.WriteString("</pre>")
	}
	b.WriteString("</body></html>")
	return b.String()
}

// injectDevJSONDebug 在 DefaultErrorHandler 生成 JSON 包络后附加顶层 debug 对象；
// 不改动既有 code/message/data 字段与状态码；非 JSON/编码失败时保持原响应。
func injectDevJSONDebug(c *Context, err error, ee *errs.Error) {
	if c == nil || c.resp == nil || len(c.resp.body) == 0 {
		return
	}
	if ct := c.resp.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		return
	}
	var payload map[string]any
	if json.Unmarshal(c.resp.body, &payload) != nil {
		return
	}
	debug := map[string]any{}
	if c.RequestID() != "" {
		debug["request_id"] = c.RequestID()
	}
	if method, path, route := devRequestInfo(c); method != "" {
		debug["method"] = method
		debug["path"] = path
		if route != "" {
			debug["route"] = route
		}
	}
	status := c.resp.status
	if status < 100 || status > 599 {
		status = 500
	}
	debug["status"] = status
	if code, ok := payload["code"].(string); ok && code != "" {
		debug["code"] = code
	} else if ee != nil {
		debug["code"] = ee.Code
	}
	if cause := devCause(err, ee, c.resp.status); cause != "" {
		debug["cause"] = cause
	}
	if fields := devFieldsFromError(err, ee); len(fields) > 0 {
		debug["fields"] = fields
	}
	payload["debug"] = debug
	b, jerr := json.Marshal(payload)
	if jerr != nil {
		return
	}
	c.resp.body = b
}

func devCause(err error, ee *errs.Error, status int) string {
	if status == 499 { // context canceled 空响应，不附加调试 cause
		return ""
	}
	var ve *validate.Errors
	if errors.As(err, &ve) {
		return ""
	}
	if ee != nil {
		return causeChain(errors.Unwrap(ee))
	}
	return causeChain(err)
}

func devFieldsFromError(err error, ee *errs.Error) []devField {
	if ee != nil {
		if fs := extractDevFields(ee.Meta["fields"]); len(fs) > 0 {
			return fs
		}
	}
	var ve *validate.Errors
	if errors.As(err, &ve) {
		out := make([]devField, 0, len(ve.Fields))
		for _, f := range ve.Fields {
			out = append(out, devField{Field: f.Field, Rule: f.Rule, Message: f.Message})
		}
		return out
	}
	return nil
}

func extractDevFields(raw any) []devField {
	switch fields := raw.(type) {
	case []map[string]string:
		out := make([]devField, 0, len(fields))
		for _, m := range fields {
			out = append(out, devField{Field: m["field"], Rule: m["rule"], Message: m["message"]})
		}
		return out
	case []map[string]any:
		out := make([]devField, 0, len(fields))
		for _, m := range fields {
			out = append(out, devField{
				Field:   devString(m["field"]),
				Rule:    devString(m["rule"]),
				Message: devString(m["message"]),
			})
		}
		return out
	case []any:
		out := make([]devField, 0, len(fields))
		for _, item := range fields {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			out = append(out, devField{
				Field:   devString(m["field"]),
				Rule:    devString(m["rule"]),
				Message: devString(m["message"]),
			})
		}
		return out
	case []validate.FieldError:
		out := make([]devField, 0, len(fields))
		for _, f := range fields {
			out = append(out, devField{Field: f.Field, Rule: f.Rule, Message: f.Message})
		}
		return out
	}
	return nil
}

func devString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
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
