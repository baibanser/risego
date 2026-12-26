// Package errs 是 RiseGo Framework 的第 0 层错误包（ADR-001）：
// 不依赖任何框架包，可被所有层引用。类型与哨兵的完整规范见文档 06。
package errs

import (
	"errors"
	"fmt"
	"regexp"
)

// Error 是框架唯一的一等错误类型。
type Error struct {
	Code    string         // 业务码："user.not_found"，小写、点分隔
	Status  int            // 建议 HTTP 状态码
	Message string         // 面向人的消息，可本地化
	Meta    map[string]any // 附加信息，默认不输出到生产响应
	cause   error          // 内部原因，仅日志可见
}

// 框架通用码允许单段（not_found），业务码为 <module>.<reason>（附录 A）
var codeRe = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z0-9_]+)?$`)

func (e *Error) Error() string { return e.Code + ": " + e.Message }
func (e *Error) Unwrap() error { return e.cause }

// Code 与 Status 为导出字段（文档 06 §3 结构体定义），Go 不允许同名访问器，
// 读取直接用 e.Code / e.Status。

// Is 按业务码比较：同为 *Error 且 Code 相等即 true。
func (e *Error) Is(target error) bool {
	var t *Error
	if errors.As(target, &t) {
		return t.Code == e.Code
	}
	return false
}

// WithMeta 返回携带附加信息的副本（不可变语义）。
func (e *Error) WithMeta(k string, v any) *Error {
	c := *e
	m := make(map[string]any, len(e.Meta)+1)
	for k2, v2 := range e.Meta {
		m[k2] = v2
	}
	m[k] = v
	c.Meta = m
	return &c
}

// WithCause 返回携带内部原因的副本（cause 仅日志可见，文档 06 §3）。
func (e *Error) WithCause(cause error) *Error {
	c := *e
	c.cause = cause
	return &c
}

// WithMessage 返回携带新 message 的副本（i18n 翻译用，文档 06 §8）。
func (e *Error) WithMessage(msg string) *Error {
	c := *e
	c.Message = msg
	return &c
}

// Option 定制 *Error。
type Option func(*Error)

func WithStatus(status int) Option {
	return func(e *Error) {
		if status >= 100 && status <= 599 {
			e.Status = status
		}
	}
}
func WithCause(err error) Option { return func(e *Error) { e.cause = err } }

// defaultStatusByCode 框架通用码与已知组件码的默认 HTTP 状态映射：
// 未显式传 WithStatus 时使用，避免同一业务码在 500 与其他状态间漂移。
var defaultStatusByCode = map[string]int{
	"invalid_argument":    422,
	"not_found":           404,
	"unauthorized":        401,
	"forbidden":           403,
	"conflict":            409,
	"rate_limited":        429,
	"timeout":             504,
	"internal_error":      500,
	"client_closed":       499,
	"payload_too_large":   413,
	"cache.miss":          404,
	"db.unique_violation": 409,
	"db.deadlock":         409,
}

// NewError 构造错误。Code 非法（大写、空格、无双段点分隔）时 panic——
// 这是程序员错误，必须在注册期暴露。已知框架码未显式 WithStatus 时使用
// defaultStatusByCode 的默认状态（显式 WithStatus 可覆盖），未知码默认 500。
func NewError(code, message string, opts ...Option) *Error {
	if !codeRe.MatchString(code) {
		panic(fmt.Sprintf("errs: 非法业务码 %q：必须小写、点分隔，如 user.not_found", code))
	}
	status := 500
	if s, ok := defaultStatusByCode[code]; ok {
		status = s
	}
	e := &Error{Code: code, Message: message, Status: status}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

// Wrap 包装底层错误：cause 保留原始错误链，仅日志可见，
// 生产响应 MUST NOT 泄漏 err 的文本（文档 06 §3 规则 2、S17）。
func Wrap(err error, code, message string) *Error {
	e := NewError(code, message)
	e.cause = err
	return e
}

// 框架通用哨兵（文档 06 §4）。
var (
	ErrInvalid      = NewError("invalid_argument", "参数错误", WithStatus(422))
	ErrNotFound     = NewError("not_found", "资源不存在", WithStatus(404))
	ErrUnauthorized = NewError("unauthorized", "未认证", WithStatus(401))
	ErrForbidden    = NewError("forbidden", "无权限", WithStatus(403))
	ErrConflict     = NewError("conflict", "状态冲突", WithStatus(409))
	ErrRateLimited  = NewError("rate_limited", "请求过于频繁", WithStatus(429))
	ErrTimeout      = NewError("timeout", "请求超时", WithStatus(504))
	ErrInternal     = NewError("internal_error", "服务内部错误", WithStatus(500))
)

// 组件层哨兵（文档 06 §4）。
var (
	ErrMiss            = NewError("cache.miss", "缓存未命中", WithStatus(404))
	ErrUniqueViolation = NewError("db.unique_violation", "唯一约束冲突", WithStatus(409))
	ErrDeadlock        = NewError("db.deadlock", "数据库冲突", WithStatus(409))
	ErrPayloadTooLarge = NewError("payload_too_large", "请求体过大", WithStatus(413))
)
