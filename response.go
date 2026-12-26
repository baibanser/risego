package risego

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

// Response 是缓冲响应（D09）：响应方法只记录意图，handler 返回后统一写出。
type Response struct {
	status    int
	header    http.Header
	body      []byte
	committed bool // 流式接口（M2 Stream/SSE）写入后置 true
}

// Status 返回当前缓冲状态码。
func (r *Response) Status() int { return r.status }

// Committed 流式接口是否已写出（commitment，文档 03 §5.3）。
func (r *Response) Committed() bool { return r.committed }

// Body 当前缓冲体（只读用途，如压缩中间件）。
func (r *Response) Body() []byte { return r.body }

// SetBody 覆盖缓冲体（压缩等后置中间件使用）。
func (r *Response) SetBody(b []byte) { r.body = b }

// Header 返回缓冲 Header，中间件可在 next 返回后改写。
func (r *Response) Header() http.Header { return r.header }

// reset 重置缓冲（Context 非池化、每请求新建，随请求释放）。
func (r *Response) reset() {
	r.status = http.StatusOK
	r.header = make(http.Header)
	r.body = r.body[:0]
	r.committed = false
}

// entityHeaders 旧响应的实体头：Abandon/错误包络写出前必须清理，
// 避免成功响应的 Content-Length/ETag/Content-Encoding 等污染错误响应（ADR-102）。
var entityHeaders = []string{
	"Content-Length",
	"Content-Encoding",
	"Transfer-Encoding",
	"ETag",
	"Content-Range",
	"Content-MD5",
	"Digest",
}

func clearEntityHeaders(h http.Header) {
	for _, k := range entityHeaders {
		h.Del(k)
	}
}

// Abandon 丢弃已缓冲的响应体、状态与实体头（Content-Length/ETag/Content-Encoding 等），
// 保留 Header 中的非实体头（中间件设置的 Retry-After/CORS/安全头/Set-Cookie 必须在错误路径存活）。
func (r *Response) Abandon() {
	r.status = http.StatusOK
	r.body = r.body[:0]
	r.committed = false
	clearEntityHeaders(r.header)
}

// Encoder 包络编码接口（文档 03 §5.2）：包络结构可配置。
type Encoder interface {
	EncodeSuccess(code, message string, data any) ([]byte, error)
	EncodeError(e *errs.Error) ([]byte, error)
}

// DefaultEncoder 产出 {"code":"ok","message":"操作成功","data":{}} 包络。
type DefaultEncoder struct{}

type successEnvelope struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

type errorEnvelope struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

// v1.7.4 P-07：固定结构体序列化（替代 map：避免键排序与多次分配）。
func (DefaultEncoder) EncodeSuccess(code, message string, data any) ([]byte, error) {
	return json.Marshal(successEnvelope{Code: code, Message: message, Data: data})
}

func (DefaultEncoder) EncodeError(e *errs.Error) ([]byte, error) {
	var data any
	if len(e.Meta) > 0 {
		data = e.Meta // 校验失败时携带字段明细（文档 06 §5）
	}
	return json.Marshal(errorEnvelope{Code: e.Code, Message: e.Message, Data: data})
}

// ErrorHandler 错误映射写出接口（文档 06 §5），可用 WithErrorHandler 覆盖。
type ErrorHandler interface {
	Handle(c *Context, err error)
}

// writeBuffered 写出缓冲响应；setLength=true 时（非流式最终响应）设置
// Content-Length 避免 >2KB 响应退化为 chunked（v1.7.4 P-07）。
func writeBuffered(w http.ResponseWriter, r *Response, isHead, setLength bool) {
	h := w.Header()
	for k, vs := range r.header {
		for _, v := range vs {
			h.Add(k, v)
		}
	}
	status := r.status
	if status < 100 || status > 599 {
		status = http.StatusInternalServerError
	}
	if status == http.StatusNoContent || status == http.StatusNotModified {
		w.WriteHeader(status)
		return
	}
	if setLength && h.Get("Content-Length") == "" && h.Get("Transfer-Encoding") == "" {
		h.Set("Content-Length", strconv.Itoa(len(r.body)))
	}
	w.WriteHeader(status)
	// HEAD：由 GET 路由承接但丢弃 body（文档 03 §7.2.8）
	if !isHead && len(r.body) > 0 {
		_, _ = w.Write(r.body)
	}
}

func setJSONHeader(r *Response) {
	r.header.Set("Content-Type", "application/json; charset=utf-8")
}

func marshalJSON(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "响应编码失败")
	}
	return b, nil
}

// contentTypeOf 返回规范化的 Content-Type。
func contentTypeOf(r *http.Request) string {
	return strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]))
}
