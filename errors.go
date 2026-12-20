// 根包 errs re-export（ADR-001，文档 03 §6）：业务代码可直接使用
// risego.ErrXxx / risego.NewError / risego.Wrap，无需引入 errs 包。
// 实体与语义均在 errs 包，本文件仅做引用转发；组件层哨兵
// （ErrMiss/ErrUniqueViolation/ErrDeadlock/ErrPayloadTooLarge）不在公开
// re-export 清单内，仍经 errs 包使用。
package risego

import "github.com/baibanser/risego/v2/errs"

// 框架通用错误哨兵（文档 03 §6 已定清单）。
var (
	ErrInvalid      = errs.ErrInvalid
	ErrNotFound     = errs.ErrNotFound
	ErrUnauthorized = errs.ErrUnauthorized
	ErrForbidden    = errs.ErrForbidden
	ErrConflict     = errs.ErrConflict
	ErrRateLimited  = errs.ErrRateLimited
	ErrTimeout      = errs.ErrTimeout
	ErrInternal     = errs.ErrInternal
)

// NewError 构造业务错误；语义同 errs.NewError（非法 code panic）。
func NewError(code, message string, opts ...errs.Option) *errs.Error {
	return errs.NewError(code, message, opts...)
}

// Wrap 包装底层错误；语义同 errs.Wrap。
func Wrap(err error, code, message string) *errs.Error {
	return errs.Wrap(err, code, message)
}
