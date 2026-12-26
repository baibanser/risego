package risego

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/validate"
)

func errInvalid(msg string) error { return errs.ErrInvalid.WithMessage(msg) }

// ---- 响应方法（文档 03 §5.1）：只记录意图，统一写出（D09） ----

// JSON 裸 JSON，不加包络。
func (c *Context) JSON(v any) error {
	b, err := marshalJSON(v)
	if err != nil {
		return err
	}
	setJSONHeader(c.resp)
	c.resp.status = http.StatusOK
	c.resp.body = b
	return nil
}

// Success 包络成功响应（默认 200）。
func (c *Context) Success(msg string, data any) error {
	return c.writeEnvelope(http.StatusOK, "ok", msg, data)
}

// Created 包络 + 201。
func (c *Context) Created(msg string, data any) error {
	return c.writeEnvelope(http.StatusCreated, "ok", msg, data)
}

// NoContent 空响应 204。
func (c *Context) NoContent() error {
	c.resp.status = http.StatusNoContent
	c.resp.body = nil
	return nil
}

// Error 用错误映射写出（文档 06 §5），返回 nil 以便 return 链式写法。
func (c *Context) Error(err error) error {
	c.app.errorHandler.Handle(c, err)
	c.errHandled = true
	return nil
}

// Redirect 校验目标为相对路径或白名单域（S13），默认 302。
// 拒绝绝对地址与协议相对地址（//host），防开放重定向。
func (c *Context) Redirect(target string, code ...int) error {
	u, err := url.Parse(target)
	if err != nil || u.IsAbs() || strings.HasPrefix(target, "//") ||
		strings.Contains(target, "\\") || strings.Contains(target, "\r") || strings.Contains(target, "\n") {
		return errInvalid("Redirect 目标必须为相对路径")
	}
	status := http.StatusFound
	if len(code) > 0 {
		status = code[0]
	}
	if status < 300 || status > 399 {
		return errInvalid("Redirect 状态码必须为 3xx")
	}
	c.resp.status = status
	c.resp.header.Set("Location", target)
	return nil
}

func (c *Context) writeEnvelope(status int, code, message string, data any) error {
	enc := c.app.encoder
	b, err := enc.EncodeSuccess(code, message, data)
	if err != nil {
		// 编码失败降级为 500 纯文本（文档 03 §5.2）
		c.resp.status = http.StatusInternalServerError
		c.resp.header.Set("Content-Type", "text/plain; charset=utf-8")
		c.resp.body = []byte("internal error: response encode failed")
		return nil
	}
	setJSONHeader(c.resp)
	c.resp.status = status
	c.resp.body = b
	return nil
}

// writeErrorEnvelope 由 ErrorHandler 调用：映射错误并写入缓冲。
// i18n（文档 06 §8）：在写出前经 translator 按 ctx.Locale 翻译 e.Message。
func (c *Context) writeErrorEnvelope(e *errs.Error) {
	enc := c.app.encoder
	// 兜底清理旧响应实体头（Content-Length/Content-Encoding/ETag 等），
	// 防止 error 覆盖缓冲响应后客户端按旧长度截断或误判编码（ADR-102）。
	clearEntityHeaders(c.resp.header)
	// i18n：翻译 message（不改 Code/Status/Meta）
	if c.app.translator != nil {
		translated := c.app.translator.T(c, e.Code, e.Message)
		if translated != e.Message {
			e = e.WithMessage(translated)
		}
	}
	b, err := enc.EncodeError(e)
	if err != nil {
		c.resp.status = http.StatusInternalServerError
		c.resp.header.Set("Content-Type", "text/plain; charset=utf-8")
		c.resp.body = []byte("internal error")
		return
	}
	setJSONHeader(c.resp)
	status := e.Status
	if status < 100 || status > 599 {
		status = http.StatusInternalServerError
	}
	c.resp.status = status
	c.resp.body = b
}

// DefaultErrorHandler 总纲 §5.2 / 文档 06 §5 的默认映射。
type DefaultErrorHandler struct{}

func (DefaultErrorHandler) Handle(c *Context, err error) {
	var ve *validate.Errors
	if errors.As(err, &ve) {
		// *validate.Errors → 422，data 携带字段明细（文档 06 §5）
		// i18n 深化（v1.1.2）：字段消息经 translator 翻译（key = validate.<rule>，
		// fallback = M1 内嵌中文模板——D08 两套验证共用机制落地）。
		fields := make([]map[string]string, 0, len(ve.Fields))
		for _, f := range ve.Fields {
			msg := f.Message
			if c.app.translator != nil {
				msg = c.app.translator.T(c, "validate."+f.Rule, f.Message)
			}
			fields = append(fields, map[string]string{"field": f.Field, "rule": f.Rule, "message": msg})
		}
		e := errs.ErrInvalid.WithMeta("fields", fields)
		c.writeErrorEnvelope(e)
		c.logError(e)
		return
	}
	if errors.Is(err, context.Canceled) {
		// 文档 06：client_closed → 499 空响应（v1.7.4：显式写入状态，避免观测记为 200）
		clearEntityHeaders(c.resp.header)
		c.resp.status = 499
		c.resp.body = nil
		c.logClosed(err)
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		e := errs.ErrTimeout.WithCause(err)
		c.writeErrorEnvelope(e)
		c.logError(e)
		return
	}
	var ce *errs.Error
	if errors.As(err, &ce) {
		c.writeErrorEnvelope(ce)
		c.logError(ce)
		return
	}
	// *http.MaxBytesError → 413（BodyLimit/上传超限，文档 06 §7）
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		e := errs.ErrPayloadTooLarge.WithCause(err)
		c.writeErrorEnvelope(e)
		c.logError(e)
		return
	}
	// 未识别错误：通用文案，原始错误仅日志可见（S17）
	e := errs.ErrInternal.WithCause(err)
	c.writeErrorEnvelope(e)
	c.logError(e)
}

func (c *Context) logError(e *errs.Error) {
	status := e.Status
	if status < 100 || status > 599 {
		status = http.StatusInternalServerError
	}
	attrs := []any{"error_code", e.Code, "message", e.Message}
	if cause := causeChain(errors.Unwrap(e)); cause != "" {
		attrs = append(attrs, "cause", cause)
	}
	if status >= 500 {
		c.Logger().Error("request error", attrs...)
		return
	}
	c.Logger().Info("request error", attrs...)
}

func (c *Context) logClosed(err error) {
	c.Logger().Info("client closed request", "msg", err.Error())
}

// causeChain 展开完整错误链文本（支持单 cause 与 errors.Join，深度上限防异常循环）。
func causeChain(err error) string {
	const maxDepth = 32
	var parts []string
	var walk func(error, int)
	walk = func(e error, depth int) {
		if e == nil || depth >= maxDepth {
			return
		}
		if text := e.Error(); text != "" {
			dup := false
			for _, p := range parts {
				if p == text || strings.Contains(p, text) {
					dup = true
					break
				}
			}
			if !dup {
				parts = append(parts, text)
			}
		}
		if multi, ok := e.(interface{ Unwrap() []error }); ok {
			for _, child := range multi.Unwrap() {
				walk(child, depth+1)
			}
			return
		}
		walk(errors.Unwrap(e), depth+1)
	}
	walk(err, 0)
	return strings.Join(parts, ": ")
}
